package login

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/oauth2"

	"github.com/setrsoft/holds-dataset-hub/backend/internal/vote"
)

// Handlers are the HTTP endpoints of the login flow. They are always registered; when no
// provider is configured, Start and Callback answer 404 and Me returns an empty logins list.
type Handlers struct {
	Store     *Store
	Providers map[string]Provider // keyed by provider name, only the configured ones
	PublicURL string
	Log       *slog.Logger
}

// NewHandlers returns the login handlers. providers maps provider names to their configuration;
// an empty map disables the login flow but keeps /api/me and /api/logout available.
func NewHandlers(store *Store, providers map[string]Provider, publicURL string, log *slog.Logger) *Handlers {
	return &Handlers{
		Store:     store,
		Providers: providers,
		PublicURL: publicURL,
		Log:       log,
	}
}

// secure reports whether the website is reached over https, which makes cookies Secure.
func (h *Handlers) secure() bool {
	return strings.HasPrefix(h.PublicURL, "https://")
}

// provider reads the provider name from the path and checks it is configured.
func (h *Handlers) provider(r *http.Request) (Provider, bool) {
	name := chi.URLParam(r, "provider")
	p, ok := h.Providers[name]
	return p, ok
}

// Start handles GET /api/login/{provider}?hold=12: it redirects to the provider's authorization
// page. The hold is optional, digits only, and kept in the state cookie to return to after the
// login.
func (h *Handlers) Start(w http.ResponseWriter, r *http.Request) {
	p, ok := h.provider(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	hold, ok := parseHoldID(r.URL.Query().Get("hold"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_hold")
		return
	}
	s, err := newState(hold)
	if err != nil {
		h.logError(r, "cannot create the login state", err)
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	encoded, err := encodeState(s)
	if err != nil {
		h.logError(r, "cannot encode the login state", err)
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	writeStateCookie(w, encoded, h.secure())
	// #nosec G710 -- the redirect URL is built from the provider's trusted configuration, not
	// from request data.
	http.Redirect(w, r, p.AuthorizationURL(h.PublicURL, s), http.StatusFound)
}

// Callback handles GET /api/login/{provider}/callback: it verifies the state, exchanges the
// code, finds or creates the account, starts a session, moves the visitor's votes, and redirects
// to / or /?hold=12. On any failure it redirects to /?login=failed. It never redirects to an
// address taken from the request.
func (h *Handlers) Callback(w http.ResponseWriter, r *http.Request) {
	p, ok := h.provider(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	fail := func() {
		clearStateCookie(w)
		http.Redirect(w, r, "/?login=failed", http.StatusFound)
	}

	s, ok := readState(r)
	if !ok {
		h.logError(r, "login callback without a state cookie", nil)
		fail()
		return
	}
	clearStateCookie(w)

	// Compare the state in constant time before looking at the error parameter.
	if !constantTimeEqual(r.URL.Query().Get("state"), s.State) {
		h.logError(r, "login state mismatch", nil)
		fail()
		return
	}
	// The person refused the login or an error came back from the provider.
	if errParam := r.URL.Query().Get("error"); errParam != "" {
		h.logError(r, "login refused by the person or provider error", errors.New(errParam))
		fail()
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" {
		h.logError(r, "login callback without a code", nil)
		fail()
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	// Pass the HTTP client with its time limit through the context for the token exchange.
	ctx = context.WithValue(ctx, oauth2.HTTPClient, &http.Client{Timeout: 10 * time.Second})
	userinfo, err := p.userinfo(ctx, h.PublicURL, code, s.Verifier)
	if err != nil {
		h.logError(r, "cannot read the userinfo", err)
		fail()
		return
	}
	sub, err := subject(userinfo)
	if err != nil {
		h.logError(r, "userinfo has no subject", err)
		fail()
		return
	}
	name, err := p.displayName(userinfo)
	if err != nil {
		h.logError(r, "userinfo has no name", err)
		fail()
		return
	}

	// The visitor may have votes to move to the account. The visitor cookie is removed
	// afterwards, whether or not there was one.
	var visitorTokenHash []byte
	if cookie, err := r.Cookie(vote.CookieName); err == nil {
		if hash, ok := vote.ParseToken(cookie.Value); ok {
			visitorTokenHash = hash
		}
	}
	token, _, err := h.Store.finishLogin(ctx, p.Name, sub, name, visitorTokenHash)
	if err != nil {
		h.logError(r, "cannot finish the login", err)
		fail()
		return
	}

	WriteSessionCookie(w, token, h.secure())
	clearVisitorCookie(w)
	// Redirect once: to the hold when there is one, otherwise to the home page.
	target := "/"
	if s.Hold != "" {
		target = "/?hold=" + s.Hold
	}
	http.Redirect(w, r, target, http.StatusFound)
}

// Logout handles POST /api/logout: it deletes the session and the cookie.
func (h *Handlers) Logout(w http.ResponseWriter, r *http.Request) {
	if hash, ok := ReadSessionToken(r); ok {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if err := h.Store.DeleteSession(ctx, hash); err != nil {
			h.logError(r, "cannot delete the session", err)
		}
	}
	ClearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

// Me handles GET /api/me: it returns the account (or null) and the offered login providers
// (empty when none is configured).
func (h *Handlers) Me(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	// The offered providers, sorted by name. Empty when no provider is configured.
	offered := make([]string, 0, len(h.Providers))
	for name := range h.Providers {
		offered = append(offered, name)
	}
	slices.Sort(offered)

	resp := map[string]any{
		"account": nil,
		"logins":  offered,
	}
	hash, ok := ReadSessionToken(r)
	if !ok {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	accountID, name, found, err := h.Store.AccountBySession(ctx, hash)
	if err != nil {
		h.logError(r, "cannot find the session", err)
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	if !found {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	isMaintainer, err := h.Store.IsMaintainer(ctx, accountID)
	if err != nil {
		h.logError(r, "cannot check for a maintainer", err)
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	resp["account"] = map[string]any{"name": name, "is_maintainer": isMaintainer}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handlers) logError(r *http.Request, msg string, err error) {
	args := []any{"path", r.URL.Path}
	if err != nil {
		args = append(args, "error", err)
	}
	h.Log.ErrorContext(r.Context(), msg, args...)
}

// clearVisitorCookie removes the visitor cookie.
func clearVisitorCookie(w http.ResponseWriter) {
	// #nosec G124 -- clearing a cookie does not need Secure.
	http.SetCookie(w, &http.Cookie{
		Name:     vote.CookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
