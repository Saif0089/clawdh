package panel

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"clawdh/internal/gateway"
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

const (
	yearlyTok  = "sk-ant-oat01-abcdefghijklmnopqrstuvwxyz0123456789"
	yearlyTok2 = "sk-ant-oat01-ZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZ"
)

// probeFake replaces probeToken for one test: each token answers with the
// organization it is given, a call is counted per token, and a token with no
// entry is refused. A handler goroutine calls it, so everything goes through mu.
type probeFake struct {
	mu    sync.Mutex
	orgs  map[string]string
	calls map[string]int
	err   map[string]error
}

// count is how many times token was probed.
func (f *probeFake) count(token string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[token]
}

// counts is a copy of every token's probe count.
func (f *probeFake) counts() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]int, len(f.calls))
	for k, v := range f.calls {
		out[k] = v
	}
	return out
}

// setErr makes token's probe fail with err (nil: answer again).
func (f *probeFake) setErr(token string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err == nil {
		delete(f.err, token)
		return
	}
	f.err[token] = err
}

// setOrg makes token's probe answer with org.
func (f *probeFake) setOrg(token, org string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.orgs[token] = org
}

func fakeProbe(t *testing.T, orgs map[string]string) *probeFake {
	t.Helper()
	f := &probeFake{orgs: orgs, calls: map[string]int{}, err: map[string]error{}}
	old := probeToken
	probeToken = func(ctx context.Context, token string) (gateway.ProbeResult, error) {
		f.mu.Lock()
		f.calls[token]++
		e := f.err[token]
		org, ok := f.orgs[token]
		f.mu.Unlock()
		if e != nil {
			return gateway.ProbeResult{}, e
		}
		if !ok {
			return gateway.ProbeResult{Status: 401}, fmt.Errorf("%w (HTTP 401)", gateway.ErrTokenRefused)
		}
		return gateway.ProbeResult{Status: 200, OrganizationID: org}, nil
	}
	t.Cleanup(func() { probeToken = old })
	// The scope check is its own test; here every token is a one-year one.
	oldScope := tokenScope
	tokenScope = func(ctx context.Context, token string) (string, error) { return scopeInferenceOnly, nil }
	t.Cleanup(func() { tokenScope = oldScope })
	return f
}

// fourWeekAt is a four-week login (base64, as a machine hands it up) with the
// given access token, short token end and sign-in end.
func fourWeekAt(access string, expires, ends time.Time) string {
	return base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf(
		`{"claudeAiOauth":{"accessToken":%q,"refreshToken":"r","expiresAt":%d,"refreshTokenExpiresAt":%d}}`,
		access, expires.UnixMilli(), ends.UnixMilli())))
}

// storedCredential is what the panel holds for the account, opened.
func (h *harness) storedCredential(accountID string) []byte {
	h.t.Helper()
	d, err := h.store.Load()
	if err != nil {
		h.t.Fatal(err)
	}
	a, ok := d.Account(accountID)
	if !ok {
		h.t.Fatalf("no account %s", accountID)
	}
	raw, err := h.ps.secret.Open(a.Credential)
	if err != nil {
		h.t.Fatal(err)
	}
	return raw
}

func (h *harness) activity() string {
	h.t.Helper()
	d, err := h.store.Load()
	if err != nil {
		h.t.Fatal(err)
	}
	var b strings.Builder
	for _, e := range d.Activity {
		b.WriteString(e.What + "\n")
	}
	return b.String()
}

// addFourWeek hands up a four-week account whose short token is live for 8 hours.
func (h *harness) addFourWeek(tok, name, email, access string) string {
	h.t.Helper()
	code, body := h.do("POST", "/api/v1/accounts", map[string]string{"name": name, "email": email,
		"credential": fourWeekAt(access, h.clock.Add(8*time.Hour), h.clock.Add(10*24*time.Hour))}, tok)
	if code != 201 {
		h.t.Fatalf("adding %s = %d %v", name, code, body)
	}
	return body["accountId"].(string)
}

func (h *harness) attach(tok, name, email, token, org string) (int, map[string]any) {
	return h.do("POST", "/api/v1/accounts/yearly", map[string]string{"name": name, "email": email, "token": token, "organizationId": org}, tok)
}

