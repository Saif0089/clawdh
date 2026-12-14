package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// The gateway is the single place a shared subscription's token is refreshed.
// No client ever rotates it, so two live sessions on one login stop colliding —
// that collision is the whole reason the one-holder model existed, and it is
// what this removes.

var testTokenEndpoint string // set only by tests

// A one-year sign-in (`claude setup-token`) is a bare access token with no
// refresh token: it is served until its year ends and can only be replaced.
var (
	ErrNoRefreshToken = errors.New("this login has no refresh token, so it cannot be renewed: only a new one replaces it")
	ErrTokenRefused   = errors.New("Anthropic refused the token")
)

const (
	tokenEndpoint = "https://platform.claude.com/v1/oauth/token"
	// claudeCodeClientID is Claude Code's public OAuth client id (from the
	// shipped binary). It is not a secret — it is visible in the login URL.
	claudeCodeClientID = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"
	// refreshLead is how long before expiry the token is refreshed, so a request
	// is never served with one about to die mid-stream.
	refreshLead = 10 * time.Minute
)

// Credential is the part of a Claude login the gateway forwards with and rolls
// forward. The refresh token is single-use: each refresh returns a new one, and
// the old one dies — which is exactly why only the gateway may hold it.
type Credential struct {
	AccessToken  string
	RefreshToken string
	ExpiresAt    time.Time
}

func (c Credential) stale(now time.Time) bool {
	return c.AccessToken == "" || !now.Before(c.ExpiresAt.Add(-refreshLead))
}

// newerThan reports whether c was issued after o. Between two credentials for
// the same login only the later one can still be rolled forward — the earlier
// one's refresh token was spent producing it — and an expiry is the issue time
// plus a fixed lifetime, so it orders them.
//
// Adopting a stored credential merely because it differs is what this guards
// against: a store that missed rotations (the database was unreachable while
// the gateway kept refreshing in memory) holds an earlier, spent credential,
// and swapping to it kills a login that was working.
func (c Credential) newerThan(o Credential) bool {
	return c.ExpiresAt.After(o.ExpiresAt)
}

// RefreshError is the token service turning a refresh down, in its own words.
// "Refresh token expired" and "already used" both arrive as a bare 400, and they
// need opposite answers: an expired one is a login that reached the end of its
// life, which no one did anything to cause and only signing in again can fix.
type RefreshError struct {
	Status      string // "400 Bad Request"
	Code        string // OAuth error code, e.g. "invalid_grant"
	Description string // e.g. "Refresh token expired"
}

func (e *RefreshError) Error() string {
	msg := "refreshing the shared login: the token service answered " + e.Status
	switch {
	case e.Code != "" && e.Description != "":
		msg += ": " + e.Code + " (" + e.Description + ")"
	case e.Code != "":
		msg += ": " + e.Code
	}
	return msg
}

// Expired reports that the login's refresh token reached the end of its life.
// Claude logins last about four weeks from the sign-in, however often they are
// refreshed in between, so this is the ordinary end of a shared login.
func (e *RefreshError) Expired() bool {
	return e.Code == "invalid_grant" && strings.Contains(strings.ToLower(e.Description), "expired")
}

// IsLoginExpired reports whether err says a login's refresh token has expired.
func IsLoginExpired(err error) bool {
	var re *RefreshError
	return errors.As(err, &re) && re.Expired()
}

// refresh trades a refresh token for a fresh credential.
func refresh(ctx context.Context, httpc *http.Client, refreshToken string) (Credential, error) {
	body, _ := json.Marshal(map[string]string{
		"grant_type":    "refresh_token",
		"refresh_token": refreshToken,
		"client_id":     claudeCodeClientID,
	})
	ep := tokenEndpoint
	if testTokenEndpoint != "" {
		ep = testTokenEndpoint
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep, bytes.NewReader(body))
	if err != nil {
		return Credential{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpc.Do(req)
	if err != nil {
		return Credential{}, fmt.Errorf("refreshing the shared login: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		// An error reply carries no token, only the service's reason; keep it.
		reason := &RefreshError{Status: resp.Status}
		var body struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		if raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<10)); err == nil && json.Unmarshal(raw, &body) == nil {
			reason.Code, reason.Description = body.Error, body.Description
		}
		return Credential{}, reason
	}
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return Credential{}, err
	}
	if out.AccessToken == "" {
		return Credential{}, fmt.Errorf("the token service returned no access token")
	}
	return Credential{
		AccessToken:  out.AccessToken,
		RefreshToken: out.RefreshToken,
		ExpiresAt:    time.Now().Add(time.Duration(out.ExpiresIn) * time.Second),
	}, nil
}

