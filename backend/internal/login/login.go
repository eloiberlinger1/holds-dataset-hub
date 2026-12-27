// Package login handles the OAuth login flow with Hugging Face and Google. It finds or creates
// an account for the person, starts a session, and moves the votes of the visitor to the account.
// No email address is requested or stored, and the provider's tokens are used once and never
// stored or logged.
package login

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"

	"golang.org/x/oauth2"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/setrsoft/holds-dataset-hub/backend/internal/vote"
)

// SessionCookieName is the cookie that identifies a logged-in account.
const SessionCookieName = "hub_session"

// stateCookieName is the short-lived cookie that holds the state and the PKCE verifier of one
// login attempt.
const stateCookieName = "hub_login"

// stateLifetime is how long a login attempt stays valid.
const stateLifetime = 10 * time.Minute

// sessionLifetime is how long a session stays valid.
const sessionLifetime = 30 * 24 * time.Hour

// maxUserInfoBytes bounds the response of the userinfo endpoint.
const maxUserInfoBytes = 1 << 20

// maxNameRunes is the longest accepted account name.
const maxNameRunes = 100

// Provider describes one OAuth provider. The endpoints are fields so tests can use a fake
// provider with httptest.
type Provider struct {
	Name         string // "huggingface" or "google"
	ClientID     string
	ClientSecret string
	AuthURL      string
	TokenURL     string
	UserInfoURL  string
	Scopes       string
	// NameFromUserInfo extracts the display name from the userinfo response.
	NameFromUserInfo func(userinfo map[string]any) string
}

// HuggingFace returns the provider configuration for Hugging Face.
func HuggingFace(clientID, clientSecret string) Provider {
	// #nosec G101 -- the credentials are passed as parameters, not hardcoded.
	return Provider{
		Name:         "huggingface",
		ClientID:     clientID,
		ClientSecret: clientSecret,
		AuthURL:      "https://huggingface.co/oauth/authorize",
		TokenURL:     "https://huggingface.co/oauth/token",
		UserInfoURL:  "https://huggingface.co/oauth/userinfo",
		Scopes:       "openid profile",
		NameFromUserInfo: func(userinfo map[string]any) string {
			name, _ := userinfo["preferred_username"].(string)
			return name
		},
	}
}

// Google returns the provider configuration for Google.
func Google(clientID, clientSecret string) Provider {
	// #nosec G101 -- the credentials are passed as parameters, not hardcoded.
	return Provider{
		Name:         "google",
		ClientID:     clientID,
		ClientSecret: clientSecret,
		AuthURL:      "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL:     "https://oauth2.googleapis.com/token",
		UserInfoURL:  "https://openidconnect.googleapis.com/v1/userinfo",
		Scopes:       "openid profile",
		NameFromUserInfo: func(userinfo map[string]any) string {
			if given, _ := userinfo["given_name"].(string); given != "" {
				return given
			}
			name, _ := userinfo["name"].(string)
			return name
		},
	}
}

// config returns the oauth2 configuration of the provider. The callback address is
// PUBLIC_URL + /api/login/<provider>/callback.
func (p Provider) config(publicURL string) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     p.ClientID,
		ClientSecret: p.ClientSecret,
		Endpoint: oauth2.Endpoint{
			AuthURL:  p.AuthURL,
			TokenURL: p.TokenURL,
		},
		RedirectURL: publicURL + "/api/login/" + p.Name + "/callback",
		Scopes:      strings.Fields(p.Scopes),
	}
}

// Store reads and writes accounts, logins and sessions in the database.
type Store struct {
	pool        *pgxpool.Pool
	maintainers []string
}

// NewStore returns a store on the given pool. maintainers are Hugging Face user IDs.
func NewStore(pool *pgxpool.Pool, maintainers []string) *Store {
	return &Store{pool: pool, maintainers: maintainers}
}

// AccountBySession returns the account of the session with this token hash, or false when there
// is no valid session.
func (s *Store) AccountBySession(ctx context.Context, tokenHash []byte) (accountID int64, name string, found bool, err error) {
	row := s.pool.QueryRow(ctx, `SELECT a.id, a.name FROM session s
		JOIN account a ON a.id = s.account_id
		WHERE s.token_hash = $1 AND s.expires_at > now()`, tokenHash)
	if err := row.Scan(&accountID, &name); errors.Is(err, pgx.ErrNoRows) {
		return 0, "", false, nil
	} else if err != nil {
		return 0, "", false, err
	}
	return accountID, name, true, nil
}

