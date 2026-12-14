// Browser test for the panel's usage board: each person's bar is split into
// per-model slices (on "Who spent the week" and on "Everyone, across all
// accounts"), with a colour key and a tap readout. The panel bundle in
// panel/webui is served as it is, and every /api/** call is answered by a fixture.
const { test, expect } = require("@playwright/test");
const http = require("http");
const fs = require("fs");
const path = require("path");

const ROOT = path.join(__dirname, "..", "..", "panel", "webui");
const TYPES = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".json": "application/json" };

let server;
let base;

test.beforeAll(async () => {
  server = http.createServer((req, res) => {
    const url = new URL(req.url, "http://x");
    let p = url.pathname === "/" ? "/index.html" : url.pathname;
    const file = path.normalize(path.join(ROOT, p));
    if (!file.startsWith(ROOT) || !fs.existsSync(file) || fs.statSync(file).isDirectory()) {
      res.writeHead(404);
      res.end();
      return;
    }
    res.writeHead(200, { "content-type": TYPES[path.extname(file)] || "application/octet-stream" });
    fs.createReadStream(file).pipe(res);
  });
  await new Promise((r) => server.listen(0, "127.0.0.1", r));
  base = "http://127.0.0.1:" + server.address().port;
});
test.afterAll(() => server.close());

const byModel = [
  { model: "claude-opus-5", weighted: 600, input: 0, output: 0, cacheCreation: 0, cacheRead: 0 },
  { model: "claude-fable-1", weighted: 300, input: 0, output: 0, cacheCreation: 0, cacheRead: 0 },
  { model: "claude-sonnet-5", weighted: 100, input: 0, output: 0, cacheCreation: 0, cacheRead: 0 },
];
const bobModels = [{ model: "claude-haiku-5", weighted: 50, input: 0, output: 0, cacheCreation: 0, cacheRead: 0 }];

async function openUsage(page) {
  await page.addInitScript(() => localStorage.setItem("clawdh:intro:v1", "1"));
  await page.route("**/api/**", (route) => {
    const u = new URL(route.request().url()).pathname;
    const json = (o) => route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(o) });
    if (u === "/api/status") return json({ needsSetup: false, signedIn: true, actor: "Test" });
    if (u === "/api/panel") return json({ accounts: [], people: [], activity: [] });
    if (u === "/api/usage/accounts")
      return json({
        asOf: new Date().toISOString(),
        accounts: [{
          accountId: "a1", name: "Team", sevenD: 0.5, updatedAt: new Date().toISOString(), hasReading: true,
          weekBasis: "history", unaccounted: 0, tokensPerWeek: 3000, weighted: 1050, byModel: [...byModel, ...bobModels],
          people: [
            { id: "p1", name: "Alice", weighted: 1000, ofWeekly: 0.3, byModel },
            { id: "p2", name: "Bob", weighted: 50, ofWeekly: 0.1, byModel: bobModels },
          ],
        }],
      });
    if (u === "/api/usage/people")
      return json({
        window: "week", asOf: new Date().toISOString(), removedPeople: 20,
        subjects: [
          { id: "p1", name: "Alice", weighted: 1000, byModel },
          { id: "p2", name: "Bob", weighted: 50, byModel: bobModels },
        ],
      });
    return json({});
  });
  await page.goto(base + "/");
  await page.getByRole("button", { name: "Usage", exact: true }).click();
}

test("Who spent the week: each person's bar is split by model", async ({ page }) => {
  await openUsage(page);
  const card = page.locator('[data-testid="who-week"]');
  await expect(card).toBeVisible();
  const alice = card.locator('[data-testid="split-bar"]', { has: page.locator('[data-slice="Opus"]') }).first();
  const slices = alice.locator("[data-slice]");
  await expect(slices).toHaveCount(3);
  await expect(slices.nth(0)).toHaveCSS("background-color", "rgb(220, 38, 38)");
  await expect(slices.nth(1)).toHaveCSS("background-color", "rgb(91, 125, 177)");
  await expect(slices.nth(2)).toHaveCSS("background-color", "rgb(20, 184, 166)");
  await expect(alice.locator('[data-slice="Opus"]')).toHaveAttribute("title", "Alice · Opus · 18% of this week · 600 tokens");

  // the key at the top of the section
  const key = card.locator('[data-testid="model-key"]');
  await expect(key).toHaveText(/Fable \/ Mythos.*Opus.*Sonnet.*Haiku/);

  // the cut-off text line is gone
  await expect(page.getByText("Opus 60%")).toHaveCount(0);

  // tapping a slice shows its exact share
  await alice.locator('[data-slice="Opus"]').click();
  // (readout format per the U7 review ruling: every model's share for that person)
  await expect(card.locator('[data-testid="picked"]')).toContainText("Alice · Fable / Mythos 9% · Opus 18% · Sonnet 3% of this week");
});

