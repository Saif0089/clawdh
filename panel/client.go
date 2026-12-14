package panel

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"clawdh/internal/accounts"
	"clawdh/internal/buildinfo"
	"clawdh/internal/config"
)

// ErrNotEnrolled means the panel no longer recognises this machine — it was
// cut off, or the panel was rebuilt. Everything the panel lent is given back.
var ErrNotEnrolled = errors.New("this machine is no longer enrolled with the panel")

// ClientConfig is what a machine remembers about the panel it answers to.
type ClientConfig struct {
	Server     string `json:"server"`
	DeviceID   string `json:"deviceId"`
	Token      string `json:"token"`
	PersonName string `json:"personName,omitempty"`
	// Remote is whether this machine's owner turned remote help on: the consent
	// that lets the panel ask it to diagnose itself or send a transcript. Off by
	// default — nothing remote happens until the person runs `clawdh remote on`.
	Remote bool `json:"remote,omitempty"`
}

// Configured reports whether this machine answers to a panel at all. clawdh
// without one behaves exactly as it always has.
func (c ClientConfig) Configured() bool {
	return strings.TrimSpace(c.Server) != "" && strings.TrimSpace(c.Token) != ""
}

// LoadClientConfig reads the panel a machine is enrolled with. A missing file
// means it is enrolled with none.
func LoadClientConfig(path string) (ClientConfig, error) {
	var c ClientConfig
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return c, nil
		}
		return c, err
	}
	return c, json.Unmarshal(raw, &c)
}

// PusherName is the member name to record for the machine pushing a login: the
// person this machine already enrolled as with the same panel, or the machine's
// hostname when it is not enrolled there. It is only a label for the panel — the
// account's own login is unaffected either way.
func PusherName(server string) string {
	server = strings.TrimRight(server, "/")
	if path, err := config.PanelClientFile(); err == nil {
		if c, err := LoadClientConfig(path); err == nil &&
			c.Configured() && strings.TrimRight(c.Server, "/") == server &&
			strings.TrimSpace(c.PersonName) != "" {
			return c.PersonName
		}
	}
	if h, err := os.Hostname(); err == nil && strings.TrimSpace(h) != "" {
		return h
	}
	return "the machine that added it"
}

