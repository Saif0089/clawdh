package ptyauth

import (
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// conptyLike behaves as Windows ConPTY does: the child's exit is reported
// by Wait, but the output stream never ends while the pseudo console is
// open (conhost keeps its end of the pipe), and the last output may be
// rendered only after the exit is reported. Read ends only on Close.
type conptyLike struct {
	data   chan string
	exited chan struct{}

	mu      sync.Mutex
	pending string
	closed  chan struct{}
	once    sync.Once
}

func newConptyLike() *conptyLike {
	return &conptyLike{data: make(chan string, 16), exited: make(chan struct{}), closed: make(chan struct{})}
}

func (c *conptyLike) Read(p []byte) (int, error) {
	c.mu.Lock()
	if c.pending != "" {
		n := copy(p, c.pending)
		c.pending = c.pending[n:]
		c.mu.Unlock()
		return n, nil
	}
	c.mu.Unlock()
	select {
	case s := <-c.data:
		n := copy(p, s)
		c.mu.Lock()
		c.pending = s[n:]
		c.mu.Unlock()
		return n, nil
	case <-c.closed:
		return 0, io.EOF
	}
}

func (c *conptyLike) Write(p []byte) (int, error) { return len(p), nil }
func (c *conptyLike) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}
func (c *conptyLike) Resize(int, int) error { return nil }
func (c *conptyLike) Wait(ctx context.Context) (int, error) {
	select {
	case <-c.exited:
		return 1, nil
	case <-ctx.Done():
		return -1, ctx.Err()
	}
}

// A bad code on Windows: claude says "Invalid code" and exits, but the
// terminal's output never ends. The attempt must still fail at once with
// claude's words, not sit until its ten-minute timeout.
func TestSetupTokenEndsWhenClaudeExitsThoughTheTerminalStaysOpen(t *testing.T) {
	pty := newConptyLike()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	s := &Session{events: make(chan Event, 8), pty: pty, cancel: cancel, splitEnter: true}
	go s.runSetupToken(ctx, t.TempDir())
	defer s.Close()

	pty.data <- "If the browser didn't open, visit: " + fakeURL + "\r\nPaste code here if prompted > "
	if ev := <-s.Events(); ev.Type != EventURL {
		t.Fatalf("first event = %+v, want the link", ev)
	}
	// The exit is reported before ConPTY has rendered claude's last words.
	close(pty.exited)
	time.Sleep(150 * time.Millisecond)
	pty.data <- "\r\nOAuth error: Invalid code. Please make sure the full code was copied\r\n"

	select {
	case ev, ok := <-s.Events():
		if !ok || ev.Type != EventFailed || !strings.Contains(ev.Message, "Invalid code") {
			t.Fatalf("event = %+v (open=%v), want a failure naming Invalid code", ev, ok)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("no failure within 8 s of claude exiting")
	}
}

// The same terminal, but claude's last screen holds the token: it is the
// answer even though the output never ended.
func TestSetupTokenTakesTheTokenWhenClaudeExitsThoughTheTerminalStaysOpen(t *testing.T) {
	pty := newConptyLike()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	s := &Session{events: make(chan Event, 8), pty: pty, cancel: cancel, splitEnter: true}
	go s.runSetupToken(ctx, t.TempDir())
	defer s.Close()

	pty.data <- "visit: " + fakeURL + "\r\n"
	if ev := <-s.Events(); ev.Type != EventURL {
		t.Fatalf("first event = %+v, want the link", ev)
	}
	close(pty.exited)
	pty.data <- "Your OAuth token (valid for 1 year): " + yearlyToken + "\r\n"

	select {
	case ev := <-s.Events():
		if ev.Type != EventToken || ev.Token != yearlyToken {
			t.Fatalf("event type = %s, want the whole token", ev.Type)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("no token within 8 s of claude exiting")
	}
}

const fakeURL = "https://claude.com/cai/oauth/authorize?code=true&state=s"