func TestYearlyTokenGoesOnTheMatchingAccount(t *testing.T) {
	h := newHarness(t)
	h.setUp()
	_, tok := h.join("Alice", "alice-laptop")
	f := fakeProbe(t, map[string]string{"at-live": "org-1", yearlyTok: "org-1"})
	id := h.addFourWeek(tok, "Team", "team@example.com", "at-live")
	before, _ := h.store.Load()
	sharesBefore := len(before.Shares)

	code, body := h.attach(tok, "Team", "team@example.com", yearlyTok, "org-9")
	if code != 200 || body["loginKind"] != "yearly" || body["accountId"] != id {
		t.Fatalf("attach = %d %v, want 200 yearly on the same account", code, body)
	}
	if end, _ := body["loginEndsAt"].(string); !strings.HasPrefix(end, h.clock.Add(365*24*time.Hour).UTC().Format("2006-01-02T15:04")) {
		t.Errorf("loginEndsAt = %q, want a year out", end)
	}
	raw := h.storedCredential(id)
	if LoginKind(raw) != "yearly" || yearlyOrganization(raw) != "org-1" {
		t.Errorf("stored credential kind/org = %q/%q, want yearly/org-1", LoginKind(raw), yearlyOrganization(raw))
	}
	after, _ := h.store.Load()
	if len(after.Shares) != sharesBefore || len(after.Accounts) != 1 || after.Accounts[0].Email != "team@example.com" {
		t.Errorf("shares %d->%d accounts %d: attaching must leave shares and the account's details alone", sharesBefore, len(after.Shares), len(after.Accounts))
	}
	if !strings.Contains(h.activity(), "put a one-year sign-in on Team from alice-laptop") {
		t.Errorf("activity missing the line:\n%s", h.activity())
	}
	if f.count(yearlyTok) != 1 {
		t.Errorf("token probed %d times, want once", f.count(yearlyTok))
	}
}

func TestYearlyTokenForAnotherAccountIsRefused(t *testing.T) {
	h := newHarness(t)
	h.setUp()
	_, tok := h.join("Alice", "alice-laptop")
	fakeProbe(t, map[string]string{"at-live": "org-1", yearlyTok: "org-2"})
	id := h.addFourWeek(tok, "Team", "team@example.com", "at-live")
	stored := string(h.storedCredential(id))

	code, body := h.attach(tok, "Team", "team@example.com", yearlyTok, "org-1")
	if code != 409 {
		t.Fatalf("attach = %d %v, want 409", code, body)
	}
	msg, _ := body["error"].(string)
	if !strings.Contains(msg, "belongs to a different Claude account than Team") || !strings.Contains(msg, "sign in to team@example.com") {
		t.Errorf("message = %q", msg)
	}
	if string(h.storedCredential(id)) != stored {
		t.Error("a refused token must leave the stored credential unchanged")
	}
	if !strings.Contains(h.activity(), "refused a one-year sign-in for Team from alice-laptop: it belongs to a different Claude account") {
		t.Errorf("refusal not logged:\n%s", h.activity())
	}
	if strings.Contains(msg, yearlyTok) || strings.Contains(h.activity(), yearlyTok) {
		t.Error("the token leaked into a message or the log")
	}
}

func TestYearlyTokenCheckedAgainstTheLiveFourWeekLogin(t *testing.T) {
	h := newHarness(t)
	h.setUp()
	_, tok := h.join("Alice", "alice-laptop")
	f := fakeProbe(t, map[string]string{"at-live": "org-1", yearlyTok: "org-1"})
	h.addFourWeek(tok, "Team", "team@example.com", "at-live")

	// The machine's own copy says org-9; the stored live login says org-1 and wins.
	if code, body := h.attach(tok, "Team", "team@example.com", yearlyTok, "org-9"); code != 200 {
		t.Fatalf("attach = %d %v, want 200", code, body)
	}
	if f.count("at-live") != 1 {
		t.Errorf("the live four-week login probed %d times, want once", f.count("at-live"))
	}
}

func TestYearlyTokenFirstSignInUsesTheMachinesOrganizationWhenTheFourWeekLoginIsDead(t *testing.T) {
	h := newHarness(t)
	h.setUp()
	_, tok := h.join("Alice", "alice-laptop")
	f := fakeProbe(t, map[string]string{"at-dead": "org-1", yearlyTok: "org-1"})
	code, body := h.do("POST", "/api/v1/accounts", map[string]string{"name": "Team", "email": "team@example.com",
		"credential": fourWeekAt("at-dead", h.clock.Add(-time.Hour), h.clock.Add(10*24*time.Hour))}, tok)
	if code != 201 {
		t.Fatalf("adding = %d %v", code, body)
	}
	id := body["accountId"].(string)

	if code, body := h.attach(tok, "Team", "team@example.com", yearlyTok, "org-9"); code != 409 {
		t.Errorf("a machine copy of org-9 against token org-1 = %d %v, want 409", code, body)
	}
	code, body = h.attach(tok, "Team", "team@example.com", yearlyTok, "")
	msg, _ := body["error"].(string)
	if code != 400 || !strings.Contains(msg, "Choose Reconnect on its card once") {
		t.Errorf("no organization anywhere = %d %q, want 400 with the Reconnect advice", code, msg)
	}
	if code, body := h.attach(tok, "Team", "team@example.com", yearlyTok, "org-1"); code != 200 {
		t.Fatalf("matching machine copy = %d %v, want 200", code, body)
	}
	if f.count("at-dead") != 0 {
		t.Errorf("a dead four-week access token was probed %d times, want 0", f.count("at-dead"))
	}
	if LoginKind(h.storedCredential(id)) != "yearly" {
		t.Error("account not switched to the one-year kind")
	}
}

