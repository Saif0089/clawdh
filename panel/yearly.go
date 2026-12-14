package panel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"

	"clawdh/internal/gateway"
)

// A one-year sign-in is the token `claude setup-token` makes: inference only,
// no refresh token, valid for a year from the day it is made. It sits next to the
// four-week sign-in (`claude auth login`) as a second kind of stored credential;
// the four-week path is untouched. An account can hold either and move between
// them.

// LoginKindYearly is the kind a one-year sign-in reports; a four-week one has
// no kind ("").
const LoginKindYearly = "yearly"

// yearlyLifetime is how long a one-year token lives.
const yearlyLifetime = 365 * 24 * time.Hour

// YearlyCredential is the stored credential for a one-year token: the token as
// the access token with a date a year out, and no refresh token. That shape is
// what the gateway reads as "serve it, never refresh it", and loginEndOf reads
// its end date unchanged. clawdhYearly marks the kind and remembers which
// organization the token was proven to belong to.
func YearlyCredential(token, organizationID string, now time.Time) []byte {
	return yearlyCredentialReplacing(token, organizationID, now, time.Time{})
}

// yearlyCredentialReplacing is YearlyCredential that also remembers when the
// four-week sign-in it replaced was to end (replacedEnd, omitted when zero), so
// a copy of that sign-in handed up later is known for what it is. now is the day
// the token was made.
func yearlyCredentialReplacing(token, organizationID string, now, replacedEnd time.Time) []byte {
	end := now.Add(yearlyLifetime).UnixMilli()
	type oauth struct {
		AccessToken           string   `json:"accessToken"`
		ExpiresAt             int64    `json:"expiresAt"`
		RefreshTokenExpiresAt int64    `json:"refreshTokenExpiresAt"`
		Scopes                []string `json:"scopes"`
	}
	type mark struct {
		OrganizationID      string `json:"organizationId"`
		CreatedAt           int64  `json:"createdAt"`
		ReplacedLoginEndsAt int64  `json:"replacedLoginEndsAt,omitempty"`
	}
	m := mark{OrganizationID: organizationID, CreatedAt: now.UnixMilli()}
	if !replacedEnd.IsZero() {
		m.ReplacedLoginEndsAt = replacedEnd.UnixMilli()
	}
	raw, _ := json.Marshal(struct {
		O oauth `json:"claudeAiOauth"`
		Y mark  `json:"clawdhYearly"`
	}{
		O: oauth{AccessToken: token, ExpiresAt: end, RefreshTokenExpiresAt: end, Scopes: []string{"user:inference"}},
		Y: m,
	})
	return raw
}

// yearlyTimes reads the two dates of the clawdhYearly mark, in unix ms.
func yearlyTimes(raw []byte) (createdAt, replacedEnd int64) {
	var b struct {
		Y *struct {
			CreatedAt           int64 `json:"createdAt"`
			ReplacedLoginEndsAt int64 `json:"replacedLoginEndsAt"`
		} `json:"clawdhYearly"`
	}
	if json.Unmarshal(raw, &b) != nil || b.Y == nil {
		return 0, 0
	}
	return b.Y.CreatedAt, b.Y.ReplacedLoginEndsAt
}

// yearlyCreatedAt is the day the stored one-year token was made.
func yearlyCreatedAt(raw []byte) (time.Time, bool) {
	c, _ := yearlyTimes(raw)
	return time.UnixMilli(c), c > 0
}

// replacedLoginEnd is when the four-week sign-in a one-year token replaced was
// to end; false when the credential does not say.
func replacedLoginEnd(raw []byte) (time.Time, bool) {
	_, r := yearlyTimes(raw)
	return time.UnixMilli(r), r > 0
}

// yearlyMark reads the clawdhYearly object, nil when the credential has none.
func yearlyMark(raw []byte) *struct {
	OrganizationID string `json:"organizationId"`
} {
	var b struct {
		Y *struct {
			OrganizationID string `json:"organizationId"`
		} `json:"clawdhYearly"`
	}
	if json.Unmarshal(raw, &b) != nil {
		return nil
	}
	return b.Y
}

// LoginKind is "yearly" for a one-year credential, "" for any other.
func LoginKind(raw []byte) string {
	if yearlyMark(raw) != nil {
		return LoginKindYearly
	}
	return ""
}

// yearlyOrganization is the organization a one-year credential was proven to
// belong to, "" for any other credential.
func yearlyOrganization(raw []byte) string {
	if y := yearlyMark(raw); y != nil {
		return y.OrganizationID
	}
	return ""
}

