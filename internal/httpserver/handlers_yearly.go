package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"clawdh/internal/accounts"
	"clawdh/internal/ptyauth"
	"clawdh/panel"
)

// One-year sign-in from the local page. `claude setup-token` runs in the
// background in a throwaway directory (see ptyauth.StartSetupToken), the person
// approves the link in the right browser profile and pastes back the code the
// browser shows, and the token it makes goes straight to the panel in place of
// the account's four-week sign-in. The token lives only in this process, for
// the length of one call: it is never published to the page, logged or stored.

// eventAttached is the event the page waits for: the panel now holds the
// one-year token for this account, and EndsAt says when it runs out.
const eventAttached ptyauth.EventType = "attached"

// attachYearlyBudget bounds the whole hand-over to the panel: panel.AttachYearly
// allows 45 s for the panel's own checks with Anthropic, then a check-in.
const attachYearlyBudget = 60 * time.Second

// tokenLike matches anything that looks like a Claude token, whole or cut.
var tokenLike = regexp.MustCompile(`sk-ant-[A-Za-z0-9_-]*`)

// handleStartYearly begins a one-year sign-in for one account. It returns as
// soon as the attempt is under way; progress comes from GET .../yearly/events.
// An attempt already running is reused, as for a login, so a reload does not
// kill the link the person has open.
func (s *Server) handleStartYearly(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	account, err := s.manager.Get(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	client, err := s.panelClient()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	org, email := accounts.OrganizationOf(account.ConfigDir)
	if org == "" {
		writeError(w, http.StatusBadRequest, "clawdh cannot tell which Claude account this is: it has never been signed in on this machine. Choose Reconnect once, then try again.")
		return
	}

	// Held across the whole start, as for logins: a double click must not
	// spawn two `claude` processes.
	s.startMu.Lock()
	defer s.startMu.Unlock()

	s.mu.Lock()
	existing := s.yearly[id]
	s.mu.Unlock()
	if existing != nil && !existing.finished() {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	s.cancelYearly(id) // retire a finished attempt before starting a new one

	session, err := ptyauth.StartSetupToken(context.Background(), ptyauth.Config{
		ClaudeBinary: s.claudeBinary,
		Timeout:      10 * time.Minute,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	broadcast := newLoginBroadcast(session)
	s.mu.Lock()
	s.yearly[id] = broadcast
	s.mu.Unlock()

	out := make(chan ptyauth.Event, 8)
	go broadcast.run(out)
	go s.relayYearly(client, account.Name, email, org, session.Events(), out)
	go s.retireYearly(id, broadcast)

	w.WriteHeader(http.StatusAccepted)
}

// relayYearly passes the setup-token events on to the broadcast, except the
// token: on that it hands the token to the panel and reports only the outcome.
func (s *Server) relayYearly(client *panel.Client, name, email, org string, in <-chan ptyauth.Event, out chan<- ptyauth.Event) {
	defer close(out)
	for ev := range in {
		if ev.Type != ptyauth.EventToken {
			out <- ev
			continue
		}
		out <- s.attachYearly(client, name, email, org, ev.Token)
	}
}

// attachYearly hands one token to the panel and says how it went. The returned
// event never carries the token.
func (s *Server) attachYearly(client *panel.Client, name, email, org, token string) ptyauth.Event {
	ctx, cancel := context.WithTimeout(context.Background(), attachYearlyBudget)
	defer cancel()
	contributed, err := client.AttachYearly(ctx, name, email, token, org)
	if err != nil {
		var netErr *url.Error
		msg := err.Error()
		if errors.As(err, &netErr) {
			msg = "The panel could not be reached: " + msg
		}
		msg = strings.ReplaceAll(msg, token, "[token]")
		msg = tokenLike.ReplaceAllString(msg, "[token]")
		log.Printf("one-year sign-in for %s was not accepted: %s", name, msg)
		return ptyauth.Event{Type: ptyauth.EventFailed, Message: msg}
	}
	// Let this machine see the new kind of sign-in at once.
	if _, err := client.CheckIn(ctx); err != nil {
		log.Printf("one-year sign-in for %s is on the panel; the check-in after it failed: %v", name, tokenLike.ReplaceAllString(err.Error(), "[token]"))
	}
	ev := ptyauth.Event{Type: eventAttached}
	if !contributed.LoginEndsAt.IsZero() {
		ev.EndsAt = contributed.LoginEndsAt.UTC().Format(time.RFC3339)
	}
	return ev
}

// retireYearly drops a finished attempt once no one could still be asking for
// its events.
func (s *Server) retireYearly(id string, broadcast *loginBroadcast) {
	ch, unsubscribe := broadcast.subscribe()
	for range ch {
	}
	unsubscribe()
	time.AfterFunc(loginRetentionAfterFinish, func() {
		s.mu.Lock()
		if s.yearly[id] == broadcast {
			delete(s.yearly, id)
		}
		s.mu.Unlock()
	})
}

// handleYearlyEvents streams one account's one-year sign-in events as SSE.
func (s *Server) handleYearlyEvents(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	broadcast := s.yearly[id]
	s.mu.Unlock()
	if broadcast == nil {
		writeError(w, http.StatusNotFound, "no one-year sign-in in progress for this account; POST to yearly first")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	ch, unsubscribe := broadcast.subscribe()
	defer unsubscribe()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				// Over: a long retry stops the browser replaying the history.
				fmt.Fprint(w, "retry: 86400000\n\n")
				flusher.Flush()
				return
			}
			// Event marshals without its Token (json:"-").
			data, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "data: %s\n\n", data)
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

// handleSubmitYearlyCode types the "<code>#<state>" the browser showed into
// the waiting `claude setup-token`.
func (s *Server) handleSubmitYearlyCode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req submitCodeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	s.mu.Lock()
	broadcast := s.yearly[id]
	s.mu.Unlock()
	if broadcast == nil {
		writeError(w, http.StatusNotFound, "no one-year sign-in in progress for this account")
		return
	}
	if err := broadcast.submitCode(req.Code); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleCancelYearly(w http.ResponseWriter, r *http.Request) {
	s.cancelYearly(r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) cancelYearly(id string) {
	s.mu.Lock()
	broadcast := s.yearly[id]
	delete(s.yearly, id)
	s.mu.Unlock()
	if broadcast != nil {
		broadcast.stop()
	}
}
