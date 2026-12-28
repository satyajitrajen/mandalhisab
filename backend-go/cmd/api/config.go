package main

import (
	"errors"
	"fmt"
	"net"
	netmail "net/mail"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"mandalhisab/internal/httpapi"
	"mandalhisab/internal/jobs"
	"mandalhisab/internal/mail"
	"mandalhisab/internal/push"
	"mandalhisab/internal/registration"
)

// options reads the variable names Laravel already uses. An integration that is
// only partly configured stops the server from starting, instead of failing later.
func options(env func(string) string) (httpapi.Options, error) {
	var o httpapi.Options
	or := func(key, fallback string) string {
		if v := env(key); v != "" {
			return v
		}
		return fallback
	}
	complete := func(keys ...string) (bool, error) {
		set := 0
		for _, k := range keys {
			if env(k) != "" {
				set++
			}
		}
		if set != 0 && set != len(keys) {
			return false, fmt.Errorf("set all of %v or none", keys)
		}
		return set > 0, nil
	}
	for _, v := range strings.FieldsFunc(env("MANDAL_TRUSTED_PROXIES"), func(r rune) bool { return r == ',' || r == ' ' }) {
		prefix, err := netip.ParsePrefix(v)
		if err != nil {
			addr, bad := netip.ParseAddr(v)
			if bad != nil {
				return o, errors.New("MANDAL_TRUSTED_PROXIES needs addresses or CIDR ranges")
			}
			prefix = netip.PrefixFrom(addr, addr.BitLen())
		}
		if prefix.Bits() == 0 {
			return o, errors.New("MANDAL_TRUSTED_PROXIES must not trust every address")
		}
		o.TrustedProxies = append(o.TrustedProxies, prefix.Masked())
	}
	c := &o.Registration
	amount, err := strconv.ParseInt(or("RAZORPAY_REGISTRATION_AMOUNT_PAISE", "10100"), 10, 64)
	if err != nil || amount < 100 {
		return o, errors.New("RAZORPAY_REGISTRATION_AMOUNT_PAISE must be at least 100")
	}
	days, err := strconv.Atoi(or("REGISTRATION_RENEWAL_WINDOW_DAYS", "30"))
	if err != nil || days < 0 || days > 365 {
		return o, errors.New("REGISTRATION_RENEWAL_WINDOW_DAYS must be 0 to 365")
	}
	c.AmountPaise, c.RenewalDays, c.Currency = amount, days, or("RAZORPAY_CURRENCY", "INR")
	if _, err = complete("RAZORPAY_KEY_ID", "RAZORPAY_KEY_SECRET"); err != nil {
		return o, err
	}
	c.Razorpay = registration.Razorpay{KeyID: env("RAZORPAY_KEY_ID"), KeySecret: env("RAZORPAY_KEY_SECRET")}

	if apple, _ := strconv.ParseBool(or("APPLE_IAP_ENABLED", "false")); apple {
		keys := []string{"APPLE_IAP_BUNDLE_ID", "APPLE_IAP_ISSUER_ID", "APPLE_IAP_KEY_ID", "APPLE_IAP_PRIVATE_KEY_PATH"}
		if ok, err := complete(keys...); err != nil || !ok {
			return o, fmt.Errorf("APPLE_IAP_ENABLED needs %v", keys)
		}
		raw, err := os.ReadFile(env("APPLE_IAP_PRIVATE_KEY_PATH"))
		if err != nil {
			return o, errors.New("cannot read APPLE_IAP_PRIVATE_KEY_PATH")
		}
		key, err := registration.ParseAppleKey(raw)
		if err != nil {
			return o, err
		}
		c.Apple = &registration.Apple{BundleID: env(keys[0]), IssuerID: env(keys[1]), KeyID: env(keys[2]), Key: key,
			ProductID: or("APPLE_IAP_PRODUCT_ID", "mandal.registration.yearly")}
	}

	if v := env("MANDAL_PUBLIC_URL"); v != "" {
		u, err := url.Parse(v)
		if err != nil || u.Host == "" || u.Path != "" && u.Path != "/" || u.Scheme != "https" && !(u.Scheme == "http" && local(u.Hostname())) {
			return o, errors.New("MANDAL_PUBLIC_URL must be an https origin")
		}
		o.PublicURL = u.Scheme + "://" + u.Host
	}
	if ok, err := complete("MAIL_HOST", "MAIL_FROM_ADDRESS"); err != nil {
		return o, err
	} else if ok {
		if o.PublicURL == "" {
			return o, errors.New("recovery email needs MANDAL_PUBLIC_URL")
		}
		if _, err = complete("MAIL_USERNAME", "MAIL_PASSWORD"); err != nil {
			return o, err
		}
		from, err := netmail.ParseAddress(env("MAIL_FROM_ADDRESS"))
		if err != nil {
			return o, errors.New("MAIL_FROM_ADDRESS is not an email address")
		}
		o.Mail = mail.SMTP{Host: env("MAIL_HOST"), Port: or("MAIL_PORT", "587"), Username: env("MAIL_USERNAME"), Password: env("MAIL_PASSWORD"),
			From: netmail.Address{Name: or("MAIL_FROM_NAME", "MandalHishob"), Address: from.Address}}
	}
	number := func(key string) (int, error) {
		n, err := strconv.Atoi(or(key, "0"))
		if err != nil || n < 0 {
			return 0, errors.New(key + " must be a whole number")
		}
		return n, nil
	}
	o.Release = httpapi.Release{Version: or("APP_LATEST_VERSION", "1.0.0"), MinVersion: or("APP_MIN_SUPPORTED_VERSION", "1.0.0")}
	if o.Release.Build, err = number("APP_LATEST_BUILD_NUMBER"); err != nil {
		return o, err
	}
	if o.Release.Build > 0 && o.PublicURL == "" {
		return o, errors.New("APP_LATEST_BUILD_NUMBER needs MANDAL_PUBLIC_URL for the download link")
	}
	if o.Release.MinBuild, err = number("APP_MIN_SUPPORTED_BUILD_NUMBER"); err != nil {
		return o, err
	}
	if o.Release.Force, err = strconv.ParseBool(or("APP_FORCE_UPDATE", "false")); err != nil {
		return o, errors.New("APP_FORCE_UPDATE must be true or false")
	}
	if o.Release.SizeMB, err = strconv.ParseFloat(or("APP_APK_SIZE_MB", "0"), 64); err != nil {
		return o, errors.New("APP_APK_SIZE_MB must be a number")
	}
	if o.WebRoot = env("MANDAL_WEB_ROOT"); o.WebRoot != "" {
		if _, err := os.Stat(filepath.Join(o.WebRoot, "index.html")); err != nil {
			return o, errors.New("MANDAL_WEB_ROOT has no index.html")
		}
	}
	return o, nil
}

// firebase returns nil when notifications are switched off.
func firebase(env func(string) string) (jobs.Pusher, error) {
	if on, _ := strconv.ParseBool(env("FIREBASE_ENABLED")); !on {
		return nil, nil
	}
	raw, err := os.ReadFile(env("FIREBASE_CREDENTIALS"))
	if err != nil {
		return nil, errors.New("cannot read FIREBASE_CREDENTIALS")
	}
	return push.Parse(raw)
}

func local(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}
