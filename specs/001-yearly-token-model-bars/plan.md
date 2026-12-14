# 001-yearly-token-model-bars: plan

Paths are relative to the build folder. "Yearly" in names = the one-year `claude setup-token` sign-in;
"four-week" = today's `claude auth login` sign-in, whose behaviour must not change.
Never print, log or commit a real token. The real test token lives only at /tmp/clawdh-yt/token.

Measured while planning (2026-12-14): the reply header `anthropic-organization-id` of the test token equals
`oauthAccount.organizationUuid` in /Users/hassan/.clawdh/accounts/hassandh/.claude.json (the test account),
and /Users/hassan/.clawdh/accounts/darryl-epstein/.claude.json has an organizationUuid. `claude setup-token`
wrote no credential into its config dir (only .claude.json bookkeeping). So the account's organization is
known on the machine even after its four-week sign-in has ended.

## Done
Acceptance check:
1. `go test -count=1 -v -run 'Yearly|Probe|SetupToken|OrganizationOf' ./internal/gateway/ ./cmd/clawdh-server/ ./panel/ ./internal/ptyauth/ ./internal/accounts/ ./internal/httpserver/ 2>&1 | grep -E '^(--- FAIL|FAIL|ok)'`
   -> six `ok` lines, no FAIL (every test named on the cards below runs and passes).
2. `cd test/browser && npx playwright test panel-board.spec.js && npx playwright test ui.spec.js -g "one-year"` -> all passed, chromium and webkit.
3. Real token (local only, never CI): `CLAWDH_REAL_YEARLY_TOKEN_FILE=/tmp/clawdh-yt/token CLAWDH_REAL_YEARLY_ORG=<organizationUuid from /Users/hassan/.clawdh/accounts/hassandh/.claude.json> go test -count=1 -v -run TestRealYearlyToken ./cmd/clawdh-server/`
   -> `--- PASS: TestRealYearlyTokenThroughTheGateway`; and `CLAWDH_REAL_CLAUDE=1 go test -count=1 -v -run TestRealSetupTokenShowsTheAuthorizeLink ./internal/ptyauth/` -> PASS.
   (data: fakeclaude `setup-token`, httptest Anthropic / panel / token service, the test token for check 3 only;
   held out: darryl-epstein and the live panel and gateway, never touched.)
Cheap check: `go vet ./internal/... ./cmd/... ./panel/... && go test -count=1 ./internal/gateway/ ./cmd/clawdh-server/ ./panel/ ./internal/ptyauth/ ./internal/accounts/ ./internal/httpserver/` (about 2 minutes, estimated)
Full proof: `go vet ./... && go build ./... && go test ./... && go test ./test/e2e/... -timeout 8m && (cd web && npm run build) && git diff --exit-code -- panel/webui && (cd test/browser && npx playwright test)`, then check 3 (about 10 minutes; runs once).
Optional, needs the user's browser approval: `CLAWDH_REAL_SETUP_TOKEN_CODE_FILE=<file> CLAWDH_REAL_SETUP_TOKEN_OUT=<file> go test -count=1 -v -run TestRealSetupTokenCapturesTheToken -timeout 15m ./internal/ptyauth/`.
Release point: in: a one-year sign-in made from a local account card (link shown, code pasted, token captured and never shown), checked against the account's organization and put on the existing panel account; the gateway serving it without ever calling the token service, keeping its weekly % fresh with a 1-token probe when idle; switching both ways; the board's per-model split bars with key and tap readout.
  out: going live (panel deploy, gateway side-by-side handover, client release); making darryl-epstein's token; per-model weekly bars for a one-year account (scope keys are opaque); adding a brand-new account with a one-year token; deleting /tmp/clawdh-yt (coordinator, after check 3).
Cut rule: what is not clean inside its box becomes a stated limit with its measured share.

## Track
| Step | Units | Box | What it adds to the release point |
|---|---|---|---|
| 1 | U1 (U4, U7 may run beside it) | 30 min | gateway can hold a token with no refresh token, and can probe a token for its week and organization |
| 2 | U2 | 45 min | panel takes a one-year token for an existing account after the organization check; both kinds shown and switchable |
| 3 | U3 (U5 may run beside it) | 45 min | gateway serves it, takes over from a cached four-week login, probes it when idle; real-token proof |
| 4 | U4 | 40 min | `claude setup-token` driven in a pty, token captured; account organization read locally |
| 5 | U5 | 40 min | local endpoints that run the flow and hand the token to the panel |
| 6 | U6 | 45 min | the local page button, dialog, and kind-aware sign-in lines |
| 7 | U7 (T15: code, bundle rebuild and spec in one step) | 45 min | per-model split bars, key and tap readout on "Who spent the week" and "Everyone, across all accounts"; rebuilt bundle |
| 8 | full proof | 10 min | the whole release point, once |
Slots: 1, so steps run in this order; U7 and U4 have no needs and can move earlier.