func TestYearlyTokenRefusedByAnthropic(t *testing.T) {
	h := newHarness(t)
	h.setUp()
	_, tok := h.join("Alice", "alice-laptop")
	f := fakeProbe(t, map[string]string{"at-live": "org-1"})
	h.addFourWeek(tok, "Team", "team@example.com", "at-live")

	code, body := h.attach(tok, "Team", "team@example.com", yearlyTok, "org-1")
	if code != 400 || !strings.Contains(fmt.Sprint(body["error"]), "Anthropic did not accept that token") {
		t.Errorf("refused token = %d %v, want 400", code, body)
	}
	f.setErr(yearlyTok2, errors.New("the probe got HTTP 500"))
	code, body = h.attach(tok, "Team", "team@example.com", yearlyTok2, "org-1")
	if code != 502 || !strings.Contains(fmt.Sprint(body["error"]), "could not be checked with Anthropic") {
		t.Errorf("probe failure = %d %v, want 502", code, body)
	}
	// An org-less reply is not enough to prove anything.
	f.setOrg(yearlyTok2, "")
	f.setErr(yearlyTok2, nil)
	code, body = h.attach(tok, "Team", "team@example.com", yearlyTok2, "org-1")
	if code != 502 || !strings.Contains(fmt.Sprint(body["error"]), "did not say which account") {
		t.Errorf("no org in reply = %d %v, want 502", code, body)
	}
}

func TestYearlyTokenShapeIsChecked(t *testing.T) {
	h := newHarness(t)
	h.setUp()
	_, tok := h.join("Alice", "alice-laptop")
	f := fakeProbe(t, map[string]string{})
	h.addFourWeek(tok, "Team", "team@example.com", "at-live")
	for _, bad := range []string{"", "sk-ant-oat01-short", "not-a-token-not-a-token-not-a-token-not-a-token", yearlyTok + " x", "sk-ant-oat01-abcdefghijklmnopqrstuvwxyz\n0123456789"} {
		code, body := h.attach(tok, "Team", "team@example.com", bad, "org-1")
		if code != 400 || body["error"] != "That is not a one-year token." {
			t.Errorf("token %q = %d %v, want 400 not a one-year token", bad, code, body)
		}
	}
	if len(f.counts()) != 0 {
		t.Errorf("a malformed token reached Anthropic: %v", f.counts())
	}
	if code, _ := h.attach("", "Team", "team@example.com", yearlyTok, "org-1"); code != 401 {
		t.Errorf("no enrolment = %d, want 401", code)
	}
}

func TestYearlyTokenForAnUnknownAccount(t *testing.T) {
	h := newHarness(t)
	h.setUp()
	_, tok := h.join("Alice", "alice-laptop")
	f := fakeProbe(t, map[string]string{yearlyTok: "org-1"})
	code, body := h.attach(tok, "Nobody", "", yearlyTok, "org-1")
	if code != 404 || !strings.Contains(fmt.Sprint(body["error"]), "There is no account Nobody on the panel") {
		t.Errorf("unknown account = %d %v, want 404", code, body)
	}
	if len(f.counts()) != 0 {
		t.Errorf("an unknown account reached Anthropic: %v", f.counts())
	}
}

