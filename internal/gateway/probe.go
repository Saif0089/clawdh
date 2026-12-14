package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ProbeModel is the cheapest model; a probe asks it for one token.
const ProbeModel = "claude-haiku-5-5"

// ProbeResult is what one probe request learned. A one-year token cannot read
// Anthropic's usage page (it lacks the profile scope), but every reply to a
// message carries the weekly reading and the organization in its headers.
type ProbeResult struct {
	Status         int
	Windows        Windows
	HasWindows     bool
	OrganizationID string
}

// Probe sends one 1-token request with token and reads the week and the
// organization off the reply. A nil httpc is a 30 s client on the gateway's
// upstream transport. Only Anthropic's own refusal is ErrTokenRefused (see
// refusal); any other non-2xx reply — an edge's or Cloudflare's 401/403 among
// them — is a passing error unless it carried the weekly reading (a 429 at the
// limit does).
// No error text contains the token.
func Probe(ctx context.Context, httpc *http.Client, token string) (ProbeResult, error) {
	if httpc == nil {
		httpc = &http.Client{Timeout: 30 * time.Second, Transport: upstreamTransport}
	}
	url := "https://api.anthropic.com/v1/messages"
	if testTargetHost != "" { // set only by tests
		url = "http://" + testTargetHost + "/v1/messages"
	}
	body := []byte(`{"model":"` + ProbeModel + `","max_tokens":1,"system":"You are Claude Code, Anthropic's official CLI for Claude.","messages":[{"role":"user","content":"hi"}]}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return ProbeResult{}, fmt.Errorf("the probe could not be built")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("anthropic-version", anthropicVersion)
	req.Header.Set("anthropic-beta", oauthBeta)
	req.Header.Set("content-type", "application/json")
	resp, err := httpc.Do(req)
	if err != nil {
		// a *url.Error names the URL, never a header, but keep the text our own
		return ProbeResult{}, fmt.Errorf("the probe could not reach Anthropic: %w", errWithoutToken(err, token))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	res := ProbeResult{Status: resp.StatusCode, OrganizationID: resp.Header.Get("anthropic-organization-id")}
	res.Windows, res.HasWindows = parseWindows(resp.Header)
	if errorType, ok := refusal(resp.StatusCode, raw); ok {
		return res, fmt.Errorf("%w (HTTP %d %s)", ErrTokenRefused, resp.StatusCode, errorType)
	}
	switch {
	case resp.StatusCode/100 == 2 || res.HasWindows:
		return res, nil
	}
	return res, fmt.Errorf("the probe got HTTP %d", resp.StatusCode)
}

// refusal reports whether a reply is Anthropic refusing the token itself: a 401
// whose JSON error is an authentication_error, or a 403 whose JSON error is a
// permission_error. It returns that error type (never anything else of the body).
func refusal(status int, body []byte) (string, bool) {
	if status != http.StatusUnauthorized && status != http.StatusForbidden {
		return "", false
	}
	var b struct {
		Type  string `json:"type"`
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &b) != nil || b.Type != "error" {
		return "", false
	}
	switch {
	case status == http.StatusUnauthorized && b.Error.Type == "authentication_error",
		status == http.StatusForbidden && b.Error.Type == "permission_error":
		return b.Error.Type, true
	}
	return "", false
}

// errWithoutToken returns err's text with the token blanked out, as a plain error.
func errWithoutToken(err error, token string) error {
	msg := err.Error()
	if token != "" {
		msg = strings.ReplaceAll(msg, token, "[token]")
	}
	return fmt.Errorf("%s", msg)
}