// Refresh trades a refresh token for a fresh credential against the live token
// endpoint. It is exported for the gateway's `diagnose` command; ordinary
// serving goes through a Manager, which caches and persists. Note the refresh
// token is single-use — a successful call rotates it, so the caller must
// persist the result or the old token is lost.
func Refresh(ctx context.Context, refreshToken string) (Credential, error) {
	return refresh(ctx, &http.Client{Timeout: 30 * time.Second}, refreshToken)
}

// Manager keeps one account's credential fresh and hands out usable access
// tokens. It is the exported handle the DB-backed gateway builds one of per
// shared account.
type Manager = tokenManager

// NewManager builds a token manager for one account's credential. onRefresh
// persists a rotated credential (in practice, sealed back into the database).
func NewManager(access, refreshTok string, expiresAt time.Time, onRefresh func(Credential)) *Manager {
	return newTokenManager(Credential{AccessToken: access, RefreshToken: refreshTok, ExpiresAt: expiresAt}, onRefresh)
}

// Token returns a currently-valid access token, refreshing first if needed.
func (m *Manager) Token(ctx context.Context) (string, error) { return m.get(ctx) }

// Reload gives the manager a way to re-read the stored credential before it
// refreshes. A refresh token is single-use: if anything else rotated this
// credential since the manager loaded it — the panel re-adding the login, or
// `clawdh-server diagnose` testing the refresh — refreshing with the cached
// token would fail and read as a collision. With a reload, the manager adopts
// the stored credential first and only refreshes if that one is stale too.
func (m *Manager) Reload(fn func() (Credential, bool)) { m.reload = fn }

// tokenManager keeps one account's credential fresh. Get returns a usable access
// token, refreshing first if it is close to expiry, and persists a refreshed
// credential through onRefresh so a restart does not lose the rotation.
type tokenManager struct {
	mu        sync.Mutex
	cred      Credential
	httpc     *http.Client
	now       func() time.Time
	onRefresh func(Credential)          // persist the rotated credential (e.g. back to the DB)
	reload    func() (Credential, bool) // re-read the stored credential before refreshing (see Reload)
}

func newTokenManager(cred Credential, onRefresh func(Credential)) *tokenManager {
	return &tokenManager{cred: cred, httpc: &http.Client{Timeout: 30 * time.Second}, now: time.Now, onRefresh: onRefresh}
}

// Renew is called when Anthropic just refused the access token `bad` (a 401
// on a token the clock still calls valid): it answers with a different one.
// Anthropic revokes the previous access token whenever the login's credential
// rotates — a refresh by the panel re-adding the login, by `clawdh-server
// diagnose`, or by the same account being used first-party — so the manager
// first adopts whatever the store holds now, and only if that is the same
// revoked token does it spend the refresh token. A caller whose token is
// already not the current one simply gets the current one.
func (m *Manager) Renew(ctx context.Context, bad string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cred.AccessToken != bad {
		return m.cred.AccessToken, nil // someone renewed it already
	}
	if m.reload != nil {
		if c, ok := m.reload(); ok && c.AccessToken != "" && c.AccessToken != bad && c.newerThan(m.cred) {
			m.cred = c
			return m.cred.AccessToken, nil
		}
	}
	if m.cred.RefreshToken == "" {
		return "", fmt.Errorf("%w: a one-year token cannot be renewed", ErrTokenRefused)
	}
	fresh, err := refresh(ctx, m.httpc, m.cred.RefreshToken)
	if err != nil {
		return "", err
	}
	m.cred = fresh
	if m.onRefresh != nil {
		m.onRefresh(fresh)
	}
	return fresh.AccessToken, nil
}

func (m *tokenManager) get(ctx context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.cred.stale(m.now()) {
		return m.cred.AccessToken, nil
	}
	// Adopt a credential someone else rotated before spending ours (see Reload)
	// — but only a newer one; see newerThan.
	if m.reload != nil {
		if c, ok := m.reload(); ok && c.RefreshToken != "" && c.newerThan(m.cred) {
			m.cred = c
			if !m.cred.stale(m.now()) {
				return m.cred.AccessToken, nil
			}
		}
	}
	if m.cred.RefreshToken == "" {
		if m.cred.AccessToken != "" && m.now().Before(m.cred.ExpiresAt) {
			return m.cred.AccessToken, nil
		}
		return "", ErrNoRefreshToken
	}
	fresh, err := refresh(ctx, m.httpc, m.cred.RefreshToken)
	if err != nil {
		// Fall back to the current token if it has not literally expired yet —
		// a refresh blip should not take the account down.
		if m.cred.AccessToken != "" && m.now().Before(m.cred.ExpiresAt) {
			return m.cred.AccessToken, nil
		}
		return "", err
	}
	m.cred = fresh
	if m.onRefresh != nil {
		m.onRefresh(fresh)
	}
	return fresh.AccessToken, nil
}
