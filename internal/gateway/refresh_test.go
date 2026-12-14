package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The refresh request must carry the grant type, the single-use refresh token,
// and Claude Code's client id — checked against a stand-in token service so no
// real login is rotated.
func TestRefreshRequestShapeAndRotation(t *testing.T) {
	var got map[string]string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		json.NewEncoder(w).Encode(map[string]any{
			"access_token": "new-access", "refresh_token": "new-refresh", "expires_in": 3600,
		})
	}))
	defer ts.Close()

	// Point refresh at the fake by swapping the package endpoint for the test.
	old := testTokenEndpoint
	testTokenEndpoint = ts.URL
	defer func() { testTokenEndpoint = old }()

	cred, err := refresh(context.Background(), ts.Client(), "old-refresh")
	if err != nil {
		t.Fatal(err)
	}
	if got["grant_type"] != "refresh_token" || got["refresh_token"] != "old-refresh" || got["client_id"] != claudeCodeClientID {
		t.Errorf("refresh sent %v", got)
	}
	if cred.AccessToken != "new-access" || cred.RefreshToken != "new-refresh" {
		t.Errorf("rotated credential = %+v", cred)
	}
	if cred.ExpiresAt.Before(time.Now().Add(59 * time.Minute)) {
		t.Errorf("expiry not set from expires_in: %v", cred.ExpiresAt)
	}
}

// The manager refreshes a stale token and hands back the fresh one, persisting it.
func TestTokenManagerRefreshesWhenStale(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"access_token": "fresh", "refresh_token": "r2", "expires_in": 3600})
	}))
	defer ts.Close()
	old := testTokenEndpoint
	testTokenEndpoint = ts.URL
	defer func() { testTokenEndpoint = old }()

	var persisted Credential
	m := newTokenManager(Credential{AccessToken: "expired", RefreshToken: "r1", ExpiresAt: time.Now().Add(-time.Minute)},
		func(c Credential) { persisted = c })
	m.httpc = ts.Client()
	tok, err := m.get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if tok != "fresh" {
		t.Errorf("got %q, want the refreshed token", tok)
	}
	if persisted.RefreshToken != "r2" {
		t.Error("the rotated credential was not persisted")
	}
}

// A credential rotated by another process (diagnose, a re-added login) is
// adopted from the store instead of refreshing with our now-spent token.
func TestTokenManagerAdoptsAReloadedCredentialBeforeRefreshing(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("refresh was called although the store held a fresh credential")
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer ts.Close()
	old := testTokenEndpoint
	testTokenEndpoint = ts.URL
	defer func() { testTokenEndpoint = old }()

	m := newTokenManager(Credential{AccessToken: "expired", RefreshToken: "r1", ExpiresAt: time.Now().Add(-time.Minute)}, nil)
	m.httpc = ts.Client()
	m.Reload(func() (Credential, bool) {
		return Credential{AccessToken: "rotated-elsewhere", RefreshToken: "r2", ExpiresAt: time.Now().Add(time.Hour)}, true
	})
	tok, err := m.get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if tok != "rotated-elsewhere" {
		t.Errorf("got %q, want the credential the store now holds", tok)
	}
}

// A store that missed rotations — the database was unreachable while the
// gateway kept refreshing in memory — holds an earlier credential whose refresh
// token is already spent. The manager must keep rolling its own forward, not
// swap to that one: on 2026-09-28 the running gateway would have done exactly
// that to every shared login the moment the database came back.
func TestTokenManagerNeverAdoptsAnOlderStoredCredential(t *testing.T) {
	var usedRefresh string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got map[string]string
		json.NewDecoder(r.Body).Decode(&got)
		usedRefresh = got["refresh_token"]
		json.NewEncoder(w).Encode(map[string]any{"access_token": "fresh", "refresh_token": "r-next", "expires_in": 28800})
	}))
	defer ts.Close()
	old := testTokenEndpoint
	testTokenEndpoint = ts.URL
	defer func() { testTokenEndpoint = old }()

	var persisted Credential
	// Due for a refresh (inside refreshLead) but issued long after the stored one.
	m := newTokenManager(Credential{AccessToken: "current", RefreshToken: "r-current", ExpiresAt: time.Now().Add(5 * time.Minute)},
		func(c Credential) { persisted = c })
	m.httpc = ts.Client()
	m.Reload(func() (Credential, bool) {
		return Credential{AccessToken: "before-outage", RefreshToken: "r-spent", ExpiresAt: time.Now().Add(-3 * time.Hour)}, true
	})

	tok, err := m.get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if usedRefresh != "r-current" {
		t.Errorf("refreshed with %q; the store's older credential must not replace the one in memory", usedRefresh)
	}
	if tok != "fresh" || persisted.RefreshToken != "r-next" {
		t.Errorf("got token %q, persisted %+v; want the rotation of our own credential", tok, persisted)
	}
}