// An account on a one-year sign-in takes a four-week one back: the sign-in
// being older than the one-year end must not stop it, only a sign-in that has
// already ended is refused. A held four-week sign-in keeps today's rule.
func TestYearlyAccountTakesAFourWeekSignInBack(t *testing.T) {
	h := newHarness(t)
	h.setUp()
	_, tok := h.join("Alice", "alice-laptop")
	fakeProbe(t, map[string]string{"at-live": "org-1", yearlyTok: "org-1"})
	id := h.addFourWeek(tok, "Team", "team@example.com", "at-live")
	if code, body := h.attach(tok, "Team", "team@example.com", yearlyTok, ""); code != 200 {
		t.Fatalf("attach = %d %v", code, body)
	}

	post := func(access string, ends time.Time) (int, map[string]any) {
		return h.do("POST", "/api/v1/accounts", map[string]string{"name": "Team", "email": "team@example.com",
			"credential": fourWeekAt(access, h.clock.Add(8*time.Hour), ends)}, tok)
	}
	code, body := post("at-new", h.clock.Add(-time.Hour))
	msg, _ := body["error"].(string)
	if code != 409 || !strings.Contains(msg, "already ended") || !strings.Contains(msg, "one-year sign-in") {
		t.Errorf("an ended sign-in = %d %q, want 409 saying it already ended", code, msg)
	}
	if LoginKind(h.storedCredential(id)) != "yearly" {
		t.Fatal("a refused four-week sign-in replaced the one-year one")
	}

	code, body = post("at-new", h.clock.Add(20*24*time.Hour))
	if code != 200 || body["refreshed"] != true {
		t.Fatalf("a sign-in ending in 20 days = %d %v, want 200 refreshed", code, body)
	}
	if LoginKind(h.storedCredential(id)) != "" {
		t.Error("the account should be four-week again")
	}
	if !strings.Contains(h.activity(), "replaced the one-year sign-in on Team with a four-week one from alice-laptop") {
		t.Errorf("activity missing the replacement line:\n%s", h.activity())
	}

	// And it is a four-week account again, with today's rule: the same sign-in is refused.
	if code, _ := post("at-new", h.clock.Add(20*24*time.Hour)); code != 409 {
		t.Errorf("the same four-week sign-in again = %d, want 409 (today's rule)", code)
	}
}

func TestYearlyKindRidesOnTheCheckIn(t *testing.T) {
	s, secret := loginServer(t)
	sealed, err := secret.Seal(YearlyCredential(yearlyTok, "org-1", loginNow))
	if err != nil {
		t.Fatal(err)
	}
	s.usage = &fakeUsage{windows: []AccountWindow{{AccountID: "y", SevenD: 0.2, UpdatedAt: loginNow}, {AccountID: "f", SevenD: 0.1, UpdatedAt: loginNow}}}
	d := Data{
		Accounts: []Account{
			{ID: "y", Name: "Yearly", Email: "y@example.com", Credential: sealed},
			{ID: "f", Name: "Four", Email: "f@example.com", Credential: sealedLogin(t, secret, loginNow.Add(3*24*time.Hour))},
		},
		Shares: []Share{{AccountID: "y", PersonID: "p"}, {AccountID: "f", PersonID: "p"}},
	}
	byEmail := map[string]string{}
	for _, w := range s.checkinWindows(context.Background(), "p", d) {
		byEmail[w.Email] = w.LoginKind
	}
	if byEmail["y@example.com"] != "yearly" || byEmail["f@example.com"] != "" {
		t.Errorf("window kinds = %v, want yearly for y and none for f", byEmail)
	}

	views := []accountView{{ID: "y"}, {ID: "f"}}
	s.applyLoginEnds(d, views)
	if views[0].LoginKind != "yearly" || views[1].LoginKind != "" {
		t.Errorf("account kinds = %q, %q", views[0].LoginKind, views[1].LoginKind)
	}
}

func TestYearlyLoginEndWarningSaysHowToRenew(t *testing.T) {
	for _, c := range []struct {
		left time.Duration
		want string
	}{
		{-3 * 24 * time.Hour, "Its login ended 3 days ago."},
		{2 * 24 * time.Hour, "Its login ends in 2 days."},
	} {
		got := yearlyLoginEndWarning(c.left)
		if !strings.Contains(got, c.want) || !strings.Contains(got, "A one-year sign-in ends a year after it is made") || strings.Contains(got, "four weeks") {
			t.Errorf("%v left: %q", c.left, got)
		}
	}
	if got := yearlyLoginEndWarning(30 * 24 * time.Hour); got != "" {
		t.Errorf("far off = %q, want nothing", got)
	}

	// The board and the notices use it for a one-year account only.
	s, secret := loginServer(t)
	sealed, _ := secret.Seal(YearlyCredential(yearlyTok, "org-1", loginNow.Add(-363*24*time.Hour)))
	d := Data{Accounts: []Account{
		{ID: "y", Name: "Yearly", Credential: sealed, AddedBy: "p"},
		{ID: "f", Name: "Four", Credential: sealedLogin(t, secret, loginNow.Add(2*24*time.Hour)), AddedBy: "p"},
	}}
	views := []accountView{{ID: "y"}, {ID: "f"}}
	s.applyLoginEnds(d, views)
	if !strings.Contains(views[0].Warning, "A one-year sign-in ends a year after it is made") {
		t.Errorf("yearly warning = %q", views[0].Warning)
	}
	if !strings.Contains(views[1].Warning, "Claude logins last about four weeks") {
		t.Errorf("four-week warning = %q, want today's wording", views[1].Warning)
	}
	bodies := map[string]string{}
	for _, n := range s.loginEndNotices("p", d) {
		bodies[n.ID[:len("loginend:y")]] = n.Body
	}
	if !strings.HasSuffix(bodies["loginend:y"], "make a new one-year sign-in for it from a clawdh page") {
		t.Errorf("yearly notice = %q", bodies["loginend:y"])
	}
	if !strings.HasSuffix(bodies["loginend:f"], "its owner needs to sign in to it again and add it to the panel") {
		t.Errorf("four-week notice = %q, want today's wording", bodies["loginend:f"])
	}
}

