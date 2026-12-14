package main

import (
	"encoding/json"
	"testing"
	"time"

	"clawdh/internal/gateway"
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