// replacedLoginEnd is when the four-week sign-in the account's one-year sign-in
// replaced was to end, as that sign-in's own mark remembers it.
func (s *Server) replacedLoginEnd(a Account) (time.Time, bool) {
	if s.secret == nil || !a.HasLogin() {
		return time.Time{}, false
	}
	raw, err := s.secret.Open(a.Credential)
	if err != nil {
		return time.Time{}, false
	}
	return replacedLoginEnd(raw)
}

// loginKind is the kind of the account's stored sign-in; "" for four-week and
// on any failure to read it.
func (s *Server) loginKind(a Account) string {
	if s.secret == nil || !a.HasLogin() {
		return ""
	}
	raw, err := s.secret.Open(a.Credential)
	if err != nil {
		return ""
	}
	return LoginKind(raw)
}

// probeToken checks a token with Anthropic: one 1-token request, which says
// which organization the token belongs to. Tests replace it.
var probeToken = func(ctx context.Context, token string) (gateway.ProbeResult, error) {
	return gateway.Probe(ctx, nil, token)
}

// probeWithin is probeToken under its own limit, yearlyProbeTimeout.
func probeWithin(r *http.Request, token string) (gateway.ProbeResult, error) {
	ctx, cancel := context.WithTimeout(r.Context(), yearlyProbeTimeout)
	defer cancel()
	return probeToken(ctx, token)
}

// yearlyProbeTimeout is how long the panel waits for one call to Anthropic when
// it checks a one-year token (the scope check and each probe).
var yearlyProbeTimeout = 10 * time.Second

// profileURL is the Claude profile endpoint. It needs the user:profile scope, so
// a one-year token (user:inference only) is refused there and a normal sign-in
// token is not. Tests point it at a test server.
var profileURL = "https://api.anthropic.com/api/oauth/profile"

const (
	scopeInferenceOnly = "inference-only"
	scopeProfile       = "profile"
)