func TestYearlyAttachThroughTheClient(t *testing.T) {
	h := newHarness(t)
	cfg, accountID, _ := setupSharing(t, h)
	f := fakeProbe(t, map[string]string{yearlyTok: "org-1", yearlyTok2: "org-2"})
	c := &Client{Config: cfg}

	// The account's four-week login is the fake one with no dates, so the
	// machine's own copy of the organization is what the token is checked against.
	got, err := c.AttachYearly(context.Background(), "Work", "work@example.com", yearlyTok, "org-1")
	if err != nil {
		t.Fatalf("AttachYearly: %v", err)
	}
	if got.LoginKind != "yearly" || got.AccountID != accountID || got.LoginEndsAt.IsZero() {
		t.Errorf("Contributed = %+v, want yearly on %s with an end", got, accountID)
	}

	// The account is now proven to be org-1, so a token of org-2 is refused.
	_, err = c.AttachYearly(context.Background(), "Work", "work@example.com", yearlyTok2, "org-2")
	if err == nil || !strings.Contains(err.Error(), "belongs to a different Claude account than Work") {
		t.Errorf("a 409 came back as %v, want the panel's own message", err)
	}
	f.setErr(yearlyTok, errors.New("the probe got HTTP 500"))
	_, err = c.AttachYearly(context.Background(), "Work", "work@example.com", yearlyTok, "org-1")
	if err == nil || !strings.Contains(err.Error(), "could not be checked with Anthropic") {
		t.Errorf("a 502 came back as %v, want the panel's own message", err)
	}
	bad := &Client{Config: ClientConfig{Server: cfg.Server, Token: "not-enrolled"}}
	if _, err := bad.AttachYearly(context.Background(), "Work", "", yearlyTok, ""); !errors.Is(err, ErrNotEnrolled) {
		t.Errorf("an unknown machine got %v, want ErrNotEnrolled", err)
	}
}

// A credential that already carries the one-year mark can reach the panel only
// through the checked endpoint: the contribute endpoint never looks at the
// token's organization, so it must not store one.
func TestYearlyContributeRefusesAMarkedCredential(t *testing.T) {
	h := newHarness(t)
	h.setUp()
	_, tok := h.join("Alice", "alice-laptop")
	f := fakeProbe(t, map[string]string{"at-live": "org-1"})
	id := h.addFourWeek(tok, "Team", "team@example.com", "at-live")
	stored := string(h.storedCredential(id))
	marked := base64.StdEncoding.EncodeToString(YearlyCredential(yearlyTok, "org-1", h.clock))

	code, body := h.do("POST", "/api/v1/accounts", map[string]string{"name": "Team", "email": "team@example.com", "credential": marked}, tok)
	msg, _ := body["error"].(string)
	if code != 400 || !strings.Contains(msg, "A one-year sign-in can only be put on an account with One-year sign-in") {
		t.Errorf("a marked credential for an existing account = %d %v, want 400", code, body)
	}
	if string(h.storedCredential(id)) != stored {
		t.Error("a refused marked credential changed the stored login")
	}

	before, _ := h.store.Load()
	code, body = h.do("POST", "/api/v1/accounts", map[string]string{"name": "Brand new", "email": "new@example.com", "credential": marked}, tok)
	if code != 400 {
		t.Errorf("a marked credential for a new name = %d %v, want 400", code, body)
	}
	after, _ := h.store.Load()
	if len(after.Accounts) != len(before.Accounts) || len(after.Activity) != len(before.Activity) {
		t.Errorf("accounts %d->%d, activity %d->%d: a refusal must create and log nothing", len(before.Accounts), len(after.Accounts), len(before.Activity), len(after.Activity))
	}
	if len(f.counts()) != 0 {
		t.Errorf("probeToken was called: %v", f.counts())
	}
}

