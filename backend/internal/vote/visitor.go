package vote

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net"
	"net/http"
	"sync"
	"time"
)

// CookieName is the cookie that identifies a visitor.
const CookieName = "hub_visitor"

// tokenBytes is the length of a visitor token in bytes.
const tokenBytes = 32

// NewToken returns a new visitor token: 32 random bytes, base64url encoded. Only its hash is
// ever stored, so the token itself cannot be recovered from the database.
func NewToken() (string, error) {
	var buf [tokenBytes]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf[:]), nil
}

// HashToken returns the SHA-256 of a token, the only form stored in the database.
func HashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// ParseToken validates a cookie value and returns the SHA-256 of the token. A malformed value
// is not a token.
func ParseToken(value string) ([]byte, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(raw) != tokenBytes {
		return nil, false
	}
	return HashToken(value), true
}

// ReadToken returns the SHA-256 of the visitor token in the request cookie, or false when the
// cookie is missing or malformed. An unknown cookie is treated as no cookie by the caller.
func ReadToken(r *http.Request) ([]byte, bool) {
	cookie, err := r.Cookie(CookieName)
	if err != nil {
		return nil, false
	}
	return ParseToken(cookie.Value)
}

// WriteCookie sets the visitor cookie: HttpOnly, SameSite=Lax, path /, one year. Secure is true
// when the website is reached over https.
func WriteCookie(w http.ResponseWriter, token string, secure bool) {
	// #nosec G124 -- Secure follows the address of the website: http in development, https in
	// production.
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int((365 * 24 * time.Hour).Seconds()),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// ClientAddress returns the address of the request: the X-Real-IP header set by the proxy, or
// RemoteAddr without its port.
func ClientAddress(r *http.Request) string {
	if ip := r.Header.Get("X-Real-IP"); ip != "" {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// AddressKey normalizes an address for the limit: an IPv6 address counts by its /64, so one
// provider cannot create many visitors with different addresses.
func AddressKey(address string) string {
	ip := net.ParseIP(address)
	if ip == nil {
		return address
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	return ip.Mask(net.CIDRMask(64, 128)).String()
}

const (
	// maxVisitorsPerAddress is how many visitors one address can create in visitorWindow.
	maxVisitorsPerAddress = 20
	// visitorWindow is the period of the address limit.
	visitorWindow = 24 * time.Hour
	// sweepAfter bounds the memory of the limiter: past this many addresses, the expired
	// entries of all of them are removed.
	sweepAfter = 4096
)

// AddressLimiter keeps in memory how many visitors each address created recently. It is never
// written to the database or the log.
type AddressLimiter struct {
	mu      sync.Mutex
	now     func() time.Time
	entries map[string][]time.Time
}

// NewAddressLimiter returns a limiter with an injectable clock, for tests.
func NewAddressLimiter(now func() time.Time) *AddressLimiter {
	return &AddressLimiter{now: now, entries: map[string][]time.Time{}}
}

// Allow records a new visitor of the address key and returns ErrTooMany when the address
// already created maxVisitorsPerAddress visitors in the last 24 hours.
func (l *AddressLimiter) Allow(key string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cutoff := now.Add(-visitorWindow)
	kept := recent(l.entries[key], cutoff)
	if len(kept) >= maxVisitorsPerAddress {
		l.entries[key] = kept
		return ErrTooMany
	}
	l.entries[key] = append(kept, now)
	if len(l.entries) > sweepAfter {
		l.sweep(cutoff)
	}
	return nil
}

// recent drops the entries older than the cutoff.
func recent(times []time.Time, cutoff time.Time) []time.Time {
	kept := times[:0]
	for _, t := range times {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	return kept
}

func (l *AddressLimiter) sweep(cutoff time.Time) {
	for key, times := range l.entries {
		if kept := recent(times, cutoff); len(kept) == 0 {
			delete(l.entries, key)
		} else {
			l.entries[key] = kept
		}
	}
}
