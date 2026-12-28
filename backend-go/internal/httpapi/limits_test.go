package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestClientAddress(t *testing.T) {
	proxies := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("::1/128")}
	for _, c := range []struct {
		name, remote, forwarded, want string
		trusted                       []netip.Prefix
	}{
		{"no proxy configured", "10.0.0.1:5", "203.0.113.9", "10.0.0.1:5", nil},
		{"direct client cannot spoof", "203.0.113.1:5", "198.51.100.1", "203.0.113.1:5", proxies},
		{"one proxy", "10.0.0.1:5", "203.0.113.9", "203.0.113.9:0", proxies},
		{"forged left entry", "10.0.0.1:5", "1.1.1.1, 203.0.113.9, 10.0.0.2", "203.0.113.9:0", proxies},
		{"missing header", "10.0.0.1:5", "", "10.0.0.1:0", proxies},
		{"garbage", "10.0.0.1:5", "1.1.1.1, nonsense", "10.0.0.1:0", proxies},
		{"ipv6", "[::1]:5", "2001:db8::7", "[2001:db8::7]:0", proxies},
		{"mapped proxy", "[::ffff:10.0.0.1]:5", "203.0.113.9", "203.0.113.9:0", proxies},
	} {
		var got string
		h := fromClient(c.trusted, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.RemoteAddr }))
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.forwarded != "" {
			r.Header.Set("X-Forwarded-For", c.forwarded)
		}
		h.ServeHTTP(httptest.NewRecorder(), r)
		if got != c.want {
			t.Errorf("%s: %s", c.name, got)
		}
	}
	var l limiter
	if !l.allowHost("[2001:db8::1]:9", 1) || l.allowHost("[2001:db8::2]:9", 1) || !l.allowHost("[2001:db8:0:1::1]:9", 1) {
		t.Error("an IPv6 /64 must share one limit")
	}
}