func TestYearlyScopeCheckReadsTheProfileReply(t *testing.T) {
	var status int
	var ctype, body string
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.Header().Set("Content-Type", ctype)
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	defer srv.Close()
	old := profileURL
	profileURL = srv.URL
	t.Cleanup(func() { profileURL = old })

	measured := `{"type":"error","error":{"type":"permission_error","message":"OAuth token does not meet scope requirement user:profile","details":{"error_code":"oauth_scope_insufficient"}}}`
	for _, c := range []struct {
		name, ctype, body, want string
		status                  int
		wantErr                 bool
	}{
		{"the measured one-year reply", "application/json", measured, scopeInferenceOnly, 403, false},
		{"a profile", "application/json", "{}", scopeProfile, 200, false},
		{"an html 403", "text/html", "<html>403 Forbidden</html>", "", 403, true},
		{"a 500", "application/json", "{}", "", 500, true},
		{"another error code", "application/json", strings.Replace(measured, "oauth_scope_insufficient", "something_else", 1), "", 403, true},
	} {
		status, ctype, body = c.status, c.ctype, c.body
		scope, err := tokenScope(context.Background(), yearlyTok)
		if (err != nil) != c.wantErr || scope != c.want {
			t.Errorf("%s: scope %q err %v, want %q (error %v)", c.name, scope, err, c.want, c.wantErr)
		}
		if err != nil && (strings.Contains(err.Error(), yearlyTok) || strings.Contains(err.Error(), "403 Forbidden")) {
			t.Errorf("%s: the error holds the token or the body: %v", c.name, err)
		}
		if got.Get("Authorization") != "Bearer "+yearlyTok || got.Get("anthropic-beta") != "oauth-2025-04-20" || got.Get("Accept") != "application/json" {
			t.Errorf("%s: headers = %v", c.name, got)
		}
	}
}

func TestYearlyNormalSignInTokenIsRefused(t *testing.T) {
	h := newHarness(t)
	h.setUp()
	_, tok := h.join("Alice", "alice-laptop")
	f := fakeProbe(t, map[string]string{"at-live": "org-1", yearlyTok: "org-1"})
	id := h.addFourWeek(tok, "Team", "team@example.com", "at-live")
	stored := string(h.storedCredential(id))

	tokenScope = func(ctx context.Context, token string) (string, error) { return scopeProfile, nil }
	code, body := h.attach(tok, "Team", "team@example.com", yearlyTok, "org-1")
	if msg, _ := body["error"].(string); code != 400 || !strings.Contains(msg, "normal sign-in token") {
		t.Errorf("a normal token = %d %v, want 400 normal sign-in token", code, body)
	}
	tokenScope = func(ctx context.Context, token string) (string, error) {
		return "", errors.New("the scope check got HTTP 529")
	}
	code, body = h.attach(tok, "Team", "team@example.com", yearlyTok, "org-1")
	if msg, _ := body["error"].(string); code != 502 || !strings.Contains(msg, "Try again") {
		t.Errorf("an unreadable scope = %d %v, want 502 Try again", code, body)
	}
	if len(f.counts()) != 0 {
		t.Errorf("probeToken was called before the scope was known: %v", f.counts())
	}
	if string(h.storedCredential(id)) != stored {
		t.Error("a refused token changed the stored login")
	}
}

func TestYearlyLiveLoginCheckFailureIsNotOverruledByTheMachine(t *testing.T) {
	h := newHarness(t)
	h.setUp()
	_, tok := h.join("Alice", "alice-laptop")
	f := fakeProbe(t, map[string]string{"at-live": "org-1", yearlyTok: "org-1"})
	id := h.addFourWeek(tok, "Team", "team@example.com", "at-live")

	f.setErr("at-live", errors.New("the probe got HTTP 529"))
	code, body := h.attach(tok, "Team", "team@example.com", yearlyTok, "org-1")
	if msg, _ := body["error"].(string); code != 502 || !strings.Contains(msg, "Try again") {
		t.Errorf("a failed check of the live login = %d %v, want 502 Try again", code, body)
	}
	if LoginKind(h.storedCredential(id)) != "" || f.count("at-live") != 1 {
		t.Errorf("kind %q, live login probed %d times: want nothing stored and one probe", LoginKind(h.storedCredential(id)), f.count("at-live"))
	}

	f.setErr("at-live", nil)
	f.setOrg("at-live", "")
	if code, body := h.attach(tok, "Team", "team@example.com", yearlyTok, "org-1"); code != 502 {
		t.Errorf("a reply with no organization = %d %v, want 502", code, body)
	}

	// Anthropic's own refusal: the login is dead, so the machine's copy decides.
	f.setErr("at-live", fmt.Errorf("%w (HTTP 401)", gateway.ErrTokenRefused))
	if code, body := h.attach(tok, "Team", "team@example.com", yearlyTok, "org-9"); code != 409 {
		t.Errorf("a refused login, machine org-9 against token org-1 = %d %v, want 409", code, body)
	}
	if code, body := h.attach(tok, "Team", "team@example.com", yearlyTok, "org-1"); code != 200 {
		t.Errorf("a refused login, machine org-1 = %d %v, want 200", code, body)
	}
}

