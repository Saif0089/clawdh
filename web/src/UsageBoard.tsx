import { useEffect, useRef, useState } from "react";
import { motion } from "framer-motion";
import { api, Board, Subject, AccountUsage, Presence } from "./api";
import { PresenceBadge } from "./Presence";
import { fmtNum, agoFrom, untilReset, windowTone, pct, when, MODEL_COLORS, MODEL_ORDER, modelSlices, shareLabels, Slice } from "./format";

// The board's unit is the account. Each shared login gets one card holding
// everything about it: its weekly window — Claude's own number for how full
// it is — and, for the chosen period, who ran it and on which models. A short across-accounts list of people follows.
//
// Window bars use green, amber and red for one thing only: how full the window
// is. A person's bar on both usage lists is split by model instead, in its own
// colours (red Fable / Mythos, blue Opus, teal Sonnet, grey Haiku), so the two
// never look alike: no model colour is green, amber or the window red.
//
// Every figure is per account and per person as the gateway attributes it, so
// an editor session and a terminal session land on the same rows.

type Period = "day" | "week" | "month";

const PERIOD_LABEL: Record<Period, string> = { day: "last 24 hours", week: "last 7 days", month: "last 30 days" };

// The neutral hue of a bar that has no model split: the "Unknown" row, and people
// since removed.
const SHARE = "#7C8797";

// SplitBar draws a person's filled bar as slices, one per model family, at the
// family's share of what that person spent. width (0..1) is how far the whole
// bar reaches. The bar is one control: Tab to it, Enter or Space (or a tap
// anywhere on it) opens a readout under the row listing every model's share, and
// a slice's own hover title still gives that slice's exact share. The labels are
// worked out so a person's parts add up to their total (largest remainder).
// ofWeekly is the person's part of the plan's week, or null when there is none
// (then the parts are shares of the person's own tokens).
function splitReadout(name: string, slices: Slice[], ofWeekly: number | null, value: number): { titles: string[]; readout: string } {
  const labels = shareLabels(ofWeekly === null ? 1 : ofWeekly, slices.map((sl) => sl.frac));
  const titles = slices.map((sl, i) =>
    ofWeekly === null
      ? `${name} \u00b7 ${sl.family} \u00b7 ${fmtNum(value * sl.frac)} tokens`
      : `${name} \u00b7 ${sl.family} \u00b7 ${labels[i]} of this week \u00b7 ${fmtNum(value * sl.frac)} tokens`,
  );
  const parts = slices.map((sl, i) => `${sl.family} ${labels[i]}`).join(" \u00b7 ");
  return { titles, readout: `${name} \u00b7 ${parts}${ofWeekly === null ? "" : " of this week"} \u00b7 ${fmtNum(value)} tokens` };
}

function SplitBar({ name, slices, width, ofWeekly, value, open, onToggle }: { name: string; slices: Slice[]; width: number; ofWeekly: number | null; value: number; open: boolean; onToggle: () => void }) {
  const { titles, readout } = splitReadout(name, slices, ofWeekly, value);
  return (
    <div
      data-testid="split-bar"
      role="button"
      tabIndex={0}
      aria-expanded={open}
      aria-label={readout}
      onClick={onToggle}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          onToggle();
        }
      }}
      className="col-span-2 col-start-1 row-start-2 mt-1.5 h-2 cursor-pointer overflow-hidden rounded-full bg-sunken outline-none focus-visible:ring-2 focus-visible:ring-offset-1 focus-visible:ring-[#5B7DB1] sm:col-span-1 sm:col-start-2 sm:row-start-1 sm:mt-0"
    >
      <motion.div className="flex h-full gap-px" initial={{ width: 0 }} animate={{ width: `${Math.min(Math.max(width, 0), 1) * 100}%` }} transition={{ duration: 0.5, ease: [0.2, 0.8, 0.2, 1] }}>
        {slices.map((sl, i) => (
          <div key={sl.family} data-slice={sl.family} title={titles[i]} className="h-full" style={{ width: `${sl.frac * 100}%`, background: MODEL_COLORS[sl.family] }} />
        ))}
      </motion.div>
    </div>
  );
}