## Units
| Unit | Cards | Tier | Owns files | Needs | Side by side with | Risky | Box |
|---|---|---|---|---|---|---|---|
| U1 gateway core | T1 T2 | Sonnet · high | internal/gateway/refresh.go, refresh_test.go, probe.go (new), probe_test.go (new) | - | U4 U7 | yes | 30 min |
| U2 panel yearly | T3 T4 T5 T6 | Sonnet · high | panel/yearly.go (new), panel/yearly_test.go (new), panel/server.go, panel/handlers.go, panel/loginend.go, panel/notices.go, panel/client.go | U1 | U4 U7 | yes | 45 min |
| U3 gateway server | T7 T8 T9 | Opus · high | cmd/clawdh-server/db.go, dbwriter.go, usagepoll.go, db_test.go, yearly_test.go (new), yearly_real_test.go (new); internal/gateway/gateway.go, gateway_test.go, probe.go, probe_test.go | U1 U2 | U4 U5 U7 | yes | 45 min |
| U4 capture | T10 T11 | Sonnet · high | internal/ptyauth/session.go, setuptoken.go (new), setuptoken_test.go (new), realclaude_test.go, testdata/fakeclaude/main.go at the repo root, internal/accounts/discover.go, internal/accounts/organization_test.go (new) | - | U1 U2 U3 U7 | no | 40 min |
| U5 local endpoints | T12 | Sonnet · high | internal/httpserver/handlers_yearly.go (new), handlers_yearly_test.go (new), router.go, server.go, handlers_login.go (stopAllLogins only) | U2 U4 | U3 U7 | no | 40 min |
| U6 local page | T13 T14 | Sonnet · high | internal/httpserver/webui/static/app.js, index.html, test/browser/ui.spec.js | U2 U5 | U3 U7 | no | 45 min |
| U7 board | T15 (T16 folded in) | Sonnet · high | web/src/UsageBoard.tsx, format.ts, Tour.tsx, App.tsx, api.ts, panel/webui/** (rebuilt), test/browser/panel-board.spec.js (new) | - | all | no | 45 min |

## Cards

Five situations the plain tests would miss, each with a test on its card: (1) a one-year token attached while
the gateway has the four-week login cached and serving (T7); (2) a four-week login the gateway rotates must
keep its cached manager exactly as today (T7); (3) the user approves in the wrong browser profile, so the token
is another account's (T4); (4) the token is read off the screen half-printed (T10); (5) a one-year account at
its weekly limit (probe gets 429 with the reading) or with a revoked token (401) (T2, T8).

- [x] T1 A token with no refresh token is served and never refreshed   [routine]   [Sonnet · high]
  Files: internal/gateway/refresh.go (new vars; tokenManager.get; Manager.Renew), refresh_test.go
  Change: add `var ErrNoRefreshToken = errors.New("this login has no refresh token, so it cannot be renewed: only a new one replaces it")`
  and `var ErrTokenRefused = errors.New("Anthropic refused the token")`. In get(), after the existing reload block and
  before calling refresh(): if `m.cred.RefreshToken == ""` return the access token when it is non-empty and
  `now < ExpiresAt`, else `ErrNoRefreshToken`; no network call. In Renew(), after the existing reload block and before
  refresh(): if `m.cred.RefreshToken == ""` return `fmt.Errorf("%w: a one-year token cannot be renewed", ErrTokenRefused)`.
  Nothing else changes; a credential with a refresh token takes exactly today's path.
  Test first (each counts hits on an httptest token endpoint via testTokenEndpoint; hits must be 0):
  TestYearlyTokenIsServedWithoutTheTokenService (NewManager("sk-ant-oat01-x","",now+365d,onRefresh): Token == "sk-ant-oat01-x", onRefresh never called);
  TestYearlyTokenPastItsYearSaysItEnded (ExpiresAt in the past: errors.Is(err, ErrNoRefreshToken));
  TestYearlyTokenRefusedOnRenewIsNotRefreshed (Renew(ctx, same token): errors.Is(err, ErrTokenRefused));
  TestYearlyTokenStoredIsAdoptedOnRenew (four-week manager at-1/rt-1/+8h, Reload returns the yearly credential: Renew(ctx,"at-1") == the yearly token).
  Check: `go test -count=1 ./internal/gateway/` -> ok (all old tests still pass unchanged)

- [x] T2 Probe: one 1-token request that reads the week and the organization   [routine]   [Sonnet · high]
  Files: internal/gateway/probe.go (new), probe_test.go (new)
  Change: `const ProbeModel = "claude-haiku-5-5"`; `type ProbeResult struct { Status int; Windows Windows; HasWindows bool; OrganizationID string }`;
  `func Probe(ctx context.Context, httpc *http.Client, token string) (ProbeResult, error)` (nil httpc = a 30 s client using
  upstreamTransport). POST `https://api.anthropic.com/v1/messages` (`http://`+testTargetHost when set), headers
  Authorization `Bearer <token>`, anthropic-version 2023-06-01 (anthropicVersion), anthropic-beta oauth-2025-04-20 (oauthBeta),
  content-type application/json; body `{"model":"claude-haiku-5-5","max_tokens":1,"system":"You are Claude Code, Anthropic's official CLI for Claude.","messages":[{"role":"user","content":"hi"}]}`.
  Fill Status, OrganizationID from `anthropic-organization-id`, Windows/HasWindows from parseWindows(resp.Header) whatever the status.
  Errors: 401 or 403 -> `fmt.Errorf("%w (HTTP %d)", ErrTokenRefused, status)`; other non-2xx with no windows -> `fmt.Errorf("the probe got HTTP %d", status)`;
  2xx, or any status that carried windows (429 at the limit) -> nil. Read at most 64 KiB of body, close it. No error text ever contains the token.
  Test first: TestProbeReadsTheWeekAndTheOrganization (fake asserts path, the three headers, model, max_tokens 1, system prefix;
  replies 200 with 7d-utilization "0.03", 7d-reset "1797800400", organization id "org-1": SevenD 0.03, reset unix 1797800400, OrganizationID "org-1");
  TestProbeAtTheWeeklyLimitStillReadsTheWeek (429 + utilization "1.0": err nil, HasWindows, SevenD 1.0);
  TestProbeRefusedTokenIsErrTokenRefused (401 and 403); TestProbeErrorNeverCarriesTheToken (500: err does not contain the token).
  Check: `go test -count=1 -run Probe -v ./internal/gateway/` -> 4 PASS

- [x] T3 The stored one-year credential and its kind   [routine]   [Sonnet · high]
  Files: panel/yearly.go (new), panel/yearly_test.go (new)
  Change: `const LoginKindYearly = "yearly"`; `const yearlyLifetime = 365 * 24 * time.Hour`;
  `func YearlyCredential(token, organizationID string, now time.Time) []byte` = JSON
  `{"claudeAiOauth":{"accessToken":token,"expiresAt":E,"refreshTokenExpiresAt":E,"scopes":["user:inference"]},"clawdhYearly":{"organizationId":organizationID,"createdAt":now ms}}`
  with E = now+yearlyLifetime in unix ms and no refreshToken key (so the gateway's parseCredential gives an empty refresh token
  and a one-year expiry, storeCredential never lets a four-week rotation overwrite it, and loginEndOf reads its end unchanged);
  `func LoginKind(raw []byte) string` ("yearly" when a top-level "clawdhYearly" object exists, else "");
  `func yearlyOrganization(raw []byte) string`; `func (s *Server) loginKind(a Account) string` (open, LoginKind; "" on any failure).
  Test first: TestYearlyCredentialShape (LoginKind == "yearly", loginEndOf == now+365d, yearlyOrganization == org, LoginKind of a four-week blob == "").
  Check: `go test -count=1 -run Yearly ./panel/` -> ok

- [x] T4 POST /api/v1/accounts/yearly: put a one-year token on an existing account   [routine]   [Sonnet · high]
  Files: panel/yearly.go, panel/server.go (route next to "POST /api/v1/accounts": `mux.HandleFunc("POST /api/v1/accounts/yearly", s.device(s.handleAttachYearly))`), panel/yearly_test.go
  Change: `var probeToken = func(ctx context.Context, token string) (gateway.ProbeResult, error) { return gateway.Probe(ctx, nil, token) }` (tests replace it);
  `func (s *Server) handleAttachYearly(w http.ResponseWriter, r *http.Request, dev Device)`, body `{name,email,token,organizationId}`.
  As in handleContribute: `now := s.now()`, `who := d.personName(dev.PersonID)`, device name = `dev.Name`, name = trimmed name, else trimmed email. Each probe gets its own 15 s context. In order:
  token must start "sk-ant-oat01-", be at least 40 chars, no whitespace, else 400 "That is not a one-year token.";
  account = d.accountByLogin(email, name) on s.store.Load(), none -> 404 "There is no account <name> on the panel to put it on. Add it to the panel first.";
  probe the token: ErrTokenRefused -> 400 "Anthropic did not accept that token. Make it again from the account card."; other error -> 502 "That token could not be checked with Anthropic: <err>";
  empty OrganizationID -> 502 "Anthropic's reply did not say which account that token belongs to, so it was not used.";
  the account's organization, first that is non-empty: (a) yearlyOrganization of the stored credential; (b) when the stored credential is four-week and its
  claudeAiOauth.expiresAt (unix ms) is after now + 1 minute, probeToken with its claudeAiOauth.accessToken and take OrganizationID (any error: skip to c);
  (c) the request's organizationId (the org of the enrolling machine's own copy of the account; allowed by ruling). (a) or (b), when found, wins over (c).
  None -> 400 "This machine cannot tell which Claude account <name> belongs to, so the token cannot be checked. Choose Reconnect on its card once, then try again.";
  mismatch -> in s.store.Mutate only d.Log(now, who, "refused a one-year sign-in for <name> from <dev.Name>: it belongs to a different Claude account"), then
  409 "That token belongs to a different Claude account than <name>. In the browser, sign in to <account email, else name> and make the token again.";
  match -> in s.store.Mutate re-find the account by ID, Credential = Seal(YearlyCredential(token, org, now)), d.Log(now, who, "put a one-year sign-in on <name> from <dev.Name>"),
  200 `{"accountId","name","loginEndsAt":now+365d,"loginKind":"yearly"}`. Shares, AddedBy, email and plan are left as they are.
  Test first (panel harness: newHarness, setUp, join, do; probeToken replaced per test, restored in t.Cleanup; the fake returns an org per token and counts calls):
  TestYearlyTokenGoesOnTheMatchingAccount (four-week account added via /api/v1/accounts with expiresAt +8 h, its access token probes "org-1", attach token "org-1": 200, loginKind yearly, LoginKind of the stored credential "yearly", shares unchanged, the activity line present);
  TestYearlyTokenForAnotherAccountIsRefused (token "org-2", stored login "org-1": 409, stored credential unchanged, refusal line logged);
  TestYearlyTokenCheckedAgainstTheLiveFourWeekLogin (stored access token probes "org-1", request organizationId "org-9", token "org-1": 200);
  TestYearlyTokenFirstSignInUsesTheMachinesOrganizationWhenTheFourWeekLoginIsDead (stored four-week expiresAt 1 hour in the past, so probeToken is called only for the new token:
  organizationId "org-1" + token "org-1" -> 200; organizationId "org-9" -> 409; organizationId "" -> 400 with "Choose Reconnect on its card once");
  TestYearlyTokenRefusedByAnthropic (ErrTokenRefused: 400); TestYearlyTokenForAnUnknownAccount (404).
  Check: `go test -count=1 -run Yearly -v ./panel/` -> all PASS

- [x] T5 Both kinds on the panel: switch back, say which kind, right wording   [routine]   [Sonnet · high]
  Files: panel/handlers.go (handleContribute refresh branch; accountView), panel/loginend.go, panel/notices.go (ShareWindow fill at :215), panel/client.go (ShareWindow), panel/yearly_test.go
  Change: handleContribute: when the held credential's kind is yearly, skip the not-newer guard; instead refuse only an incoming credential whose
  loginEndOf is known and not after now: 409 "That sign-in has already ended, so it cannot replace <name>'s one-year sign-in. Sign in to the account again on this machine first, then add it.";
  log "replaced the one-year sign-in on <name> with a four-week one from <device>" instead of the refreshed line. A held four-week credential keeps today's code exactly.
  Add `LoginKind string \`json:"loginKind,omitempty"\`` to accountView (set in applyLoginEnds for every shown account) and to ShareWindow (set at notices.go:215 via s.loginKind).
  `func yearlyLoginEndWarning(left time.Duration) string`: same spans as loginEndWarning with fix "A one-year sign-in ends a year after it is made: make a new one from the account's card on a clawdh page.";
  applyLoginEnds uses it for yearly accounts; loginEndNotices ends a yearly body with " — make a new one-year sign-in for it from a clawdh page". loginEndWarning and its tests stay as they are.
  Test first: TestYearlyAccountTakesAFourWeekSignInBack (attach yearly, then contribute a four-week credential ending in 20 days: 200 refreshed, LoginKind ""; an ended one: 409 with the message);
  TestYearlyKindRidesOnTheCheckIn (check-in windows and /api/panel accounts carry loginKind "yearly"); TestYearlyLoginEndWarningSaysHowToRenew.
  Check: `go test -count=1 ./panel/` -> ok (TestRefreshingTheLoginNeedsANewerSignIn unchanged and passing)

- [x] T6 Client.AttachYearly   [routine]   [Sonnet · high]
  Files: panel/client.go (next to Contribute), panel/yearly_test.go
  Change: Contributed gains `LoginKind string \`json:"loginKind,omitempty"\``;
  `func (c *Client) AttachYearly(ctx context.Context, name, email, token, organizationID string) (Contributed, error)` posts
  `{"name","email","token","organizationId"}` to Server+"/api/v1/accounts/yearly" with post(); errUnauthorized -> ErrNotEnrolled; out.Error -> errors.New(out.Error), as Contribute does.
  Test first: TestYearlyAttachThroughTheClient (harness server, enrolled client: Contributed.LoginKind "yearly"; a 409 comes back as the panel's own message).
  Check: `go test -count=1 -run Yearly ./panel/` -> ok

- [x] T7 The gateway picks up a one-year token at once, and leaves four-week rotation alone   [hard]   [Opus · high]
  Files: cmd/clawdh-server/db.go (dbUpstream fields, newUpstream, managerFor, forget), cmd/clawdh-server/yearly_test.go (new)
  Change: fields `managerSeen map[string]string` (sealed credential the cached manager was last checked against) and `managerYearly map[string]bool`.
  managerFor: with a cached manager, if managerSeen[id] == string(acct.Credential) return it (today's fast path); otherwise set managerSeen[id], open
  the stored credential, and keep the cached manager unless panel.LoginKind(raw) == yearly or managerYearly[id]; in those two cases build a new manager
  from the stored credential (same NewManager/Reload code as now). On every build record managerSeen and managerYearly. forget() deletes all three entries.
  Two four-week credentials therefore keep the cached manager exactly as today, and only a decrypt happens once per stored change.
  Test first (helpers in db_test.go: newTestUpstream returns u, the fakeBackend b, the fakeDB and the secret s; to change what is stored, marshal a new panel.Data
  with the same share sh1/testMemberKey and do `b.set(func(b *fakeBackend) { b.raw, b.ver = raw, b.ver+1 })` then `ageState(u, 5*time.Second)`, exactly as
  TestAShareGrantedMomentsAgoResolvesOnItsFirstRequest does; if Resolve on a known key does not re-read, call `u.freshRead()` once before it; seal a yearly credential with `s.Seal(panel.YearlyCredential(...))`):
  TestYearlyTokenTakesOverFromACachedFourWeekLogin (Resolve(testMemberKey) gives at-1; store the yearly credential "sk-ant-oat01-y"/"org-1"; Resolve gives "sk-ant-oat01-y";
  then u.storeCredential("acct1", gateway.Credential{at-2, rt-2, now+8h}) and the stored credential's panel.LoginKind is still "yearly");
  TestYearlySupportLeavesARotatedFourWeekLoginsManagerAlone (store sealedLogin(at-2, rt-2, +9h): Resolve still gives at-1 and u.managers["acct1"] is the same pointer as before);
  TestYearlySwitchBackToAFourWeekLoginTakesOver (yearly stored and served, then sealedLogin(at-3, rt-3, +8h) stored: Resolve gives at-3);
  TestYearlyNewerOneYearTokenReplacesTheServedOne (the token manager alone never adopts a stored token with no refresh token, so this is managerFor's job:
  store y1 = s.Seal(panel.YearlyCredential("sk-ant-oat01-y1","org-1", now.Add(-365*24*time.Hour + 5*time.Minute))), i.e. in its last 10 minutes; Resolve gives y1;
  then store y2 = YearlyCredential("sk-ant-oat01-y2","org-1", now); Resolve gives "sk-ant-oat01-y2", u.managers["acct1"] is a new pointer, and after u.flush() fakeDB.notes has no entry for acct1).
  Check: `go test -count=1 ./cmd/clawdh-server/` -> ok (every existing db_test still passes)

- [x] T8 The poller probes a one-year account when idle, never the usage endpoint   [hard]   [Opus · high]
  Files: cmd/clawdh-server/usagepoll.go (pollUsageOnce; new probeYearly), db.go (RecordWindows, markEnded, new helpers, newUpstream), dbwriter.go (notes, loginNote), db_test.go (fakeDB.RecordWindows records its calls), yearly_test.go;
  internal/gateway/gateway.go (loginMessage at :300 and two new message constants beside expiredMessage), internal/gateway/gateway_test.go,
  internal/gateway/probe.go (the status switch at :58 and the body read at :54), internal/gateway/probe_test.go (U1 is merged, so U3 owns these now)
  Change: dbUpstream fields `probe func(ctx context.Context, token string) (gateway.ProbeResult, error)` (newUpstream default: gateway.Probe(ctx, nil, token)),
  `readMu sync.Mutex`, `lastReading map[string]time.Time`, `probed map[string]bool`. RecordWindows also notes lastReading[id] = now (under readMu, not u.mu).
  `func (u *dbUpstream) isYearly(acct panel.Account) bool`; `func (u *dbUpstream) readingDue(accountID string, now time.Time) bool` = !probed[id] || now-lastReading[id] >= usagePollEvery;
  `func (u *dbUpstream) markEndedWith(acct panel.Account, err error, note string)` (today's markEnded body with the note given; markEnded calls it with expiredNote).
  `func probeYearly(ctx context.Context, u *dbUpstream, acct panel.Account) error`: not due -> nil; managerFor + Token; u.probe; on success with windows:
  u.RecordWindowsAndModels(acct.ID, res.Windows, []panel.ModelWindow{}) (empty, not nil: clears the four-week era's per-model bars), set probed and lastReading;
  success without windows -> error "the probe reply carried no weekly reading". The probe is never metered (it does not pass the proxy).
  pollUsageOnce: right after the HasLogin/knownEnded skip, `if u.isYearly(acct) { ... ; continue }`: ErrTokenRefused -> markEndedWith(acct, err, yearlyRefusedNote);
  ErrNoRefreshToken -> markEndedWith(acct, err, yearlyEndedNote); other -> log "usage: probing <name>: <err>". The four-week path below is untouched.
  dbwriter.go: `yearlyRefusedNote = "Anthropic refused this account's one-year token — it may have been revoked; make a new one-year sign-in for it from a clawdh page"`,
  `yearlyEndedNote = "this account's one-year token reached the end of its year — make a new one-year sign-in for it from a clawdh page"`; loginNote checks ErrTokenRefused then ErrNoRefreshToken before its current two cases.
  What members are told (internal/gateway/gateway.go; used at :146 after a failed Renew and at :260 after a failed Resolve): add
  `const yearlyEndedMessage = "This account's one-year sign-in has reached the end of its year. Whoever looks after the account needs to make a new one-year sign-in for it from the account's card on a clawdh page."` and
  `const yearlyRefusedMessage = "Anthropic refused this account's one-year sign-in — it may have been revoked. Whoever looks after the account needs to make a new one-year sign-in for it from the account's card on a clawdh page."`;
  loginMessage returns yearlyRefusedMessage when errors.Is(err, ErrTokenRefused), else yearlyEndedMessage when errors.Is(err, ErrNoRefreshToken), else exactly today's two cases.
  Only Anthropic's own refusal counts as "refused" (probe.go): Probe reads the body (still at most 64 KiB) and decodes
  `struct{ Type string `json:"type"`; Error struct{ Type string `json:"type"` } `json:"error"` }`; it returns ErrTokenRefused only for
  status 401 with Type "error" and Error.Type "authentication_error", or status 403 with Type "error" and Error.Type "permission_error"
  (wrapped as `fmt.Errorf("%w (HTTP %d %s)", ErrTokenRefused, status, errorType)`). Every other non-2xx reply (an HTML or empty 401/403 from an edge or Cloudflare,
  any other error type, a body that is not JSON) without windows is the transient `fmt.Errorf("the probe got HTTP %d", status)`; with windows it stays nil as now.
  A transient error is only logged by the poller: no note, not knownEnded, no lastReading/probed change, so the next round probes again; members are served as before.
  Error text never includes the body or the token.
  Test first (usage client = usage.Client{Endpoint: a server that fails the test if hit}):
  TestYearlyAccountIsProbedOnlyWhenIdle (round 1 probes once and writes models len 0 not nil; a traffic RecordWindows then a round: no probe; lastReading set 5 min back: probes again);
  TestYearlyAccountNeverAsksTheUsageEndpoint; TestYearlyRevokedTokenIsNotedAndNotProbedAgain (probe returns ErrTokenRefused: note == yearlyRefusedNote, knownEnded, next round no probe);
  TestYearlyRenewFailureNoteIsNotACollision (loginNote(ErrTokenRefused-wrapped) == yearlyRefusedNote; a RefreshError still maps as before);
  internal/gateway/gateway_test.go TestYearlyMemberMessageNamesTheOneYearSignIn, built like TestGatewayNamesAnExpiredLogin (:429, failingUpstream, 502 body checked):
  fmt.Errorf("refreshing the shared login for Darryl: %w", ErrNoRefreshToken) -> yearlyEndedMessage; fmt.Errorf("%w: a one-year token cannot be renewed", ErrTokenRefused) -> yearlyRefusedMessage;
  neither body contains "another machine". TestGatewayNamesAnExpiredLogin stays unchanged and passing.
  internal/gateway/probe_test.go: TestProbeRefusedTokenIsErrTokenRefused keeps its assertion, but its fake now answers as Anthropic does, with content-type application/json:
  401 `{"type":"error","error":{"type":"authentication_error","message":"invalid token"}}` and 403 `{"type":"error","error":{"type":"permission_error","message":"not allowed"}}`
  (the rule was narrowed by ruling; nothing is loosened). New TestProbeEdgeReplyIsNotARefusal, table, each must return an error that is NOT ErrTokenRefused:
  403 text/html `<html><body><h1>403 Forbidden</h1>cloudflare</body></html>`; 401 with an empty body; 403 JSON with error.type "rate_limit_error"; 401 `{"type":"error","error":{"type":"permission_error"}}` (type/status mismatch).
  cmd/clawdh-server/yearly_test.go: TestYearlyEdge403KeepsTheAccountWatched: u.probe = gateway.Probe with an *http.Client whose Transport is a small RoundTripper that sends every
  request to an httptest server answering the HTML 403 above; two pollUsageOnce rounds: the fake is hit twice, after u.flush() fakeDB.notes has no entry for acct1,
  u.knownEnded(acct) is false, and Resolve(testMemberKey) still gives the stored one-year token.
  Check: `go test -count=1 ./cmd/clawdh-server/ ./internal/gateway/` -> ok, ok

- [x] T9 Real-token proof through the gateway code   [routine]   [Opus · high]
  Files: cmd/clawdh-server/yearly_real_test.go (new)
  Change: TestRealYearlyTokenThroughTheGateway, skipped unless CLAWDH_REAL_YEARLY_TOKEN_FILE is set. Reads the token (never logs it or anything containing it);
  builds a test upstream whose account holds panel.YearlyCredential(token, "", now) with a real u.probe; probeYearly records a window (SevenD in 0..1) and
  the probe's OrganizationID is non-empty and equals CLAWDH_REAL_YEARLY_ORG when set; then serves gateway.New wired as main.go wires it on httptest and sends one
  member request (Bearer testMemberKey; model claude-haiku-5-5, max_tokens 1, the system line) -> 200 and a window recorded from the traffic; the stored credential bytes are unchanged (nothing was refreshed).
  Test first: it is the test; without the env var it reports SKIP.
  Check: `go test -count=1 -run TestRealYearlyToken -v ./cmd/clawdh-server/` -> SKIP here; the coordinator runs acceptance check 3.

- [x] T10 Drive `claude setup-token` and capture the token   [routine]   [Sonnet · high]
  Files: internal/ptyauth/setuptoken.go (new), internal/ptyauth/session.go (Event, Session, SubmitCode), internal/ptyauth/setuptoken_test.go (new), internal/ptyauth/realclaude_test.go,
  and the fake at the REPO ROOT: testdata/fakeclaude/main.go (the one session_test.go's buildFakeClaude builds from `../../testdata/fakeclaude`).
  Change: Event gains `Token string \`json:"-"\`` and `EndsAt string \`json:"endsAt,omitempty"\``; `const EventToken EventType = "token"`; Config gains `TempParent string`;
  Session gains `splitEnter bool`: SubmitCode then writes the code, waits 300 ms, writes "\r" (the measured driver did this); false keeps today's single write.
  `func StartSetupToken(ctx context.Context, cfg Config) (*Session, error)`: binary = cfg.ClaudeBinary (default "claude", as Start), args via
  `claudebin.Invocation(binary, []string{"setup-token"})`, ptyio.Start in cfg.WorkingDir (default homeDir()); a fresh dir from os.MkdirTemp(cfg.TempParent, "clawdh-setup-token-");
  env = accounts.EnvForConfigDir(tmp) + cfg.Env with every CLAUDE_CODE_OAUTH_TOKEN, CLAUDECODE, CLAUDE_CODE_ENTRYPOINT, BROWSER and ANTHROPIC_* entry dropped,
  then BROWSER=/usr/bin/true unless runtime.GOOS == "windows"; timeout default 10 min; splitEnter true. ConfigDir, Prober and PollInterval are not used.
  Its run loop (`func (s *Session) runSetupToken(ctx context.Context, tmp string)`) closes the events channel and the pty in defers like run(), and its last defer is
  os.RemoveAll(tmp), so the dir is gone once Events() is closed (Close() cancels ctx and closes the pty, which ends the loop). Same pumpScreen and emit as run().
  On each screen text: first match of `https://[^\s"'<>]*/oauth/authorize\?[^\s"'<>]+` -> EventURL; when the text matches `sk-ant-oat01-[A-Za-z0-9_-]{20,}` AND contains
  "Store this token securely" -> EventToken{Token: that match}, return. When the screen stream closes (claude exited): if the last text received matched the token pattern,
  EventToken with that match (claude flushes before exiting; a cut token would be refused by the panel's probe anyway), else EventFailed
  "claude setup-token ended without making a token: <last non-empty line of the last text, max 200 chars>". ctx done -> EventTimeout "timed out waiting for the one-year sign-in". Never log screen text.
  fakeclaude: a new `case hasArgs(args, "setup-token")` in main's switch calling `setupToken(configDir)`: exit 3 with "fakeclaude: a token leaked into setup-token's environment" if
  CLAUDE_CODE_OAUTH_TOKEN or ANTHROPIC_AUTH_TOKEN is set; write <CLAUDE_CONFIG_DIR>/.setup-token-ran; print
  `https://claude.com/cai/oauth/authorize?code=true&client_id=9d1c250a-e61b-44d9-88ed-5944d1962f5e&response_type=code&redirect_uri=https%3A%2F%2Fplatform.claude.com%2Foauth%2Fcode%2Fcallback&scope=user%3Ainference&code_challenge=fake&code_challenge_method=S256&state=fakestate`
  and "Paste code here if prompted > "; FAKECLAUDE_NEVER_COMPLETE blocks (select{}); read a line from stdin; no "#" -> print "OAuth error: Invalid code", exit 1; else print
  "✓ Long-lived authentication token created successfully!", "Your OAuth token (valid for 1 year): <T>", "", "Store this token securely. You won't be able to see it again.";
  with FAKECLAUDE_SLOW_TOKEN set it prints the first 40 chars of T, sleeps 700 ms, then the rest and the lines after; then sleep 200 ms, exit 0.
  T = "sk-ant-oat01-FAKE" + "a1B2c3D4e5" repeated 9 times + "-_x" (110 chars; tests repeat this constant).
  Test first (buildFakeClaude from session_test.go; TempParent = t.TempDir(); wait for Events() to close before checking dirs):
  TestSetupTokenCapturesTheTokenAfterTheCode (URL event carries "scope=user%3Ainference"; SubmitCode("abc#state"); EventToken.Token == T; TempParent has no entries afterwards;
  t.Setenv("CLAUDE_CODE_OAUTH_TOKEN","leak") does not reach the fake, so it does not exit 3);
  TestSetupTokenWaitsForTheWholeToken (FAKECLAUDE_SLOW_TOKEN: Token == T, not the 40-char prefix); TestSetupTokenBadCodeFails (EventFailed mentions "Invalid code"; no EventToken);
  TestSetupTokenEventNeverMarshalsTheToken (json.Marshal(Event{Type: EventToken, Token: T}) has no "sk-ant").
  realclaude_test.go: TestRealSetupTokenShowsTheAuthorizeLink (CLAWDH_REAL_CLAUDE set, binary from CLAWDH_CLAUDE_BIN or "claude": URL with "oauth/authorize" and "scope=user%3Ainference" within 60 s, then Close) and
  TestRealSetupTokenCapturesTheToken (CLAWDH_REAL_SETUP_TOKEN_CODE_FILE set: logs the URL, polls the file up to 10 min, submits its trimmed content, writes the token to CLAWDH_REAL_SETUP_TOKEN_OUT with mode 600, logs only its length).
  Check: `go test -count=1 -run SetupToken -v ./internal/ptyauth/` -> 4 PASS, 2 SKIP; `go test -count=1 ./internal/ptyauth/` -> ok.

- [x] T11 The account's organization, read locally   [routine]   [Sonnet · high]
  Files: internal/accounts/discover.go (next to identityFor), internal/accounts/organization_test.go (new)
  Change: `func OrganizationOf(configDir string) (organizationID, email string)` - same identityDir rule as identityFor ("" = home), ReadOAuthAccount,
  oauthAccount.organizationUuid and emailAddress; "" when missing. Needs no credential.
  Test first: TestOrganizationOfReadsTheAccountsOwnFile (dir with .claude.json oauthAccount {organizationUuid "org-1", emailAddress "a@x"}: ("org-1","a@x"); no file: ("","")).
  Check: `go test -count=1 -run OrganizationOf ./internal/accounts/` -> ok

- [x] T12 Local endpoints that run the flow   [routine]   [Sonnet · high]
  Files: internal/httpserver/handlers_yearly.go (new), handlers_yearly_test.go (new), router.go (four routes after the login ones), server.go (`yearly map[string]*loginBroadcast`, initialised beside logins), handlers_login.go (stopAllLogins at :220 also stops these)
  Change: `POST /api/accounts/{id}/yearly` handleStartYearly: account by id (404); s.panelClient() error -> 400 with its message; OrganizationOf(account.ConfigDir), empty org ->
  400 "clawdh cannot tell which Claude account this is: it has never been signed in on this machine. Choose Reconnect once, then try again."; a running one -> 202;
  ptyauth.StartSetupToken(ClaudeBinary s.claudeBinary, Timeout 10 min) -> 202. A relay goroutine passes every event to newLoginBroadcast(session).run except EventToken:
  on it, client.AttachYearly(45 s, name = account.Name, email and org from OrganizationOf, the token), then client.CheckIn; publishes `{type:"attached", endsAt: RFC 3339 of LoginEndsAt}` or
  `{type:"failed", message: the panel's error}`. The token is never published, logged or stored.
  `GET .../yearly/events` (SSE, same as handleLoginEvents), `POST .../yearly/code` {code} (submitCode), `POST .../yearly/cancel`. Retention after finish as for logins.
  Test first (fakeclaude via the existing test helpers; fake panel on httptest recording the body; panel client file written as handlers_panel_test.go does):
  TestYearlySignInPutsTheTokenOnThePanelWithoutShowingIt (url event, code "abc#state", attached with endsAt; panel got T, organizationId "org-1", email, name; no "sk-ant-oat01" anywhere in the SSE text; no .setup-token-ran in the account dir);
  TestYearlySignInRefusedByThePanelSaysWhy (409 message arrives as failed); TestYearlySignInNeedsAnEnrolledPanel (400, claude not started); TestYearlySignInNeedsTheAccountsOrganization (400).
  Check: `go test -count=1 -run Yearly -v ./internal/httpserver/` -> 4 PASS

- [x] T13 The local page: "One-year sign-in" on each account card   [routine]   [Sonnet · high]
  Files: internal/httpserver/webui/static/index.html (new `<dialog id="yearly-dialog">`, built like `<dialog id="share-dialog">` at :289 with the same classes, so style.css needs no change), app.js (buildCardMenu :262, wireMenu :322, new functions), test/browser/ui.spec.js
  Change: a menu item `yearly-btn` "One-year sign-in…" after Reconnect on every card that has a local account (not on share-only cards). Not enrolled -> the same alert as openShareDialog.
  Dialog ids: yearly-title, yearly-note, yearly-link (a, target _blank), yearly-copy, yearly-form, yearly-code, yearly-go, yearly-status, yearly-err, yearly-cancel.
  Title "Give <name> a one-year sign-in". Note: "1. Open the link in the browser profile that is signed in to <email or name>, and approve. 2. Claude then shows a code: paste it below.
  clawdh keeps the token it makes itself (you never see it) and puts it on the panel in place of this account's four-week sign-in. The account, the people using it and its history stay as they are, and nothing changes in how anyone runs it, in a terminal or an editor."
  Functions openYearlyDialog(account), startYearly(account) (POST /api/accounts/{id}/yearly, then EventSource on .../yearly/events), handleYearlyEvent(ev), submitYearlyCode() (POST .../yearly/code {code}), cancelYearly() (POST .../yearly/cancel).
  Status: "Starting…" -> after url "Waiting for the code…" -> after submit "Checking the token with Anthropic…" -> attached "<name> now runs on a one-year sign-in. It ends <endMoment(endsAt)>." then refreshPanel() and refreshAccounts(); failed/timeout -> yearly-err. Cancel posts cancel and closes.
  Test first: ui.spec.js test "gives an account a one-year sign-in without ever showing the token". The harness in beforeAll already runs `clawdh serve` with HOME=<workDir>/home and
  CLAWDH_CLAUDE_BIN = the fake built from ./testdata/fakeclaude (so `setup-token` is the T10 fake). In the test: start a fake panel with node http on a free port that answers
  POST /api/v1/accounts/yearly (records the JSON body; replies 200 {"accountId":"a1","name":<name>,"loginEndsAt":<now+365 d ISO>,"loginKind":"yearly"}), POST /api/v1/checkin (replies `{}`), anything else 404;
  write <workDir>/home/.clawdh/panel-client.json = {"server":<fake URL>,"deviceId":"dev-1","token":"tok-1"}; create the account with POST <baseURL>/api/accounts as the page does, take its configDir
  from GET /api/accounts, write <configDir>/.claude.json = {"oauthAccount":{"emailAddress":"yearly@example.com","organizationUuid":"org-1"}}; open the page, the card menu, "One-year sign-in…";
  the link's href contains "oauth/authorize"; fill "abc#state", submit; expect "now runs on a one-year sign-in" and "PKT"; the fake panel got token T (T10's constant) and organizationId "org-1";
  `page.content()` never contains "sk-ant-oat01". In a finally: delete panel-client.json and the account, close the fake panel, so later tests see an unenrolled machine.
  Check: `cd test/browser && npx playwright test ui.spec.js -g "one-year"` -> passed (chromium, webkit); the whole ui.spec.js still passes.

- [x] T14 The local page names the kind and does not block switching back   [routine]   [Sonnet · high]
  Files: internal/httpserver/webui/static/app.js (openShareDialog, showLoginEnd), test/browser/ui.spec.js
  Change: openShareDialog: when `there.window.loginKind === "yearly"`, not blocked, comparison "\n\nThe panel holds a one-year sign-in for this account (it ends <endMoment(panelEnd)>). Handing up this four-week sign-in replaces it.";
  four-week accounts keep today's text. showLoginEnd: when the share's window loginKind is "yearly", the head reads "One-year sign-in ends <at> · in <span>" / "One-year sign-in ended <at> · <span> ago",
  and the fix reads "Choose One-year sign-in on this card to make a new one." (canFix) or "Whoever added it needs to make a new one-year sign-in for it."
  Test first: ui.spec.js "a one-year account can take a four-week sign-in back": the fake panel's check-in lends the account with window {loginEndsAt +300 days, loginKind "yearly"}; the card line starts "One-year sign-in ends";
  Refresh on the panel is enabled and its note says "one-year sign-in".
  Check: `cd test/browser && npx playwright test ui.spec.js -g "one-year"` -> passed

- [x] T15 Both usage lists: each person's bar split by model; rebuild the bundle (one step, T16 folded in)   [routine]   [Sonnet · high]
  Files: web/src/format.ts (MODEL_COLORS, MODEL_ORDER, Slice, modelSlices, loginEndLine, comment at :10), web/src/UsageBoard.tsx (new SplitBar and ModelKey; ShareRow; TokenRow; AccountCard; the "Everyone" section; bottom legend; top comment),
  web/src/Tour.tsx (:230 copy), web/src/api.ts (Account.loginKind?: string), web/src/App.tsx (:425), test/browser/panel-board.spec.js (new), panel/webui/index.html and panel/webui/assets/* (rebuilt; old hashed files removed, new added, staged by path)
  Change: format.ts: `export const MODEL_COLORS: Record<string,string> = {"Fable / Mythos":"#DC2626", Opus:"#5B7DB1", Sonnet:"#14B8A6", Haiku:"#8B95A3", Other:"#CBD5E1"}`;
  `export const MODEL_ORDER = ["Fable / Mythos","Opus","Sonnet","Haiku","Other"]`; `export interface Slice { family: string; weighted: number; frac: number }`;
  `export function modelSlices(models: ModelUsage[]): Slice[]` (fold by modelLabel, anything outside the four families -> "Other", drop weighted <= 0, MODEL_ORDER order, frac of the person's total, sums to 1).
  `loginEndLine(iso, kind?)` begins "One-year sign-in ends"/"One-year sign-in ended" when kind === "yearly"; App.tsx:425 passes a.loginKind.
  UsageBoard.tsx: `function SplitBar({ name, slices, width, ofWeekly, value, onPick }: { name: string; slices: Slice[]; width: number; ofWeekly: number | null; value: number; onPick: (title: string) => void })`
  draws the filled part at `width` (0..1) as a flex row (gap-px) of slice divs at width frac, background MODEL_COLORS[family], each with
  title = "<name> · <family> · <pct(ofWeekly*frac)> of this week · <fmtNum(value*frac)> tokens", or "<name> · <family> · <fmtNum(value*frac)> tokens" when ofWeekly is null,
  onClick -> onPick(title); the bar has role="img" and an aria-label listing every slice title. `function ModelKey({ families }: { families: string[] })`: swatch h-2 w-3 rounded-full + label, text-[11.5px] text-faint, flex-wrap gap-x-3, nothing when empty.
  Each row keeps `const [picked, setPicked] = useState<string | null>(null)`; onPick sets it (the same title again clears it); when set, one line under the row (text-[12px] text-faint) shows it.
  ShareRow (Who spent the week): people rows take `slices` instead of `detail`; width = ofWeekly, or when ofWeekly is null p.weighted / the card's largest p.weighted; ofWeekly passed through.
  The "Unknown" row keeps its detail, hatch and today's bar. AccountCard: a ModelKey of the families present among the card's people, directly under the "Who spent the week" header.
  TokenRow (Everyone, across all accounts): people rows take `slices` instead of `detail`; width = value / most (today's basis); ofWeekly always null (no %, as its comment says).
  The "People since removed" row has no byModel: it stays as today (plain SHARE bar, its detail line). A ModelKey of the families present among `ranked` goes directly under the "Everyone, across all accounts" heading.
  Remove the "one person's slice" legend swatch. modelSplit is no longer used: delete it. Comments and Tour copy: window bars green/amber/red = how full; person bars on both usage lists are split by model (red Fable / Mythos, blue Opus, teal Sonnet, grey Haiku).
  Then `cd web && npm run build` and commit panel/webui with the code.
  Test first: panel-board.spec.js serves <repo>/panel/webui with node http (index.html for "/", files by path), routes every request to /api/** to fixtures with page.route
  (/api/status -> {needsSetup:false, signedIn:true, actor:"Test"}; /api/panel -> {accounts:[], people:[], activity:[]}; /api/usage/accounts -> one account "Team", hasReading true, sevenD 0.5,
  weekBasis "history", people Alice weighted 1000 ofWeekly 0.3 byModel opus 600 / fable 300 / sonnet 100, Bob weighted 50 ofWeekly 0.1 byModel haiku 50;
  /api/usage/people -> subjects Alice and Bob with the same byModel, removedPeople 20; any other /api/** -> {}), sets localStorage "clawdh:intro:v1"="1" with addInitScript, clicks the Usage tab.
  Asserts on "Who spent the week": Alice's slices coloured rgb(220, 38, 38), rgb(91, 125, 177), rgb(20, 184, 166) in that order; the Opus title "Alice · Opus · 18% of this week · 600 tokens";
  the key reads Fable / Mythos, Opus, Sonnet, Haiku; no text "Opus 60%"; tapping the Opus slice shows "18% of this week".
  On "Everyone, across all accounts": Alice's Opus title "Alice · Opus · 600 tokens" (no %); the key is present; "People since removed" has no slices; no text "Opus 60%".
  Check: `cd web && npm run build && git diff --exit-code -- ../panel/webui` -> exit 0 after the commit; `cd test/browser && npx playwright test panel-board.spec.js` -> passed (chromium, webkit).

- [ ] T16 Folded into T15 (code, rebuild and check are one step).

## Later
- Per-model weekly bars for a one-year account (the usage-scopes header keys are opaque ids; the usage endpoint refuses the token).
- Adding a brand-new account to the panel with a one-year token (today it must already be on the panel).
- Review F3 (U1): if the token service ever answered a four-week refresh with no refresh_token, the next Renew would say "a one-year token cannot be renewed" and the panel note would call it a revoked one-year token. Hypothetical (the service always rotates it); not handled in this run.
- `clawdh-server diagnose` naming a one-year token as such instead of trying its (missing) refresh token.
- A CLI path (`clawdh panel ...`) for the one-year sign-in; the page is the way in for now.
- Going live: panel deploy, gateway side-by-side handover, client release, then darryl-epstein's token; delete /tmp/clawdh-yt after check 3.

## Fix round 1 (U2)
From logs/review-U2.txt. Tier: the unit's own (Sonnet · high). Files: panel/yearly.go, panel/handlers.go (the wasYearly branch :283-287, the collision warning :109, the contribute entry :212-230), panel/notices.go (:150), panel/client.go (AttachYearly), panel/yearly_test.go. Build order: T5c, T4c, T4a, T4b, T5a, T5b, T6a.

- [x] T5a A one-year token refuses a four-week copy from before it   [routine]   [Sonnet · high]
  Files: panel/yearly.go (mark struct, YearlyCredential, handleAttachYearly's match branch), panel/handlers.go (:283-287), panel/yearly_test.go
  Change: the clawdhYearly mark gains `ReplacedLoginEndsAt int64 \`json:"replacedLoginEndsAt,omitempty"\`` (unix ms).
  `func yearlyCredentialReplacing(token, organizationID string, now, replacedEnd time.Time) []byte` builds what YearlyCredential builds today plus that field (omitted when replacedEnd is zero);
  YearlyCredential(token, organizationID, now) keeps its signature and returns yearlyCredentialReplacing(token, organizationID, now, time.Time{}) (U3's cards call it).
  `func replacedLoginEnd(raw []byte) (time.Time, bool)` reads the field (false when absent or <= 0).
  handleAttachYearly, inside the Mutate after re-finding the account: open its stored credential; replacedEnd = replacedLoginEnd(stored) when the stored kind is yearly (a re-attach carries it over),
  else loginEndOf(stored) (the four-week sign-in being replaced); zero when neither has one. Seal yearlyCredentialReplacing(token, org, now, replacedEnd).
  handleContribute wasYearly branch, for an incoming credential whose loginEndOf is known: not after now -> today's 409 "already ended" message, unchanged;
  else, when the held credential has a replacedLoginEnd and the incoming end is not after it -> 409
  "That is a copy of the four-week sign-in " + a.Name + " had before its one-year sign-in, and it stopped working when the one-year sign-in replaced it. Sign in to the account again on this machine first, then add it."
  Otherwise accepted as now. An incoming credential with no date is accepted, as it is for a four-week account today. The four-week else-branch is untouched.
  Test first (fourWeekAt and h.attach as in the existing tests): TestYearlyRefusesAFourWeekCopyFromBeforeIt (add "Team" with a four-week credential ending h.clock+10 d; attach a one-year token: 200;
  POST /api/v1/accounts with ends +5 d -> 409 containing "before its one-year sign-in"; with ends +10 d -> 409 the same; the stored kind is still "yearly"; with ends +20 d -> 200 refreshed, kind "");
  TestYearlyReattachKeepsTheReplacedLoginEnd (four-week +10 d, attach token A, attach token B: B's stored mark has replacedLoginEndsAt == +10 d; POST ends +5 d -> 409);
  TestYearlyCredentialShape and TestYearlyAccountTakesAFourWeekSignInBack keep passing unchanged.
  Check: `go test -count=1 ./panel/` -> ok

- [x] T6a AttachYearly waits as long as the panel's calls to Anthropic can take   [routine]   [Sonnet · high]
  Files: panel/yearly.go (probeWithin :107-111), panel/client.go (AttachYearly), panel/yearly_test.go
  Change: in yearly.go `var yearlyProbeTimeout = 10 * time.Second`, used by probeWithin in place of the literal and by T4c's scope check; in client.go `var attachYearlyTimeout = 45 * time.Second`.
  (The panel now makes up to three calls to Anthropic per attach, the scope check and two probes; each normally takes 1-3 s.)
  AttachYearly posts with c.HTTP when set, else with `&http.Client{Timeout: attachYearlyTimeout}` (not c.http()'s 20 s). Every other client call keeps 20 s.
  Test first: TestYearlyAttachClientOutwaitsBothProbes: (1) with the real values, attachYearlyTimeout >= 3*yearlyProbeTimeout + 10*time.Second;
  (2) wiring, with a live stored four-week login and probeToken sleeping 150 ms per call (so two probes take about 300 ms): attachYearlyTimeout = 200 ms -> AttachYearly returns an error
  (proves this var, not the 20 s default, governs; do not assert what the panel stored, that races the handler); attachYearlyTimeout = 2 s -> Contributed.LoginKind "yearly".
  Restore both vars in t.Cleanup. The client must have HTTP nil.
  Check: `go test -count=1 -run Yearly -v ./panel/` -> all PASS

- [x] T4a A live four-week login that cannot be checked right now is not overruled by the machine   [routine]   [Sonnet · high]
  Files: panel/yearly.go (handleAttachYearly, the "which Claude account" block at :193-212), panel/yearly_test.go
  Change: when the stored credential is four-week and fourWeekAccessToken reports it live, probe its access token and:
  success with a non-empty OrganizationID -> want = it; errors.Is(err, gateway.ErrTokenRefused) (Anthropic's own refusal) -> the login is dead, fall through to the machine's organizationId;
  any other error, or success with an empty OrganizationID -> 502 "The account's current sign-in could not be checked with Anthropic just now, so the token was not used. Try again in a minute." and nothing is stored.
  Not live (no access token, or claudeAiOauth.expiresAt not after now + 1 minute: the gateway's 4-minute poller keeps a working login's access token fresh, so a passed expiry means it could not renew it) -> fall through, as now.
  Test first: TestYearlyLiveLoginCheckFailureIsNotOverruledByTheMachine (stored four-week login expiresAt +8 h; probeToken gives "org-1" for the new token and, for the stored access token:
  `errors.New("the probe got HTTP 529")` -> attach with organizationId "org-1" = 502 containing "Try again", stored kind still "", the stored token probed once;
  an empty OrganizationID -> 502; `fmt.Errorf("%w (HTTP 401)", gateway.ErrTokenRefused)` -> organizationId "org-1" = 200 and organizationId "org-9" = 409).
  TestYearlyTokenCheckedAgainstTheLiveFourWeekLogin keeps passing unchanged.
  Check: `go test -count=1 -run Yearly -v ./panel/` -> all PASS

- [x] T4b Attaching the same token again keeps its end date   [routine]   [Sonnet · high]
  Files: panel/yearly.go (the mark, handleAttachYearly's Mutate where T5a reads the stored credential), panel/yearly_test.go
  Change: `func yearlyCreatedAt(raw []byte) (time.Time, bool)` reads clawdhYearly.createdAt (unix ms, false when absent or <= 0). In the Mutate: when the stored credential is yearly and its
  claudeAiOauth.accessToken equals the incoming token, build with created = that createdAt instead of now (end = created + 365 d, so the stored expiresAt and refreshTokenExpiresAt do not move);
  a different token uses now. The reply's loginEndsAt is created + 365 d. The activity line is the same "put a one-year sign-in on ..." line.
  Test first: TestYearlyReattachingTheSameTokenKeepsItsEnd (attach token T at h.clock: loginEndsAt E = clock + 365 d; h.clock += 30 d; attach T again: 200, loginEndsAt == E, stored loginEndOf == E;
  attach a different token U: loginEndsAt == the new clock + 365 d).
  Check: `go test -count=1 -run Yearly -v ./panel/` -> all PASS

- [x] T4c Refuse a normal sign-in token sent as a one-year one   [routine]   [Sonnet · high]
  Files: panel/yearly.go (new tokenScope; handleAttachYearly right after the account lookup, before the first probe), panel/yearly_test.go
  Change: a four-week access token also starts "sk-ant-oat01-", so the shape check alone cannot tell them apart. The one-year token has only the user:inference scope.
  `var profileURL = "https://api.anthropic.com/api/oauth/profile"` (tests point it at httptest); `const (scopeInferenceOnly = "inference-only"; scopeProfile = "profile")`;
  `var tokenScope = func(ctx context.Context, token string) (string, error)` (tests replace it): GET profileURL with Authorization "Bearer <token>", anthropic-beta "oauth-2025-04-20",
  Accept "application/json" (the headers internal/usage/client.go:134-136 sends), an http.Client with Timeout yearlyProbeTimeout, at most 64 KiB of body read. Answer:
  200 -> scopeProfile; 403 whose JSON has type "error", error.type "permission_error" and error.details.error_code "oauth_scope_insufficient" (the measured one-year reply,
  /tmp/clawdh-yt/body_api_oauth_profile) -> scopeInferenceOnly; anything else (other status, other error type, HTML, not JSON, transport error) -> an error "the scope check got HTTP <n>" (never the token or the body).
  The handler: scopeProfile -> 400 "That is a normal sign-in token, not a one-year one. Use One-year sign-in on the account's card to make one."; error -> 502
  "That token could not be checked with Anthropic just now, so it was not used. Try again in a minute."; scopeInferenceOnly -> carry on to the probe as now. Nothing is stored on a refusal.
  (That a four-week token gets 200 is inferred, not measured: /api/oauth/usage needs user:profile and the gateway reads it with four-week tokens every 4 minutes.)
  The existing attach tests set tokenScope to return scopeInferenceOnly (in the shared test helper), so their expectations are unchanged.
  Test first: TestYearlyScopeCheckReadsTheProfileReply (httptest at profileURL: 403 with the measured JSON body -> scopeInferenceOnly; 200 `{}` -> scopeProfile;
  403 text/html "<html>403 Forbidden</html>" -> error; 500 -> error; 403 JSON with error_code "something_else" -> error; the request carried the three headers);
  TestYearlyNormalSignInTokenIsRefused (tokenScope returns scopeProfile: 400 with "normal sign-in token", probeToken never called, stored credential unchanged;
  tokenScope returns an error: 502 with "Try again").
  Check: `go test -count=1 -run Yearly -v ./panel/` -> all PASS

- [x] T5b A broken one-year account says make a new one-year sign-in, never re-add the login   [routine]   [Sonnet · high]
  Files: panel/handlers.go (the RecentCollisions loop at :105-112), panel/notices.go (the collision notice at :148-151), panel/yearly_test.go
  Change: for an account whose s.loginKind is LoginKindYearly (look it up with d.Account(id)): the board warning is
  "Its one-year sign-in stopped working in the last day: Anthropic refused its token, which may have been revoked. Make a new one-year sign-in for it from the account's card on a clawdh page."
  and the member notice body is name + "'s one-year sign-in stopped working — make a new one-year sign-in for it from the account's card on a clawdh page". Notice IDs stay as they are.
  A four-week account keeps today's two strings exactly. Neither yearly text mentions another machine or re-adding the login.
  Test first: TestYearlyBrokenLoginSaysMakeANewOneYearSignIn (newHarnessUsage with fakeUsage reporting a recent collision for a yearly account and for a four-week one:
  GET /api/panel: the yearly account's warning contains "make a new one-year sign-in" and neither "Re-add" nor "another machine"; the four-week one's warning is today's string exactly;
  a member's check-in notice for the yearly account contains "one-year sign-in stopped working" and not "re-add it"; the four-week notice is today's string exactly).
  Check: `go test -count=1 ./panel/` -> ok

- [x] T5c One-year tokens enter only through the checked endpoint   [routine]   [Sonnet · high]
  Files: panel/handlers.go (handleContribute, right after decoding `raw`, before Seal at :226), panel/yearly_test.go
  Change: if LoginKind(raw) == LoginKindYearly -> 400 "A one-year sign-in can only be put on an account with One-year sign-in on the account's card, which checks that it belongs to that account."
  Nothing is sealed, stored, created or logged. Every other credential takes today's path.
  Test first: TestYearlyContributeRefusesAMarkedCredential (credential = base64 of YearlyCredential("sk-ant-oat01-"+40 chars, "org-1", now): for the existing account -> 400, stored credential unchanged;
  for a new name -> 400 and the account list is unchanged; probeToken and tokenScope never called).
  Check: `go test -count=1 ./panel/` -> ok

## Fix round 1 (U3)
From logs/recheck-U3.txt (C1-C6, all TRUE; details in logs/review-U3.txt and logs/review2-U3.txt). One fixer, Opus · high, on unit/001-U3.
Files: cmd/clawdh-server/db.go, cmd/clawdh-server/usagepoll.go, cmd/clawdh-server/yearly_test.go, panel/yearly_test.go (test-only). Build order: T7a, T8a, T8b, T8c, T6b.
"Newest" below means the account as the gateway last read it: `u.data` (read under u.mu; every read lands there before any caller sees it, so it is never older than a caller's snapshot).
Four-week accounts keep today's behaviour except that they too are read from the newest state, which is the same or later.

- [x] T7a Only the newest stored credential builds a manager or gets probed   [hard]   [Opus · high]
  Files: cmd/clawdh-server/db.go (managerFor :447-470; new newest), cmd/clawdh-server/usagepoll.go (pollUsageOnce; new pollOne; probeYearly), cmd/clawdh-server/yearly_test.go
  Change: `func (u *dbUpstream) newest(acct panel.Account) (panel.Account, bool)` returns u.data's copy of the account (false when u.data no longer has it), locking u.mu;
  managerFor, already holding u.mu, starts with `if cur, ok := u.data.Account(acct.ID); ok { acct = *cur }` and then runs today's code, so a caller's older copy can neither rebuild nor build from a replaced credential.
  Move the body of pollUsageOnce's loop into `func pollOne(ctx context.Context, u *dbUpstream, client *usage.Client, acct panel.Account) (stop bool)` (stop = the rate-limited return);
  pollOne starts with `acct, ok := u.newest(acct)` and returns false when !ok; pollUsageOnce loops over its snapshot calling pollOne and returns when it says stop.
  probeYearly: after u.probe returns, take u.newest(acct) again; if the account is gone or its Credential differs from the probed one, drop the result: no RecordWindowsAndModels, no noteProbed, return nil (no mark either).
  Test first (helpers as in T7's tests; `stale` = the account copied out of u.snapshot() before the change):
  TestYearlyStaleRoundDoesNotUndoAOneYearToken (four-week at-1 served; store the one-year "sk-ant-oat01-y" and read it; Resolve gives it; managerFor(stale) returns the same manager pointer and its Token is "sk-ant-oat01-y";
  pollOne(ctx, u, client, stale) leaves Resolve giving "sk-ant-oat01-y");
  TestYearlyStaleRoundDoesNotProbeAFourWeekLogin (one-year stored and served; store sealedLogin(at-4w, rt-4w, +8 h) and read it; pollOne with the stale one-year copy: u.probe is never called and fakeDB has no
  RecordWindows call with a non-nil empty models slice; Resolve gives at-4w; the usage client is pointed at a stub that answers one usage report);
  TestYearlyProbeResultIsDroppedWhenTheLoginChangedMeanwhile (u.probe stores a four-week credential and reads it while it runs, then returns a reading: no RecordWindows call, knownEnded false).
  Check: `go test -count=1 ./cmd/clawdh-server/` -> ok

- [x] T8a Every request in flight when a one-year token is refused gets the one-year message   [routine]   [Opus · high]
  Files: cmd/clawdh-server/db.go (Renew :285-304), cmd/clawdh-server/yearly_test.go
  Change: in Renew, when there is no cached manager (a concurrent 401 already dropped it): take u.newest by ID (u.current().Account(accountID)); if it exists and panel.LoginKind of its opened credential is yearly,
  m, err = u.managerFor(*that) and carry on exactly as with a cached manager (m.Renew answers ErrTokenRefused for the same refused token with no network call, or the newer stored token if one was put on meanwhile;
  a refusal again does forget + collision(loginNote(err)), which is yearlyRefusedNote). Otherwise today's `fmt.Errorf("no login is open for account %s", accountID)`, unchanged.
  Test first: TestYearlyInFlightRefusalsAllGetTheOneYearText (one-year account, Resolve once; u.Renew("acct1", token) -> errors.Is(err, gateway.ErrTokenRefused); u.Renew("acct1", token) again with the manager now gone ->
  errors.Is(err, gateway.ErrTokenRefused) too, and after u.flush() the note is yearlyRefusedNote; with a newer one-year token stored and read before the second call, it returns that token);
  TestYearlyRenewOfAFourWeekLoginWithNoManagerIsUnchanged (four-week acct1, no Resolve: err.Error() == "no login is open for account acct1").
  Check: `go test -count=1 ./cmd/clawdh-server/` -> ok

- [x] T8b A refused one-year account is watched again once it is shown to work, and re-checked hourly   [routine]   [Opus · high]
  Files: cmd/clawdh-server/db.go (fields, newUpstream; new helpers), cmd/clawdh-server/usagepoll.go (pollOne), cmd/clawdh-server/yearly_test.go
  Change: `const yearlyRecheckEvery = time.Hour`; field `yearlyRefusedAt map[string]time.Time` (under readMu). When pollOne marks a one-year account refused (markEndedWith ... yearlyRefusedNote) it also sets yearlyRefusedAt[id] = now.
  pollOne's skip: a knownEnded four-week account is skipped exactly as today. A knownEnded one-year account: if lastReading[id] is after yearlyRefusedAt[id] (a member's request got a real reply from Anthropic since; the proxy records windows only on non-401 replies),
  clear the mark (`func (u *dbUpstream) clearEnded(accountID string)` deletes endedLogins[id] under u.mu and yearlyRefusedAt[id] under readMu) and carry on with the normal one-year path; else if now - yearlyRefusedAt[id] < yearlyRecheckEvery skip;
  else probe once more: success -> clearEnded and record as usual; refused again -> marked again with yearlyRefusedAt[id] = now; any other error -> logged, the mark and its time stay.
  T8's TestYearlyRevokedTokenIsNotedAndNotProbedAgain still holds (the next round is inside the hour).
  Test first: TestYearlyRefusedAccountIsWatchedAgainAfterTraffic (probe refuses: ended, probes 1; next round: probes 1; u.RecordWindows("acct1", ...) ; next round with the probe now answering: knownEnded false, probes 2);
  TestYearlyRefusedAccountIsRecheckedHourly (refused; yearlyRefusedAt set 61 min back and lastReading older than it: next round probes (2); refused again: next round probes still 2);
  TestYearlySupportLeavesAnEndedFourWeekLoginEnded (markEnded on four-week acct1, then RecordWindows, then a round: no manager built, as today).
  Check: `go test -count=1 ./cmd/clawdh-server/` -> ok

- [x] T8c The idle test's traffic step must fail without its code   [mechanical]   [Opus · high]
  Files: cmd/clawdh-server/yearly_test.go (TestYearlyAccountIsProbedOnlyWhenIdle, the traffic step at :213-214)
  Change: before `u.RecordWindows("acct1", ...)`, set lastReading["acct1"] (under readMu) to 5 minutes ago, so the next round would probe unless the traffic reading moved it; keep the assertion "no probe".
  Test first: the changed step. Check: delete the three lines that note lastReading in RecordWindows (db.go:318-321), run `go test -count=1 -run TestYearlyAccountIsProbedOnlyWhenIdle ./cmd/clawdh-server/` -> FAIL;
  restore them (`git diff -- cmd/clawdh-server/db.go` shows nothing from this step); run again -> ok.

- [x] T6b The panel test fakes are safe under -race   [mechanical]   [Opus · high]
  Files: panel/yearly_test.go (probeFake and fakeProbe :82-95; any other fake counter there that a handler goroutine writes, such as the tokenScope fake)
  Change: probeFake gains `mu sync.Mutex`; the replaced probeToken locks it around reading err/orgs and `calls[token]++`; assertions read counts through `func (f *probeFake) count(token string) int` that locks. Same for the other fakes. No assertion changes.
  Test first: none new. Check: `go test -race -count=1 -run Yearly ./panel/` -> ok with no "DATA RACE"; `go test -count=1 ./panel/` -> ok.

## Repair after the full proof
From logs/proof-read.txt (fullproof at 5ce297d). What the card left open: T13/T14 told the one-year tests to delete their account in `finally` without saying the page must stop first,
and the console-error guard (ui.spec.js:206-210) throws without saying which resource failed. Note: the server log prints durations, not status codes ("302.46925ms"), so it cannot show the 404.

- [x] repair-1 Find and remove the 404 behind webkit ui.spec.js:852   [hard: timing]   [Opus · high]   box 45 min
  Files: test/browser/ui.spec.js (the guard at :206-210; the `finally` blocks of the one-year tests at :704, :727, :745, :774, :844, :881).
  internal/httpserver/webui/static/app.js only if step 2 shows the 404 is a request the page should not make (then say which and why in the commit).
  1. Make the guard name the resource, keeping its behaviour: `throw new Error(\`console error: ${msg.text()} (${msg.location().url || "no url"})\`)`. It still throws on every console error.
     Also record, for the run only (not committed), `page.on("response", r => r.status() >= 400 && console.log("HTTP", r.status(), r.request().method(), r.url()))`.
  2. Reproduce: `cd test/browser && npx playwright test ui.spec.js --project=webkit -g "one-year" --repeat-each=5`, and if that stays green, the full `npx playwright test ui.spec.js --project=webkit`.
     Write the failing URL and status into the commit message. Expected (from the server log at fullproof.log:4160-4172, not yet proven): after the "attached" event the page runs
     refreshPanel/refreshAccounts; the test's `finally` DELETEs the account while GET /api/logins (about 230 ms) is still running, and when it returns the page re-renders and asks
     GET /api/accounts/<deleted id>/usage, which answers 404 (handlers_usage.go:19). WebKit reports a failed load as a console error; Playwright's chromium console event does not, so only webkit trips.
  3. Fix by the cause found. If it is the expected one: every one-year test's `finally` first does `await page.goto("about:blank")` (the page stops asking) and only then unenrols, deletes the account
     and closes the fake panel. If it is a request the page itself should not make, fix the page instead and add an assertion for it. Do not filter, skip or relax the guard for any URL or status.
  Check: `cd test/browser && npx playwright test ui.spec.js --project=webkit` run twice -> both runs fail only the 4 base tests (ui.spec.js:240, :549, :569, :604);
  `npx playwright test ui.spec.js --project=chromium` -> all passed; `git diff --stat` shows only the files above.

Stated limit (b), no card: internal/ptyio TestStartCapturesChildOutput failed once in the parallel `go test ./...` of the full proof (1 of 1 full runs; it got "Opening browser to sign in…" without the URL)
and passed in 3 of 3 isolated runs on the base 84fb304 and on the branch. This run changed 0 lines in internal/ptyio, so it is a timing flake of that test under load, older than this work.