// SaveClientConfig writes it back, readable only by this user: it holds this
// machine's token.
func SaveClientConfig(path string, c ClientConfig) error {
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

// Enroll trades a one-shot join code for this machine's own token. The build
// joining goes with the machine's name, so the panel can show it from the
// first moment rather than after the first check-in.
func Enroll(ctx context.Context, server, code, machine string) (ClientConfig, error) {
	var out struct {
		DeviceID   string `json:"deviceId"`
		Token      string `json:"token"`
		PersonName string `json:"personName"`
		Error      string `json:"error"`
	}
	if err := post(ctx, http.DefaultClient, server+"/api/v1/enroll", "",
		map[string]string{"code": code, "machine": machine, "version": buildinfo.Describe()}, &out); err != nil {
		return ClientConfig{}, err
	}
	if out.Error != "" {
		return ClientConfig{}, errors.New(out.Error)
	}
	return ClientConfig{Server: strings.TrimRight(server, "/"), DeviceID: out.DeviceID, Token: out.Token, PersonName: out.PersonName}, nil
}

// Client reconciles this machine against the panel.
type Client struct {
	Config   ClientConfig
	Accounts *accounts.Manager
	HTTP     *http.Client
	// AfterChange runs when something was gained or given back, so the caller
	// can re-sync shell aliases. Optional.
	AfterChange func()
	// SharesPath, when set, is where the gateway shares this machine was granted
	// are cached (0600), so `clawdh shared <slug>` and the shell aliases can run a
	// shared account without the key ever touching a dotfile. Empty on a machine
	// that only ever runs its own accounts.
	SharesPath string
	// UpdateError is why this machine's last attempt to update itself failed,
	// reported on every check-in so the panel can say which machines are stuck
	// and why. Empty when updating is working.
	UpdateError string
}

// GatewayShare is one shared account this machine may run through the gateway:
// where to route, and this person's key. It mirrors the panel's check-in reply.
type GatewayShare struct {
	Account   string    `json:"account"`
	AccountID string    `json:"accountId,omitempty"`
	Email     string    `json:"email,omitempty"` // the login's address; "" from a panel that predates it
	Slug      string    `json:"slug"`
	Gateway   string    `json:"gateway"`
	Key       string    `json:"key"`
	ExpiresAt time.Time `json:"expiresAt,omitzero"` // when this access ends on its own; zero: until revoked
	// Contributed is whether this machine's owner handed the login up — the page
	// then offers to take it back, which it does for nobody else's.
	Contributed bool `json:"contributed,omitempty"`
}

// LoadShares reads the cached gateway shares. A missing file is no shares.
func LoadShares(path string) ([]GatewayShare, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []GatewayShare
	return out, json.Unmarshal(raw, &out)
}

// SaveShares writes the cached gateway shares, readable only by this user: it
// holds gateway keys.
func SaveShares(path string, shares []GatewayShare) error {
	raw, err := json.MarshalIndent(shares, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

// Change is what one check-in altered, for the caller to report: the accounts
// this machine can newly use, and the ones it can no longer use.
type Change struct {
	Gained []string
	Lost   []string
	// Jobs are the consented remote jobs the panel handed back this check-in for
	// this machine to run. Always empty unless the owner turned remote help on.
	Jobs []RemoteJob
	// Notices are short things to tell the person at this machine — a quota
	// warning, an account whose login broke — that the panel computes for them.
	// Shown as desktop notifications, deduplicated by ID so a standing condition
	// isn't re-shown on every check-in.
	Notices []Notice
	// Windows is the gateway's captured weekly utilisation for each shared
	// account, for the page's usage bars. Present whenever the panel has metering.
	Windows []ShareWindow
}

// ShareWindow is a shared account's real weekly utilisation as the gateway
// captured it from Anthropic's own rate-limit headers — the same numbers /usage
// shows. A machine uses it to show usage for an account whose login the gateway
// now refreshes: that login's local token goes stale by design (refreshing it
// here would rotate the token out from under the gateway), so the gateway's
// reading is the only honest one.
type ShareWindow struct {
	Slug        string    `json:"slug"`
	Email       string    `json:"email,omitempty"`
	SevenD      float64   `json:"sevenD"`
	SevenDReset time.Time `json:"sevenDReset,omitempty"`
	UpdatedAt   time.Time `json:"updatedAt"`
	// LoginEndsAt is when the sign-in behind this account runs out (zero:
	// unknown). A Claude sign-in lasts about four weeks and refreshing never
	// extends it, so the page says so ahead of time and the refresh dialog
	// compares it with the sign-in on this machine.
	LoginEndsAt time.Time `json:"loginEndsAt,omitzero"`
	// LoginKind is "yearly" when the sign-in behind this account is a one-year
	// token, "" for the ordinary four-week sign-in.
	LoginKind string `json:"loginKind,omitempty"`
	// Models are the per-model weekly allowances — the "This week, Fable" bar
	// that /usage shows beside the weekly total. See ModelWindow.
	Models []ModelWindow `json:"models,omitempty"`
	// People is who spent this account's week, largest first. A shared account
	// is a shared cost: someone about to start a long run should be able to see
	// that a colleague has already taken most of the week, without having to
	// ask an admin to look at the panel for them. Nobody's own private login
	// ever appears here — only accounts the panel is lending out.
	People []SharePerson `json:"people,omitempty"`
	// Unaccounted is the part of the plan's week, as a fraction of the plan, that
	// no metered request explains — the login was used before the gateway had
	// met it, or outside it. It is shown as its own line and is nobody's share.
	// WeekBasis says whether the people's percentages could be worked out at all
	// ("none": not yet, so only their tokens are exact).
	Unaccounted float64 `json:"unaccounted,omitempty"`
	WeekBasis   string  `json:"weekBasis,omitempty"`
}

// SharePerson is one person's slice of a shared account's real weekly
// allowance: a share of the plan, not of each other, so it can be read against
// the same bar as the week itself.
type SharePerson struct {
	Name     string  `json:"name"`
	OfWeekly float64 `json:"ofWeekly"`
	Weighted float64 `json:"weighted"`
	// Presence is whether they are working, online or offline, and since when —
	// nothing more about them than that.
	Presence *Presence `json:"presence,omitempty"`
}

// ModelWindow is one model's own weekly allowance on a plan: Claude meters the
// top-tier models separately from the all-models week, so a subscription can
// have plenty of its week left and none of its Fable.
//
// It reaches a machine only through the gateway. The utilisation headers that
// ride on forwarded traffic carry the all-models window and nothing else, so
// for a shared login this bar was structurally absent — the page drew one bar
// where /usage draws two, and the missing one was the one that runs
// out first. The gateway holds the login, so it is the one place that can ask
// the usage endpoint for the full set and pass it down.
type ModelWindow struct {
	// Label is Claude's own display name for the model, as the usage endpoint
	// gives it ("Fable 5.1") — never a name clawdh invents, so the bar matches
	// what /usage says.
	Label    string    `json:"label"`
	Percent  float64   `json:"percent"` // 0..100, as the endpoint reports it
	ResetsAt time.Time `json:"resetsAt,omitzero"`
}

// Notice is one short, self-contained thing to tell the person at a machine.
// ID identifies the underlying event (a window's threshold, one login breakage)
// so the client shows it once however many check-ins carry it; Body is the line
// itself, kept short.
type Notice struct {
	ID   string `json:"id"`
	Body string `json:"body"`
}

// Empty reports whether the check-in changed the set of shared accounts. Jobs
// are handled separately, so they do not count as a share change.
func (c Change) Empty() bool { return len(c.Gained) == 0 && len(c.Lost) == 0 }

// RemoteJob is one thing the panel asked this machine to do: look at itself and
// report back. Kind is diagnose | sessions | transcript; Params is the argument
// (a session id, for a transcript).
type RemoteJob struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Params      string `json:"params"`
	RequestedBy string `json:"requestedBy"` // the panel signer who asked, so the owner knows who
}

// CheckIn asks the panel which accounts are shared with this machine and makes
// that true: it caches the gateway keys (so `clawdh shared <slug>` and the shell
// aliases can run them) and re-syncs aliases when the set changed.
//
// Nothing here writes a Claude credential. That is the point of the gateway:
// the login stays on the server, the machine only ever holds a scoped key, and
// taking access away is the server dropping the share — the key simply stops
// working on the next request. This is what makes sharing safe and switching
// non-fragile, in place of the old model that copied logins onto disk.
func (c *Client) CheckIn(ctx context.Context) (Change, error) {
	var change Change
	if !c.Config.Configured() {
		return change, nil
	}
	httpc := c.HTTP
	if httpc == nil {
		httpc = &http.Client{Timeout: 20 * time.Second}
	}

	var out struct {
		Gateway []GatewayShare `json:"gateway"`
		Jobs    []RemoteJob    `json:"jobs"`
		Notices []Notice       `json:"notices"`
		Windows []ShareWindow  `json:"windows"`
		Error   string         `json:"error"`
	}
	// Report this machine's remote-help consent every check-in — the panel only
	// hands back jobs when it is on — and the build it runs, for the People tab.
	body := struct {
		Remote      bool   `json:"remote"`
		Version     string `json:"version"`
		UpdateError string `json:"updateError,omitempty"`
	}{Remote: c.Config.Remote, Version: buildinfo.Describe(), UpdateError: c.UpdateError}
	err := post(ctx, httpc, c.Config.Server+"/api/v1/checkin", c.Config.Token, body, &out)
	if errors.Is(err, errUnauthorized) {
		// Cut off: forget every shared account, then say so.
		return c.forgetShares(), ErrNotEnrolled
	}
	if err != nil {
		return change, err
	}
	if out.Error != "" {
		return change, errors.New(out.Error)
	}

	change = c.applyShares(out.Gateway)
	if c.Config.Remote {
		change.Jobs = out.Jobs
	}
	// Notices are about the person, not remote help, so they ride back whether or
	// not this machine offers itself for jobs — and so does the gateway's usage
	// reading for each shared account (the bars on this machine's page).
	change.Notices = out.Notices
	change.Windows = out.Windows
	if !change.Empty() && c.AfterChange != nil {
		c.AfterChange()
	}
	return change, nil
}

// Telemetry reads this machine's own person's usage over time from the panel:
// the series the board shows for them, at the grain asked (see Resolutions).
// since is the end of what the caller already holds, so a page that syncs
// every few seconds is sent one bucket and not the whole view; the zero time
// asks for the whole view. The panel answers only for the person this machine
// is enrolled as, so nobody else's usage is reachable this way.
func (c *Client) Telemetry(ctx context.Context, res string, since time.Time, session string) (Telemetry, error) {
	var out Telemetry
	if !c.Config.Configured() {
		return out, errors.New("This machine isn't connected to a panel yet.")
	}
	u := c.Config.Server + "/api/v1/telemetry?res=" + url.QueryEscape(res)
	if !since.IsZero() {
		u += "&since=" + url.QueryEscape(since.UTC().Format(time.RFC3339))
	}
	if session != "" {
		u += "&session=" + url.QueryEscape(session)
	}
	err := getJSON(ctx, c.http(), u, c.Config.Token, &out)
	if errors.Is(err, errUnauthorized) {
		return out, ErrNotEnrolled
	}
	return out, err
}

// Sessions is this machine's person's Claude Code sessions, newest first, with
// what each came to — by id only; the page puts the titles on.
func (c *Client) Sessions(ctx context.Context) ([]SessionUsage, error) {
	var out struct {
		Sessions []SessionUsage `json:"sessions"`
	}
	if !c.Config.Configured() {
		return nil, errors.New("This machine isn't connected to a panel yet.")
	}
	err := getJSON(ctx, c.http(), c.Config.Server+"/api/v1/telemetry/sessions", c.Config.Token, &out)
	if errors.Is(err, errUnauthorized) {
		return nil, ErrNotEnrolled
	}
	return out.Sessions, err
}

// Contributed is the panel's answer to a login handed up: the account it is
// now (or already was — Refreshed), by id and name.
type Contributed struct {
	AccountID string `json:"accountId"`
	Name      string `json:"name"`
	Refreshed bool   `json:"refreshed"`
	// LoginEndsAt is when the sign-in just handed up runs out (zero: unknown).
	LoginEndsAt time.Time `json:"loginEndsAt,omitzero"`
	// LoginKind is "yearly" when the account now holds a one-year sign-in.
	LoginKind string `json:"loginKind,omitempty"`
}

// Contribute hands a login signed in on this machine up to the panel, as the
// person this machine is enrolled as. No password: the enrolment is the
// credential, and giving your own login away needs no privilege. The reply
// names the account; access to it arrives on the next check-in like any share.
func (c *Client) Contribute(ctx context.Context, name, email, plan string, credential []byte) (Contributed, error) {
	var out struct {
		Contributed
		Error string `json:"error"`
	}
	body := map[string]string{"name": name, "email": email, "plan": plan, "credential": base64.StdEncoding.EncodeToString(credential)}
	err := post(ctx, c.http(), c.Config.Server+"/api/v1/accounts", c.Config.Token, body, &out)
	if errors.Is(err, errUnauthorized) {
		return Contributed{}, ErrNotEnrolled
	}
	if err != nil {
		return Contributed{}, err
	}
	if out.Error != "" {
		return Contributed{}, errors.New(out.Error)
	}
	return out.Contributed, nil
}

// attachYearlyTimeout is how long AttachYearly waits for the panel. Tests change it.
var attachYearlyTimeout = 45 * time.Second

// AttachYearly puts a one-year token (from `claude setup-token`) on an account
// the panel already has. The panel proves the token belongs to that account's
// Claude account before it keeps it, and its reason for refusing comes back
// as the error, even when the refusal is its own 502 ("could not be checked
// with Anthropic"), because the person needs to read why.
func (c *Client) AttachYearly(ctx context.Context, name, email, token, organizationID string) (Contributed, error) {
	var out struct {
		Contributed
		Error string `json:"error"`
	}
	body := map[string]string{"name": name, "email": email, "token": token, "organizationId": organizationID}
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(body); err != nil {
		return Contributed{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Config.Server+"/api/v1/accounts/yearly", &buf)
	if err != nil {
		return Contributed{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Config.Token)
	// The panel makes up to three calls to Anthropic before it answers, so this
	// waits longer than the 20 seconds every other call here does.
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: attachYearlyTimeout}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return Contributed{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return Contributed{}, ErrNotEnrolled
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil && resp.StatusCode < 300 {
		return Contributed{}, err
	}
	if out.Error != "" {
		return Contributed{}, errors.New(out.Error)
	}
	if resp.StatusCode >= 300 {
		return Contributed{}, errors.New("the panel answered " + resp.Status)
	}
	return out.Contributed, nil
}

// Withdraw takes back a login this machine's owner handed up: the account
// leaves the panel and everyone sharing it loses access. The panel refuses for
// an account somebody else added, and says whose it is.
func (c *Client) Withdraw(ctx context.Context, accountID string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.Config.Server+"/api/v1/accounts/"+accountID, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Config.Token)
	resp, err := c.http().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return ErrNotEnrolled
	}
	if resp.StatusCode >= 300 {
		var out struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		if out.Error == "" {
			out.Error = "the panel answered " + resp.Status
		}
		return errors.New(out.Error)
	}
	return nil
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 20 * time.Second}
}

// ReportResult posts a machine's answer to one of its remote jobs back to the
// panel. status is "done" or "error"; result is the answer (or the reason).
func (c *Client) ReportResult(ctx context.Context, jobID, status, result string) error {
	httpc := c.HTTP
	if httpc == nil {
		httpc = &http.Client{Timeout: 20 * time.Second}
	}
	var out struct {
		Error string `json:"error"`
	}
	body := struct {
		Status string `json:"status"`
		Result string `json:"result"`
	}{Status: status, Result: result}
	if err := post(ctx, httpc, c.Config.Server+"/api/v1/jobs/"+jobID+"/result", c.Config.Token, body, &out); err != nil {
		return err
	}
	if out.Error != "" {
		return errors.New(out.Error)
	}
	return nil
}

// applyShares caches the shares just fetched and reports what changed, by
// account name, against what was cached — so an unchanged check-in reports
// nothing and does not rewrite dotfiles.
//
// "Changed" is any difference, not only a share gained or lost: a share can be
// re-keyed (a revoke then a re-grant between two check-ins), re-dated (a loan
// extended), or gain a field a newer panel sends, all under the same slug. A
// running session watches this file for exactly the first of those, and for a
// while it was never written unless the set of slugs moved.
func (c *Client) applyShares(next []GatewayShare) Change {
	var change Change
	if c.SharesPath == "" {
		return change
	}
	prev, _ := LoadShares(c.SharesPath)
	change = diffShares(prev, next)
	if !change.Empty() || !sameShares(prev, next) {
		_ = SaveShares(c.SharesPath, next)
	}
	return change
}

// sameShares reports whether two share lists are identical in every field, in
// the form they are cached (so a time's zone, which a JSON round trip may
// change, cannot make equal lists look different).
func sameShares(a, b []GatewayShare) bool {
	if len(a) != len(b) {
		return false
	}
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(ja, jb)
}

// forgetShares drops every cached share, as when this machine is cut off.
func (c *Client) forgetShares() Change {
	change := c.applyShares(nil)
	if !change.Empty() && c.AfterChange != nil {
		c.AfterChange()
	}
	return change
}

// diffShares reports which accounts are newly usable and which are gone, keyed
// by the stable slug and reported by name.
func diffShares(prev, next []GatewayShare) Change {
	was := map[string]string{}
	for _, s := range prev {
		was[s.Slug] = s.Account
	}
	now := map[string]string{}
	for _, s := range next {
		now[s.Slug] = s.Account
	}
	var change Change
	for slug, name := range now {
		if _, had := was[slug]; !had {
			change.Gained = append(change.Gained, name)
		}
	}
	for slug, name := range was {
		if _, still := now[slug]; !still {
			change.Lost = append(change.Lost, name)
		}
	}
	return change
}

var errUnauthorized = errors.New("unauthorized")

// getJSON is post for a read: the panel's answer decoded into out. A reply that
// carries an "error" is that error, in the panel's own words.
func getJSON(ctx context.Context, httpc *http.Client, url, bearer string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := httpc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return errUnauthorized
	}
	if resp.StatusCode >= 500 {
		return fmt.Errorf("the panel answered %s", resp.Status)
	}
	if resp.StatusCode >= 400 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&e)
		if e.Error != "" {
			return errors.New(e.Error)
		}
		return fmt.Errorf("the panel answered %s", resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func post(ctx context.Context, httpc *http.Client, url, bearer string, body, out any) error {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(body); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := httpc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return errUnauthorized
	}
	if resp.StatusCode >= 500 {
		return fmt.Errorf("the panel answered %s", resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// SaveWindows caches the gateway's usage readings for the page (numbers only).
// Written every check-in so a reading is never older than one interval.
func SaveWindows(ws []ShareWindow) {
	path, err := config.WindowsFile()
	if err != nil {
		return
	}
	if ws == nil {
		ws = []ShareWindow{}
	}
	raw, err := json.MarshalIndent(ws, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, raw, 0o600)
}

// LoadWindows reads the cached readings; none on any error.
func LoadWindows() []ShareWindow {
	path, err := config.WindowsFile()
	if err != nil {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []ShareWindow
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return out
}
