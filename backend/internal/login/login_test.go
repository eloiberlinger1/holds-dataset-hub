package login

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/setrsoft/holds-dataset-hub/backend/internal/database"
	"github.com/setrsoft/holds-dataset-hub/backend/internal/database/dbtest"
	"github.com/setrsoft/holds-dataset-hub/backend/internal/vote"
)

// fakeProvider returns a provider backed by an httptest server. The server answers the token
// and userinfo endpoints with the given subject and name.
func fakeProvider(t *testing.T, subject, nameField, nameValue string) Provider {
	t.Helper()
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.Form.Get("code") == "" || r.Form.Get("code_verifier") == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "fake-token",
			"token_type":   "Bearer",
		})
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fake-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sub":     subject,
			nameField: nameValue,
		})
	})

	return Provider{
		Name:         "huggingface",
		ClientID:     "test-id",
		ClientSecret: "test-secret",
		AuthURL:      server.URL + "/authorize",
		TokenURL:     server.URL + "/token",
		UserInfoURL:  server.URL + "/userinfo",
		Scopes:       "openid profile",
		NameFromUserInfo: func(userinfo map[string]any) string {
			name, _ := userinfo[nameField].(string)
			return name
		},
	}
}

// testAPI returns a router with a fake provider and a real database.
func testAPI(t *testing.T) (http.Handler, *pgxpool.Pool, *Handlers) {
	t.Helper()
	pool := dbtest.New(t)
	ctx := t.Context()
	if _, err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO hold (id, metadata) VALUES (1, '{}'), (2, '{}')`); err != nil {
		t.Fatal(err)
	}
	provider := fakeProvider(t, "user-123", "preferred_username", "testuser")
	store := NewStore(pool, nil)
	var out bytes.Buffer
	h := NewHandlers(store, map[string]Provider{provider.Name: provider}, "http://localhost:5176", slog.New(slog.NewTextHandler(&out, nil)))

	r := chi.NewRouter()
	r.Get("/api/login/{provider}", h.Start)
	r.Get("/api/login/{provider}/callback", h.Callback)
	r.Get("/api/me", h.Me)
	r.Post("/api/logout", h.Logout)
	return r, pool, h
}

// doRequest sends a request through the router and returns the recorder.
func doRequest(t *testing.T, h http.Handler, method, target string, cookies ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, target, nil)
	if len(cookies) > 0 {
		req.Header.Set("Cookie", strings.Join(cookies, "; "))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// startLogin calls GET /api/login/huggingface and returns the state cookie value.
func startLogin(t *testing.T, r http.Handler, hold string) string {
	t.Helper()
	target := "/api/login/huggingface"
	if hold != "" {
		target += "?hold=" + hold
	}
	rec := doRequest(t, r, http.MethodGet, target)
	if rec.Code != http.StatusFound {
		t.Fatalf("Start %s: got %d, want 302", target, rec.Code)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == stateCookieName {
			return c.Value
		}
	}
	t.Fatal("no state cookie set")
	return ""
}

// decodeStateCookie decodes the state from its cookie value.
func decodeStateCookie(t *testing.T, value string) state {
	t.Helper()
	s, ok := decodeState(value)
	if !ok {
		t.Fatal("cannot decode state cookie")
	}
	return s
}

func TestStateRoundTrip(t *testing.T) {
	s, err := newState("12")
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := encodeState(s)
	if err != nil {
		t.Fatal(err)
	}
	decoded, ok := decodeState(encoded)
	if !ok {
		t.Fatal("decodeState failed")
	}
	if decoded.State != s.State || decoded.Verifier != s.Verifier || decoded.Hold != "12" {
		t.Errorf("got %+v, want %+v", decoded, s)
	}
	for _, bad := range []string{"", "!!!!", "aGVsbG8"} {
		if _, ok := decodeState(bad); ok {
			t.Errorf("decodeState(%q) accepted a malformed value", bad)
		}
	}
}

func TestParseHoldID(t *testing.T) {
	for _, tt := range []struct {
		input string
		ok    bool
	}{
		{"", true},
		{"12", true},
		{"0", true},
		{"12a", false},
		{"-1", false},
		{"1.5", false},
		{" 12", false},
	} {
		_, ok := parseHoldID(tt.input)
		if ok != tt.ok {
			t.Errorf("parseHoldID(%q) = %v, want %v", tt.input, ok, tt.ok)
		}
	}
}

func TestWriteSessionCookie(t *testing.T) {
	for _, tt := range []struct {
		name   string
		secure bool
		want   string
	}{
		{"http", false, "hub_session=token; Path=/; Max-Age=2592000; HttpOnly; SameSite=Lax"},
		{"https", true, "hub_session=token; Path=/; Max-Age=2592000; HttpOnly; Secure; SameSite=Lax"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			WriteSessionCookie(rec, "token", tt.secure)
			if got := rec.Header().Get("Set-Cookie"); got != tt.want {
				t.Errorf("Set-Cookie = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestWriteStateCookie(t *testing.T) {
	rec := httptest.NewRecorder()
	writeStateCookie(rec, "value", false)
	got := rec.Header().Get("Set-Cookie")
	if !strings.Contains(got, "hub_login=value") || !strings.Contains(got, "Path=/api/login") ||
		!strings.Contains(got, "Max-Age=600") || !strings.Contains(got, "HttpOnly") ||
		!strings.Contains(got, "SameSite=Lax") {
		t.Errorf("Set-Cookie = %q", got)
	}
	if strings.Contains(got, "Secure") {
		t.Error("cookie is Secure on http")
	}
}

func TestStartRedirectsToProvider(t *testing.T) {
	r, _, h := testAPI(t)

	// One request gives both the state cookie and the redirect URL.
	rec := doRequest(t, r, http.MethodGet, "/api/login/huggingface")
	if rec.Code != http.StatusFound {
		t.Fatalf("Start: got %d, want 302", rec.Code)
	}
	var stateCookie string
	for _, c := range rec.Result().Cookies() {
		if c.Name == stateCookieName {
			stateCookie = c.Value
			if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/api/login" {
				t.Errorf("state cookie attributes: %+v", c)
			}
			if c.Secure {
				t.Error("state cookie is Secure on http")
			}
		}
	}
	if stateCookie == "" {
		t.Fatal("no state cookie set")
	}
	s := decodeStateCookie(t, stateCookie)

	redirectURL := rec.Header().Get("Location")
	if !strings.HasPrefix(redirectURL, h.Providers["huggingface"].AuthURL) {
		t.Errorf("redirect = %q, want to start with %q", redirectURL, h.Providers["huggingface"].AuthURL)
	}
	if !strings.Contains(redirectURL, "state="+s.State) || !strings.Contains(redirectURL, "code_challenge=") {
		t.Errorf("redirect missing state or code_challenge: %q", redirectURL)
	}
}

func TestStartUnknownProvider(t *testing.T) {
	r, _, _ := testAPI(t)
	rec := doRequest(t, r, http.MethodGet, "/api/login/unknown")
	if rec.Code != http.StatusNotFound {
		t.Errorf("got %d, want 404", rec.Code)
	}
}

func TestStartInvalidHold(t *testing.T) {
	r, _, _ := testAPI(t)
	rec := doRequest(t, r, http.MethodGet, "/api/login/huggingface?hold=12a")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("got %d, want 400", rec.Code)
	}
}

func TestCallbackMissingStateCookie(t *testing.T) {
	r, _, _ := testAPI(t)
	rec := doRequest(t, r, http.MethodGet, "/api/login/huggingface/callback?code=abc&state=xyz")
	if rec.Code != http.StatusFound {
		t.Fatalf("got %d, want 302", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/?login=failed" {
		t.Errorf("redirect = %q, want /?login=failed", loc)
	}
}

func TestCallbackWrongState(t *testing.T) {
	r, _, _ := testAPI(t)
	stateCookie := startLogin(t, r, "")
	rec := doRequest(t, r, http.MethodGet, "/api/login/huggingface/callback?code=abc&state=wrong",
		stateCookieName+"="+stateCookie)
	if loc := rec.Header().Get("Location"); loc != "/?login=failed" {
		t.Errorf("redirect = %q, want /?login=failed", loc)
	}
}

func TestCallbackRefusedByPerson(t *testing.T) {
	r, _, _ := testAPI(t)
	stateCookie := startLogin(t, r, "")
	s := decodeStateCookie(t, stateCookie)
	rec := doRequest(t, r, http.MethodGet, "/api/login/huggingface/callback?error=access_denied&state="+s.State,
		stateCookieName+"="+stateCookie)
	if loc := rec.Header().Get("Location"); loc != "/?login=failed" {
		t.Errorf("redirect = %q, want /?login=failed", loc)
	}
}

func TestCallbackProviderError(t *testing.T) {
	r, _, _ := testAPI(t)
	stateCookie := startLogin(t, r, "")
	s := decodeStateCookie(t, stateCookie)
	rec := doRequest(t, r, http.MethodGet, "/api/login/huggingface/callback?error=server_error&state="+s.State,
		stateCookieName+"="+stateCookie)
	if loc := rec.Header().Get("Location"); loc != "/?login=failed" {
		t.Errorf("redirect = %q, want /?login=failed", loc)
	}
}

// TestCallbackRedirectsToHold checks through a real httptest.Server (not just a recorder) that
// the callback redirects to /?hold=12 exactly once. The old code called redirectTo twice and the
// first one won on a real server.
func TestCallbackRedirectsToHold(t *testing.T) {
	r, _, _ := testAPI(t)
	server := httptest.NewServer(r)
	defer server.Close()

	// Start the login and follow the redirect manually to get the state cookie.
	client := &http.Client{
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+"/api/login/huggingface?hold=12", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusFound {
		t.Fatalf("Start: got %d, want 302", res.StatusCode)
	}
	var stateCookie string
	for _, c := range res.Cookies() {
		if c.Name == stateCookieName {
			stateCookie = c.Value
		}
	}
	if stateCookie == "" {
		t.Fatal("no state cookie")
	}
	s := decodeStateCookie(t, stateCookie)

	// Now the callback with the right state.
	callbackURL := server.URL + "/api/login/huggingface/callback?code=fake-code&state=" + s.State
	req, err = http.NewRequestWithContext(t.Context(), http.MethodGet, callbackURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Cookie", stateCookieName+"="+stateCookie)
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusFound {
		t.Fatalf("callback: got %d, want 302", res.StatusCode)
	}
	loc := res.Header.Get("Location")
	if loc != "/?hold=12" {
		t.Errorf("redirect = %q, want /?hold=12 (exactly one redirect)", loc)
	}
}

func TestFullLoginFlow(t *testing.T) {
	r, pool, _ := testAPI(t)
	ctx := t.Context()

	// Start the login.
	stateCookie := startLogin(t, r, "1")
	s := decodeStateCookie(t, stateCookie)
	if s.Hold != "1" {
		t.Errorf("hold = %q, want 1", s.Hold)
	}

	// The callback with the right state and a code.
	rec := doRequest(t, r, http.MethodGet, "/api/login/huggingface/callback?code=fake-code&state="+s.State,
		stateCookieName+"="+stateCookie)
	if rec.Code != http.StatusFound {
		t.Fatalf("callback: got %d, want 302", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/?hold=1" {
		t.Errorf("redirect = %q, want /?hold=1", loc)
	}

	// The session cookie is set.
	var sessionCookie string
	for _, c := range rec.Result().Cookies() {
		if c.Name == SessionCookieName {
			sessionCookie = c.Value
			if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
				t.Errorf("session cookie attributes: %+v", c)
			}
		}
	}
	if sessionCookie == "" {
		t.Fatal("no session cookie set")
	}

	// The account was created.
	var accountName string
	var accountID int64
	if err := pool.QueryRow(ctx, `SELECT a.id, a.name FROM account a
		JOIN account_login l ON l.account_id = a.id
		WHERE l.provider = 'huggingface' AND l.subject = 'user-123'`).Scan(&accountID, &accountName); err != nil {
		t.Fatal(err)
	}
	if accountName != "testuser" {
		t.Errorf("account name = %q, want testuser", accountName)
	}

	// The session was created.
	var sessionCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM session WHERE account_id = $1`, accountID).Scan(&sessionCount); err != nil {
		t.Fatal(err)
	}
	if sessionCount != 1 {
		t.Errorf("got %d sessions, want 1", sessionCount)
	}

	// /api/me returns the account.
	rec = doRequest(t, r, http.MethodGet, "/api/me", SessionCookieName+"="+sessionCookie)
	if rec.Code != 200 {
		t.Fatalf("Me: got %d", rec.Code)
	}
	var me struct {
		Account *struct {
			Name string `json:"name"`
		} `json:"account"`
		Logins []string `json:"logins"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	if me.Account == nil || me.Account.Name != "testuser" {
		t.Errorf("account = %+v, want testuser", me.Account)
	}
	if len(me.Logins) != 1 || me.Logins[0] != "huggingface" {
		t.Errorf("logins = %v, want [huggingface]", me.Logins)
	}
}

func TestSecondLoginSameAccount(t *testing.T) {
	r, pool, _ := testAPI(t)
	ctx := t.Context()

	// First login.
	stateCookie := startLogin(t, r, "")
	s := decodeStateCookie(t, stateCookie)
	rec := doRequest(t, r, http.MethodGet, "/api/login/huggingface/callback?code=fake-code&state="+s.State,
		stateCookieName+"="+stateCookie)
	if rec.Code != http.StatusFound {
		t.Fatalf("first login: got %d", rec.Code)
	}

	// Second login with the same subject.
	stateCookie2 := startLogin(t, r, "")
	s2 := decodeStateCookie(t, stateCookie2)
	rec = doRequest(t, r, http.MethodGet, "/api/login/huggingface/callback?code=fake-code&state="+s2.State,
		stateCookieName+"="+stateCookie2)
	if rec.Code != http.StatusFound {
		t.Fatalf("second login: got %d", rec.Code)
	}

	// There is still one account.
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM account`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Errorf("got %d accounts, want 1", count)
	}
	// There are two sessions.
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM session`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Errorf("got %d sessions, want 2", count)
	}
}

func TestLogout(t *testing.T) {
	r, pool, _ := testAPI(t)
	ctx := t.Context()

	// Login first.
	stateCookie := startLogin(t, r, "")
	s := decodeStateCookie(t, stateCookie)
	rec := doRequest(t, r, http.MethodGet, "/api/login/huggingface/callback?code=fake-code&state="+s.State,
		stateCookieName+"="+stateCookie)
	var sessionCookie string
	for _, c := range rec.Result().Cookies() {
		if c.Name == SessionCookieName {
			sessionCookie = c.Value
		}
	}
	if sessionCookie == "" {
		t.Fatal("no session cookie")
	}

	// Logout.
	rec = doRequest(t, r, http.MethodPost, "/api/logout", SessionCookieName+"="+sessionCookie)
	if rec.Code != http.StatusNoContent {
		t.Errorf("got %d, want 204", rec.Code)
	}
	// The session is deleted.
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM session`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Errorf("got %d sessions after logout, want 0", count)
	}
	// The cookie is cleared.
	for _, c := range rec.Result().Cookies() {
		if c.Name == SessionCookieName && c.MaxAge != -1 {
			t.Error("session cookie was not cleared")
		}
	}
}