// tokenScope says whether a token has the one-year token's only scope
// (scopeInferenceOnly) or can also read the profile (scopeProfile), by one GET
// of the profile. Anything it cannot tell is an error that never holds the token
// or the reply. Tests replace it.
var tokenScope = func(ctx context.Context, token string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, yearlyProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, profileURL, nil)
	if err != nil {
		return "", errors.New("the scope check could not be made")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	req.Header.Set("Accept", "application/json")
	resp, err := (&http.Client{Timeout: yearlyProbeTimeout}).Do(req)
	if err != nil {
		return "", errors.New("the scope check got no answer")
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	switch resp.StatusCode {
	case http.StatusOK:
		return scopeProfile, nil
	case http.StatusForbidden:
		var e struct {
			Type  string `json:"type"`
			Error struct {
				Type    string `json:"type"`
				Details struct {
					ErrorCode string `json:"error_code"`
				} `json:"details"`
			} `json:"error"`
		}
		if json.Unmarshal(body, &e) == nil && e.Type == "error" && e.Error.Type == "permission_error" && e.Error.Details.ErrorCode == "oauth_scope_insufficient" {
			return scopeInferenceOnly, nil
		}
	}
	return "", fmt.Errorf("the scope check got HTTP %d", resp.StatusCode)
}

// looksLikeYearlyToken is the shape `claude setup-token` prints: the sk-ant-oat01-
// prefix, long enough to be real, no whitespace inside.
func looksLikeYearlyToken(t string) bool {
	if !strings.HasPrefix(t, "sk-ant-oat01-") || len(t) < 40 {
		return false
	}
	return strings.IndexFunc(t, unicode.IsSpace) < 0
}

// fourWeekAccessToken is the short access token of a four-week credential and
// whether it is still good for more than a minute at now.
func fourWeekAccessToken(raw []byte, now time.Time) (string, bool) {
	var b struct {
		O struct {
			AccessToken string `json:"accessToken"`
			ExpiresAt   int64  `json:"expiresAt"`
		} `json:"claudeAiOauth"`
	}
	if json.Unmarshal(raw, &b) != nil || b.O.AccessToken == "" {
		return "", false
	}
	return b.O.AccessToken, time.UnixMilli(b.O.ExpiresAt).After(now.Add(time.Minute))
}

// handleAttachYearly is a machine putting a one-year token on an account the
// panel already has. The token must prove, with a reply from Anthropic, that it
// belongs to the same Claude account as the login the panel holds; a token made
// in the wrong browser profile is refused and nothing is changed. Shares, who
// added the account, its address and plan are left as they are, so the account
// keeps its history and everyone's access.
func (s *Server) handleAttachYearly(w http.ResponseWriter, r *http.Request, dev Device) {
	var in struct {
		Name           string `json:"name"`
		Email          string `json:"email"`
		Token          string `json:"token"`
		OrganizationID string `json:"organizationId"`
	}
	if err := readJSON(r, &in); err != nil {
		fail(w, 400, "That request could not be read.")
		return
	}
	token := strings.TrimSpace(in.Token)
	if !looksLikeYearlyToken(token) {
		fail(w, 400, "That is not a one-year token.")
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = strings.TrimSpace(in.Email)
	}
	d, err := s.store.Load()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	found := d.accountByLogin(in.Email, name)
	if found == nil {
		fail(w, 404, "There is no account "+name+" on the panel to put it on. Add it to the panel first.")
		return
	}
	acct := *found
	label := acct.Name

	// A normal sign-in's access token starts the same way and is good for the
	// probe below, so only its scope tells it from a one-year token.
	scope, err := tokenScope(r.Context(), token)
	if err != nil {
		fail(w, 502, "That token could not be checked with Anthropic just now, so it was not used. Try again in a minute.")
		return
	}
	if scope == scopeProfile {
		fail(w, 400, "That is a normal sign-in token, not a one-year one. Use One-year sign-in on the account's card to make one.")
		return
	}

	res, err := probeWithin(r, token)
	if errors.Is(err, gateway.ErrTokenRefused) {
		fail(w, 400, "Anthropic did not accept that token. Make it again from the account card.")
		return
	}
	if err != nil {
		fail(w, 502, "That token could not be checked with Anthropic: "+err.Error())
		return
	}
	if res.OrganizationID == "" {
		fail(w, 502, "Anthropic's reply did not say which account that token belongs to, so it was not used.")
		return
	}

	// Which Claude account the panel's account is: its stored one-year mark, else
	// the live four-week login (asked of Anthropic), else the enrolling machine's
	// own copy of the account. The first two win over the machine's say-so.
	now := s.now()
	want := ""
	if s.secret != nil && acct.HasLogin() {
		if raw, err := s.secret.Open(acct.Credential); err == nil {
			want = yearlyOrganization(raw)
			if want == "" && LoginKind(raw) == "" {
				if access, live := fourWeekAccessToken(raw, now); live {
					// A login that looks live is asked about; only Anthropic's own
					// refusal says it is dead. Any other failure leaves the question
					// open, and the machine's say-so does not settle it.
					pr, err := probeWithin(r, access)
					switch {
					case err == nil && pr.OrganizationID != "":
						want = pr.OrganizationID
					case errors.Is(err, gateway.ErrTokenRefused):
						// dead: the machine's copy decides, below
					default:
						fail(w, 502, "The account's current sign-in could not be checked with Anthropic just now, so the token was not used. Try again in a minute.")
						return
					}
				}
			}
		}
	}
	if want == "" {
		want = strings.TrimSpace(in.OrganizationID)
	}
	if want == "" {
		fail(w, 400, "This machine cannot tell which Claude account "+label+" belongs to, so the token cannot be checked. Choose Reconnect on its card once, then try again.")
		return
	}

	mismatch := want != res.OrganizationID
	var gone bool
	created := now
	err = s.store.Mutate(func(d *Data) error {
		who := d.personName(dev.PersonID)
		a, ok := d.Account(acct.ID)
		if !ok {
			gone = true
			return nil
		}
		if mismatch {
			d.Log(now, who, "refused a one-year sign-in for "+a.Name+" from "+dev.Name+": it belongs to a different Claude account")
			return nil
		}
		// The token's own date: the same token sent again keeps the end it had.
		// The four-week sign-in being replaced (or the one a one-year sign-in
		// already remembers replacing) is kept in the mark.
		var replacedEnd time.Time
		created = now
		if s.secret != nil && a.HasLogin() {
			if stored, err := s.secret.Open(a.Credential); err == nil {
				if LoginKind(stored) == LoginKindYearly {
					replacedEnd, _ = replacedLoginEnd(stored)
					if access, _ := fourWeekAccessToken(stored, now); access == token {
						if c, ok := yearlyCreatedAt(stored); ok {
							created = c
						}
					}
				} else {
					replacedEnd, _ = loginEndOf(stored)
				}
			}
		}
		sealed, err := s.secret.Seal(yearlyCredentialReplacing(token, res.OrganizationID, created, replacedEnd))
		if err != nil {
			return err
		}
		a.Credential = sealed
		d.Log(now, who, "put a one-year sign-in on "+a.Name+" from "+dev.Name)
		return nil
	})
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	if gone {
		fail(w, 404, "There is no account "+name+" on the panel to put it on. Add it to the panel first.")
		return
	}
	if mismatch {
		who := strings.TrimSpace(acct.Email)
		if who == "" {
			who = label
		}
		fail(w, 409, "That token belongs to a different Claude account than "+label+". In the browser, sign in to "+who+" and make the token again.")
		return
	}
	writeJSON(w, 200, map[string]any{
		"accountId":   acct.ID,
		"name":        label,
		"loginEndsAt": created.Add(yearlyLifetime).UTC(),
		"loginKind":   LoginKindYearly,
	})
}
