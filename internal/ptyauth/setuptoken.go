package ptyauth

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strings"
	"time"

	"clawdh/internal/accounts"
	"clawdh/internal/claudebin"
	"clawdh/internal/ptyio"

	"github.com/hinshun/vt10x"
)

// `claude setup-token` makes a one-year, inference-only token. Measured
// 2026-12-14 with the real CLI: it prints an authorize link, waits at "Paste
// code here if prompted >", and after the "<code>#<state>" the browser shows is
// typed in it prints "Your OAuth token (valid for 1 year): sk-ant-oat01-..."
// followed by "Store this token securely". Nothing is written to the config dir
// that matters, so the whole run happens in a throwaway one.

var (
	// authorizeURLPattern is the sign-in link of setup-token (any host, so the
	// fake can stand in).
	authorizeURLPattern = regexp.MustCompile(`https://[^\s"'<>]*/oauth/authorize\?[^\s"'<>]+`)
	// yearlyTokenPattern is the token itself.
	yearlyTokenPattern = regexp.MustCompile(`sk-ant-oat01-[A-Za-z0-9_-]{20,}`)
	// anyTokenPattern redacts anything that looks like a token, whole or cut.
	anyTokenPattern = regexp.MustCompile(`sk-ant-[A-Za-z0-9_-]*`)
)

const tokenDoneMarker = "Store this token securely"

// setupTokenEnv is the environment of one `claude setup-token`: the throwaway
// config dir, and none of the variables that would make claude use another
// login, another provider or another browser instead of asking for a sign-in.
func setupTokenEnv(tmp string, extra []string) []string {
	env := accounts.EnvForConfigDir(tmp)
	for _, e := range extra {
		name, _, _ := strings.Cut(e, "=")
		switch {
		case name == "CLAUDE_CODE_OAUTH_TOKEN", name == "CLAUDECODE", name == "CLAUDE_CODE_ENTRYPOINT",
			name == "BROWSER", strings.HasPrefix(name, "ANTHROPIC_"),
			name == accounts.ConfigDirEnvVar, name == accounts.SecureStorageEnvVar:
			continue
		}
		env = append(env, e)
	}
	// EnvForConfigDir passes the surrounding environment through; drop the
	// same names from it.
	kept := env[:0]
	for _, e := range env {
		name, _, _ := strings.Cut(e, "=")
		switch {
		case name == "CLAUDE_CODE_OAUTH_TOKEN", name == "CLAUDECODE", name == "CLAUDE_CODE_ENTRYPOINT",
			name == "BROWSER", strings.HasPrefix(name, "ANTHROPIC_"):
			continue
		}
		kept = append(kept, e)
	}
	if runtime.GOOS != "windows" {
		// Nothing may open a browser by itself: the person opens the link in
		// the right profile. (On Windows the link is only printed.)
		kept = append(kept, "BROWSER=/usr/bin/true")
	}
	return kept
}

// StartSetupToken spawns `claude setup-token` in a fresh throwaway config
// directory and streams Events: EventURL with the link to approve, then (once
// SubmitCode has typed in what the browser showed) EventToken with the token,
// or EventFailed / EventTimeout. The caller reads Events() until it closes; the
// throwaway directory is gone by then. cfg.ConfigDir, Prober and PollInterval
// are not used.
func StartSetupToken(ctx context.Context, cfg Config) (*Session, error) {
	binary := cfg.ClaudeBinary
	if binary == "" {
		binary = "claude"
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	workingDir := cfg.WorkingDir
	if workingDir == "" {
		workingDir = homeDir()
	}
	tmp, err := os.MkdirTemp(cfg.TempParent, "clawdh-setup-token-")
	if err != nil {
		return nil, fmt.Errorf("making a working directory: %w", err)
	}

	name, args := claudebin.Invocation(binary, []string{"setup-token"})
	pty, err := ptyio.Start(name, args, setupTokenEnv(tmp, cfg.Env), workingDir)
	if err != nil {
		_ = os.RemoveAll(tmp)
		return nil, fmt.Errorf("starting %s: %w", binary, err)
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	s := &Session{
		events:     make(chan Event, 8),
		pty:        pty,
		cancel:     cancel,
		splitEnter: true,
	}
	go s.runSetupToken(ctx, tmp)
	return s, nil
}

// removeDir removes the throwaway directory; on Windows the child may need a
// moment to let go of it.
func removeDir(dir string) {
	for i := 0; i < 10; i++ {
		if os.RemoveAll(dir) == nil {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (s *Session) runSetupToken(ctx context.Context, tmp string) {
	// Deferred in reverse: the pty goes first (which ends the child), then
	// the directory, then the events channel, so a reader who sees the
	// channel close finds the directory gone.
	defer close(s.events)
	defer removeDir(tmp)
	defer func() {
		s.mu.Lock()
		if !s.closed {
			s.closed = true
			s.pty.Close()
		}
		s.mu.Unlock()
	}()

	term := vt10x.New(vt10x.WithSize(ptyio.DefaultCols, ptyio.DefaultRows))
	screens := make(chan string, 8)
	go pumpScreen(s.pty, term, screens)
	defer func() {
		go func() {
			for range screens {
			}
		}()
	}()

	emit := func(ev Event) {
		select {
		case s.events <- ev:
		case <-time.After(5 * time.Second):
		}
	}

	urlSent := false
	lastText := ""
	for {
		select {
		case text, ok := <-screens:
			if !ok {
				// claude exited. It flushes the token before it does, so
				// whatever it last showed is the answer. A token cut short
				// would not match, and is refused by the panel's check anyway.
				if m := yearlyTokenPattern.FindString(lastText); m != "" {
					emit(Event{Type: EventToken, Token: m})
				} else {
					emit(Event{Type: EventFailed, Message: "claude setup-token ended without making a token: " + lastLine(lastText)})
				}
				return
			}
			lastText = text
			if !urlSent {
				if u := authorizeURLPattern.FindString(text); u != "" {
					urlSent = true
					emit(Event{Type: EventURL, URL: u})
				}
			}
			if strings.Contains(text, tokenDoneMarker) {
				if m := yearlyTokenPattern.FindString(text); m != "" {
					emit(Event{Type: EventToken, Token: m})
					return
				}
			}
		case <-ctx.Done():
			emit(Event{Type: EventTimeout, Message: "timed out waiting for the one-year sign-in"})
			return
		}
	}
}

// lastLine is the last non-empty line of a screen, at most 200 characters,
// with anything that looks like a token blanked: it goes into a message.
func lastLine(text string) string {
	lines := strings.Split(text, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		line = anyTokenPattern.ReplaceAllString(line, "[token]")
		if r := []rune(line); len(r) > 200 {
			line = string(r[:200])
		}
		return line
	}
	return "no output"
}
