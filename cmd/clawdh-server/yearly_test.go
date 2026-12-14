package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"clawdh/internal/gateway"
	"clawdh/internal/usage"
	"clawdh/panel"
)

// These pin how the gateway takes up a one-year token (a credential with no
// refresh token, made by `claude setup-token`) next to the four-week logins,
// whose handling must not change at all.

// sealedYearly is a stored one-year credential made at made.
func sealedYearly(t *testing.T, s *panel.Secret, token, org string, made time.Time) []byte {
	t.Helper()
	sealed, err := s.Seal(panel.YearlyCredential(token, org, made))
	if err != nil {
		t.Fatal(err)
	}
	return sealed
}

// storeAccountCredential puts cred on acct1 (same share, same member key) and
// makes the upstream read it, as a re-read some seconds later would.
func storeAccountCredential(t *testing.T, u *dbUpstream, b *fakeBackend, cred []byte) {
	t.Helper()
	d := panel.Data{
		Accounts: []panel.Account{{ID: "acct1", Name: "Shared", Credential: cred}},
		Shares:   []panel.Share{{ID: "sh1", AccountID: "acct1", PersonID: "p1", KeyHash: panel.HashToken(testMemberKey)}},
	}
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	b.set(func(b *fakeBackend) { b.raw, b.ver = raw, b.ver+1 })
	ageState(u, 5*time.Second)
	if _, ok := u.freshRead(); !ok {
		t.Fatal("the stored change was not read")
	}
}

func resolveToken(t *testing.T, u *dbUpstream) string {
	t.Helper()
	res, err := u.Resolve(testMemberKey)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	return res.AccessToken
}

func cachedManager(u *dbUpstream, id string) *gateway.Manager {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.managers[id]
}

// storedRaw is acct1's stored credential, opened.
func storedRaw(t *testing.T, b *fakeBackend, s *panel.Secret) []byte {
	t.Helper()
	b.mu.Lock()
	raw := b.raw
	b.mu.Unlock()
	var d panel.Data
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	acct, ok := d.Account("acct1")
	if !ok {
		t.Fatal("acct1 is gone")
	}
	open, err := s.Open(acct.Credential)
	if err != nil {
		t.Fatal(err)
	}
	return open
}