// ModelKey is the small colour key over a list: one swatch per model family
// present in it, in a fixed order.
function ModelKey({ families }: { families: string[] }) {
  const shown = MODEL_ORDER.filter((f) => families.includes(f));
  if (shown.length === 0) return null;
  return (
    <div data-testid="model-key" className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-[11.5px] text-faint">
      {shown.map((f) => (
        <span key={f} className="inline-flex items-center gap-1.5"><span className="h-2 w-3 rounded-full" style={{ background: MODEL_COLORS[f] }} />{f}</span>
      ))}
    </div>
  );
}

// familiesOf lists the model families that appear in any of these slice sets.
function familiesOf(sets: Slice[][]): string[] {
  const out = new Set<string>();
  for (const set of sets) for (const sl of set) out.add(sl.family);
  return [...out];
}


// --- controls --------------------------------------------------------------

export function Seg<T extends string>({ value: v, onChange, options, id = "seg-active" }: { value: T; onChange: (v: T) => void; options: [T, string][]; id?: string }) {
  return (
    <div className="inline-flex rounded-xl border border-line bg-sunken p-1">
      {options.map(([opt, label]) => (
        <button key={opt} onClick={() => onChange(opt)} className="relative rounded-lg px-3.5 py-1.5 text-[14px] font-medium transition-colors">
          {opt === v && (
            <motion.span layoutId={id} className="absolute inset-0 rounded-lg bg-raised-2" transition={{ type: "spring", stiffness: 500, damping: 38 }} />
          )}
          <span className={`relative ${opt === v ? "text-ink" : "text-muted hover:text-ink"}`}>{label}</span>
        </button>
      ))}
    </div>
  );
}

// --- pieces ----------------------------------------------------------------

// WindowMeter is one of an account's rolling windows: the only coloured thing
// on the board. The number is always beside the bar, so the state is never
// carried by colour alone.
function WindowMeter({ label, frac, reset }: { label: string; frac: number; reset?: string }) {
  const color = windowTone(frac);
  return (
    <div className="min-w-0 flex-1">
      <div className="flex items-baseline justify-between gap-2">
        <span className="text-[13px] text-muted">{label}</span>
        <span className="text-[12px] text-faint">{untilReset(reset)}</span>
      </div>
      <div className="mt-1 flex items-center gap-3">
        <div className="h-2.5 min-w-0 flex-1 overflow-hidden rounded-full bg-sunken">
          <motion.div className="h-full rounded-full" style={{ background: color }} initial={{ width: 0 }} animate={{ width: `${Math.min(frac, 1) * 100}%` }} transition={{ duration: 0.6, ease: [0.2, 0.8, 0.2, 1] }} />
        </div>
        <span className="w-12 shrink-0 text-right text-[17px] font-semibold tabular-nums text-ink">{pct(frac)}</span>
      </div>
    </div>
  );
}

// TokenRow is one person across every account: a token count with a bar
// relative to the busiest person. Deliberately no percentage — these accounts
// have separate plans and separate weeks, so there is nothing a percentage
// here could honestly be a percentage of.
function TokenRow({ name, detail, slices, value, most, presence, testId }: { name: string; detail?: string; slices?: Slice[]; value: number; most: number; presence?: Presence; testId?: string }) {
  const rel = most > 0 ? value / most : 0;
  // Whether the readout is open. The text is worked out from the current data on
  // every render, so a reload changes it and a row that is gone takes it along.
  const [open, setOpen] = useState(false);
  const readout = open && slices && slices.length > 0 ? splitReadout(name, slices, null, value).readout : null;
  return (
    <div data-testid={testId} className="grid grid-cols-[minmax(0,1fr)_96px] items-center gap-x-4 py-2 sm:grid-cols-[minmax(0,200px)_minmax(0,1fr)_96px]">
      <div className="col-start-1 row-start-1 min-w-0">
        <div className="flex min-w-0 items-center gap-2">
          <span className="truncate text-[14.5px] font-medium text-ink">{name}</span>
          <PresenceBadge p={presence} />
        </div>
        {detail && <div className="truncate text-[12px] text-faint">{detail}</div>}
      </div>
      {slices && slices.length > 0 ? (
        <SplitBar name={name} slices={slices} width={rel} ofWeekly={null} value={value} open={open} onToggle={() => setOpen((o) => !o)} />
      ) : (
        <div className="col-span-2 col-start-1 row-start-2 mt-1.5 h-2 overflow-hidden rounded-full bg-sunken sm:col-span-1 sm:col-start-2 sm:row-start-1 sm:mt-0">
          <motion.div className="h-full rounded-full" style={{ background: SHARE }} initial={{ width: 0 }} animate={{ width: `${rel * 100}%` }} transition={{ duration: 0.5, ease: [0.2, 0.8, 0.2, 1] }} />
        </div>
      )}
      <div className="col-start-2 row-start-1 text-right text-[14.5px] font-semibold tabular-nums text-ink sm:col-start-3">{fmtNum(value)}</div>
      {readout && <div data-testid="picked" className="col-span-full row-start-3 mt-1 text-[12px] text-faint">{readout}</div>}
    </div>
  );
}

