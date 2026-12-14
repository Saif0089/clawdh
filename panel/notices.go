package panel

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Notices the panel computes for the person at a checking-in machine. These are
// the events the machine can't see for itself — its own quota standing, and an
// account whose shared login just broke — so the panel works them out from the
// metering it holds and hands them back on the check-in. They are read-only and
// best-effort: a metering read that errors just yields no notice, never a failed
// check-in. A file-backed panel with no metering (s.usage == nil) yields none.

// checkinNotices is every notice for the person this machine belongs to.
func (s *Server) checkinNotices(ctx context.Context, personID string, d Data) []Notice {
	if personID == "" {
		return nil
	}
	var out []Notice
	if s.usage != nil {
		out = append(out, s.quotaNotice(ctx, personID, d)...)
		out = append(out, s.collisionNotices(ctx, personID, d)...)
	}
	// A login running out is known from the credential itself, so it needs no
	// metering: it is told even to a panel that has none.
	out = append(out, s.loginEndNotices(personID, d)...)
	out = append(out, s.updateStuckNotices(personID, d)...)
	return out
}

// updateStuckRepeat is how often a machine that still cannot update is told
// again: often enough that a notice dismissed by mistake comes back, rare enough
// not to nag.
const updateStuckRepeat = 3 * 24 * time.Hour

// updateBlockedByAHeldFile reports whether a machine's update error is the one
// builds before the fix made on a folder the person owns: the swap was refused
// because an older clawdh session still had the previous executable open, which
// those builds took for "needs administrator rights". Such a build cannot
// update itself out of it — every attempt fails the same way, whatever is
// answered to the prompt — so the person has to be told what to do. The newer
// message ("press Update now") is a folder that really is protected, with a
// different remedy, and is not this.
func updateBlockedByAHeldFile(updateError string) bool {
	return strings.Contains(updateError, "needs administrator rights") &&
		!strings.Contains(updateError, "Update now")
}

// updateStuckNotices tells a person whose machine is stuck in that state how to
// get out of it. The panel cannot do it for them: it holds no way to run
// anything on a machine, by design, and the machine's own updater is the part
// that is broken. A notice reaches the person on their own screen, which is the
// one place that works.
func (s *Server) updateStuckNotices(personID string, d Data) []Notice {
	window := s.now().Unix() / int64(updateStuckRepeat/time.Second)
	var out []Notice
	for _, dev := range d.Devices {
		if dev.PersonID != personID || !updateBlockedByAHeldFile(dev.UpdateError) {
			continue
		}
		out = append(out, Notice{
			ID: fmt.Sprintf("updatestuck:%s:%d", dev.ID, window),
			Body: dev.Name + " can't install clawdh updates: an older clawdh window is still open. " +
				"Close every Claude / clawdh window, or paste this into PowerShell: irm " + installWin + " | iex",
		})
	}
	return out
}

// quotaNotice is a single "approaching / past your ceiling" notice, for the
// tightest of the person's own ceilings — the same ones the gateway enforces.
// Nothing under 75% is worth a notice.
//
// A ceiling is measured the way the board measures it: against the fullest
// weekly window among the accounts the person can use (ceilingWindow), so the
// notice names the account whose window it is.
func (s *Server) quotaNotice(ctx context.Context, personID string, d Data) []Notice {
	limits, err := s.usage.ListLimits(ctx)
	if err != nil {
		return nil
	}
	var mine []Limit
	for _, l := range limits {
		if l.SubjectType == "person" && l.SubjectID == personID && l.MaxPercent > 0 {
			mine = append(mine, l)
		}
	}
	if len(mine) == 0 {
		return nil
	}
	windows, err := s.usage.AccountWindows(ctx)
	if err != nil {
		return nil
	}
	var best float64
	var account string
	var reset time.Time
	for _, l := range mine {
		w, ok := ceilingWindow(d, windows, l)
		if !ok {
			continue
		}
		if frac := w.SevenD / l.MaxPercent; frac > best {
			best, account, reset = frac, d.accountName(w.AccountID), w.SevenDReset
		}
	}
	th := quotaThreshold(best)
	if th == "" {
		return nil
	}
	// The window's reset keys the notice, so a fresh window re-notifies but a
	// standing one over the same threshold does not.
	return []Notice{{
		ID:   fmt.Sprintf("quota:%s:%d", th, reset.Unix()),
		Body: quotaBody(th, account),
	}}
}

