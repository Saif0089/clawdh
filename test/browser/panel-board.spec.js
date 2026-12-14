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
  await expect(card.getByText("18% of this week").first()).toBeVisible();
  await expect(card.locator('[data-testid="picked"]')).toContainText("Alice · Opus · 18% of this week");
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