// ShareRow is one person on an account: how much of the plan's week they
// account for. The bar is drawn against the whole week, not against the other
// people, so the rows stack up to the weekly meter above them and a short bar
// means "barely touched it" rather than "less than the others".
//
// ofWeekly is null when the plan's size is not known yet: the tokens are exact,
// but turning them into a share of the week would be a guess, so the row shows
// the tokens alone. unmetered is the "Unknown" row: the part of the week no
// request run through clawdh explains — hatched, with no tokens, because nobody's
// tokens are behind it.
function ShareRow({ name, detail, slices, relWidth, ofWeekly, value, unmetered, presence }: { name: string; detail?: string; slices?: Slice[]; relWidth?: number; ofWeekly: number | null; value?: number; unmetered?: boolean; presence?: Presence }) {
  const frac = ofWeekly ?? 0;
  const [open, setOpen] = useState(false);
  const readout = open && slices && slices.length > 0 ? splitReadout(name, slices, ofWeekly, value || 0).readout : null;
  const title = unmetered
    ? `${pct(frac)} of this week that nothing run through clawdh explains: at least that much was used outside it, or before the gateway watched this login. It is nobody's share.`
    : ofWeekly === null
      ? `${name} · ${fmtNum(value || 0)} tokens`
      : `${name} · ${pct(frac)} of this week · ${fmtNum(value || 0)} tokens`;
  const fill: React.CSSProperties = unmetered
    ? { background: `repeating-linear-gradient(135deg, ${SHARE} 0 3px, transparent 3px 7px)`, opacity: 0.55 }
    : { background: SHARE };
  return (
    <div className="grid grid-cols-[minmax(0,1fr)_96px] items-center gap-x-4 py-2 sm:grid-cols-[minmax(0,200px)_minmax(0,1fr)_96px]">
      <div className="col-start-1 row-start-1 min-w-0">
        <div className="flex min-w-0 items-center gap-2">
          <span className={`truncate text-[14.5px] font-medium ${unmetered ? "text-muted" : "text-ink"}`}>{name}</span>
          <PresenceBadge p={presence} />
        </div>
        {detail && <div className="truncate text-[12px] text-faint">{detail}</div>}
      </div>
      {slices && slices.length > 0 ? (
        <SplitBar name={name} slices={slices} width={ofWeekly ?? relWidth ?? 0} ofWeekly={ofWeekly} value={value || 0} open={open} onToggle={() => setOpen((o) => !o)} />
      ) : (
        <div className="col-span-2 col-start-1 row-start-2 mt-1.5 h-2 overflow-hidden rounded-full bg-sunken sm:col-span-1 sm:col-start-2 sm:row-start-1 sm:mt-0" title={title}>
          {ofWeekly !== null && (
            <motion.div className="h-full rounded-full" style={fill} initial={{ width: 0 }} animate={{ width: `${Math.min(frac, 1) * 100}%` }} transition={{ duration: 0.5, ease: [0.2, 0.8, 0.2, 1] }} />
          )}
        </div>
      )}
      <div className="col-start-2 row-start-1 text-right sm:col-start-3">
        {ofWeekly !== null && <span className={`text-[14.5px] font-semibold tabular-nums ${unmetered ? "text-muted" : "text-ink"}`}>{pct(frac)}</span>}
        {value !== undefined && <span className={`${ofWeekly !== null ? "ml-2 text-[12px] text-faint" : "text-[14.5px] font-semibold text-ink"} tabular-nums`}>{fmtNum(value)}</span>}
      </div>
      {readout && <div data-testid="picked" className="col-span-full row-start-3 mt-1 text-[12px] text-faint">{readout}</div>}
    </div>
  );
}

