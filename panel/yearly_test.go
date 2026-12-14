package panel

import (
	"strings"
	"testing"
	"time"
)

func TestYearlyCredentialShape(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	raw := YearlyCredential("sk-ant-oat01-abcdefghijklmnopqrstuvwxyz0123456789", "org-1", now)

	if got := LoginKind(raw); got != "yearly" {
		t.Errorf("LoginKind = %q, want yearly", got)
	}
	end, ok := loginEndOf(raw)
	if !ok || !end.Equal(now.Add(365*24*time.Hour)) {
		t.Errorf("loginEndOf = %v %v, want now+365d", end, ok)
	}
	if got := yearlyOrganization(raw); got != "org-1" {
		t.Errorf("yearlyOrganization = %q, want org-1", got)
	}
	if strings.Contains(string(raw), "refreshToken\"") {
		t.Errorf("a one-year credential must carry no refresh token: %s", raw)
	}
	if !strings.Contains(string(raw), `"scopes":["user:inference"]`) {
		t.Errorf("scopes missing: %s", raw)
	}

	fourWeek := []byte(`{"claudeAiOauth":{"accessToken":"a","refreshToken":"r","expiresAt":1,"refreshTokenExpiresAt":2}}`)
	if got := LoginKind(fourWeek); got != "" {
		t.Errorf("LoginKind of a four-week blob = %q, want empty", got)
	}
	if got := yearlyOrganization(fourWeek); got != "" {
		t.Errorf("yearlyOrganization of a four-week blob = %q, want empty", got)
	}
	if got := LoginKind([]byte("not json")); got != "" {
		t.Errorf("LoginKind of junk = %q", got)
	}
}

func TestYearlyLoginKindOfAStoredAccount(t *testing.T) {
	h := newHarness(t)
	now := h.clock
	sealed, err := h.ps.secret.Seal(YearlyCredential("sk-ant-oat01-abcdefghijklmnopqrstuvwxyz0123456789", "org-1", now))
	if err != nil {
		t.Fatal(err)
	}
	if got := h.ps.loginKind(Account{Credential: sealed}); got != "yearly" {
		t.Errorf("loginKind = %q, want yearly", got)
	}
	if got := h.ps.loginKind(Account{}); got != "" {
		t.Errorf("loginKind of no login = %q, want empty", got)
	}
	if got := h.ps.loginKind(Account{Credential: []byte("garbage")}); got != "" {
		t.Errorf("loginKind of an unreadable login = %q, want empty", got)
	}
}
