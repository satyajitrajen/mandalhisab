package httpapi

import (
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// fromClient replaces RemoteAddr with the client's own address when the request
// came through a trusted proxy. Read right to left: each proxy appends the
// address it saw, so anything left of the first untrusted hop can be forged.
func fromClient(trusted []netip.Prefix, next http.Handler) http.Handler {
	if len(trusted) == 0 {
		return next
	}
	known := func(a netip.Addr) bool {
		for _, p := range trusted {
			if p.Contains(a) {
				return true
			}
		}
		return false
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		client, ok := address(r.RemoteAddr)
		if ok && known(client) {
			hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
			for i := len(hops) - 1; i >= 0 && known(client); i-- {
				hop, ok := address(strings.TrimSpace(hops[i]))
				if !ok {
					break
				}
				client = hop
			}
			r = r.Clone(r.Context())
			r.RemoteAddr = netip.AddrPortFrom(client, 0).String()
		}
		next.ServeHTTP(w, r)
	})
}

func address(s string) (netip.Addr, bool) {
	if p, err := netip.ParseAddrPort(s); err == nil {
		return p.Addr().Unmap().WithZone(""), true
	}
	a, err := netip.ParseAddr(s)
	return a.Unmap().WithZone(""), err == nil
}

type limiter struct {
	sync.Mutex
	until    time.Time
	requests map[string]int
}

// One IPv6 customer usually holds a whole /64.
func (l *limiter) allowHost(remote string, max int) bool {
	key := remote
	if a, ok := address(remote); ok {
		key = a.String()
		if a.Is6() {
			p, _ := a.Prefix(64)
			key = p.String()
		}
	}
	_, ok := l.reserve(key, max)
	return ok
}

// Count concurrent requests before doing expensive verification.
func (l *limiter) reserve(key string, max int) (time.Time, bool) {
	l.Lock()
	defer l.Unlock()
	if time.Now().After(l.until) {
		l.until = time.Now().Add(time.Minute)
		l.requests = make(map[string]int)
	}
	if l.requests[key] >= max {
		return l.until, false
	}
	l.requests[key]++
	return l.until, true
}

// release returns a slot only in the window it was reserved in.
func (l *limiter) release(key string, window time.Time) {
	l.Lock()
	defer l.Unlock()
	if l.until == window {
		l.requests[key]--
	}
}