func TestExpiredSession(t *testing.T) {
	r, pool, _ := testAPI(t)
	ctx := t.Context()

	// Login first.
	stateCookie := startLogin(t, r, "")
	s := decodeStateCookie(t, stateCookie)
	rec := doRequest(t, r, http.MethodGet, "/api/login/huggingface/callback?code=fake-code&state="+s.State,
		stateCookieName+"="+stateCookie)
	var sessionCookie string
	for _, c := range rec.Result().Cookies() {
		if c.Name == SessionCookieName {
			sessionCookie = c.Value
		}
	}
	if sessionCookie == "" {
		t.Fatal("no session cookie")
	}

	// Expire the session.
	hash := vote.HashToken(sessionCookie)
	if _, err := pool.Exec(ctx, `UPDATE session SET expires_at = now() - interval '1 hour' WHERE token_hash = $1`, hash); err != nil {
		t.Fatal(err)
	}

	// /api/me returns no account.
	rec = doRequest(t, r, http.MethodGet, "/api/me", SessionCookieName+"="+sessionCookie)
	var me struct {
		Account *struct {
			Name string `json:"name"`
		} `json:"account"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	if me.Account != nil {
		t.Errorf("account = %+v, want null for an expired session", me.Account)
	}
}

func TestMovesVotesOnLogin(t *testing.T) {
	r, pool, _ := testAPI(t)
	ctx := t.Context()

	// Create a visitor with votes.
	visitorToken, err := newVisitorToken()
	if err != nil {
		t.Fatal(err)
	}
	var visitorID int64
	if err := pool.QueryRow(ctx, `INSERT INTO visitor (token_hash) VALUES ($1) RETURNING id`, vote.HashToken(visitorToken)).Scan(&visitorID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO vote (hold_id, visitor_id, manufacturer) VALUES (1, $1, 'Aix'), (2, $1, 'Flathold')`, visitorID); err != nil {
		t.Fatal(err)
	}

	// Login with the visitor cookie.
	stateCookie := startLogin(t, r, "")
	s := decodeStateCookie(t, stateCookie)
	rec := doRequest(t, r, http.MethodGet, "/api/login/huggingface/callback?code=fake-code&state="+s.State,
		stateCookieName+"="+stateCookie, vote.CookieName+"="+visitorToken)
	if rec.Code != http.StatusFound {
		t.Fatalf("callback: got %d", rec.Code)
	}

	// The votes moved to the account.
	var accountVotes int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM vote v JOIN account_login l ON l.account_id = v.account_id
		WHERE l.provider = 'huggingface' AND l.subject = 'user-123'`).Scan(&accountVotes); err != nil {
		t.Fatal(err)
	}
	if accountVotes != 2 {
		t.Errorf("got %d account votes, want 2", accountVotes)
	}
	// The visitor is gone.
	var visitorCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM visitor WHERE id = $1`, visitorID).Scan(&visitorCount); err != nil {
		t.Fatal(err)
	}
	if visitorCount != 0 {
		t.Errorf("visitor still exists")
	}
}