// collisionNotices tells a person any account they can use whose shared login
// just stopped working (used first-party outside the gateway, which rotates the
// token out from under it) — so whoever can re-add it learns it needs re-adding.
func (s *Server) collisionNotices(ctx context.Context, personID string, d Data) []Notice {
	cols, err := s.usage.RecentCollisions(ctx, s.now().Add(-24*time.Hour))
	if err != nil || len(cols) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []Notice
	for _, sh := range d.Shares {
		if sh.PersonID != personID || seen[sh.AccountID] {
			continue
		}
		at, broke := cols[sh.AccountID]
		if !broke {
			continue
		}
		seen[sh.AccountID] = true
		name := sh.AccountID
		body := "'s shared login broke — re-add it"
		if acct, ok := d.Account(sh.AccountID); ok {
			name = acct.Name
			if s.loginEnded(*acct) {
				continue // the login-ended notice says why, and says it better
			}
			if s.loginKind(*acct) == LoginKindYearly {
				body = "'s one-year sign-in stopped working — make a new one-year sign-in for it from the account's card on a clawdh page"
			}
		}
		out = append(out, Notice{
			ID:   fmt.Sprintf("collision:%s:%d", sh.AccountID, at.Unix()),
			Body: name + body,
		})
	}
	return out
}

// quotaThreshold is the highest usage band a fraction has crossed, or "" under
// the first one — the 75% / 95% marks the gateway warns and blocks at.
func quotaThreshold(frac float64) string {
	switch {
	case frac >= 1.0:
		return "cap"
	case frac >= 0.95:
		return "95"
	case frac >= 0.75:
		return "75"
	}
	return ""
}

// quotaBody is the short line for a ceiling notice: about the account's
// window, since that — not the person's own spend — is what the ceiling reads.
func quotaBody(threshold, account string) string {
	if threshold == "cap" {
		return account + "'s weekly window is past your ceiling — you're turned away until it resets"
	}
	return account + "'s weekly window is at " + threshold + "% of your ceiling"
}

// checkinWindows is the gateway's captured utilisation for each account the
// person can use — keyed by the share's slug and the account's email, so the
// machine can pair a reading with either a shared card or a local login the
// gateway now holds. Nothing without metering.
func (s *Server) checkinWindows(ctx context.Context, personID string, d Data) []ShareWindow {
	if s.usage == nil || personID == "" {
		return nil
	}
	rows, err := s.usage.AccountWindows(ctx)
	if err != nil {
		return nil
	}
	byAccount := map[string]AccountWindow{}
	for _, w := range rows {
		byAccount[w.AccountID] = w
	}
	var out []ShareWindow
	present := s.presence(ctx, d)
	slugs := shareSlugs(d, personID)
	for _, sh := range d.Shares {
		if sh.PersonID != personID {
			continue
		}
		w, ok := byAccount[sh.AccountID]
		if !ok {
			continue
		}
		acct, _ := d.Account(sh.AccountID)
		week := s.weeklyShares(ctx, d, acct.ID, w.SevenD, w.SevenDReset)
		var people []SharePerson
		for _, p := range week.People {
			pr := present[p.ID]
			people = append(people, SharePerson{Name: p.Name, OfWeekly: p.OfWeekly, Weighted: p.Weighted, Presence: &pr})
		}
		out = append(out, ShareWindow{
			Slug: slugs[acct.ID], Email: acct.Email,
			SevenD: w.SevenD, SevenDReset: w.SevenDReset, LoginEndsAt: loginEndOrZero(s, *acct), LoginKind: s.loginKind(*acct),
			Models: w.Models, People: people, Unaccounted: week.Unaccounted, WeekBasis: week.Basis,
			UpdatedAt: w.UpdatedAt,
		})
	}
	return out
}
