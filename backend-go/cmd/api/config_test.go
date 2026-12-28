package main

import "testing"

func TestOptions(t *testing.T) {
	base := map[string]string{"RAZORPAY_KEY_ID": "id", "RAZORPAY_KEY_SECRET": "secret", "MAIL_HOST": "smtp.example.test",
		"MAIL_FROM_ADDRESS": "a@example.test", "MANDAL_PUBLIC_URL": "https://example.test/"}
	load := func(changes map[string]string) error {
		o, err := options(func(k string) string {
			if v, ok := changes[k]; ok {
				return v
			}
			return base[k]
		})
		if err == nil && o.PublicURL != "" && o.PublicURL != "https://example.test" {
			t.Error(o.PublicURL)
		}
		return err
	}
	if err := load(map[string]string{"MANDAL_TRUSTED_PROXIES": "127.0.0.1, 10.0.0.0/8 ::1"}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []map[string]string{{"RAZORPAY_KEY_SECRET": ""}, {"MAIL_HOST": ""}, {"MANDAL_PUBLIC_URL": "http://example.test"},
		{"APPLE_IAP_ENABLED": "true"}, {"RAZORPAY_REGISTRATION_AMOUNT_PAISE": "101 rupees"}, {"MAIL_USERNAME": "only"},
		{"MANDAL_TRUSTED_PROXIES": "0.0.0.0/0"}, {"MANDAL_TRUSTED_PROXIES": "proxy.local"},
		{"APP_LATEST_BUILD_NUMBER": "ten"}, {"APP_FORCE_UPDATE": "maybe"}, {"APP_APK_SIZE_MB": "big"}, {"MANDAL_WEB_ROOT": t.TempDir()},
		{"APP_LATEST_BUILD_NUMBER": "11", "MANDAL_PUBLIC_URL": "", "MAIL_HOST": "", "MAIL_FROM_ADDRESS": ""}} {
		if load(bad) == nil {
			t.Error("accepted", bad)
		}
	}
	if o, err := options(func(string) string { return "" }); err != nil || o.Mail != nil || o.Registration.Apple != nil {
		t.Error("empty settings must start with integrations off", err)
	}
	if p, err := firebase(func(string) string { return "" }); err != nil || p != nil {
		t.Error("push must be off by default", err)
	}
	if _, err := firebase(func(k string) string { return map[string]string{"FIREBASE_ENABLED": "true"}[k] }); err == nil {
		t.Error("accepted push without credentials")
	}
}