func TestYearlyReattachingTheSameTokenKeepsItsEnd(t *testing.T) {
	h := newHarness(t)
	h.setUp()
	_, tok := h.join("Alice", "alice-laptop")
	fakeProbe(t, map[string]string{"at-live": "org-1", yearlyTok: "org-1", yearlyTok2: "org-1"})
	id := h.addFourWeek(tok, "Team", "team@example.com", "at-live")

	code, body := h.attach(tok, "Team", "team@example.com", yearlyTok, "")
	if code != 200 {
		t.Fatalf("attach = %d %v", code, body)
	}
	first, _ := body["loginEndsAt"].(string)
	if want := h.clock.Add(365 * 24 * time.Hour).UTC().Format("2006-01-02T15:04"); !strings.HasPrefix(first, want) {
		t.Fatalf("loginEndsAt = %q, want %s", first, want)
	}
	endBefore, _ := loginEndOf(h.storedCredential(id))

	h.clock = h.clock.Add(30 * 24 * time.Hour)
	code, body = h.attach(tok, "Team", "team@example.com", yearlyTok, "")
	if code != 200 || body["loginEndsAt"] != first {
		t.Errorf("the same token again = %d loginEndsAt %v, want %s", code, body["loginEndsAt"], first)
	}
	if end, _ := loginEndOf(h.storedCredential(id)); !end.Equal(endBefore) {
		t.Errorf("stored end moved: %v -> %v", endBefore, end)
	}

	code, body = h.attach(tok, "Team", "team@example.com", yearlyTok2, "")
	if want := h.clock.Add(365 * 24 * time.Hour).UTC().Format("2006-01-02T15:04"); code != 200 || !strings.HasPrefix(fmt.Sprint(body["loginEndsAt"]), want) {
		t.Errorf("a different token = %d %v, want %s", code, body["loginEndsAt"], want)
	}
}

func TestYearlyRefusesAFourWeekCopyFromBeforeIt(t *testing.T) {
	h := newHarness(t)
	h.setUp()
	_, tok := h.join("Alice", "alice-laptop")
	fakeProbe(t, map[string]string{"at-live": "org-1", yearlyTok: "org-1"})
	id := h.addFourWeek(tok, "Team", "team@example.com", "at-live") // ends +10 d
	if code, body := h.attach(tok, "Team", "team@example.com", yearlyTok, ""); code != 200 {
		t.Fatalf("attach = %d %v", code, body)
	}
	post := func(days int) (int, map[string]any) {
		return h.do("POST", "/api/v1/accounts", map[string]string{"name": "Team", "email": "team@example.com",
			"credential": fourWeekAt("at-new", h.clock.Add(8*time.Hour), h.clock.Add(time.Duration(days)*24*time.Hour))}, tok)
	}
	for _, days := range []int{5, 10} {
		code, body := post(days)
		if msg, _ := body["error"].(string); code != 409 || !strings.Contains(msg, "before its one-year sign-in") {
			t.Errorf("a copy ending in %d days = %d %v, want 409 before its one-year sign-in", days, code, body)
		}
		if LoginKind(h.storedCredential(id)) != "yearly" {
			t.Fatalf("a copy ending in %d days replaced the one-year sign-in", days)
		}
	}
	code, body := post(20)
	if code != 200 || body["refreshed"] != true || LoginKind(h.storedCredential(id)) != "" {
		t.Errorf("a new sign-in ending in 20 days = %d %v kind %q, want 200 refreshed, four-week", code, body, LoginKind(h.storedCredential(id)))
	}
}

func TestYearlyReattachKeepsTheReplacedLoginEnd(t *testing.T) {
	h := newHarness(t)
	h.setUp()
	_, tok := h.join("Alice", "alice-laptop")
	fakeProbe(t, map[string]string{"at-live": "org-1", yearlyTok: "org-1", yearlyTok2: "org-1"})
	id := h.addFourWeek(tok, "Team", "team@example.com", "at-live") // ends +10 d
	for _, token := range []string{yearlyTok, yearlyTok2} {
		if code, body := h.attach(tok, "Team", "team@example.com", token, ""); code != 200 {
			t.Fatalf("attach = %d %v", code, body)
		}
	}
	got, ok := replacedLoginEnd(h.storedCredential(id))
	if want := h.clock.Add(10 * 24 * time.Hour); !ok || !got.Equal(want) {
		t.Errorf("replacedLoginEnd = %v %v, want %v", got, ok, want)
	}
	code, body := h.do("POST", "/api/v1/accounts", map[string]string{"name": "Team", "email": "team@example.com",
		"credential": fourWeekAt("at-new", h.clock.Add(8*time.Hour), h.clock.Add(5*24*time.Hour))}, tok)
	if code != 409 {
		t.Errorf("an old copy after a second attach = %d %v, want 409", code, body)
	}
}

