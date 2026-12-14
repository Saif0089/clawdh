package httpserver

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeYearlyPanel is a panel that records what AttachYearly sent it and
// answers with `reply` (status and body) for it.
type fakeYearlyPanel struct {
	*httptest.Server
	mu   sync.Mutex
	body map[string]string
}

func newFakeYearlyPanel(t *testing.T, status int, reply string) *fakeYearlyPanel {
	t.Helper()
	p := &fakeYearlyPanel{}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/accounts/yearly":
			var got map[string]string
			_ = json.NewDecoder(r.Body).Decode(&got)
			p.mu.Lock()
			p.body = got
			p.mu.Unlock()
			w.WriteHeader(status)
			_, _ = w.Write([]byte(reply))
		case "/api/v1/checkin":
			_, _ = w.Write([]byte(`{}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(p.Close)
	return p
}

func (p *fakeYearlyPanel) received() map[string]string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.body
}

func enrolWith(t *testing.T, home, server string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(home, ".clawdh"), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := `{"server":"` + server + `","deviceId":"dev-1","token":"tok-1","personName":"Alice"}`
	if err := os.WriteFile(filepath.Join(home, ".clawdh", "panel-client.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
}

// makeAccount creates an account through the page's own endpoint and returns
// its id and config directory.
func makeAccount(t *testing.T, base, name string) (id, configDir string) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"name": name})
	resp, err := http.Post(base+"/api/accounts", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		ID        string `json:"id"`
		ConfigDir string `json:"configDir"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.ID == "" {
		t.Fatalf("creating the account: %v (%+v)", err, out)
	}
	return out.ID, out.ConfigDir
}

func writeIdentity(t *testing.T, configDir string) {
	t.Helper()
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	doc := `{"oauthAccount":{"emailAddress":"yearly@example.com","organizationUuid":"org-1"}}`
	if err := os.WriteFile(filepath.Join(configDir, ".claude.json"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
}

// streamYearly reads one account's yearly events until the stream closes. The
// returned channel gets the first "url" sighting and then, after the close, the
// whole text.
func streamYearly(t *testing.T, base, id string) (sawURL <-chan struct{}, all <-chan string) {
	t.Helper()
	resp, err := http.Get(base + "/api/accounts/" + id + "/yearly/events")
	if err != nil {
		t.Fatal(err)
	}
	urlCh, allCh := make(chan struct{}, 1), make(chan string, 1)
	go func() {
		defer resp.Body.Close()
		var text strings.Builder
		sent := false
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			line := sc.Text()
			text.WriteString(line + "\n")
			if !sent && strings.Contains(line, `"type":"url"`) {
				sent = true
				urlCh <- struct{}{}
			}
		}
		allCh <- text.String()
	}()
	return urlCh, allCh
}

func postJSON(t *testing.T, url, body string) *http.Response {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func runYearly(t *testing.T, panelStatus int, panelReply string) (text string, p *fakeYearlyPanel, configDir string) {
	t.Helper()
	srv, home := newTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	defer srv.stopAllLogins()
	p = newFakeYearlyPanel(t, panelStatus, panelReply)
	enrolWith(t, home, p.URL)
	id, configDir := makeAccount(t, ts.URL, "darryl-epstein")
	writeIdentity(t, configDir)

	resp := postJSON(t, ts.URL+"/api/accounts/"+id+"/yearly", ``)
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("start = %d, want 202", resp.StatusCode)
	}
	sawURL, all := streamYearly(t, ts.URL, id)
	select {
	case <-sawURL:
	case <-time.After(15 * time.Second):
		t.Fatal("no authorize link arrived")
	}
	resp = postJSON(t, ts.URL+"/api/accounts/"+id+"/yearly/code", `{"code":"abc#state"}`)
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("code = %d, want 204", resp.StatusCode)
	}
	select {
	case text = <-all:
	case <-time.After(30 * time.Second):
		t.Fatal("the sign-in never finished")
	}
	return text, p, configDir
}

func TestYearlySignInPutsTheTokenOnThePanelWithoutShowingIt(t *testing.T) {
	ends := time.Now().Add(365 * 24 * time.Hour).UTC().Format(time.RFC3339)
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	text, p, configDir := runYearly(t, 200,
		`{"accountId":"a1","name":"darryl-epstein","loginEndsAt":"`+ends+`","loginKind":"yearly"}`)

	if !strings.Contains(text, `"type":"attached"`) || !strings.Contains(text, `"endsAt":"`+ends+`"`) {
		t.Errorf("no attached event with the end date in:\n%s", text)
	}
	if strings.Contains(text, "sk-ant-") {
		t.Errorf("the token reached the event stream:\n%s", text)
	}
	got := p.received()
	if !strings.HasPrefix(got["token"], "sk-ant-oat01-") {
		t.Errorf("the panel got token %q, want the one claude made", got["token"])
	}
	if got["organizationId"] != "org-1" || got["email"] != "yearly@example.com" || got["name"] != "darryl-epstein" {
		t.Errorf("the panel got %v, want org-1, yearly@example.com and darryl-epstein", got)
	}
	if strings.Contains(logged.String(), "sk-ant-") {
		t.Errorf("the token reached the log:\n%s", logged.String())
	}
	if _, err := os.Stat(filepath.Join(configDir, ".setup-token-ran")); err == nil {
		t.Error("setup-token ran inside the account's own directory")
	}
}

func TestYearlySignInRefusedByThePanelSaysWhy(t *testing.T) {
	text, _, _ := runYearly(t, 409, `{"error":"That sign-in belongs to a different Claude account."}`)
	if !strings.Contains(text, `"type":"failed"`) || !strings.Contains(text, "belongs to a different Claude account") {
		t.Errorf("the panel's refusal did not arrive as a failure:\n%s", text)
	}
	if strings.Contains(text, "sk-ant-") {
		t.Errorf("the token reached the event stream:\n%s", text)
	}
}

func TestYearlySignInNeedsAnEnrolledPanel(t *testing.T) {
	srv, _ := newTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	id, configDir := makeAccount(t, ts.URL, "darryl-epstein")
	writeIdentity(t, configDir)

	resp := postJSON(t, ts.URL+"/api/accounts/"+id+"/yearly", ``)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("unenrolled start = %d, want 400", resp.StatusCode)
	}
	srv.mu.Lock()
	n := len(srv.yearly)
	srv.mu.Unlock()
	if n != 0 {
		t.Error("claude was started although the machine is not enrolled")
	}
}

func TestYearlySignInNeedsTheAccountsOrganization(t *testing.T) {
	srv, home := newTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	p := newFakeYearlyPanel(t, 200, `{}`)
	enrolWith(t, home, p.URL)
	id, _ := makeAccount(t, ts.URL, "darryl-epstein") // never signed in: no .claude.json

	resp := postJSON(t, ts.URL+"/api/accounts/"+id+"/yearly", ``)
	defer resp.Body.Close()
	var out struct {
		Error string `json:"error"`
	}
	json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(out.Error, "Choose Reconnect once") {
		t.Errorf("start = %d %q, want 400 telling the person to Reconnect once", resp.StatusCode, out.Error)
	}
	srv.mu.Lock()
	n := len(srv.yearly)
	srv.mu.Unlock()
	if n != 0 {
		t.Error("claude was started for an account with no known organization")
	}
}

// Deleting an account must end its running one-year attempt: the claude
// process, its throwaway directory and its registration (ruling U5 review F1).
func TestDeletingAnAccountEndsItsRunningYearlyAttempt(t *testing.T) {
	tmp := t.TempDir()
	// The attempt's throwaway directory is made in os.TempDir(): TMPDIR on
	// Unix, TMP (then TEMP) on Windows, where TMPDIR is never read.
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	srv, home := newTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	defer srv.stopAllLogins()
	p := newFakeYearlyPanel(t, 200, `{}`)
	enrolWith(t, home, p.URL)
	id, configDir := makeAccount(t, ts.URL, "darryl-epstein")
	writeIdentity(t, configDir)

	resp := postJSON(t, ts.URL+"/api/accounts/"+id+"/yearly", ``)
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("start = %d, want 202", resp.StatusCode)
	}
	sawURL, _ := streamYearly(t, ts.URL, id)
	select {
	case <-sawURL:
	case <-time.After(15 * time.Second):
		t.Fatal("no authorize link arrived")
	}
	attemptDirs := func() []string {
		m, _ := filepath.Glob(filepath.Join(tmp, "clawdh-setup-token-*"))
		return m
	}
	if len(attemptDirs()) == 0 {
		t.Fatal("the attempt has no throwaway directory while running")
	}

	req, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/accounts/"+id+"?confirm=true", nil)
	del, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	del.Body.Close()
	if del.StatusCode != http.StatusNoContent {
		t.Fatalf("delete = %d, want 204", del.StatusCode)
	}

	srv.mu.Lock()
	_, registered := srv.yearly[id]
	srv.mu.Unlock()
	if registered {
		t.Error("the attempt is still registered after the account was deleted")
	}
	deadline := time.Now().Add(10 * time.Second)
	for len(attemptDirs()) != 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if left := attemptDirs(); len(left) != 0 {
		t.Errorf("the attempt's throwaway directory is still there: %v", left)
	}
	code := postJSON(t, ts.URL+"/api/accounts/"+id+"/yearly/code", `{"code":"abc#state"}`)
	code.Body.Close()
	if code.StatusCode != http.StatusNotFound {
		t.Errorf("posting a code after the delete = %d, want 404", code.StatusCode)
	}
}
