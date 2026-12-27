package vote

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestTokenRoundTrip(t *testing.T) {
	token, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if len(token) != 43 { // 32 bytes, base64url without padding
		t.Errorf("token length = %d, want 43", len(token))
	}
	hash, ok := ParseToken(token)
	if !ok {
		t.Fatal("ParseToken rejected a new token")
	}
	if string(hash) != string(HashToken(token)) {
		t.Error("ParseToken and HashToken disagree")
	}
	for _, value := range []string{"", "short", "!!!!", strings.Repeat("a", 44)} {
		if _, ok := ParseToken(value); ok {
			t.Errorf("ParseToken(%q) accepted a malformed value", value)
		}
	}
}

func TestReadToken(t *testing.T) {
	token, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	if _, ok := ReadToken(req); ok {
		t.Error("no cookie: ReadToken ok")
	}
	req.Header.Set("Cookie", CookieName+"=malformed")
	if _, ok := ReadToken(req); ok {
		t.Error("malformed cookie: ReadToken ok")
	}
	req = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	req.Header.Set("Cookie", CookieName+"="+token)
	hash, ok := ReadToken(req)
	if !ok || string(hash) != string(HashToken(token)) {
		t.Error("valid cookie not read")
	}
}

func TestWriteCookie(t *testing.T) {
	for _, tt := range []struct {
		name   string
		secure bool
		want   string
	}{
		{"http", false, "hub_visitor=token; Path=/; Max-Age=31536000; HttpOnly; SameSite=Lax"},
		{"https", true, "hub_visitor=token; Path=/; Max-Age=31536000; HttpOnly; Secure; SameSite=Lax"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			WriteCookie(rec, "token", tt.secure)
			if got := rec.Header().Get("Set-Cookie"); got != tt.want {
				t.Errorf("Set-Cookie = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestClientAddress(t *testing.T) {
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	req.RemoteAddr = "192.0.2.1:1234"
	if got := ClientAddress(req); got != "192.0.2.1" {
		t.Errorf("RemoteAddr = %q, want 192.0.2.1", got)
	}
	req.Header.Set("X-Real-IP", "203.0.113.7")
	if got := ClientAddress(req); got != "203.0.113.7" {
		t.Errorf("X-Real-IP = %q, want 203.0.113.7", got)
	}
}

func TestAddressKey(t *testing.T) {
	if got := AddressKey("192.0.2.1"); got != "192.0.2.1" {
		t.Errorf("IPv4 = %q, want 192.0.2.1", got)
	}
	// An IPv6 address counts by its /64.
	a := AddressKey("2001:db8:aaaa:bbbb::1")
	b := AddressKey("2001:db8:aaaa:bbbb::2")
	c := AddressKey("2001:db8:aaaa:cccc::1")
	if a != b {
		t.Errorf("same /64: %q != %q", a, b)
	}
	if a == c {
		t.Errorf("different /64: %q == %q", a, c)
	}
	if got := AddressKey("not an address"); got != "not an address" {
		t.Errorf("invalid address = %q", got)
	}
}

func TestAddressLimiter(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	limiter := NewAddressLimiter(func() time.Time { return now })

	key := AddressKey("192.0.2.1")
	for i := 0; i < 20; i++ {
		if err := limiter.Allow(key); err != nil {
			t.Fatalf("visitor %d: %v", i+1, err)
		}
	}
	if err := limiter.Allow(key); !errors.Is(err, ErrTooMany) {
		t.Errorf("21st visitor: got %v, want ErrTooMany", err)
	}
	// Another address is not affected.
	if err := limiter.Allow(AddressKey("192.0.2.2")); err != nil {
		t.Errorf("other address: %v", err)
	}
	// An IPv6 address counts by its /64.
	for i := 0; i < 20; i++ {
		if err := limiter.Allow(AddressKey("2001:db8::" + strconv.Itoa(i+2))); err != nil {
			t.Fatalf("IPv6 visitor %d: %v", i+1, err)
		}
	}
	if err := limiter.Allow(AddressKey("2001:db8::1")); !errors.Is(err, ErrTooMany) {
		t.Errorf("same /64: got %v, want ErrTooMany", err)
	}
	// After 24 hours the old entries are gone.
	now = now.Add(25 * time.Hour)
	if err := limiter.Allow(key); err != nil {
		t.Errorf("after 24 hours: %v", err)
	}
}