// IsMaintainer reports whether the account belongs to a maintainer. Only a Hugging Face login counts: the subject of
// a Google login says nothing about a Hugging Face user.
func (s *Store) IsMaintainer(ctx context.Context, accountID int64) (bool, error) {
	var isMaintainer bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM account_login
		WHERE account_id = $1 AND provider = 'huggingface' AND subject = ANY($2))`, accountID, s.maintainers).Scan(&isMaintainer)
	return isMaintainer, err
}

// DeleteSession removes a session.
func (s *Store) DeleteSession(ctx context.Context, tokenHash []byte) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM session WHERE token_hash = $1`, tokenHash)
	return err
}

// finishLogin finds or creates the account for (provider, subject), updates its name, starts a
// session, and moves the visitor's votes to the account in one transaction. It returns the new
// session token and the account id.
//
// A transaction-level advisory lock on (provider, subject) serializes concurrent logins of the
// same person: the first one creates the account, the others find it. The visitor's row is
// locked too, so a vote cast at the same time waits and then finds the visitor gone.
func (s *Store) finishLogin(ctx context.Context, provider, subject, name string, visitorTokenHash []byte) (token string, accountID int64, err error) {
	token, err = vote.NewToken()
	if err != nil {
		return "", 0, err
	}
	tokenHash := vote.HashToken(token)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Serialize logins of the same person.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, provider+":"+subject); err != nil {
		return "", 0, err
	}

	var loginAccountID int64
	err = tx.QueryRow(ctx, `SELECT account_id FROM account_login WHERE provider = $1 AND subject = $2`, provider, subject).Scan(&loginAccountID)
	if errors.Is(err, pgx.ErrNoRows) {
		if err := tx.QueryRow(ctx, `INSERT INTO account (name) VALUES ($1) RETURNING id`, name).Scan(&loginAccountID); err != nil {
			return "", 0, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO account_login (provider, subject, account_id) VALUES ($1, $2, $3)`, provider, subject, loginAccountID); err != nil {
			return "", 0, err
		}
	} else if err != nil {
		return "", 0, err
	}
	accountID = loginAccountID

	if _, err := tx.Exec(ctx, `UPDATE account SET name = $1 WHERE id = $2`, name, accountID); err != nil {
		return "", 0, err
	}

	// Start the session and remove the expired ones.
	if _, err := tx.Exec(ctx, `INSERT INTO session (token_hash, account_id, expires_at) VALUES ($1, $2, now() + $3::interval)`,
		tokenHash, accountID, sessionLifetime.String()); err != nil {
		return "", 0, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM session WHERE expires_at <= now()`); err != nil {
		return "", 0, err
	}

	// Move the visitor's votes to the account. The visitor's row is locked so that a vote cast
	// at the same time waits and then finds the visitor gone.
	if len(visitorTokenHash) > 0 {
		var visitorID int64
		err := tx.QueryRow(ctx, `SELECT id FROM visitor WHERE token_hash = $1 FOR UPDATE`, visitorTokenHash).Scan(&visitorID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			// The visitor is already gone (another login moved its votes): nothing to move.
		case err != nil:
			return "", 0, err
		default:
			// For conflicting holds, if the visitor's vote is more recent, copy its values to the
			// account's vote.
			if _, err := tx.Exec(ctx, `UPDATE vote a SET
				manufacturer = v.manufacturer, model = v.model,
				type = v.type, size = v.size, updated_at = v.updated_at
				FROM vote v
				WHERE a.account_id = $1 AND v.visitor_id = $2 AND a.hold_id = v.hold_id
				AND v.updated_at > a.updated_at`, accountID, visitorID); err != nil {
				return "", 0, err
			}
			// Delete the visitor's votes on holds where the account already has a vote.
			if _, err := tx.Exec(ctx, `DELETE FROM vote v WHERE v.visitor_id = $2
				AND EXISTS (SELECT 1 FROM vote a WHERE a.account_id = $1 AND a.hold_id = v.hold_id)`, accountID, visitorID); err != nil {
				return "", 0, err
			}
			// Move the remaining visitor votes to the account.
			if _, err := tx.Exec(ctx, `UPDATE vote SET account_id = $1, visitor_id = NULL WHERE visitor_id = $2`, accountID, visitorID); err != nil {
				return "", 0, err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM visitor WHERE id = $1`, visitorID); err != nil {
				return "", 0, err
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return "", 0, err
	}
	return token, accountID, nil
}

// ReadSessionToken returns the SHA-256 of the session token in the request cookie, or false
// when the cookie is missing or malformed.
func ReadSessionToken(r *http.Request) ([]byte, bool) {
	cookie, err := r.Cookie(SessionCookieName)
	if err != nil {
		return nil, false
	}
	return vote.ParseToken(cookie.Value)
}

// WriteSessionCookie sets the session cookie: HttpOnly, SameSite=Lax, path /, 30 days. Secure
// is true when the website is reached over https.
func WriteSessionCookie(w http.ResponseWriter, token string, secure bool) {
	// #nosec G124 -- Secure follows the address of the website: http in development, https in
	// production.
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(sessionLifetime.Seconds()),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// ClearSessionCookie removes the session cookie.
func ClearSessionCookie(w http.ResponseWriter) {
	// #nosec G124 -- clearing a cookie does not need Secure.
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// state holds the state and the PKCE verifier of one login attempt, stored in a cookie.
type state struct {
	State    string
	Verifier string
	Hold     string // optional hold id to return to after the login
}

// encodeState serializes the state to base64url JSON.
func encodeState(s state) (string, error) {
	data, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

// decodeState parses the state from its cookie value.
func decodeState(value string) (state, bool) {
	data, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return state{}, false
	}
	var s state
	if err := json.Unmarshal(data, &s); err != nil || s.State == "" || s.Verifier == "" {
		return state{}, false
	}
	return s, true
}

// newState generates a random state and a PKCE verifier using the oauth2 package helpers.
func newState(hold string) (state, error) {
	verifier := oauth2.GenerateVerifier()
	stateBytes := make([]byte, 32)
	if _, err := rand.Read(stateBytes); err != nil {
		return state{}, err
	}
	return state{
		State:    base64.RawURLEncoding.EncodeToString(stateBytes),
		Verifier: verifier,
		Hold:     hold,
	}, nil
}

// writeStateCookie sets the short-lived cookie that holds the state and the PKCE verifier.
func writeStateCookie(w http.ResponseWriter, value string, secure bool) {
	// #nosec G124 -- Secure follows the address of the website.
	http.SetCookie(w, &http.Cookie{
		Name:     stateCookieName,
		Value:    value,
		Path:     "/api/login",
		MaxAge:   int(stateLifetime.Seconds()),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// clearStateCookie removes the state cookie.
func clearStateCookie(w http.ResponseWriter) {
	// #nosec G124 -- clearing a cookie does not need Secure.
	http.SetCookie(w, &http.Cookie{
		Name:     stateCookieName,
		Value:    "",
		Path:     "/api/login",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// readState reads the state cookie from the request.
func readState(r *http.Request) (state, bool) {
	cookie, err := r.Cookie(stateCookieName)
	if err != nil {
		return state{}, false
	}
	return decodeState(cookie.Value)
}

// AuthorizationURL builds the authorization URL of the provider, with state and PKCE.
func (p Provider) AuthorizationURL(publicURL string, s state) string {
	cfg := p.config(publicURL)
	return cfg.AuthCodeURL(s.State,
		oauth2.S256ChallengeOption(s.Verifier),
	)
}

// userinfo exchanges the code for a token and reads the userinfo endpoint. The provider's
// tokens are used once and never stored or logged. The HTTP client with its time limit is
// passed through the context.
func (p Provider) userinfo(ctx context.Context, publicURL, code, verifier string) (map[string]any, error) {
	cfg := p.config(publicURL)
	token, err := cfg.Exchange(ctx, code,
		oauth2.VerifierOption(verifier),
	)
	if err != nil {
		return nil, fmt.Errorf("exchange the code: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.UserInfoURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token.AccessToken)
	res, err := oauth2.NewClient(ctx, nil).Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("userinfo: %s", res.Status)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxUserInfoBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxUserInfoBytes {
		return nil, errors.New("userinfo response is too large")
	}
	var userinfo map[string]any
	if err := json.Unmarshal(body, &userinfo); err != nil {
		return nil, err
	}
	return userinfo, nil
}

// subject returns the identity of the person: the "sub" of the userinfo.
func subject(userinfo map[string]any) (string, error) {
	sub, _ := userinfo["sub"].(string)
	if sub == "" {
		return "", errors.New("userinfo has no sub")
	}
	return sub, nil
}

// displayName returns the name to store on the account: trimmed, without control characters,
// cut by characters (not bytes) to at most maxNameRunes.
func (p Provider) displayName(userinfo map[string]any) (string, error) {
	name := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(p.NameFromUserInfo(userinfo)))
	// Cut by characters, not bytes, to keep valid UTF-8. Trim last: the cut can leave a space at the end.
	runes := []rune(name)
	name = strings.TrimSpace(string(runes[:min(len(runes), maxNameRunes)]))
	if name == "" {
		return "", errors.New("userinfo has no name")
	}
	return name, nil
}

// constantTimeEqual compares two strings in constant time.
func constantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// parseHoldID validates the optional hold query parameter: digits only.
func parseHoldID(raw string) (string, bool) {
	if raw == "" {
		return "", true
	}
	for _, r := range raw {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	return raw, true
}