function AccountCard({ a, period }: { a: AccountUsage; period: Period }) {
  const people = a.people || [];
  // Shares of the plan exist only once its size is known (see weekScale); before
  // that the rows carry exact tokens and the card says why there is no percentage.
  const sized = a.weekBasis !== "none";
  // Under a percent is rounding, not a gap worth a row.
  const unmetered = a.hasReading && sized && (a.unaccounted || 0) >= 0.01;
  const rows = people.map((p) => ({ p, slices: modelSlices(p.byModel) }));
  const biggest = Math.max(0, ...people.map((p) => p.weighted));
  return (
    <div className="rounded-2xl border border-line bg-raised p-5">
      <div className="flex items-baseline justify-between gap-3">
        <div className="min-w-0 truncate text-[17px] font-semibold">{a.name}</div>
        <div className="shrink-0 text-[12px] text-faint">{a.hasReading ? "read " + when(a.updatedAt) : ""}</div>
      </div>

      {a.hasReading ? (
        <>
          <div className="mt-3.5 flex flex-col gap-4 sm:flex-row sm:gap-8">
            <WindowMeter label="Weekly window" frac={a.sevenD} reset={a.sevenDReset} />
          </div>
          {/* The per-model weeks, which usually run out well before the week
              itself does — an account can read 40% here and still refuse the
              only model someone wants. */}
          {(a.models || []).length > 0 && (
            <div className="mt-4 flex flex-col gap-4 sm:flex-row sm:gap-8">
              {(a.models || []).map((m) => (
                <WindowMeter key={m.label} label={m.label.replace(/^This week,\s*/i, "")} frac={(m.percent || 0) / 100} reset={m.resetsAt} />
              ))}
            </div>
          )}
        </>
      ) : (
        <div className="mt-3 text-[13.5px] text-muted">No window reading yet — the gateway reads each login every few minutes.</div>
      )}

      <div data-testid="who-week" className="mt-5 border-t border-line pt-3.5">
        <div className="flex items-baseline justify-between gap-3">
          <div className="text-[12px] font-medium uppercase tracking-[0.08em] text-faint">Who spent the week</div>
          {a.weighted > 0 && <div className="text-[12px] tabular-nums text-faint">{fmtNum(a.weighted)} tokens · {PERIOD_LABEL[period]}</div>}
        </div>
        <ModelKey families={familiesOf(rows.map((r) => r.slices))} />
        {people.length === 0 ? (
          <div className="mt-2 text-[13.5px] text-muted">Nobody ran it in the {PERIOD_LABEL[period]}.</div>
        ) : (
          <div className="mt-1 divide-y divide-line/60">
            {rows.map(({ p, slices }) => <ShareRow key={`${period}:${p.id}`} name={p.name} slices={slices} relWidth={biggest > 0 ? p.weighted / biggest : 0} ofWeekly={a.hasReading && sized ? p.ofWeekly : null} value={p.weighted} presence={p.presence} />)}
            {unmetered && (
              <ShareRow
                name="Unknown"
                detail={a.meteredSince ? `used outside clawdh, or before the gateway watched this login (since ${when(a.meteredSince)})` : "used outside clawdh"}
                ofWeekly={a.unaccounted}
                unmetered
              />
            )}
          </div>
        )}
        {a.hasReading && !sized && people.length > 0 && (
          <div className="mt-2 text-[12.5px] leading-snug text-faint">
            The gateway has not yet watched this login for a whole week, so a person's share of the plan cannot be worked out without guessing. The token counts are exact.
          </div>
        )}
      </div>
    </div>
  );
}

// --- board -----------------------------------------------------------------

const REFRESH_MS = 12000;

