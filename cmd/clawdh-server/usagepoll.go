package main

import (
	"context"
	"errors"
	"log"
	"math/rand/v2"
	"time"

	"clawdh/internal/gateway"
	"clawdh/internal/usage"
	"clawdh/panel"
)

// The usage poller keeps every shared login's window numbers fresh whether or
// not anyone is using it. Until now the only source of an account's 5h/weekly
// utilisation was the headers on traffic the gateway forwarded — so an idle
// account had no reading at all, and a busy one had a reading as old as its
// last request. The gateway is the one place that holds each login's token
// without colliding with anyone, so it asks Anthropic's usage endpoint
// directly (the same one a machine's page reads for its own logins), on a
// schedule, and stores the answer where the boards and every machine's
// check-in already read it (account_windows). A token Anthropic refuses is
// renewed the same way a forwarded request's is.

// usagePollEvery is how often each held login is read. The usage endpoint
// rate-limits eagerly, so this stays coarse; boards poll the stored reading
// every few seconds, machines every check-in.
const usagePollEvery = 4 * time.Minute

// runUsagePoller reads every held login's usage on a schedule, forever.
func runUsagePoller(ctx context.Context, u *dbUpstream) {
	client := usage.NewClient()
	// A little jitter so restarts across a fleet never line up on the endpoint.
	time.Sleep(time.Duration(rand.IntN(20)) * time.Second)
	for {
		pollUsageOnce(ctx, u, client)
		select {
		case <-ctx.Done():
			return
		case <-time.After(usagePollEvery):
		}
	}
}

// pollUsageOnce reads each account that has a login and records its windows.
// Best-effort per account: one failing login never stops the others.
func pollUsageOnce(ctx context.Context, u *dbUpstream, client *usage.Client) {
	d := u.snapshot()
	for _, acct := range d.Accounts {
		if pollOne(ctx, u, client, acct) {
			return // the whole endpoint is throttled, not this one login
		}
	}
}

// pollOne reads one account. It reports stop when Anthropic is rate-limiting
// usage reads, so the rest of the round waits for the next one.
//
// It reads the account as last read, not the round's copy: a login replaced
// since the round began is neither rebuilt nor probed.
func pollOne(ctx context.Context, u *dbUpstream, client *usage.Client, acct panel.Account) (stop bool) {
	acct, ok := u.newest(acct)
	if !ok {
		return false
	}
	if !acct.HasLogin() {
		return false
	}
	if u.isYearly(acct) {
		ended := u.knownEnded(acct)
		if ended && !u.yearlyWatchAgain(acct.ID, time.Now()) {
			return false
		}
		// A one-year token cannot read the usage page (it lacks the profile
		// scope): its week comes off the reply to a 1-token probe instead.
		err := probeYearly(ctx, u, acct)
		switch {
		case err == nil:
			if ended {
				u.clearEnded(acct.ID)
			}
		case errors.Is(err, gateway.ErrTokenRefused):
			u.markYearlyRefused(acct, err)
		case errors.Is(err, gateway.ErrNoRefreshToken):
			u.markEndedWith(acct, err, yearlyEndedNote)
		default:
			// A passing failure: only logged, so the next round probes again
			// (an ended mark and its time stay as they were).
			log.Printf("usage: probing %s: %v", acct.Name, err)
		}
		return false
	}
	if u.knownEnded(acct) {
		return false
	}
	if err := pollAccountUsage(ctx, u, client, acct); err != nil {
		var rl *usage.RateLimited
		if errors.As(err, &rl) {
			log.Printf("usage: Anthropic is rate-limiting usage reads for %s; next round waits", acct.Name)
			return true
		}
		if gateway.IsLoginExpired(err) {
			// Its sign-in is over. Say so once and stop asking the token
			// service every round; a re-added login is read again.
			u.markEnded(acct, err)
			return false
		}
		log.Printf("usage: reading %s: %v", acct.Name, err)
	}
	return false
}

// probeYearly keeps a one-year account's weekly reading fresh while nobody is
// using it: when no reading came in for a poll interval (traffic brings one on
// every reply), one 1-token request is sent and its reply headers read. The
// probe goes straight to Anthropic, not through the proxy, so it is never
// metered to anyone.
func probeYearly(ctx context.Context, u *dbUpstream, acct panel.Account) error {
	if !u.readingDue(acct, time.Now()) {
		return nil
	}
	mgr, err := u.managerFor(acct)
	if err != nil {
		return err
	}
	tok, err := mgr.Token(ctx)
	if err != nil {
		return err
	}
	res, err := u.probe(ctx, tok)
	// The login may have been replaced while the probe ran: its answer is about
	// a token no longer stored, so it is dropped, whatever it was.
	if cur, ok := u.newest(acct); !ok || string(cur.Credential) != string(acct.Credential) {
		return nil
	}
	if err != nil {
		return err
	}
	if !res.HasWindows {
		return errors.New("the probe reply carried no weekly reading")
	}
	// Empty, not nil: the four-week era's per-model bars are cleared, since a
	// one-year token cannot read them.
	u.RecordWindowsAndModels(acct.ID, res.Windows, []panel.ModelWindow{})
	u.noteProbed(acct, time.Now())
	return nil
}

func pollAccountUsage(ctx context.Context, u *dbUpstream, client *usage.Client, acct panel.Account) error {
	mgr, err := u.managerFor(acct)
	if err != nil {
		return err
	}
	tok, err := mgr.Token(ctx)
	if err != nil {
		return err
	}
	report, err := client.Fetch(ctx, usage.Credentials{AccessToken: tok})
	if err != nil && usage.IsUnauthorized(err) {
		// Anthropic refused the token — it was rotated elsewhere. Renew and try
		// once more, exactly as a forwarded request would.
		fresh, rerr := u.Renew(acct.ID, tok)
		if rerr != nil {
			return rerr
		}
		report, err = client.Fetch(ctx, usage.Credentials{AccessToken: fresh})
	}
	if err != nil {
		return err
	}
	w, ok := windowsFromReport(report)
	if !ok {
		return errors.New("the usage reply carried no session or weekly window")
	}
	u.RecordWindowsAndModels(acct.ID, w, modelsFromReport(report))
	return nil
}

// modelsFromReport lifts the per-model weekly allowances out of a usage report.
//
// These are the bars the headers can never produce, so this poller is the only
// place they enter the system — and the reason a shared account's page used to
// show two bars where /usage shows three. An empty slice (not nil) when the
// plan meters no model separately, so a stored reading is replaced rather than
// left standing after a plan change.
func modelsFromReport(r *usage.Report) []panel.ModelWindow {
	out := []panel.ModelWindow{}
	for _, l := range r.Limits {
		if l.Kind != "weekly_scoped" {
			continue
		}
		m := panel.ModelWindow{Label: l.Label, Percent: l.Percent}
		if l.ResetsAt != nil {
			m.ResetsAt = *l.ResetsAt
		}
		out = append(out, m)
	}
	return out
}

// windowsFromReport lifts the window the boards show — the all-models week —
// out of a usage report.
func windowsFromReport(r *usage.Report) (gateway.Windows, bool) {
	var w gateway.Windows
	found := false
	for _, l := range r.Limits {
		switch l.Kind {
		case "weekly_all":
			w.SevenD = l.Percent / 100
			if l.ResetsAt != nil {
				w.SevenDReset = *l.ResetsAt
			}
			found = true
		}
	}
	return w, found
}
