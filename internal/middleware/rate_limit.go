package middleware

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// KeyedLimiter keeps one token bucket per key (an IP, an email). It lives in memory, so it resets on
// restart and only counts for one instance of the API.
type KeyedLimiter struct {
	limit rate.Limit
	burst int

	mu      sync.Mutex
	buckets map[string]*bucket
	swept   time.Time
}

type bucket struct {
	*rate.Limiter
	lastSeen time.Time
}

func NewKeyedLimiter(limit rate.Limit, burst int) *KeyedLimiter {
	return &KeyedLimiter{limit: limit, burst: burst, buckets: map[string]*bucket{}, swept: time.Now()}
}

func (l *KeyedLimiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if now.Sub(l.swept) > time.Minute {
		// A bucket idle this long is full again, so dropping it forgets nothing.
		full := time.Duration(float64(l.burst) / float64(l.limit) * float64(time.Second))
		for k, b := range l.buckets {
			if now.Sub(b.lastSeen) > full {
				delete(l.buckets, k)
			}
		}
		l.swept = now
	}
	b := l.buckets[key]
	if b == nil {
		b = &bucket{Limiter: rate.NewLimiter(l.limit, l.burst)}
		l.buckets[key] = b
	}
	b.lastSeen = now
	return b.Allow()
}

// clientIP is the address to rate limit by. In production every request arrives through Caddy, so
// the connection's own address is the proxy's. X-Forwarded-For is believed only when the connection
// comes from a private address, and is read from the right, past our own hops: entries further left
// are whatever the client sent.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	if internal(addr) {
		hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
		for i := len(hops) - 1; i >= 0; i-- {
			hop, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
			if err != nil {
				break
			}
			if !internal(hop) {
				addr = hop
				break
			}
		}
	}
	addr = addr.Unmap()
	if addr.Is6() { // one IPv6 customer gets a whole /64
		p, _ := addr.Prefix(64)
		return p.String()
	}
	return addr.String()
}

func internal(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsPrivate() || a.IsLoopback()
}

// RateLimitMiddleware allows each client limit requests a second, with bursts up to burst.
func RateLimitMiddleware(limit rate.Limit, burst int) func(http.Handler) http.Handler {
	clients := NewKeyedLimiter(limit, burst)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !clients.Allow(clientIP(r)) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusTooManyRequests)
				w.Write([]byte(`{"error": "too many requests, please wait a moment"}`))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