test("Everyone, across all accounts: the same split, without a percentage", async ({ page }) => {
  await openUsage(page);
  const box = page.locator('[data-testid="everyone"]');
  await expect(box).toBeVisible();
  const alice = box.locator('[data-testid="split-bar"]', { has: page.locator('[data-slice="Opus"]') }).first();
  await expect(alice.locator('[data-slice="Opus"]')).toHaveAttribute("title", "Alice · Opus · 600 tokens");
  await expect(alice.locator("[data-slice]").nth(0)).toHaveCSS("background-color", "rgb(220, 38, 38)");
  await expect(box.locator('[data-testid="model-key"]')).toHaveText(/Fable \/ Mythos.*Opus.*Sonnet.*Haiku/);
  // people since removed have no model data: no slices on that row
  const removed = box.locator('[data-testid="removed-row"]');
  await expect(removed).toBeVisible();
  await expect(removed.locator("[data-slice]")).toHaveCount(0);
  await expect(page.getByText("Opus 60%")).toHaveCount(0);
});

// --- the readout and the bar as a control (U7 review) -----------------------
//
// A fixture whose answer depends on the period asked for and can be changed
// while the page is open, so a reload (every 12 s) brings different data.

const M = (model, weighted) => ({ model, weighted, input: 0, output: 0, cacheCreation: 0, cacheRead: 0 });

// person: { id, name, models: [[model, weighted], ...], ofWeekly }
async function openLive(page, state) {
  await page.addInitScript(() => localStorage.setItem("clawdh:intro:v1", "1"));
  await page.route("**/api/**", (route) => {
    const u = new URL(route.request().url());
    const win = u.searchParams.get("window") || "week";
    const people = state[win] || [];
    const withModels = people.map((p) => ({ id: p.id, name: p.name, weighted: p.models.reduce((a, m) => a + m[1], 0), ofWeekly: p.ofWeekly, byModel: p.models.map(([m, w]) => M(m, w)) }));
    const json = (o) => route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(o) });
    const total = withModels.reduce((a, p) => a + p.weighted, 0);
    if (u.pathname === "/api/status") return json({ needsSetup: false, signedIn: true, actor: "Test" });
    if (u.pathname === "/api/panel") return json({ accounts: [], people: [], activity: [] });
    if (u.pathname === "/api/usage/accounts")
      return json({
        asOf: new Date().toISOString(),
        accounts: [{
          accountId: "a1", name: "Team", sevenD: 0.5, updatedAt: new Date().toISOString(), hasReading: true,
          weekBasis: "history", unaccounted: 0, tokensPerWeek: 3000, weighted: total, byModel: [], people: withModels,
        }],
      });
    if (u.pathname === "/api/usage/people")
      return json({ window: win, asOf: new Date().toISOString(), removedPeople: 0, subjects: withModels.map((p) => ({ id: p.id, name: p.name, weighted: p.weighted, byModel: p.byModel })) });
    return json({});
  });
  await page.goto(base + "/");
  await page.getByRole("button", { name: "Usage", exact: true }).click();
}

const aliceWeek = () => ({ id: "p1", name: "Alice", ofWeekly: 0.3, models: [["claude-opus-5", 600], ["claude-fable-1", 300], ["claude-sonnet-5", 100]] });
const bobWeek = () => ({ id: "p2", name: "Bob", ofWeekly: 0.1, models: [["claude-haiku-5", 50]] });