func TestYearlyTokenTakesOverFromACachedFourWeekLogin(t *testing.T) {
	u, b, _, s := newTestUpstream(t)
	if got := resolveToken(t, u); got != "at-1" {
		t.Fatalf("four-week login served %q, want at-1", got)
	}
	storeAccountCredential(t, u, b, sealedYearly(t, s, "sk-ant-oat01-y", "org-1", time.Now()))
	if got := resolveToken(t, u); got != "sk-ant-oat01-y" {
		t.Fatalf("after a one-year token was stored, served %q, want it at once", got)
	}
	// A four-week rotation still queued from before must not overwrite it.
	if err := u.storeCredential("acct1", gateway.Credential{AccessToken: "at-2", RefreshToken: "rt-2", ExpiresAt: time.Now().Add(8 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if kind := panel.LoginKind(storedRaw(t, b, s)); kind != panel.LoginKindYearly {
		t.Fatalf("stored kind after a late four-week rotation = %q, want yearly", kind)
	}
}

func TestYearlySupportLeavesARotatedFourWeekLoginsManagerAlone(t *testing.T) {
	u, b, _, s := newTestUpstream(t)
	if got := resolveToken(t, u); got != "at-1" {
		t.Fatalf("served %q, want at-1", got)
	}
	before := cachedManager(u, "acct1")
	storeAccountCredential(t, u, b, sealedLogin(t, s, "at-2", "rt-2", time.Now().Add(9*time.Hour)))
	if got := resolveToken(t, u); got != "at-1" {
		t.Fatalf("after a four-week rotation was stored, served %q, want at-1 from the same manager as today", got)
	}
	if after := cachedManager(u, "acct1"); after != before {
		t.Fatal("the cached four-week manager was replaced; it must be kept exactly as today")
	}
}

func TestYearlySwitchBackToAFourWeekLoginTakesOver(t *testing.T) {
	u, b, _, s := newTestUpstream(t)
	storeAccountCredential(t, u, b, sealedYearly(t, s, "sk-ant-oat01-y", "org-1", time.Now()))
	if got := resolveToken(t, u); got != "sk-ant-oat01-y" {
		t.Fatalf("served %q, want the one-year token", got)
	}
	storeAccountCredential(t, u, b, sealedLogin(t, s, "at-3", "rt-3", time.Now().Add(8*time.Hour)))
	if got := resolveToken(t, u); got != "at-3" {
		t.Fatalf("after switching back, served %q, want the four-week at-3", got)
	}
}

func TestYearlyNewerOneYearTokenReplacesTheServedOne(t *testing.T) {
	u, b, db, s := newTestUpstream(t)
	now := time.Now()
	// y1 is in its last ten minutes: the manager would want to refresh it, but has nothing to refresh with.
	storeAccountCredential(t, u, b, sealedYearly(t, s, "sk-ant-oat01-y1", "org-1", now.Add(-365*24*time.Hour+5*time.Minute)))
	if got := resolveToken(t, u); got != "sk-ant-oat01-y1" {
		t.Fatalf("served %q, want y1", got)
	}
	before := cachedManager(u, "acct1")
	storeAccountCredential(t, u, b, sealedYearly(t, s, "sk-ant-oat01-y2", "org-1", now))
	if got := resolveToken(t, u); got != "sk-ant-oat01-y2" {
		t.Fatalf("after a newer one-year token was stored, served %q, want y2", got)
	}
	if after := cachedManager(u, "acct1"); after == before {
		t.Fatal("the manager of the old one-year token was kept")
	}
	if err := u.flush(); err != nil {
		t.Fatal(err)
	}
	db.mu.Lock()
	defer db.mu.Unlock()
	if note, ok := db.notes["acct1"]; ok {
		t.Fatalf("a note was left for acct1: %q", note)
	}
}

// usageEndpointThatMustNotBeAsked is a usage client whose endpoint fails the
// test if anything reaches it: a one-year token cannot read the usage page.
func usageEndpointThatMustNotBeAsked(t *testing.T) *usage.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the usage endpoint was asked about a one-year account: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(500)
	}))
	t.Cleanup(srv.Close)
	return &usage.Client{Endpoint: srv.URL, HTTPClient: srv.Client()}
}

// yearlyUpstream is newTestUpstream with acct1 holding a one-year token and a
// probe that counts its calls and answers with res, err.
func yearlyUpstream(t *testing.T, res gateway.ProbeResult, perr error) (*dbUpstream, *fakeBackend, *fakeDB, *panel.Secret, *atomic.Int32) {
	t.Helper()
	u, b, db, s := newTestUpstream(t)
	storeAccountCredential(t, u, b, sealedYearly(t, s, "sk-ant-oat01-y", "org-1", time.Now()))
	var probes atomic.Int32
	u.probe = func(_ context.Context, token string) (gateway.ProbeResult, error) {
		if token != "sk-ant-oat01-y" {
			t.Errorf("probed with %q, want the one-year token", token)
		}
		probes.Add(1)
		return res, perr
	}
	return u, b, db, s, &probes
}

func windowCalls(db *fakeDB) []windowCall {
	db.mu.Lock()
	defer db.mu.Unlock()
	return append([]windowCall(nil), db.windows...)
}

func TestYearlyAccountIsProbedOnlyWhenIdle(t *testing.T) {
	reading := gateway.ProbeResult{Status: 200, HasWindows: true, OrganizationID: "org-1", Windows: gateway.Windows{SevenD: 0.03, SevenDReset: time.Now().Add(48 * time.Hour)}}
	u, _, db, _, probes := yearlyUpstream(t, reading, nil)
	client := usageEndpointThatMustNotBeAsked(t)
	ctx := context.Background()

	pollUsageOnce(ctx, u, client)
	if n := probes.Load(); n != 1 {
		t.Fatalf("round 1 probed %d times, want 1", n)
	}
	calls := windowCalls(db)
	if len(calls) != 1 || calls[0].accountID != "acct1" || calls[0].sevenD != 0.03 {
		t.Fatalf("stored readings = %+v, want one for acct1 at 0.03", calls)
	}
	if calls[0].models == nil || len(calls[0].models) != 0 {
		t.Fatalf("per-model bars = %#v, want empty (not nil) so the four-week era's bars are cleared", calls[0].models)
	}

	// Traffic brought a reading: the account is not idle, so no probe. The
	// last reading is made old first, so only the traffic reading can stop it.
	u.readMu.Lock()
	u.lastReading["acct1"] = time.Now().Add(-5 * time.Minute)
	u.readMu.Unlock()
	u.RecordWindows("acct1", gateway.Windows{SevenD: 0.04})
	pollUsageOnce(ctx, u, client)
	if n := probes.Load(); n != 1 {
		t.Fatalf("a round right after a traffic reading probed (%d probes), want none", n)
	}

	// No reading for a whole poll interval: probe again.
	u.readMu.Lock()
	u.lastReading["acct1"] = time.Now().Add(-5 * time.Minute)
	u.readMu.Unlock()
	pollUsageOnce(ctx, u, client)
	if n := probes.Load(); n != 2 {
		t.Fatalf("an idle round probed %d times in all, want 2", n)
	}
}