func TestMovesVotesWithConflict(t *testing.T) {
	r, pool, _ := testAPI(t)
	ctx := t.Context()

	// Create an account with a vote on hold 1.
	var accountID int64
	if err := pool.QueryRow(ctx, `INSERT INTO account (name) VALUES ('existing') RETURNING id`).Scan(&accountID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO account_login (provider, subject, account_id) VALUES ('huggingface', 'user-123', $1)`, accountID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO vote (hold_id, account_id, manufacturer) VALUES (1, $1, 'Aix')`, accountID); err != nil {
		t.Fatal(err)
	}

	// Create a visitor with votes on holds 1 and 2. The visitor's vote on hold 1 is more recent.
	visitorToken, err := newVisitorToken()
	if err != nil {
		t.Fatal(err)
	}
	var visitorID int64
	if err := pool.QueryRow(ctx, `INSERT INTO visitor (token_hash) VALUES ($1) RETURNING id`, vote.HashToken(visitorToken)).Scan(&visitorID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO vote (hold_id, visitor_id, manufacturer, updated_at) VALUES
		(1, $1, 'Flathold', now()),
		(2, $1, 'Aix', now())`, visitorID); err != nil {
		t.Fatal(err)
	}

	// Login.
	stateCookie := startLogin(t, r, "")
	s := decodeStateCookie(t, stateCookie)
	rec := doRequest(t, r, http.MethodGet, "/api/login/huggingface/callback?code=fake-code&state="+s.State,
		stateCookieName+"="+stateCookie, vote.CookieName+"="+visitorToken)
	if rec.Code != http.StatusFound {
		t.Fatalf("callback: got %d", rec.Code)
	}

	// The account has one vote per hold. On hold 1, the most recently updated vote stays.
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM vote WHERE account_id = $1`, accountID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Errorf("got %d account votes, want 2", count)
	}
	var manufacturer string
	if err := pool.QueryRow(ctx, `SELECT manufacturer FROM vote WHERE hold_id = 1 AND account_id = $1`, accountID).Scan(&manufacturer); err != nil {
		t.Fatal(err)
	}
	if manufacturer != "Flathold" {
		t.Errorf("hold 1 manufacturer = %q, want Flathold (most recent)", manufacturer)
	}
}