// The same rule on the 401 path: a refused token is renewed from our own
// refresh token when the store only has something older.
func TestRenewNeverAdoptsAnOlderStoredCredential(t *testing.T) {
	var usedRefresh string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got map[string]string
		json.NewDecoder(r.Body).Decode(&got)
		usedRefresh = got["refresh_token"]
		json.NewEncoder(w).Encode(map[string]any{"access_token": "renewed", "refresh_token": "r-next", "expires_in": 28800})
	}))
	defer ts.Close()
	old := testTokenEndpoint
	testTokenEndpoint = ts.URL
	defer func() { testTokenEndpoint = old }()

	m := newTokenManager(Credential{AccessToken: "refused", RefreshToken: "r-current", ExpiresAt: time.Now().Add(2 * time.Hour)}, nil)
	m.httpc = ts.Client()
	m.Reload(func() (Credential, bool) {
		return Credential{AccessToken: "older", RefreshToken: "r-spent", ExpiresAt: time.Now().Add(-time.Hour)}, true
	})

	tok, err := m.Renew(context.Background(), "refused")
	if err != nil {
		t.Fatal(err)
	}
	if tok != "renewed" || usedRefresh != "r-current" {
		t.Errorf("Renew returned %q after refreshing with %q; want our own credential rolled forward", tok, usedRefresh)
	}
}

// And the legitimate case still holds on the 401 path: a credential rotated
// elsewhere after ours was issued is adopted without spending our refresh token.
func TestRenewAdoptsANewerStoredCredential(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("refresh was called although the store held a newer credential")
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer ts.Close()
	old := testTokenEndpoint
	testTokenEndpoint = ts.URL
	defer func() { testTokenEndpoint = old }()

	m := newTokenManager(Credential{AccessToken: "refused", RefreshToken: "r1", ExpiresAt: time.Now().Add(time.Hour)}, nil)
	m.httpc = ts.Client()
	m.Reload(func() (Credential, bool) {
		return Credential{AccessToken: "rotated-elsewhere", RefreshToken: "r2", ExpiresAt: time.Now().Add(8 * time.Hour)}, true
	})
	tok, err := m.Renew(context.Background(), "refused")
	if err != nil || tok != "rotated-elsewhere" {
		t.Errorf("Renew = %q, %v; want the newer stored credential", tok, err)
	}
}

// The token service's reason is kept, because "expired" and "already used" are
// both a bare 400 and need opposite answers: an expired sign-in is the ordinary
// end of a login, not a collision. The reply Anthropic gave for the real
// `anthropic` login on 2 Nov 2026 is the first case below.
func TestRefreshKeepsTheTokenServicesReason(t *testing.T) {
	for _, c := range []struct {
		name    string
		status  int
		body    string
		expired bool
		says    string
	}{
		{"expired", 400, `{"error": "invalid_grant", "error_description": "Refresh token expired"}`, true, "invalid_grant (Refresh token expired)"},
		{"not found", 400, `{"error":"invalid_grant","error_description":"Refresh token not found or invalid"}`, false, "invalid_grant (Refresh token not found or invalid)"},
		{"bare code", 400, `{"error":"invalid_grant"}`, false, "400 Bad Request: invalid_grant"},
		{"outage page", 503, `<html>try later</html>`, false, "503 Service Unavailable"},
		{"empty", 400, ``, false, "400 Bad Request"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(c.status)
				w.Write([]byte(c.body))
			}))
			defer ts.Close()
			old := testTokenEndpoint
			testTokenEndpoint = ts.URL
			defer func() { testTokenEndpoint = old }()

			_, err := refresh(context.Background(), ts.Client(), "spent")
			if err == nil {
				t.Fatal("a refused refresh must be an error")
			}
			if IsLoginExpired(err) != c.expired {
				t.Errorf("IsLoginExpired = %v, want %v (%v)", IsLoginExpired(err), c.expired, err)
			}
			if !strings.Contains(err.Error(), c.says) || !strings.Contains(err.Error(), "the token service answered") {
				t.Errorf("error = %q, want it to say %q", err, c.says)
			}
			// Wrapped the way the gateway wraps it, the reason survives.
			if IsLoginExpired(fmt.Errorf("refreshing the shared login for X: %w", err)) != c.expired {
				t.Error("the reason must survive wrapping")
			}
		})
	}
}