func TestYearlyAccountNeverAsksTheUsageEndpoint(t *testing.T) {
	reading := gateway.ProbeResult{Status: 200, HasWindows: true, Windows: gateway.Windows{SevenD: 0.5}}
	u, _, _, _, probes := yearlyUpstream(t, reading, nil)
	client := usageEndpointThatMustNotBeAsked(t)
	for i := 0; i < 3; i++ {
		u.readMu.Lock()
		u.lastReading["acct1"] = time.Now().Add(-5 * time.Minute)
		u.readMu.Unlock()
		pollUsageOnce(context.Background(), u, client)
	}
	if n := probes.Load(); n != 3 {
		t.Fatalf("probed %d times over three idle rounds, want 3", n)
	}
}

func TestYearlyRevokedTokenIsNotedAndNotProbedAgain(t *testing.T) {
	u, b, db, _, probes := yearlyUpstream(t, gateway.ProbeResult{Status: 401}, fmt.Errorf("%w (HTTP 401 authentication_error)", gateway.ErrTokenRefused))
	client := usageEndpointThatMustNotBeAsked(t)
	pollUsageOnce(context.Background(), u, client)
	if err := u.flush(); err != nil {
		t.Fatal(err)
	}
	db.mu.Lock()
	note := db.notes["acct1"]
	db.mu.Unlock()
	if note != yearlyRefusedNote {
		t.Fatalf("note = %q, want the one-year refusal note", note)
	}
	acct := currentAccount(t, u, b)
	if !u.knownEnded(acct) {
		t.Fatal("a refused one-year token is not known to have ended")
	}
	pollUsageOnce(context.Background(), u, client)
	if n := probes.Load(); n != 1 {
		t.Fatalf("probed %d times, want 1: a refused token is not asked again", n)
	}
}

func TestYearlyRenewFailureNoteIsNotACollision(t *testing.T) {
	if got := loginNote(fmt.Errorf("%w: a one-year token cannot be renewed", gateway.ErrTokenRefused)); got != yearlyRefusedNote {
		t.Errorf("refused one-year token noted %q, want the one-year refusal note", got)
	}
	if got := loginNote(fmt.Errorf("refreshing the shared login for X: %w", gateway.ErrNoRefreshToken)); got != yearlyEndedNote {
		t.Errorf("ended one-year token noted %q, want the one-year end note", got)
	}
	expired := &gateway.RefreshError{Status: "400 Bad Request", Code: "invalid_grant", Description: "Refresh token expired"}
	if got := loginNote(expired); got != expiredNote {
		t.Errorf("an expired four-week login noted %q, want the expiry note as before", got)
	}
	used := &gateway.RefreshError{Status: "400 Bad Request", Code: "invalid_grant", Description: "Refresh token not found or invalid"}
	if got := loginNote(used); got != collisionNote {
		t.Errorf("a four-week refresh failure noted %q, want the collision note as before", got)
	}
}

// edgeTransport sends every request, whatever its host, to one test server.
type edgeTransport struct{ to *url.URL }

func (e edgeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host = e.to.Scheme, e.to.Host
	return http.DefaultTransport.RoundTrip(r)
}