func newVisitorToken() (string, error) {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf[:]), nil
}

func TestLogHasNoSecrets(t *testing.T) {
	r, _, h := testAPI(t)
	var out bytes.Buffer
	h.Log = slog.New(slog.NewTextHandler(&out, nil))

	// Trigger a callback failure with a secret in the query.
	stateCookie := startLogin(t, r, "")
	s := decodeStateCookie(t, stateCookie)
	doRequest(t, r, http.MethodGet, "/api/login/huggingface/callback?code=super-secret-code&state="+s.State+"&error=access_denied",
		stateCookieName+"="+stateCookie)

	line := out.String()
	if strings.Contains(line, "super-secret-code") {
		t.Errorf("log holds the code: %q", line)
	}
	if strings.Contains(line, s.State) {
		t.Errorf("log holds the state: %q", line)
	}
}

func TestRedirectStaysOnSite(t *testing.T) {
	r, _, _ := testAPI(t)
	stateCookie := startLogin(t, r, "")
	s := decodeStateCookie(t, stateCookie)
	// The callback redirects to a fixed path, never to a request-supplied address.
	rec := doRequest(t, r, http.MethodGet, "/api/login/huggingface/callback?code=fake-code&state="+s.State+"&redirect_uri=https://evil.example",
		stateCookieName+"="+stateCookie)
	loc := rec.Header().Get("Location")
	if strings.HasPrefix(loc, "http") {
		t.Errorf("redirect to external address: %q", loc)
	}
	if !strings.HasPrefix(loc, "/") {
		t.Errorf("redirect = %q, want a path on the site", loc)
	}
}

