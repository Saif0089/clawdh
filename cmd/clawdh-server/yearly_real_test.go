package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"clawdh/internal/gateway"
	"clawdh/panel"
)

// TestRealYearlyTokenThroughTheGateway proves a real one-year token end to end
// through the gateway's own code: the idle probe reads its week and its
// organization, and a member's request is served with it — against the real
// Anthropic. It runs only by hand (never in CI):
//
//	CLAWDH_REAL_YEARLY_TOKEN_FILE=<file holding the token> \
//	CLAWDH_REAL_YEARLY_ORG=<the account's organizationUuid, optional> \
//	go test -count=1 -v -run TestRealYearlyToken ./cmd/clawdh-server/
//
// The token is never printed: no message below carries it, and any reply text
// shown has it blanked out.
func TestRealYearlyTokenThroughTheGateway(t *testing.T) {
	file := os.Getenv("CLAWDH_REAL_YEARLY_TOKEN_FILE")
	if file == "" {
		t.Skip("set CLAWDH_REAL_YEARLY_TOKEN_FILE to a file holding a real one-year token to run this")
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("reading the token file: %v", err)
	}
	token := strings.TrimSpace(string(b))
	if !strings.HasPrefix(token, "sk-ant-oat01-") {
		t.Fatal("the token file does not hold a one-year token (sk-ant-oat01-...)")
	}
	blank := func(s string) string { return strings.ReplaceAll(s, token, "[token]") }

	u, back, db, s := newTestUpstream(t)
	storeAccountCredential(t, u, back, sealedYearly(t, s, token, "", time.Now()))
	before := storedRaw(t, back, s)

	// The idle probe, through the real gateway.Probe.
	var probed gateway.ProbeResult
	real := u.probe
	u.probe = func(ctx context.Context, tok string) (gateway.ProbeResult, error) {
		res, err := real(ctx, tok)
		probed = res
		return res, err
	}
	d := u.current()
	acct, ok := d.Account("acct1")
	if !ok {
		t.Fatal("acct1 is gone")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := probeYearly(ctx, u, *acct); err != nil {
		t.Fatalf("probing the one-year token: %s (HTTP %d)", blank(err.Error()), probed.Status)
	}
	calls := windowCalls(db)
	if len(calls) != 1 || calls[0].accountID != "acct1" {
		t.Fatalf("the probe stored %d readings, want one for acct1", len(calls))
	}
	if w := calls[0].sevenD; w < 0 || w > 1 {
		t.Fatalf("weekly reading %v is not a share between 0 and 1", w)
	}
	if calls[0].models == nil || len(calls[0].models) != 0 {
		t.Fatalf("per-model bars = %#v, want empty (not nil)", calls[0].models)
	}
	if probed.OrganizationID == "" {
		t.Fatal("the probe reply carried no organization")
	}
	if want := os.Getenv("CLAWDH_REAL_YEARLY_ORG"); want != "" && probed.OrganizationID != want {
		t.Fatalf("the token belongs to organization %s, want %s", probed.OrganizationID, want)
	}
	t.Logf("probe: HTTP %d, weekly %.2f, organization matches=%v", probed.Status, calls[0].sevenD, os.Getenv("CLAWDH_REAL_YEARLY_ORG") != "")

	// A member's request, through the gateway wired as main.go wires it.
	srv := httptest.NewServer(gateway.New(u, u, u))
	defer srv.Close()
	body := []byte(`{"model":"` + gateway.ProbeModel + `","max_tokens":1,"system":"You are Claude Code, Anthropic's official CLI for Claude.","messages":[{"role":"user","content":"hi"}]}`)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/v1/messages", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testMemberKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("content-type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("the member's request: %s", blank(err.Error()))
	}
	reply, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the member's request got HTTP %d: %.300s", resp.StatusCode, blank(string(reply)))
	}
	if err := u.flush(); err != nil {
		t.Fatal(err)
	}
	calls = windowCalls(db)
	var fromTraffic bool
	for _, c := range calls[1:] {
		if c.accountID == "acct1" && c.models == nil && c.sevenD >= 0 && c.sevenD <= 1 {
			fromTraffic = true
		}
	}
	if !fromTraffic {
		t.Fatalf("no weekly reading was recorded from the member's reply (%d readings in all)", len(calls))
	}
	if after := storedRaw(t, back, s); !bytes.Equal(before, after) {
		t.Fatal("the stored credential changed: a one-year token must never be refreshed")
	}
	if kind := panel.LoginKind(storedRaw(t, back, s)); kind != panel.LoginKindYearly {
		t.Fatalf("stored kind = %q, want yearly", kind)
	}
}