func TestYearlyEdge403KeepsTheAccountWatched(t *testing.T) {
	u, b, db, _ := newTestUpstream(t)
	storeAccountCredential(t, u, b, sealedYearly(t, u.secret, "sk-ant-oat01-y", "org-1", time.Now()))
	var hits atomic.Int32
	edge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("content-type", "text/html")
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`<html><body><h1>403 Forbidden</h1>cloudflare</body></html>`))
	}))
	defer edge.Close()
	to, _ := url.Parse(edge.URL)
	httpc := &http.Client{Timeout: 5 * time.Second, Transport: edgeTransport{to: to}}
	u.probe = func(ctx context.Context, token string) (gateway.ProbeResult, error) {
		return gateway.Probe(ctx, httpc, token)
	}
	client := usageEndpointThatMustNotBeAsked(t)
	pollUsageOnce(context.Background(), u, client)
	pollUsageOnce(context.Background(), u, client)
	if n := hits.Load(); n != 2 {
		t.Fatalf("the edge was reached %d times over two rounds, want 2 (a passing failure is tried again)", n)
	}
	if err := u.flush(); err != nil {
		t.Fatal(err)
	}
	db.mu.Lock()
	note, noted := db.notes["acct1"]
	db.mu.Unlock()
	if noted {
		t.Fatalf("an edge 403 left a note: %q", note)
	}
	if u.knownEnded(currentAccount(t, u, b)) {
		t.Fatal("an edge 403 marked the one-year token as ended")
	}
	if got := resolveToken(t, u); got != "sk-ant-oat01-y" {
		t.Fatalf("after an edge 403, served %q, want the one-year token still", got)
	}
}

// currentAccount is acct1 as the upstream now holds it.
func currentAccount(t *testing.T, u *dbUpstream, _ *fakeBackend) panel.Account {
	t.Helper()
	d := u.current()
	acct, ok := d.Account("acct1")
	if !ok {
		t.Fatal("acct1 is gone")
	}
	return *acct
}

// usageEndpointAnswering is a usage client whose endpoint answers one usage
// report (a weekly reading and one model's own bar) to the token want, and
// fails the test for any other token.
func usageEndpointAnswering(t *testing.T, want string) *usage.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+want {
			t.Errorf("the usage endpoint was asked with %q, want the token %q", got, want)
			w.WriteHeader(401)
			return
		}
		w.Header().Set("content-type", "application/json")
		w.Write([]byte(`{"limits": [
			{"kind": "weekly_scoped", "group": "weekly", "percent": 6, "resets_at": "2026-09-08T13:59:59.999999+00:00",
			 "scope": {"model": {"display_name": "Fable"}}},
			{"kind": "weekly_all", "group": "weekly", "percent": 59, "resets_at": "2026-09-08T13:59:59.999999+00:00"}]}`))
	}))
	t.Cleanup(srv.Close)
	return &usage.Client{Endpoint: srv.URL, HTTPClient: srv.Client()}
}

// snapshotAccount is acct1 copied out of the state a poll round starts from.
func snapshotAccount(t *testing.T, u *dbUpstream) panel.Account {
	t.Helper()
	d := u.snapshot()
	acct, ok := d.Account("acct1")
	if !ok {
		t.Fatal("acct1 is gone")
	}
	return *acct
}

func TestYearlyStaleRoundDoesNotUndoAOneYearToken(t *testing.T) {
	u, b, _, s := newTestUpstream(t)
	if got := resolveToken(t, u); got != "at-1" {
		t.Fatalf("four-week login served %q, want at-1", got)
	}
	stale := snapshotAccount(t, u)
	storeAccountCredential(t, u, b, sealedYearly(t, s, "sk-ant-oat01-y", "org-1", time.Now()))
	if got := resolveToken(t, u); got != "sk-ant-oat01-y" {
		t.Fatalf("after a one-year token was stored, served %q, want it", got)
	}
	served := cachedManager(u, "acct1")
	m, err := u.managerFor(stale)
	if err != nil {
		t.Fatal(err)
	}
	if m != served {
		t.Fatal("an older copy of the account built a new manager")
	}
	if tok, err := m.Token(context.Background()); err != nil || tok != "sk-ant-oat01-y" {
		t.Fatalf("manager for the older copy gives %q (%v), want the one-year token", tok, err)
	}
	reading := gateway.ProbeResult{Status: 200, HasWindows: true, Windows: gateway.Windows{SevenD: 0.03}}
	u.probe = func(context.Context, string) (gateway.ProbeResult, error) { return reading, nil }
	pollOne(context.Background(), u, usageEndpointAnswering(t, "at-1"), stale)
	if got := resolveToken(t, u); got != "sk-ant-oat01-y" {
		t.Fatalf("after a round holding the older copy, served %q, want the one-year token", got)
	}
}

