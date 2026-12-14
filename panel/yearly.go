package panel

import (
	"encoding/json"
	"time"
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
	end := now.Add(yearlyLifetime).UnixMilli()
	type oauth struct {
		AccessToken           string   `json:"accessToken"`
		ExpiresAt             int64    `json:"expiresAt"`
		RefreshTokenExpiresAt int64    `json:"refreshTokenExpiresAt"`
		Scopes                []string `json:"scopes"`
	}
	type mark struct {
		OrganizationID string `json:"organizationId"`
		CreatedAt      int64  `json:"createdAt"`
	}
	raw, _ := json.Marshal(struct {
		O oauth `json:"claudeAiOauth"`
		Y mark  `json:"clawdhYearly"`
	}{
		O: oauth{AccessToken: token, ExpiresAt: end, RefreshTokenExpiresAt: end, Scopes: []string{"user:inference"}},
		Y: mark{OrganizationID: organizationID, CreatedAt: now.UnixMilli()},
	})
	return raw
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
