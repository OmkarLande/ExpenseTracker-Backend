package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientIP(t *testing.T) {
	for _, c := range []struct{ remote, xff, want string }{
		{"203.0.113.7:5001", "", "203.0.113.7"},
		{"203.0.113.7:5001", "198.51.100.1", "203.0.113.7"},              // not our proxy: header ignored
		{"172.18.0.2:5001", "198.51.100.1", "198.51.100.1"},              // Caddy
		{"172.18.0.2:5001", "1.2.3.4, 198.51.100.1", "198.51.100.1"},     // client-sent entry ignored
		{"172.18.0.2:5001", "198.51.100.1, 172.18.0.9", "198.51.100.1"},  // our own extra hop skipped
		{"172.18.0.2:5001", "", "172.18.0.2"},                            // internal caller
		{"172.18.0.2:5001", "junk", "172.18.0.2"},                        //
		{"[::ffff:172.18.0.2]:5001", "198.51.100.1", "198.51.100.1"},     // IPv4 seen as IPv6
		{"172.18.0.2:5001", "2001:db8:1:2:aaaa::1", "2001:db8:1:2::/64"}, //
		{"[2001:db8:1:2:bbbb::9]:5001", "", "2001:db8:1:2::/64"},         // same customer, same key
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := clientIP(r); got != c.want {
			t.Errorf("%s via %q = %s, want %s", c.remote, c.xff, got, c.want)
		}
	}
}

func TestRateLimitCountsAcrossConnections(t *testing.T) {
	h := RateLimitMiddleware(0.001, 2)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	get := func(remote string) int {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if a, b, c := get("203.0.113.7:1"), get("203.0.113.7:2"), get("203.0.113.7:3"); a != 200 || b != 200 || c != 429 {
		t.Fatalf("got %d %d %d, want 200 200 429", a, b, c)
	}
	if c := get("203.0.113.8:1"); c != 200 {
		t.Fatalf("another client was limited: %d", c)
	}
}