func TestYearlyStaleRoundDoesNotProbeAFourWeekLogin(t *testing.T) {
	u, b, db, s := newTestUpstream(t)
	storeAccountCredential(t, u, b, sealedYearly(t, s, "sk-ant-oat01-y", "org-1", time.Now()))
	if got := resolveToken(t, u); got != "sk-ant-oat01-y" {
		t.Fatalf("served %q, want the one-year token", got)
	}
	stale := snapshotAccount(t, u)
	storeAccountCredential(t, u, b, sealedLogin(t, s, "at-4w", "rt-4w", time.Now().Add(8*time.Hour)))
	var probes atomic.Int32
	u.probe = func(_ context.Context, token string) (gateway.ProbeResult, error) {
		probes.Add(1)
		return gateway.ProbeResult{Status: 200, HasWindows: true, Windows: gateway.Windows{SevenD: 0.03}}, nil
	}
	pollOne(context.Background(), u, usageEndpointAnswering(t, "at-4w"), stale)
	if n := probes.Load(); n != 0 {
		t.Fatalf("a four-week login was probed %d times as a one-year account", n)
	}
	for _, c := range windowCalls(db) {
		if c.models != nil && len(c.models) == 0 {
			t.Fatalf("a stored reading cleared the four-week per-model bars: %+v", c)
		}
	}
	if got := resolveToken(t, u); got != "at-4w" {
		t.Fatalf("after the round, served %q, want the four-week at-4w", got)
	}
}

func TestYearlyProbeResultIsDroppedWhenTheLoginChangedMeanwhile(t *testing.T) {
	u, b, db, s := newTestUpstream(t)
	storeAccountCredential(t, u, b, sealedYearly(t, s, "sk-ant-oat01-y", "org-1", time.Now()))
	acct := snapshotAccount(t, u)
	u.probe = func(context.Context, string) (gateway.ProbeResult, error) {
		storeAccountCredential(t, u, b, sealedLogin(t, s, "at-4w", "rt-4w", time.Now().Add(8*time.Hour)))
		return gateway.ProbeResult{Status: 200, HasWindows: true, Windows: gateway.Windows{SevenD: 0.03}}, nil
	}
	pollOne(context.Background(), u, usageEndpointThatMustNotBeAsked(t), acct)
	if calls := windowCalls(db); len(calls) != 0 {
		t.Fatalf("a probe of a replaced one-year token was stored: %+v", calls)
	}
	if u.knownEnded(acct) || u.knownEnded(currentAccount(t, u, b)) {
		t.Fatal("a dropped probe marked the account as ended")
	}
}

func TestYearlyInFlightRefusalsAllGetTheOneYearText(t *testing.T) {
	u, b, db, s := newTestUpstream(t)
	storeAccountCredential(t, u, b, sealedYearly(t, s, "sk-ant-oat01-y", "org-1", time.Now()))
	token := resolveToken(t, u)
	if _, err := u.Renew("acct1", token); !errors.Is(err, gateway.ErrTokenRefused) {
		t.Fatalf("first refusal: err = %v, want ErrTokenRefused", err)
	}
	if cachedManager(u, "acct1") != nil {
		t.Fatal("the refused token's manager was kept")
	}
	// A second request that was in flight with the same token is refused too.
	if _, err := u.Renew("acct1", token); !errors.Is(err, gateway.ErrTokenRefused) {
		t.Fatalf("second in-flight refusal: err = %v, want ErrTokenRefused", err)
	}
	if err := u.flush(); err != nil {
		t.Fatal(err)
	}
	db.mu.Lock()
	note := db.notes["acct1"]
	db.mu.Unlock()
	if note != yearlyRefusedNote {
		t.Fatalf("note = %q, want the one-year refusal note", note)
	}
	// A newer one-year token stored meanwhile is what a third one gets.
	storeAccountCredential(t, u, b, sealedYearly(t, s, "sk-ant-oat01-y2", "org-1", time.Now()))
	got, err := u.Renew("acct1", token)
	if err != nil || got != "sk-ant-oat01-y2" {
		t.Fatalf("with a newer one-year token stored, Renew = %q, %v; want it", got, err)
	}
}

