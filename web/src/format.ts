export function fmtNum(n: number): string {
  n = Math.round(n || 0);
  if (n >= 1e9) return (n / 1e9).toFixed(1) + "B";
  if (n >= 1e6) return (n / 1e6).toFixed(1) + "M";
  if (n >= 1e3) return (n / 1e3).toFixed(1) + "K";
  return String(n);
}

// modelLabel folds a dated model id into its family name. On the usage lists a
// person's bar is split by these families, each in its own colour (below); a
// window's green/amber/red still only ever means how full it is.
const MODEL_FAMILIES: [RegExp, string][] = [
  [/fable|mythos/, "Fable / Mythos"], [/opus/, "Opus"], [/sonnet/, "Sonnet"], [/haiku/, "Haiku"], [/unknown/, "Unknown"],
];
export function modelLabel(m: string): string {
  const lm = (m || "").toLowerCase();
  for (const [test, label] of MODEL_FAMILIES) if (test.test(lm)) return label;
  return m || "?";
}

// The colour of each model family on the person bars. Picked by the user:
// Fable / Mythos hard red, Opus slate blue, Sonnet teal, Haiku grey. Opus is a
// muted blue (#5B7DB1), not CSS slateblue, which reads violet beside teal and red.
export const MODEL_COLORS: Record<string, string> = {
  "Fable / Mythos": "#DC2626", Opus: "#5B7DB1", Sonnet: "#14B8A6", Haiku: "#8B95A3", Other: "#CBD5E1",
};
export const MODEL_ORDER = ["Fable / Mythos", "Opus", "Sonnet", "Haiku", "Other"];

// A slice is one model family's part of a person's weighted tokens; frac is its
// share of that person's total, and the slices of one person sum to 1.
export interface Slice { family: string; weighted: number; frac: number }

// modelSlices folds a person's per-model usage into family slices in MODEL_ORDER.
// Anything outside the four families (Unknown, an odd id) becomes "Other"; empty
// slices are dropped.
export function modelSlices(models: { model: string; weighted: number }[]): Slice[] {
  const by = new Map<string, number>();
  for (const m of models || []) {
    if (!(m.weighted > 0)) continue;
    let fam = modelLabel(m.model);
    if (!MODEL_ORDER.includes(fam) || fam === "Other") fam = "Other";
    by.set(fam, (by.get(fam) || 0) + m.weighted);
  }
  const total = [...by.values()].reduce((a, v) => a + v, 0);
  if (total <= 0) return [];
  return MODEL_ORDER.filter((f) => by.has(f)).map((f) => ({ family: f, weighted: by.get(f)!, frac: by.get(f)! / total }));
}

// pct renders a 0..1 fraction as a friendly whole/one-decimal percent.
export function pct(frac: number): string {
  const p = (frac || 0) * 100;
  if (p > 0 && p < 1) return p.toFixed(1) + "%";
  return Math.round(p) + "%";
}

// shareLabels turns one person's slice fractions into percent labels that add up
// to the person's shown total (largest-remainder rounding): rounding each label
// on its own gives 34 + 34 + 33 for three thirds of a whole week. total is the
// person's part of the whole (1 = everything), shown the way pct shows it: whole
// percents, or tenths under 1%. fracs sum to 1.
export function shareLabels(total: number, fracs: number[]): string[] {
  const p = (total || 0) * 100;
  const unit = p > 0 && p < 1 ? 10 : 1;
  const units = Math.round(p * unit);
  const exact = fracs.map((f) => f * units);
  const parts = exact.map((e) => Math.floor(e + 1e-9));
  let left = units - parts.reduce((a, n) => a + n, 0);
  const order = exact.map((e, i) => i).sort((a, b) => (exact[b] - parts[b]) - (exact[a] - parts[a]) || a - b);
  for (let k = 0; left > 0 && order.length > 0; k = (k + 1) % order.length, left--) parts[order[k]]++;
  return parts.map((n) => (unit === 10 ? (n / 10).toFixed(1) : String(n)) + "%");
}

// agoFrom is the freshness line on a board: how old its newest reading is, and
// whether that is old enough to call stale (over two minutes — a board polls
// every 12 s, so anything older means the gateway has seen no traffic or the
// panel can't reach it).
export function agoFrom(iso: string): { text: string; stale: boolean } {
  if (!iso || iso.startsWith("0001")) return { text: "no usage recorded yet", stale: false };
  const mins = Math.round((Date.now() - new Date(iso).getTime()) / 60000);
  return { text: "as of " + when(iso), stale: mins > 2 };
}

// Every clock time in the panel is 12-hour with am/pm, whatever locale the
// browser would otherwise pick, so a machine set to a 24-hour locale does not
// read "15:52" here and "3:52 pm" everywhere else on the same screen.
export function clockTime(iso?: string | Date): string {
  if (!iso) return "";
  const d = iso instanceof Date ? iso : new Date(iso);
  if (isNaN(d.getTime())) return "";
  return d.toLocaleTimeString("en-US", { hour: "numeric", minute: "2-digit", hour12: true }).toLowerCase();
}

// dateAndTime is the same instant with its date, for a tooltip or anything
// that may not be today.
export function dateAndTime(iso?: string | Date): string {
  if (!iso) return "";
  const d = iso instanceof Date ? iso : new Date(iso);
  if (isNaN(d.getTime())) return "";
  return `${d.toLocaleDateString("en-US", { month: "short", day: "numeric" })}, ${clockTime(d)}`;
}