// TestConcurrentLoginsSamePerson checks that many logins of the same new person at the same
// time all succeed and give exactly one account. The advisory lock serializes them.
func TestConcurrentLoginsSamePerson(t *testing.T) {
	r, pool, _ := testAPI(t)
	ctx := t.Context()

	const n = 8
	// Start n logins.
	states := make([]struct{ cookie, state string }, n)
	for i := range n {
		cookie := startLogin(t, r, "")
		s := decodeStateCookie(t, cookie)
		states[i] = struct{ cookie, state string }{cookie, s.State}
	}

	// All callbacks at the same time.
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for _, tc := range states {
		wg.Go(func() {
			req := httptest.NewRequestWithContext(ctx, http.MethodGet,
				"/api/login/huggingface/callback?code=fake-code&state="+tc.state, nil)
			req.Header.Set("Cookie", stateCookieName+"="+tc.cookie)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusFound {
				errs <- fmt.Errorf("unexpected status: %d", rec.Code)
				return
			}
			errs <- nil
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}

	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM account`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Errorf("got %d accounts, want 1", count)
	}
	var loginCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM account_login`).Scan(&loginCount); err != nil {
		t.Fatal(err)
	}
	if loginCount != 1 {
		t.Errorf("got %d account_logins, want 1", loginCount)
	}
}

func TestDisplayNameCutsByCharacters(t *testing.T) {
	// A name longer than maxNameRunes with multi-byte characters must be cut by runes, not
	// bytes, and must not contain control characters.
	longName := strings.Repeat("é", maxNameRunes+10) // é is 2 bytes in UTF-8
	p := Provider{
		NameFromUserInfo: func(map[string]any) string { return longName + "\x00\x01" },
	}
	name, err := p.displayName(map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if len([]rune(name)) > maxNameRunes {
		t.Errorf("name has %d runes, want at most %d", len([]rune(name)), maxNameRunes)
	}
	if !strings.Contains(name, "é") {
		t.Error("name lost its multi-byte characters")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			t.Errorf("name contains control character %q", r)
		}
	}
}

func TestMeWithoutProviderConfigured(t *testing.T) {
	// Even with no provider configured, /api/me and /api/logout work.
	pool := dbtest.New(t)
	ctx := t.Context()
	if _, err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	store := NewStore(pool, nil)
	h := NewHandlers(store, map[string]Provider{}, "http://localhost:5176", slog.New(slog.DiscardHandler))

	r := chi.NewRouter()
	r.Get("/api/me", h.Me)
	r.Post("/api/logout", h.Logout)

	rec := doRequest(t, r, http.MethodGet, "/api/me")
	if rec.Code != 200 {
		t.Errorf("GET /api/me: got %d, want 200", rec.Code)
	}
	var me struct {
		Account *struct {
			Name string `json:"name"`
		} `json:"account"`
		Logins []string `json:"logins"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	if me.Account != nil {
		t.Errorf("account = %+v, want null", me.Account)
	}
	if len(me.Logins) != 0 {
		t.Errorf("logins = %v, want []", me.Logins)
	}

	rec = doRequest(t, r, http.MethodPost, "/api/logout")
	if rec.Code != 204 {
		t.Errorf("POST /api/logout: got %d, want 204", rec.Code)
	}
}