// An unrelated failure is never mistaken for an expiry.
func TestIsLoginExpiredIgnoresOtherErrors(t *testing.T) {
	if IsLoginExpired(nil) || IsLoginExpired(errors.New("Refresh token expired")) || IsLoginExpired(context.DeadlineExceeded) {
		t.Error("only the token service's own invalid_grant reply counts as an expiry")
	}
}

// A one-year token (from `claude setup-token`) has no refresh token. The
// manager serves it while it is valid and never calls the token service.
func yearlyTokenService(t *testing.T) (hits *int, cleanup func()) {
	t.Helper()
	n := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		w.WriteHeader(http.StatusBadRequest)
	}))
	old := testTokenEndpoint
	testTokenEndpoint = ts.URL
	return &n, func() { testTokenEndpoint = old; ts.Close() }
}

func TestYearlyTokenIsServedWithoutTheTokenService(t *testing.T) {
	hits, done := yearlyTokenService(t)
	defer done()
	called := false
	m := NewManager("sk-ant-oat01-x", "", time.Now().Add(365*24*time.Hour), func(Credential) { called = true })
	tok, err := m.Token(context.Background())
	if err != nil || tok != "sk-ant-oat01-x" {
		t.Fatalf("Token = %q, %v; want the one-year token", tok, err)
	}
	if called || *hits != 0 {
		t.Errorf("onRefresh called %v, token service hit %d times; want neither", called, *hits)
	}
}

func TestYearlyTokenPastItsYearSaysItEnded(t *testing.T) {
	hits, done := yearlyTokenService(t)
	defer done()
	m := NewManager("sk-ant-oat01-x", "", time.Now().Add(-time.Minute), nil)
	_, err := m.Token(context.Background())
	if !errors.Is(err, ErrNoRefreshToken) {
		t.Errorf("err = %v; want ErrNoRefreshToken", err)
	}
	if *hits != 0 {
		t.Errorf("token service hit %d times; want 0", *hits)
	}
}

func TestYearlyTokenRefusedOnRenewIsNotRefreshed(t *testing.T) {
	hits, done := yearlyTokenService(t)
	defer done()
	m := NewManager("sk-ant-oat01-x", "", time.Now().Add(365*24*time.Hour), nil)
	_, err := m.Renew(context.Background(), "sk-ant-oat01-x")
	if !errors.Is(err, ErrTokenRefused) {
		t.Errorf("err = %v; want ErrTokenRefused", err)
	}
	if *hits != 0 {
		t.Errorf("token service hit %d times; want 0", *hits)
	}
}

// A four-week manager whose store now holds the one-year credential (the
// panel swapped the login kind) adopts it on Renew instead of refreshing.
func TestYearlyTokenStoredIsAdoptedOnRenew(t *testing.T) {
	hits, done := yearlyTokenService(t)
	defer done()
	m := NewManager("at-1", "rt-1", time.Now().Add(8*time.Hour), nil)
	m.Reload(func() (Credential, bool) {
		return Credential{AccessToken: "sk-ant-oat01-y", ExpiresAt: time.Now().Add(365 * 24 * time.Hour)}, true
	})
	tok, err := m.Renew(context.Background(), "at-1")
	if err != nil || tok != "sk-ant-oat01-y" {
		t.Errorf("Renew = %q, %v; want the one-year token", tok, err)
	}
	if *hits != 0 {
		t.Errorf("token service hit %d times; want 0", *hits)
	}
}