// when renders a past instant in plain words ("3 min ago", "2 days ago"), the
// same phrasing the activity feed and device rows use everywhere.
export function when(iso?: string): string {
  if (!iso || iso.startsWith("0001")) return "";
  const d = new Date(iso);
  const mins = Math.round((Date.now() - d.getTime()) / 60000);
  if (mins < 1) return "just now";
  if (mins < 60) return `${mins} min ago`;
  const hrs = Math.round(mins / 60);
  if (hrs < 24) return `${hrs} ${hrs === 1 ? "hour" : "hours"} ago`;
  const days = Math.round(hrs / 24);
  if (days < 7) return `${days} ${days === 1 ? "day" : "days"} ago`;
  return d.toLocaleDateString("en-US", { month: "short", day: "numeric" });
}

// untilReset says how long until a usage window rolls over ("in 2h 14m"),
// or "resetting…" once the moment has passed but a fresh reading hasn't landed.
export function untilReset(iso?: string): string {
  if (!iso) return "";
  const left = new Date(iso).getTime() - Date.now();
  if (left <= 0) return "resetting…";
  const mins = Math.round(left / 60000);
  if (mins < 60) return `resets in ${mins}m`;
  const h = Math.floor(mins / 60);
  const m = mins % 60;
  if (h < 24) return `resets in ${h}h${m ? " " + m + "m" : ""}`;
  return `resets in ${Math.round(h / 24)}d`;
}

// windowTone maps a window's utilisation to the green/amber/red /usage ramp.
export function windowTone(frac: number): string {
  if (frac >= 0.95) return "#E05C53";
  if (frac >= 0.75) return "#E0A83E";
  return "#46C08A";
}

// untilExpiry says how long an invite has left, for the copy under a link.
export function untilExpiry(iso?: string): string {
  if (!iso) return "for a while";
  const left = new Date(iso).getTime() - Date.now();
  if (left <= 0) return "but it has expired";
  const mins = Math.round(left / 60000);
  if (mins < 60) return `${mins} min left`;
  return `${Math.round(mins / 60)} hr left`;
}

// accessLeft is the short tail on an access chip with a deadline: "6h left",
// "3d left", or "ended" once it has passed (the panel removes it seconds later).
export function accessLeft(iso?: string): string {
  if (!iso || iso.startsWith("0001")) return "";
  const left = new Date(iso).getTime() - Date.now();
  if (left <= 0) return "ended";
  const mins = Math.round(left / 60000);
  if (mins < 60) return `${mins}m left`;
  const hrs = Math.round(mins / 60);
  if (hrs < 48) return `${hrs}h left`;
  return `${Math.round(hrs / 24)}d left`;
}

// pktMoment writes an instant the way the team reads it: Pakistan time,
// 12-hour with am/pm, never UTC ("Mon, Nov 23, 3:52 pm PKT"). A sign-in's end is
// one fact for everyone, so it is not left to each viewer's own zone.
export function pktMoment(iso?: string | Date): string {
  if (!iso) return "";
  const d = iso instanceof Date ? iso : new Date(iso);
  if (isNaN(d.getTime()) || d.getFullYear() < 2000) return "";
  const opts: Intl.DateTimeFormatOptions = {
    timeZone: "Asia/Karachi", weekday: "short", month: "short", day: "numeric",
    hour: "numeric", minute: "2-digit", hour12: true,
  };
  // The year is named only when the date is more than 180 days from now (past
  // or future), the local page's rule (endMoment): a one-year end without it
  // ("Tue, Dec 14") reads as today, while a four-week end keeps the short form.
  if (Math.abs(d.getTime() - Date.now()) > 180 * 86400e3) opts.year = "numeric";
  const text = d.toLocaleString("en-US", opts);
  return text.replace(/\s(AM|PM)$/, (m) => m.toLowerCase()) + " PKT";
}

// spanWords is a length of time the way a person says it: "20 days", "5 hours".
export function spanWords(ms: number): string {
  const d = Math.abs(ms);
  const unit = (n: number, one: string) => `${n} ${one}${n === 1 ? "" : "s"}`;
  if (d >= 48 * 3600e3) return unit(Math.floor(d / 86400e3), "day");
  if (d >= 3600e3) return unit(Math.floor(d / 3600e3), "hour");
  if (d >= 60e3) return unit(Math.floor(d / 60e3), "minute");
  return "under a minute";
}

// loginEndLine is the card's line about a sign-in's hard end: when, and how long
// is left. tone says how loud to be: a week or less warns, past the end is red.
export function loginEndLine(iso?: string, kind?: string): { text: string; tone: "calm" | "warn" | "crit" } | null {
  const at = pktMoment(iso);
  if (!iso || !at) return null;
  const left = new Date(iso).getTime() - Date.now();
  const head = kind === "yearly" ? "One-year sign-in" : "Sign-in";
  if (left <= 0) return { text: `${head} ended ${at} · ${spanWords(left)} ago`, tone: "crit" };
  return { text: `${head} ends ${at} · in ${spanWords(left)}`, tone: left <= 7 * 86400e3 ? "warn" : "calm" };
}