test("the tapped readout is cleared when the period is switched", async ({ page }) => {
  const state = {
    week: [aliceWeek(), bobWeek()],
    day: [{ id: "p1", name: "Alice", ofWeekly: 0.05, models: [["claude-sonnet-5", 200]] }],
  };
  await openLive(page, state);
  const card = page.locator('[data-testid="who-week"]');
  await card.locator('[data-testid="split-bar"]').first().click();
  await expect(card.locator('[data-testid="picked"]')).toContainText("Opus 18%");

  await page.getByRole("button", { name: "Day", exact: true }).click();
  // the card now shows Alice's day: only Sonnet, and the old readout is gone
  await expect(card.locator('[data-slice="Sonnet"]')).toHaveCount(1);
  await expect(card.locator('[data-slice="Opus"]')).toHaveCount(0);
  await expect(page.locator('[data-testid="picked"]')).toHaveCount(0);
  await expect(page.getByText("Opus 18%")).toHaveCount(0);

  // a new tap reads the new period
  await card.locator('[data-testid="split-bar"]').first().click();
  await expect(card.locator('[data-testid="picked"]')).toContainText("Sonnet 5%");
});

test("the tapped readout is recomputed on a reload and cleared when the person is gone", async ({ page }) => {
  const state = { week: [aliceWeek(), bobWeek()] };
  await openLive(page, state);
  const card = page.locator('[data-testid="who-week"]');
  const alice = card.locator('[data-testid="split-bar"]').first();
  await alice.click();
  await expect(card.locator('[data-testid="picked"]')).toContainText("Opus 18%");

  // the next reload (every 12 s): Alice now used one model only, at a different share
  state.week = [{ id: "p1", name: "Alice", ofWeekly: 0.2, models: [["claude-sonnet-5", 400]] }, bobWeek()];
  await expect(card.locator('[data-slice="Opus"]')).toHaveCount(0, { timeout: 30_000 });
  await expect(card.locator('[data-testid="picked"]')).toContainText("Sonnet 20%");
  await expect(card.locator('[data-testid="picked"]')).not.toContainText("Opus");

  // and then she is gone from the period: no readout is left behind
  state.week = [bobWeek()];
  await expect(card.getByText("Alice")).toHaveCount(0, { timeout: 30_000 });
  await expect(page.locator('[data-testid="picked"]')).toHaveCount(0);
  await expect(card.locator('[data-testid="split-bar"]')).toHaveCount(1);
});

test("each person's bar is one keyboard control; its readout lists every model", async ({ page }) => {
  await openLive(page, { week: [aliceWeek(), bobWeek()] });
  const card = page.locator('[data-testid="who-week"]');
  const bar = card.locator('[data-testid="split-bar"]').first();

  // reachable by Tab: the bar is a button, in the tab order
  await expect(bar).toHaveAttribute("role", "button");
  await expect(bar).toHaveAttribute("tabindex", "0");
  let reached = false;
  for (let i = 0; i < 30 && !reached; i++) {
    await page.keyboard.press("Tab");
    reached = await bar.evaluate((el) => el === document.activeElement);
  }
  expect(reached).toBe(true);

  // Enter opens the readout with every model's share; Space closes it again, and opens it
  await page.keyboard.press("Enter");
  const picked = card.locator('[data-testid="picked"]');
  await expect(picked).toHaveText("Alice · Fable / Mythos 9% · Opus 18% · Sonnet 3% of this week · 1.0K tokens");
  await page.keyboard.press("Space");
  await expect(picked).toHaveCount(0);
  await page.keyboard.press("Space");
  await expect(picked).toHaveCount(1);

  // the slice hover titles stay as they were
  await expect(bar.locator('[data-slice="Opus"]')).toHaveAttribute("title", "Alice · Opus · 18% of this week · 600 tokens");
});

test("a tap anywhere on the bar toggles the readout, even on a thin slice", async ({ page }) => {
  // Sonnet is 2% of Alice's bar: a sliver under a finger
  const state = { week: [{ id: "p1", name: "Alice", ofWeekly: 0.5, models: [["claude-opus-5", 1000], ["claude-sonnet-5", 20]] }] };
  await openLive(page, state);
  const box = page.locator('[data-testid="everyone"]');
  const bar = box.locator('[data-testid="split-bar"]').first();
  const picked = box.locator('[data-testid="picked"]');
  await expect(bar.locator('[data-slice="Sonnet"]')).toHaveCount(1);
  const b = await bar.boundingBox();
  // far right edge of the bar, on the sliver: opens
  await bar.click({ position: { x: b.width - 2, y: b.height / 2 } });
  await expect(picked).toHaveText("Alice \u00b7 Opus 98% \u00b7 Sonnet 2% \u00b7 1.0K tokens");
  // left edge, on the big slice: closes; middle: opens again
  await bar.click({ position: { x: 2, y: b.height / 2 } });
  await expect(picked).toHaveCount(0);
  await bar.click({ position: { x: b.width / 2, y: b.height / 2 } });
  await expect(picked).toHaveCount(1);
});

