package ptyauth

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clawdh/internal/ptyio"

	"github.com/hinshun/vt10x"
)

// TestRealClaudeLoginScreens is a manual probe, skipped by default: it
// spawns the REAL `claude` CLI against a throwaway CLAUDE_CONFIG_DIR and
// dumps the rendered terminal screen every second, so a human can see
// exactly what its first-run/login flow puts on screen (and therefore
// what ptyauth has to recognise and respond to). CI can't run this —
// there's no real Anthropic account there — but every assumption in
// session.go about `claude`'s TUI ultimately traces back to what this
// prints.
//
//	CLAWDH_REAL_CLAUDE=1 go test ./internal/ptyauth/ -run TestRealClaudeLoginScreens -v
//
// It never completes a login and sends no keystrokes; it only watches.
func TestRealClaudeLoginScreens(t *testing.T) {
	if os.Getenv("CLAWDH_REAL_CLAUDE") == "" {
		t.Skip("manual probe; set CLAWDH_REAL_CLAUDE=1 to run against the real claude CLI")
	}

	binary := os.Getenv("CLAWDH_CLAUDE_BIN")
	if binary == "" {
		binary = "claude"
	}
	var args []string
	if raw := os.Getenv("CLAWDH_CLAUDE_ARGS"); raw != "" {
		args = strings.Fields(raw)
	}
	configDir := t.TempDir()
	t.Logf("spawning %s %v with CLAUDE_CONFIG_DIR=%s", binary, args, configDir)

	home, _ := os.UserHomeDir()
	sess, err := ptyio.Start(binary, args, append(os.Environ(),
		"CLAUDE_CONFIG_DIR="+configDir,
	), home)
	if err != nil {
		t.Fatalf("starting %s: %v", binary, err)
	}
	defer sess.Close()

	term := vt10x.New(vt10x.WithSize(120, 40))
	screens := make(chan string, 64)
	go func() {
		defer close(screens)
		reader := bufio.NewReader(sess)
		for {
			if err := term.Parse(reader); err != nil {
				return
			}
			screens <- term.String()
		}
	}()

	watchFor := 20 * time.Second
	deadline := time.After(watchFor)
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()

	latest := ""
	for done := false; !done; {
		select {
		case s, ok := <-screens:
			if !ok {
				t.Logf("=== claude's output stream ended ===")
				done = true
				continue
			}
			latest = s
		case <-tick.C:
			t.Logf("=== screen at %s ===\n%s", time.Now().Format("15:04:05"), latest)
			if url := urlPattern.FindString(latest); url != "" {
				t.Logf(">>> urlPattern MATCHED: %s", url)
			} else {
				t.Logf(">>> urlPattern found no URL yet")
			}
		case <-deadline:
			done = true
		}
	}

	t.Logf("=== final screen ===\n%s", latest)
	if entries, err := os.ReadDir(configDir); err == nil {
		for _, e := range entries {
			t.Logf("config dir now contains: %s", filepath.Join(configDir, e.Name()))
		}
	}
}

func realClaudeBinary() string {
	if b := os.Getenv("CLAWDH_CLAUDE_BIN"); b != "" {
		return b
	}
	return "claude"
}

// TestRealSetupTokenShowsTheAuthorizeLink is a manual probe, skipped by
// default: it starts the REAL `claude setup-token` in a throwaway config
// directory, expects the authorize link on screen within 60 s, then closes it.
// It types nothing, so no token is made.
//
//	CLAWDH_REAL_CLAUDE=1 go test ./internal/ptyauth/ -run TestRealSetupTokenShowsTheAuthorizeLink -v
func TestRealSetupTokenShowsTheAuthorizeLink(t *testing.T) {
	if os.Getenv("CLAWDH_REAL_CLAUDE") == "" {
		t.Skip("manual probe; set CLAWDH_REAL_CLAUDE=1 to run against the real claude CLI")
	}
	sess, err := StartSetupToken(context.Background(), Config{
		ClaudeBinary: realClaudeBinary(),
		Env:          os.Environ(),
		Timeout:      60 * time.Second,
		TempParent:   t.TempDir(),
	})
	if err != nil {
		t.Fatalf("StartSetupToken: %v", err)
	}
	defer sess.Close()
	select {
	case ev, ok := <-sess.Events():
		if !ok || ev.Type != EventURL {
			t.Fatalf("expected the link first, got %+v (open=%v)", ev, ok)
		}
		if !strings.Contains(ev.URL, "oauth/authorize") || !strings.Contains(ev.URL, "scope=user%3Ainference") {
			t.Fatalf("link is not the one-year sign-in link: %s", ev.URL)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("no link within 60 s")
	}
}

// TestRealSetupTokenCapturesTheToken is a manual end-to-end probe, skipped
// unless CLAWDH_REAL_SETUP_TOKEN_CODE_FILE is set. It logs the link, polls that
// file (up to 10 min) for the "<code>#<state>" the browser shows, submits it,
// and writes the token to CLAWDH_REAL_SETUP_TOKEN_OUT (mode 600). The token is
// never logged, only its length.
func TestRealSetupTokenCapturesTheToken(t *testing.T) {
	codeFile := os.Getenv("CLAWDH_REAL_SETUP_TOKEN_CODE_FILE")
	if codeFile == "" {
		t.Skip("manual probe; set CLAWDH_REAL_SETUP_TOKEN_CODE_FILE (and CLAWDH_REAL_SETUP_TOKEN_OUT) to run it")
	}
	out := os.Getenv("CLAWDH_REAL_SETUP_TOKEN_OUT")
	if out == "" {
		t.Fatal("CLAWDH_REAL_SETUP_TOKEN_OUT must name the file the token is written to")
	}
	sess, err := StartSetupToken(context.Background(), Config{
		ClaudeBinary: realClaudeBinary(),
		Env:          os.Environ(),
		Timeout:      10 * time.Minute,
		TempParent:   t.TempDir(),
	})
	if err != nil {
		t.Fatalf("StartSetupToken: %v", err)
	}
	defer sess.Close()

	submitted := false
	deadline := time.After(10 * time.Minute)
	poll := time.NewTicker(time.Second)
	defer poll.Stop()
	for {
		select {
		case ev, ok := <-sess.Events():
			if !ok {
				t.Fatal("events closed without a token")
			}
			switch ev.Type {
			case EventURL:
				t.Logf("open this link, approve, then put the code in %s: %s", codeFile, ev.URL)
			case EventToken:
				if err := os.WriteFile(out, []byte(ev.Token), 0o600); err != nil {
					t.Fatalf("writing the token: %v", err)
				}
				t.Logf("token captured, %d chars, written to %s", len(ev.Token), out)
				return
			case EventFailed, EventTimeout:
				t.Fatalf("%s: %s", ev.Type, ev.Message)
			}
		case <-poll.C:
			if submitted {
				continue
			}
			if b, err := os.ReadFile(codeFile); err == nil && strings.TrimSpace(string(b)) != "" {
				if err := sess.SubmitCode(strings.TrimSpace(string(b))); err != nil {
					t.Fatalf("SubmitCode: %v", err)
				}
				submitted = true
			}
		case <-deadline:
			t.Fatal("no token within 10 min")
		}
	}
}
