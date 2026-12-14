package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const probeTestToken = "sk-ant-oat01-secret-probe-token"

func probeServer(t *testing.T, h http.HandlerFunc) func() {
	t.Helper()
	ts := httptest.NewServer(h)
	testTargetHost = strings.TrimPrefix(ts.URL, "http://")
	return func() { testTargetHost = ""; ts.Close() }
}

func TestProbeReadsTheWeekAndTheOrganization(t *testing.T) {
	defer probeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" || r.Method != http.MethodPost {
			t.Errorf("request = %s %s; want POST /v1/messages", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+probeTestToken {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("anthropic-version"); got != "2023-06-01" {
			t.Errorf("anthropic-version = %q", got)
		}
		if got := r.Header.Get("anthropic-beta"); got != "oauth-2025-04-20" {
			t.Errorf("anthropic-beta = %q", got)
		}
		b, _ := io.ReadAll(r.Body)
		var body struct {
			Model     string `json:"model"`
			MaxTokens int    `json:"max_tokens"`
			System    string `json:"system"`
		}
		if err := json.Unmarshal(b, &body); err != nil {
			t.Fatal(err)
		}
		if body.Model != "claude-haiku-5-5" || body.MaxTokens != 1 || !strings.HasPrefix(body.System, "You are Claude Code") {
			t.Errorf("body = %s", b)
		}
		w.Header().Set("anthropic-ratelimit-unified-7d-utilization", "0.03")
		w.Header().Set("anthropic-ratelimit-unified-7d-reset", "1797800400")
		w.Header().Set("anthropic-organization-id", "org-1")
		w.Write([]byte(`{}`))
	})()
	res, err := Probe(context.Background(), nil, probeTestToken)
	if err != nil {
		t.Fatal(err)
	}
	if !res.HasWindows || res.Windows.SevenD != 0.03 || res.Windows.SevenDReset.Unix() != 1797800400 || res.OrganizationID != "org-1" || res.Status != 200 {
		t.Errorf("result = %+v", res)
	}
}

func TestProbeAtTheWeeklyLimitStillReadsTheWeek(t *testing.T) {
	defer probeServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("anthropic-ratelimit-unified-7d-utilization", "1.0")
		w.Header().Set("anthropic-organization-id", "org-1")
		w.WriteHeader(http.StatusTooManyRequests)
	})()
	res, err := Probe(context.Background(), nil, probeTestToken)
	if err != nil {
		t.Fatalf("err = %v; a 429 that carries the week is a reading", err)
	}
	if !res.HasWindows || res.Windows.SevenD != 1.0 || res.Status != 429 {
		t.Errorf("result = %+v", res)
	}
}

// A refusal is Anthropic's own: a JSON error of the type that goes with its status.
func TestProbeRefusedTokenIsErrTokenRefused(t *testing.T) {
	for code, body := range map[int]string{
		401: `{"type":"error","error":{"type":"authentication_error","message":"invalid token"}}`,
		403: `{"type":"error","error":{"type":"permission_error","message":"not allowed"}}`,
	} {
		func() {
			defer probeServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("content-type", "application/json")
				w.WriteHeader(code)
				w.Write([]byte(body))
			})()
			_, err := Probe(context.Background(), nil, probeTestToken)
			if !errors.Is(err, ErrTokenRefused) {
				t.Errorf("HTTP %d: err = %v; want ErrTokenRefused", code, err)
			}
		}()
	}
}

// A 401 or 403 that is not Anthropic's own refusal (an edge or Cloudflare page,
// an empty reply, another error type, a type that does not go with the status)
// is a passing failure, never a revoked token.
func TestProbeEdgeReplyIsNotARefusal(t *testing.T) {
	for _, c := range []struct {
		name, ctype, body string
		code              int
	}{
		{"cloudflare html 403", "text/html", `<html><body><h1>403 Forbidden</h1>cloudflare</body></html>`, 403},
		{"empty 401", "", ``, 401},
		{"rate_limit_error 403", "application/json", `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`, 403},
		{"permission_error on 401", "application/json", `{"type":"error","error":{"type":"permission_error"}}`, 401},
	} {
		t.Run(c.name, func(t *testing.T) {
			defer probeServer(t, func(w http.ResponseWriter, r *http.Request) {
				if c.ctype != "" {
					w.Header().Set("content-type", c.ctype)
				}
				w.WriteHeader(c.code)
				w.Write([]byte(c.body))
			})()
			_, err := Probe(context.Background(), nil, probeTestToken)
			if err == nil || errors.Is(err, ErrTokenRefused) {
				t.Errorf("err = %v; want an error that is not ErrTokenRefused", err)
			}
		})
	}
}

func TestProbeErrorNeverCarriesTheToken(t *testing.T) {
	defer probeServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		w.Write([]byte(probeTestToken))
	})()
	_, err := Probe(context.Background(), nil, probeTestToken)
	if err == nil {
		t.Fatal("want an error for HTTP 500")
	}
	if strings.Contains(err.Error(), probeTestToken) {
		t.Errorf("error carries the token: %v", err)
	}
	// the transport failing must not carry it either
	testTargetHost = "127.0.0.1:1"
	_, err = Probe(context.Background(), &http.Client{Timeout: time.Second}, probeTestToken)
	testTargetHost = ""
	if err == nil || strings.Contains(err.Error(), probeTestToken) {
		t.Errorf("transport error = %v", err)
	}
}