// A one-year account whose token Anthropic refused is told to make a new
// one-year sign-in; re-adding a login or blaming another machine is wrong for
// it. A four-week account keeps today's two strings exactly.
func TestYearlyBrokenLoginSaysMakeANewOneYearSignIn(t *testing.T) {
	usage := &fakeUsage{}
	h := newHarnessUsage(t, usage)
	h.setUp()
	_, tok := h.join("Alice", "alice-laptop")
	fakeProbe(t, map[string]string{"at-live": "org-1", yearlyTok: "org-1"})
	yearlyID := h.addFourWeek(tok, "Yearly", "y@example.com", "at-live")
	fourID := h.addFourWeek(tok, "Four", "f@example.com", "at-live")
	if code, body := h.attach(tok, "Yearly", "y@example.com", yearlyTok, ""); code != 200 {
		t.Fatalf("attach = %d %v", code, body)
	}
	broke := h.clock.Add(-time.Hour)
	usage.collisions = map[string]time.Time{yearlyID: broke, fourID: broke}

	_, pb := h.do("GET", "/api/panel", nil, "")
	warn := map[string]string{}
	for _, a := range pb["accounts"].([]any) {
		m := a.(map[string]any)
		warn[m["name"].(string)], _ = m["warning"].(string)
	}
	if w := warn["Yearly"]; !strings.Contains(strings.ToLower(w), "make a new one-year sign-in") || strings.Contains(w, "Re-add") || strings.Contains(w, "another machine") {
		t.Errorf("yearly warning = %q", w)
	}
	const fourWeekWarning = "Its shared login stopped working in the last day — most likely the same account was used directly on another machine, which kills the copy the gateway holds. Re-add the login from that machine's clawdh page."
	if warn["Four"] != fourWeekWarning {
		t.Errorf("four-week warning = %q, want today's string", warn["Four"])
	}

	d, _ := h.store.Load()
	d.Shares = append(d.Shares, Share{AccountID: yearlyID, PersonID: "p"}, Share{AccountID: fourID, PersonID: "p"})
	bodies := map[string]string{}
	for _, n := range h.ps.checkinNotices(context.Background(), "p", d) {
		bodies[n.ID[:len("collision:")+len(yearlyID)]] = n.Body
	}
	if b := bodies["collision:"+yearlyID]; !strings.Contains(b, "one-year sign-in stopped working") || strings.Contains(b, "re-add it") {
		t.Errorf("yearly notice = %q", b)
	}
	if b := bodies["collision:"+fourID]; b != "Four's shared login broke — re-add it" {
		t.Errorf("four-week notice = %q, want today's string", b)
	}
}

func TestYearlyAttachClientOutwaitsBothProbes(t *testing.T) {
	if attachYearlyTimeout < 3*yearlyProbeTimeout+10*time.Second {
		t.Errorf("attachYearlyTimeout %v must outlast the panel's three calls of %v each", attachYearlyTimeout, yearlyProbeTimeout)
	}

	h := newHarness(t)
	h.setUp()
	_, hassan := h.join("Hassan", "hassan-mbp")
	_, token, deviceID := h.joinDevice("Alice", "alice-mbp")
	cfg := ClientConfig{Server: h.srv.URL, DeviceID: deviceID, Token: token, PersonName: "Alice"}
	fakeProbe(t, map[string]string{"at-live": "org-1", yearlyTok: "org-1"})
	h.addFourWeek(hassan, "Team", "team@example.com", "at-live")
	slow := probeToken
	probeToken = func(ctx context.Context, tok string) (gateway.ProbeResult, error) {
		time.Sleep(150 * time.Millisecond)
		return slow(ctx, tok)
	}
	old := attachYearlyTimeout
	t.Cleanup(func() { attachYearlyTimeout = old })

	c := &Client{Config: cfg}
	attachYearlyTimeout = 200 * time.Millisecond
	if _, err := c.AttachYearly(context.Background(), "Team", "team@example.com", yearlyTok, ""); err == nil {
		t.Error("two probes of 150 ms against a 200 ms wait: want an error, the wait is attachYearlyTimeout")
	}
	attachYearlyTimeout = 2 * time.Second
	got, err := c.AttachYearly(context.Background(), "Team", "team@example.com", yearlyTok, "")
	if err != nil || got.LoginKind != "yearly" {
		t.Errorf("a 2 s wait = %+v, %v, want the one-year sign-in stored", got, err)
	}
}