export function UsageBoard() {
  const [period, setPeriod] = useState<Period>("week");
  const [accounts, setAccounts] = useState<AccountUsage[]>([]);
  const [people, setPeople] = useState<Subject[]>([]);
  const [asOf, setAsOf] = useState("");
  // Usage that was metered but has no card to sit on: people since removed, and
  // logins the panel has no trace of. Shown as what it is, never folded into
  // someone's row.
  const [removed, setRemoved] = useState(0);
  const [unlinked, setUnlinked] = useState(0);
  const [err, setErr] = useState("");
  const periodRef = useRef(period);
  periodRef.current = period;

  useEffect(() => {
    let live = true;
    const load = () => {
      const asked = periodRef.current;
      Promise.all([
        api<{ accounts: AccountUsage[]; asOf: string; unlinkedAccounts?: number }>("GET", `/api/usage/accounts?window=${asked}`),
        api<Board>("GET", `/api/usage/people?window=${asked}`),
      ])
        .then(([a, p]) => {
          if (!live || asked !== periodRef.current) return; // a slower answer for a period since left
          setErr("");
          setAccounts(a.accounts || []);
          setPeople(p.subjects || []);
          setRemoved(p.removedPeople || 0);
          setUnlinked(a.unlinkedAccounts || 0);
          setAsOf(a.asOf || "");
        })
        .catch((e) => live && setErr(e.message)); // keep last-known data on a transient failure
    };
    load();
    const id = setInterval(load, REFRESH_MS);
    return () => {
      live = false;
      clearInterval(id);
    };
  }, [period]);

  const teamTotal = people.reduce((a, p) => a + p.weighted, 0) + removed;
  const ranked = [...people].sort((a, b) => b.weighted - a.weighted);
  const rankedSlices = ranked.map((p) => modelSlices(p.byModel));
  const fresh = agoFrom(asOf);

  return (
    <div>
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div>
          <h1 className="text-[28px] font-bold tracking-tight">Usage</h1>
          <div className="mt-1 text-[15px] text-muted">
            Per account · last request through the gateway {fresh.text.replace(/^as of /, "")}
          </div>
        </div>
        <Seg value={period} onChange={setPeriod} options={[["day", "Day"], ["week", "Week"], ["month", "Month"]]} />
      </div>

      {err && <div className="mt-4 rounded-xl border border-crit/30 bg-crit/5 px-4 py-2.5 text-[14px] text-crit">{err}</div>}

      {accounts.length === 0 ? (
        <div className="mt-6 rounded-2xl border border-dashed border-line px-6 py-8 text-center text-[15px] text-muted">
          No account with a login yet. Add one from a machine's clawdh page and it shows here.
        </div>
      ) : (
        <div className="mt-6 flex flex-col gap-3">
          {accounts.map((a) => <AccountCard key={a.accountId} a={a} period={period} />)}
        </div>
      )}

      <div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-1 text-[12px] text-faint">
        {([["#46C08A", "room left"], ["#E0A83E", "75% used"], ["#E05C53", "95% used"]] as const).map(([c, l]) => (
          <span key={l} className="inline-flex items-center gap-1.5"><span className="h-2 w-4 rounded-full" style={{ background: c }} />{l}</span>
        ))}
      </div>

      {ranked.length > 0 && (
        <div data-testid="everyone">
          <h2 className="mb-1 mt-10 text-[13px] font-semibold uppercase tracking-[0.08em] text-muted">Everyone, across all accounts</h2>
          <div className="mb-2"><ModelKey families={familiesOf(rankedSlices)} /></div>
          <div className="rounded-2xl border border-line bg-raised px-5 py-2">
            <div className="flex items-baseline justify-between border-b border-line py-2 text-[12px] text-faint">
              <span>{PERIOD_LABEL[period]}</span>
              <span className="tabular-nums">{fmtNum(teamTotal)} total</span>
            </div>
            <div className="divide-y divide-line/60">
              {ranked.map((p, i) => <TokenRow key={`${period}:${p.id}`} name={p.name} slices={rankedSlices[i]} value={p.weighted} most={ranked[0]?.weighted || 0} presence={p.presence} />)}
              {removed > 0 && <TokenRow name="People since removed" detail="metered, with no card to show it on" testId="removed-row" value={removed} most={ranked[0]?.weighted || 0} />}
            </div>
          </div>
        </div>
      )}

      {unlinked > 0 && (
        <div className="mt-3 text-[12.5px] text-muted">
          <span className="tabular-nums text-ink">{fmtNum(unlinked)}</span> weighted tokens in the {PERIOD_LABEL[period]} ran on logins the panel no longer has any trace of. They are counted in the people above and sit on no account card.
        </div>
      )}
      <div className="mt-3 text-[12px] text-faint">Every % is a share of that account's real weekly allowance, as Claude reports it.</div>
    </div>
  );
}