func TestYearlyRenewOfAFourWeekLoginWithNoManagerIsUnchanged(t *testing.T) {
	u, _, _, _ := newTestUpstream(t)
	_, err := u.Renew("acct1", "at-1")
	if err == nil || err.Error() != "no login is open for account acct1" {
		t.Fatalf("err = %v, want today's \"no login is open for account acct1\"", err)
	}
}

func TestYearlyRefusedAccountIsWatchedAgainAfterTraffic(t *testing.T) {
	refused := fmt.Errorf("%w (HTTP 401 authentication_error)", gateway.ErrTokenRefused)
	u, b, _, _, probes := yearlyUpstream(t, gateway.ProbeResult{Status: 401}, refused)
	client := usageEndpointThatMustNotBeAsked(t)
	ctx := context.Background()
	pollUsageOnce(ctx, u, client)
	if !u.knownEnded(currentAccount(t, u, b)) || probes.Load() != 1 {
		t.Fatalf("after a refusal: ended %v, probes %d; want true, 1", u.knownEnded(currentAccount(t, u, b)), probes.Load())
	}
	pollUsageOnce(ctx, u, client)
	if n := probes.Load(); n != 1 {
		t.Fatalf("the round after a refusal probed (%d probes), want 1", n)
	}
	// The refusal was a moment ago; then a member's request got a real reply.
	u.readMu.Lock()
	u.yearlyRefusedAt["acct1"] = time.Now().Add(-time.Second)
	u.readMu.Unlock()
	u.RecordWindows("acct1", gateway.Windows{SevenD: 0.05})
	u.probe = func(context.Context, string) (gateway.ProbeResult, error) {
		probes.Add(1)
		return gateway.ProbeResult{Status: 200, HasWindows: true, Windows: gateway.Windows{SevenD: 0.05}}, nil
	}
	pollUsageOnce(ctx, u, client)
	if u.knownEnded(currentAccount(t, u, b)) {
		t.Fatal("a one-year token shown to work by traffic is still marked ended")
	}
	if n := probes.Load(); n != 2 {
		t.Fatalf("probes = %d, want 2: the account is watched again", n)
	}
}

func TestYearlyRefusedAccountIsRecheckedHourly(t *testing.T) {
	refused := fmt.Errorf("%w (HTTP 401 authentication_error)", gateway.ErrTokenRefused)
	u, b, _, _, probes := yearlyUpstream(t, gateway.ProbeResult{Status: 401}, refused)
	client := usageEndpointThatMustNotBeAsked(t)
	ctx := context.Background()
	pollUsageOnce(ctx, u, client)
	if !u.knownEnded(currentAccount(t, u, b)) {
		t.Fatal("a refused one-year token is not marked ended")
	}
	u.readMu.Lock()
	u.yearlyRefusedAt["acct1"] = time.Now().Add(-61 * time.Minute)
	u.lastReading["acct1"] = time.Now().Add(-62 * time.Minute)
	u.readMu.Unlock()
	pollUsageOnce(ctx, u, client)
	if n := probes.Load(); n != 2 {
		t.Fatalf("an hour after the refusal, probes = %d, want 2", n)
	}
	if !u.knownEnded(currentAccount(t, u, b)) {
		t.Fatal("refused again, but no longer marked ended")
	}
	pollUsageOnce(ctx, u, client)
	if n := probes.Load(); n != 2 {
		t.Fatalf("the round after a second refusal probed (%d probes), want still 2", n)
	}
}

func TestYearlySupportLeavesAnEndedFourWeekLoginEnded(t *testing.T) {
	u, b, _, _ := newTestUpstream(t)
	acct := currentAccount(t, u, b)
	u.markEnded(acct, errors.New("refresh token expired"))
	u.RecordWindows("acct1", gateway.Windows{SevenD: 0.05})
	pollUsageOnce(context.Background(), u, usageEndpointThatMustNotBeAsked(t))
	if cachedManager(u, "acct1") != nil {
		t.Fatal("a round built a manager for an ended four-week login")
	}
	if !u.knownEnded(acct) {
		t.Fatal("an ended four-week login is no longer marked ended")
	}
}