test("a person's parts add up to their total (largest remainder)", async ({ page }) => {
  // thirds of the whole week: plain rounding gives 34 + 34 + 33 = 101
  const thirds = { id: "p1", name: "Thirds", ofWeekly: 1, models: [["claude-opus-5", 335], ["claude-sonnet-5", 335], ["claude-haiku-5", 330]] };
  await openLive(page, { week: [thirds] });
  const num = (s) => Number(/(\d+)% of this week/.exec(s)[1]);

  const card = page.locator('[data-testid="who-week"]');
  await expect(card.locator("[data-slice]")).toHaveCount(3);
  const titles = await card.locator("[data-slice]").evaluateAll((els) => els.map((e) => e.getAttribute("title")));
  expect(titles.length).toBe(3);
  expect(titles.map(num).reduce((a, n) => a + n, 0)).toBe(100);

  await card.locator('[data-testid="split-bar"]').first().click();
  const text = await card.locator('[data-testid="picked"]').innerText();
  const parts = [...text.matchAll(/(?:Opus|Sonnet|Haiku) (\d+)%/g)].map((m) => Number(m[1]));
  expect(parts.length).toBe(3);
  expect(parts.reduce((a, n) => a + n, 0)).toBe(100);

  // the same on the list without a plan share: a person's models add to 100%
  const box = page.locator('[data-testid="everyone"]');
  await box.locator('[data-testid="split-bar"]').first().click();
  const t2 = await box.locator('[data-testid="picked"]').innerText();
  const p2 = [...t2.matchAll(/(?:Opus|Sonnet|Haiku) (\d+)%/g)].map((m) => Number(m[1]));
  expect(p2.length).toBe(3);
  expect(p2.reduce((a, n) => a + n, 0)).toBe(100);
});

// A one-year sign-in ends a year away, so the account card must name the year:
// "Tue, Dec 14" alone reads as today. A four-week end keeps the short form. The
// rule is the local page's (endMoment): the year only when more than 180 days away.
test("an account card names the year on a sign-in end more than 180 days away", async ({ page }) => {
  const yearEnd = new Date(Date.now() + 365 * 86400_000);
  const monthEnd = new Date(Date.now() + 20 * 86400_000);
  await page.addInitScript(() => localStorage.setItem("clawdh:intro:v1", "1"));
  await page.route("**/api/**", (route) => {
    const u = new URL(route.request().url()).pathname;
    const json = (o) => route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(o) });
    if (u === "/api/status") return json({ needsSetup: false, signedIn: true, actor: "Test" });
    if (u === "/api/panel")
      return json({
        accounts: [
          { id: "a1", name: "Yearly", hasLogin: true, loginEndsAt: yearEnd.toISOString(), loginKind: "yearly" },
          { id: "a2", name: "Monthly", hasLogin: true, loginEndsAt: monthEnd.toISOString() },
        ],
        people: [], activity: [],
      });
    return json({});
  });
  await page.goto(base + "/");
  const year = yearEnd.toLocaleString("en-US", { timeZone: "Asia/Karachi", year: "numeric" });
  const ends = page.getByTestId("login-end");
  await expect(ends).toHaveCount(2);
  const yearly = ends.filter({ hasText: "One-year sign-in ends" });
  // WebKit writes "Dec 14, 2027 at 10:33 pm", Chromium "Dec 14, 2027, 10:33 pm".
  await expect(yearly).toContainText(new RegExp(`\\b${year}\\b`));
  await expect(yearly).toContainText("PKT");
  const monthly = ends.filter({ hasText: /^Sign-in ends/ });
  await expect(monthly).toHaveCount(1);
  await expect(monthly).not.toContainText(/\d{4}/);
});
