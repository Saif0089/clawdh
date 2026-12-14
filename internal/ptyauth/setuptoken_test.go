package ptyauth

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// yearlyToken is the token testdata/fakeclaude makes (110 chars).
var yearlyToken = "sk-ant-oat01-FAKE" + strings.Repeat("a1B2c3D4e5", 9) + "-_x"

func setupTokenConfig(t *testing.T, fake, tempParent string, extraEnv ...string) Config {
	t.Helper()
	return Config{
		ClaudeBinary: fake,
		Env:          append(os.Environ(), extraEnv...),
		Timeout:      20 * time.Second,
		WorkingDir:   t.TempDir(),
		TempParent:   tempParent,
	}
}

// waitURL reads events until the link arrives.
func waitURL(t *testing.T, sess *Session) Event {
	t.Helper()
	select {
	case ev, ok := <-sess.Events():
		if !ok || ev.Type != EventURL {
			t.Fatalf("expected the link first, got %+v (open=%v)", ev, ok)
		}
		return ev
	case <-time.After(15 * time.Second):
		t.Fatal("no link within 15 s")
	}
	return Event{}
}

func TestSetupTokenCapturesTheTokenAfterTheCode(t *testing.T) {
	fake := buildFakeClaude(t)
	parent := t.TempDir()
	// Neither may reach the fake, or it exits 3.
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "leak")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "leak")

	sess, err := StartSetupToken(context.Background(), setupTokenConfig(t, fake, parent,
		"CLAUDE_CODE_OAUTH_TOKEN=leak", "BROWSER=/bin/false", "CLAUDE_CONFIG_DIR=/nonexistent/other"))
	if err != nil {
		t.Fatalf("StartSetupToken: %v", err)
	}
	defer sess.Close()

	ev := waitURL(t, sess)
	if !strings.Contains(ev.URL, "scope=user%3Ainference") || !strings.Contains(ev.URL, "oauth/authorize") {
		t.Fatalf("link = %q", ev.URL)
	}
	if err := sess.SubmitCode("abc#state"); err != nil {
		t.Fatalf("SubmitCode: %v", err)
	}
	var token string
	for ev := range sess.Events() {
		switch ev.Type {
		case EventToken:
			token = ev.Token
		case EventFailed, EventTimeout:
			t.Fatalf("unexpected %+v", ev)
		}
	}
	if token != yearlyToken {
		t.Fatalf("token = %q, want the fake's %d-char token", token, len(yearlyToken))
	}
	entries, _ := os.ReadDir(parent)
	if len(entries) != 0 {
		t.Fatalf("temp parent still holds %d entries after the events closed", len(entries))
	}
}

func TestSetupTokenWaitsForTheWholeToken(t *testing.T) {
	fake := buildFakeClaude(t)
	sess, err := StartSetupToken(context.Background(), setupTokenConfig(t, fake, t.TempDir(), "FAKECLAUDE_SLOW_TOKEN=1"))
	if err != nil {
		t.Fatalf("StartSetupToken: %v", err)
	}
	defer sess.Close()
	waitURL(t, sess)
	if err := sess.SubmitCode("abc#state"); err != nil {
		t.Fatal(err)
	}
	var tokens []string
	for ev := range sess.Events() {
		if ev.Type == EventToken {
			tokens = append(tokens, ev.Token)
		}
		if ev.Type == EventFailed {
			t.Fatalf("unexpected %+v", ev)
		}
	}
	if len(tokens) != 1 || tokens[0] != yearlyToken {
		t.Fatalf("tokens = %d (first %d chars), want exactly the whole token", len(tokens), len(strings.Join(tokens, "")))
	}
}

func TestSetupTokenBadCodeFails(t *testing.T) {
	fake := buildFakeClaude(t)
	sess, err := StartSetupToken(context.Background(), setupTokenConfig(t, fake, t.TempDir()))
	if err != nil {
		t.Fatalf("StartSetupToken: %v", err)
	}
	defer sess.Close()
	waitURL(t, sess)
	if err := sess.SubmitCode("nohash"); err != nil {
		t.Fatal(err)
	}
	var failed *Event
	for ev := range sess.Events() {
		ev := ev
		if ev.Type == EventToken {
			t.Fatalf("a token came from a bad code: %+v", ev)
		}
		if ev.Type == EventFailed {
			failed = &ev
		}
	}
	if failed == nil || !strings.Contains(failed.Message, "Invalid code") {
		t.Fatalf("failed = %+v, want a message naming Invalid code", failed)
	}
}

func TestSetupTokenTimesOutAndCleansUp(t *testing.T) {
	fake := buildFakeClaude(t)
	parent := t.TempDir()
	cfg := setupTokenConfig(t, fake, parent, "FAKECLAUDE_NEVER_COMPLETE=1")
	cfg.Timeout = 1500 * time.Millisecond
	sess, err := StartSetupToken(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	waitURL(t, sess)
	var last Event
	for ev := range sess.Events() {
		last = ev
	}
	if last.Type != EventTimeout || !strings.Contains(last.Message, "one-year") {
		t.Fatalf("last = %+v, want the one-year timeout", last)
	}
	if entries, _ := os.ReadDir(parent); len(entries) != 0 {
		t.Fatalf("temp parent holds %d entries", len(entries))
	}
}

func TestSetupTokenCloseEndsIt(t *testing.T) {
	fake := buildFakeClaude(t)
	parent := t.TempDir()
	sess, err := StartSetupToken(context.Background(), setupTokenConfig(t, fake, parent, "FAKECLAUDE_NEVER_COMPLETE=1"))
	if err != nil {
		t.Fatal(err)
	}
	waitURL(t, sess)
	sess.Close()
	done := make(chan struct{})
	go func() {
		for range sess.Events() {
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("events did not close after Close")
	}
	if entries, _ := os.ReadDir(parent); len(entries) != 0 {
		t.Fatalf("temp parent holds %d entries", len(entries))
	}
}

func TestSetupTokenEventNeverMarshalsTheToken(t *testing.T) {
	b, err := json.Marshal(Event{Type: EventToken, Token: yearlyToken})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "sk-ant") {
		t.Fatalf("event JSON carries the token: %s", b)
	}
}

func TestSetupTokenEnvDropsWhatWouldOverrideTheSignIn(t *testing.T) {
	env := setupTokenEnv("/tmp/x", []string{
		"PATH=/bin", "CLAUDE_CODE_OAUTH_TOKEN=a", "CLAUDECODE=1", "CLAUDE_CODE_ENTRYPOINT=cli",
		"BROWSER=/bin/false", "ANTHROPIC_API_KEY=k", "ANTHROPIC_FOO=1", "CLAUDE_CONFIG_DIR=/other",
	})
	got := map[string]string{}
	for _, e := range env {
		if k, v, ok := strings.Cut(e, "="); ok {
			got[k] = v
		}
	}
	for _, k := range []string{"CLAUDE_CODE_OAUTH_TOKEN", "CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "ANTHROPIC_API_KEY", "ANTHROPIC_FOO"} {
		if _, ok := got[k]; ok {
			t.Errorf("%s survived", k)
		}
	}
	if got["CLAUDE_CONFIG_DIR"] != "/tmp/x" {
		t.Errorf("CLAUDE_CONFIG_DIR = %q, want the temp dir", got["CLAUDE_CONFIG_DIR"])
	}
	if got["PATH"] == "" {
		t.Error("PATH was dropped")
	}
}
