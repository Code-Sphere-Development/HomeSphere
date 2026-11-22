# Teilprojekt 5: Apps – Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** External web apps (e.g. Uptime Kuma in its own LXC) appear in the platform behind its sign-in, with per-app rights. A separate supervisor process installs and manages catalog apps as Docker containers.

**Architecture:**
- **`internal/apps`:** stores apps and serves each one on its own origin. That origin is either a dedicated port on the core or a hostname routed on the main listener.
- **Sign-in on the app origin:** a single-use ticket hands over the platform session. A reverse proxy strips platform cookies and rechecks the session and the right on every request.
- **`cmd/smarthome-supervisor`:** a separate binary in its own container. It holds `docker.sock` and offers the core a narrow HTTP API over a Unix socket.
- **Catalog:** embedded in the supervisor and unable to express privileged settings, so the core can only request catalog apps.
- **`internal/apps/supervisor`:** the core-side client of that API.

**Tech Stack:** Go 1.27.4 (CGO_ENABLED=0, no new Go dependency, `net/http/httputil`), SQLite, Docker Engine API ≥ 1.41 via `net/http` over a Unix socket, SvelteKit 2 / Svelte 5 runes, Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-11-22-teilprojekt-5-apps-design.md` (parent: `docs/superpowers/specs/2026-11-20-smart-home-plattform-design.md` §5 „Supervisor (Apps)", „Apps einbinden", §7.3).

## Global Constraints

- **Origins:** app JavaScript never runs on the platform origin. Each app has its own origin, either a port from `SMARTHOME_APP_PORTS` (default `8100-8199`) or a hostname.
- **Proxy hygiene:** the proxy removes every request cookie whose name starts with `sh_`. It drops response `Set-Cookie` headers named `sh_…`, removes `X-Frame-Options` and replaces `frame-ancestors` with the platform origin. Paths below `/__smarthome/` are never proxied.
- **Ticket:** 32 random bytes, stored hashed, in memory, single use, valid 60 s, bound to app, session and user.
- **App session cookie:** `sh_app_<appid>`, HttpOnly, SameSite=Lax, Path=/, Secure when HTTPS, no expiry. It expires after 12 h idle.
- **Recheck:** the session and the right are cached at most 10 s. Proxied WebSockets are rechecked every 30 s and closed on revocation.
- **`next` redirects:** only local paths starting with `/` and not with `//` or `/\`; otherwise `/`.
- **Cookie conflict:** several `sh_session` cookies on a platform request mean signed out. The response clears the cookie and writes audit `auth.cookie_conflict`. The same rule applies to `sh_app_<id>`.
- **Rights:** `access_entries` with `resource_kind='app'` via `dashboards.Service.CanOpen/SetAccess/Access` (`dashboards.KindApp`). Admins always, disabled users never, default deny. A launch without the right returns 404, not 403.
- **Proxy timeouts:** dial 10 s, response header 60 s, else 502 with an error page. Bodies are streamed with no size limit.
- **Availability:** checked every 60 s with a 5 s timeout, and any HTTP response counts as up. 3 failures in a row produce health `app_unreachable` (severity problem, detail `app_id`, `name`). `supervisor_unreachable` appears when installed apps exist and the socket fails 3 checks.
- **Supervisor deployment:**
  - socket `<data>/supervisor/supervisor.sock`, seen inside the supervisor container as `/run/smarthome-supervisor/supervisor.sock`;
  - socket owner `root:${SMARTHOME_CORE_GID:-10000}`, mode `0660`; directory `0750`;
  - API prefix `/v1`; unknown JSON fields are rejected.
- **Supervisor limits:** one instance per catalog entry and one job per app at a time (else 409). Jobs are kept in memory for 1 h. Logs `tail` ≤ 1000, default 200.
- **Catalog schema:** `id, name, description{de,en}, icon, image, web_port, volumes[{name,path}], env{}, cap_add[], memory_mb`. `cap_add` must come from `CHOWN, SETUID, SETGID, DAC_OVERRIDE, FOWNER, NET_BIND_SERVICE`. There are no fields for privileged, network mode, devices, binds or security options.
- **Containers:**
  - name `smarthome-app-<catalog_id>`;
  - labels `smarthome.managed=true`, `smarthome.catalog_id`, `smarthome.image`;
  - volumes `smarthome-app-<catalog_id>-<name>`;
  - port bound to `127.0.0.1:<host_port>`, with `host_port` from `18100-18199`;
  - `RestartPolicy unless-stopped`, `CapDrop ALL` plus the catalog's `cap_add`, `no-new-privileges`, `Memory`;
  - never `Privileged`, `Devices` or `Binds`.
- **Label check:** every call that takes a container first checks the label `smarthome.managed=true`. The supervisor never touches foreign containers.
- **Sorting:**
  - apps by `position`, then `lower(name)`, then `id`;
  - catalog by name;
  - installed containers by name.
- **Audit:** `app.create|update|delete|access|install|start|stop|restart|update_image|remove` with IDs only.
- **General:**
  - all texts de + en;
  - no connection to Collin's real systems in tests; no secrets in files;
  - commit once per task in repo style, ending with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`;
  - stage only own paths; no push.

## Review Focus

1. **Malicious app JavaScript.** App JS calls `fetch('http://host:8080/api/v1/admin/users', {credentials:'include'})` or POSTs to the platform. It must get nothing: no CORS headers, and the origin check rejects unsafe methods from the app port. → Task 4 `TestAppOriginCannotPostToPlatform`.
2. **Revocation while a user has the app open.** Removing the access entry, signing out or deleting the user ends HTTP access within 10 s and an open WebSocket within 30 s (shortened intervals in tests). → Task 3 `TestRevokedRightBlocksWithinCache`, `TestWebSocketClosedOnRevoke`.
3. **Upstream redirects to its own origin or sets cookies at the path root.** `Location: http://10.0.0.5:3001/login` must become the app origin. App cookies keep working; `sh_session` set by the app is dropped. → Task 3 `TestLocationRewritten`, `TestUpstreamCannotSetPlatformCookie`.
4. **Supervisor asked to act on a container it did not create.** A container with the same name but without the label is found, and the supervisor must refuse rather than stop or delete it. → Task 7 `TestForeignContainerNeverTouched`.
5. **Update fails halfway.** If the new container does not start, the old one is renamed back and runs again; data volumes are untouched. → Task 8 `TestUpdateRollsBack`.

---

## File Structure

| Path | Responsibility |
|---|---|
| `internal/store/migrations/0032_apps.sql` | table `apps` |
| `internal/apps/store.go, validate.go` | app CRUD, validation, port allocation, order |
| `internal/apps/auth.go` | tickets, app sessions, recheck cache |
| `internal/apps/proxy.go, errorpage.go` | per-app reverse proxy and `/__smarthome/*` |
| `internal/apps/listeners.go, origins.go` | dynamic port listeners, host routing, origin list for CSP |
| `internal/apps/check.go` | availability checker + `health.ProblemSource` |
| `internal/apps/supervisor/client.go` | core-side supervisor client |
| `internal/apps/reconcile.go` | installed apps ↔ app records |
| `internal/api/app_handlers.go` | user + admin app API, supervisor admin API |
| `internal/supervisor/docker.go` | Docker Engine API client |
| `internal/supervisor/catalog.go, catalog.json` | embedded catalog + schema validation |
| `internal/supervisor/manager.go, jobs.go` | install/start/stop/update/remove, jobs |
| `internal/supervisor/server.go` | HTTP API over Unix socket |
| `cmd/smarthome-supervisor/main.go` | binary |
| `cmd/fake-app/main.go` | e2e test upstream (page, WebSocket echo, cookie/redirect probes) |
| `deploy/compose.yaml, Dockerfile, install.sh`, `Makefile` | deployment |
| `web/src/lib/apps.ts`, `web/src/routes/apps/[slug]/`, `web/src/routes/admin/apps/`, `web/src/lib/components/admin/AccessEditor.svelte` | UI |
| `e2e/apps.spec.ts`, `e2e/run.sh` | end-to-end |

---

### Task 1: App storage, validation and the platform_url setting

**Files:**
- Create: `internal/store/migrations/0032_apps.sql`, `internal/apps/{store.go,validate.go}` (+ `store_test.go`).
- Modify: `internal/settings` (register key `apps.platform_url`).

**Interfaces:**
- **Produces:**
  - `type App struct{ ID, Slug, Name, Icon, Kind, UpstreamURL, OpenMode, Hostname, CatalogID string; TLSSkipVerify bool; Port int /*0 = none*/; Position int; CreatedAt, UpdatedAt time.Time }`.
  - `Kind` is `KindExternal = "external"` or `KindInstalled = "installed"`; `OpenMode` is `OpenFrame = "frame"` or `OpenTab = "tab"`.
  - `type PortRange struct{ From, To int }`; `func ParsePortRange(s string) (PortRange, error)`; `DefaultPortRange = PortRange{8100, 8199}`.
  - `type Store struct`; `func NewStore(db *store.DB, access *dashboards.Service, ports PortRange, platformHost func(ctx) string) *Store`.
  - `List(ctx) ([]App, error)` sorted per constraints; `Get(ctx, id)`; `GetBySlug(ctx, slug)`.
  - `Create(ctx, NewApp) (App, error)`. With neither port nor hostname given, it assigns the lowest free port; the slug comes from the name, unique, like `dashboards.Slugify`.
  - `Update(ctx, id, Patch) (App, error)`.
  - `Delete(ctx, id) error`: removes the access entries in the same transaction. It refuses with `ErrInstalled` when `Kind==installed` and the caller did not pass `force`.
  - `SetOrder(ctx, ids []string) error`: every app exactly once, else `ErrInvalid`.
  - Errors `ErrInvalid`, `ErrConflict`, `ErrNotFound`, `ErrInstalled`.
  - Validation per spec §8; `hostname` is lower-cased.
  - The setting `apps.platform_url` is a string that is empty or an http(s) URL without path, query or user. `settings.Check` rejects anything else.

- [ ] **Step 1: Write the tests.**
  - `TestCreateAssignsLowestFreePort`: two apps get 8100 and 8101; deleting the first frees 8100.
  - `TestExactlyOneOfPortHostname`.
  - `TestUpstreamURLValidation`: rejects `ftp://`, `http://user:pw@h`, missing host and `?q`.
  - `TestHostnameRules`: rejects an IP, the platform host and an uppercase name (stored lower-case).
  - `TestPortOutOfRangeAndTaken`: out of range gives ErrInvalid; taken gives ErrConflict.
  - `TestListOrder`: position, then name case-insensitive, then id.
  - `TestDeleteRemovesAccessEntries`.
  - `TestDeleteInstalledRefused`.
  - `TestSetOrderRequiresAll`.
  - `TestPlatformURLSetting`: accepts `https://home.example.org`; rejects `https://h/x` and `ftp://h`.
- [ ] **Step 2:** `go test ./internal/apps/... ./internal/settings/...` fails, then implement until it passes; `go test ./...` passes.
- [ ] **Step 3:** Commit `feat(apps): App-Speicher, Prüfung und Plattform-Adresse`.

### Task 2: Tickets and app sessions

**Files:** Create `internal/apps/auth.go` (+ `auth_test.go`).

**Interfaces:**
- **Consumes:** an interface for the platform session check, so the package does not import `internal/api`.
  - `type SessionChecker interface { Subject(ctx, sessionToken string) (policy.Subject, bool) }`. `false` means the session is invalid or expired, or the user is disabled.
  - `type AccessChecker interface { CanOpen(ctx, kind, id string, sub policy.Subject) bool }`, satisfied by `*dashboards.Service`.
- **Produces:**
  - `type Auth struct`.
  - `func NewAuth(sessions SessionChecker, access AccessChecker, clock func() time.Time) *Auth`, with fields `TicketTTL = 60s`, `IdleTTL = 12h` and `RecheckTTL = 10s`, overridable in tests.
  - `IssueTicket(appID, sessionToken, userID string) (ticket string)`.
  - `Redeem(appID, ticket string) (appSession string, ok bool)`: single use; wrong app, expired or reused returns false.
  - `Check(ctx, appID, appSession string) bool`: cached ≤ RecheckTTL; refreshes idle; on failure deletes the session.
  - `Revoke(appSession string)`.
  - A janitor drops expired tickets and sessions inside `Check`/`IssueTicket` (no goroutine needed).

- [ ] **Step 1: Write the tests.**
  - `TestTicketSingleUse`.
  - `TestTicketExpires` (61 s).
  - `TestTicketBoundToApp`.
  - `TestTicketStoredHashed`: the internal map key differs from the ticket.
  - `TestCheckCachesWithinRecheck`: the checker is called once for two checks 5 s apart, and again after 11 s.
  - `TestRevokedRightBlocksWithinCache`: access removed, then false after ≤ 10 s.
  - `TestSessionEndedBlocks`.
  - `TestIdleExpiry`.
- [ ] **Step 2:** run, implement, `go test ./...`.
- [ ] **Step 3:** Commit `feat(apps): Einmal-Tickets und App-Sitzungen`.

### Task 3: Reverse proxy per app

**Files:** Create `internal/apps/{proxy.go,errorpage.go}` (+ `proxy_test.go`).

**Interfaces:**
- **Consumes:** `Auth` (Task 2), `App` (Task 1).
- **Produces:**
  - `func NewAppHandler(app App, auth *Auth, platformOrigin func(r *http.Request) string, opts ProxyOptions) http.Handler`.
  - `ProxyOptions{DialTimeout 10s, HeaderTimeout 60s, WSRecheck 30s, Audit func(action string, r *http.Request)}`.
  - Routes:
    - `/__smarthome/enter?ticket&next`: Redeem, set the cookie, 303 to the safe `next`.
    - `/__smarthome/logout`: clear the cookie, 303 to the platform `/`.
    - No valid cookie: 303 to `<platformOrigin>/apps/<slug>?next=<escaped path+query>`.
    - Multiple `sh_app_<id>` cookies: treated as a conflict (clear, audit, redirect).
  - The proxy uses `httputil.ReverseProxy`. Rewrite strips `sh_*` cookies, sets the X-Forwarded headers, sets Host to the upstream and prepends the upstream path.
  - ModifyResponse:
    - drop `Set-Cookie sh_*`;
    - remove XFO;
    - set or replace `frame-ancestors <platformOrigin>` in CSP;
    - rewrite a `Location` pointing at the upstream origin to the request's origin.
  - ErrorHandler: 502 with the error page (German and English text, chosen by `Accept-Language`).
  - TLS: `InsecureSkipVerify` only when `TLSSkipVerify`.
  - WebSockets: the hijacked connection is wrapped so it closes when `auth.Check` fails at the WSRecheck interval.

- [ ] **Step 1: Write the tests** (httptest upstream, fake checkers).
  - `TestEnterSetsCookieAndRedirects`: checks the cookie attributes.
  - `TestUnsafeNextFallsBackToRoot`: `//evil`, `/\evil`, `http://x` and empty.
  - `TestNoCookieRedirectsToPlatform`.
  - `TestPlatformCookiesStripped`: the upstream sees no `sh_session` or `sh_app_x`, but keeps its own `kuma=1`.
  - `TestUpstreamCannotSetPlatformCookie` (Review Focus 3).
  - `TestLocationRewritten` (Review Focus 3).
  - `TestFrameHeaders`: XFO removed; an upstream CSP `default-src 'self'; frame-ancestors 'none'` becomes `…; frame-ancestors <platform>`.
  - `TestUpstreamPathPrefix`.
  - `TestUpstreamDown502`.
  - `TestSmarthomePathsNotProxied`.
  - `TestWebSocketProxied`.
  - `TestWebSocketClosedOnRevoke` (Review Focus 2, WSRecheck 50 ms).
  - `TestCookieConflictOnAppOrigin`.
- [ ] **Step 2:** run, implement, `go test ./...`.
- [ ] **Step 3:** Commit `feat(apps): Durchleitung mit Cookie- und Rahmenschutz`.

### Task 4: Listeners, host routing, platform CSP and cookie-conflict rule; wiring

**Files:**
- Create: `internal/apps/{listeners.go,origins.go}` (+ tests).
- Modify: `internal/api/middleware.go` (frame-src, sh_session conflict), `internal/api/server.go` (host routing hook in `Deps`), `internal/app/app.go` (wiring, `SMARTHOME_APP_PORTS`), `cmd/smarthome/main.go` if flags are needed.

**Interfaces:**
- **Produces:**
  - `type Manager struct`.
  - `func NewManager(st *Store, auth *Auth, listenHost string, opts ProxyOptions) *Manager`.
  - `Start(ctx) error`: opens one listener per port-mode app.
  - `Reload(ctx) error`: diffs the apps and opens or closes listeners. A bind failure is logged, and the app is marked with `PortBusy(appID) bool`.
  - `Close()`.
  - `HostHandler(host string) (http.Handler, bool)`: for hostname-mode apps.
  - `FrameOrigins(r *http.Request) []string`: per spec §5.3.
  - `PlatformOrigin(r *http.Request) string`: `apps.platform_url` if set, else the request scheme and hostname with the main port.
- **Wiring:**
  - `api.Deps` gets `Apps AppsRouter`, an interface with `HostHandler` and `FrameOrigins`.
  - `NewServer` puts a host-routing handler in front of chi: a Host matching an app hostname goes to that app's handler before any other middleware except `realIP`.
  - `securityHeaders` appends `frame-src 'self' <origins>` to `baseCSP` for core pages.
  - `authenticate`: with more than one `sh_session` cookie the request is anonymous; the cookie is cleared and audit `auth.cookie_conflict` written.
  - `Manager.Reload` is called after every app change (Task 6).

- [ ] **Step 1: Write the tests.**
  - `TestManagerOpensAndClosesListeners`: create, then the port answers; delete, then it is closed.
  - `TestPortBusyMarked`.
  - `TestHostRouting`: Host `kuma.example.org` goes to the app; the platform host goes to the SPA.
  - `TestFrameSrcContainsAppOrigins`.
  - `TestDuplicateSessionCookieSignsOut` (api).
  - `TestAppOriginCannotPostToPlatform` (Review Focus 1): POST with `Origin: http://host:8100` gets 403, and a GET has no `Access-Control-Allow-*`.
  - `TestParsePortRangeEnv`.
- [ ] **Step 2:** run, implement, `go test ./...`.
- [ ] **Step 3:** Commit `feat(apps): Eigene Ursprünge pro App und Einbindung in den Kern`.

### Task 5: Availability checker and health

**Files:**
- Create: `internal/apps/check.go` (+ test).
- Modify: `internal/health/platform.go` (kinds `KindAppUnreachable = "app_unreachable"`, `KindSupervisorUnreachable = "supervisor_unreachable"`), `internal/app/app.go` (`Extra` problem source, start the checker).

**Interfaces:**
- **Produces:**
  - `type Checker struct`.
  - `func NewChecker(st *Store, client *http.Client /*per app TLS*/, clock func() time.Time) *Checker`, with `Interval = 60s`, `Timeout = 5s` and `Threshold = 3`.
  - `Run(ctx)`.
  - `Status(appID) string`, which returns `up|down|unknown`.
  - `Problems(ctx) []health.Problem`: `app_unreachable` per app past the threshold, with Since = first failure.
  - `SetSupervisorProbe(func(ctx) error, hasInstalled func(ctx) bool)`: adds `supervisor_unreachable` after 3 failures (wired in Task 9).

- [ ] **Step 1: Write the tests.**
  - `TestAnyHTTPResponseIsUp`: a 500 counts as up.
  - `TestThreeFailuresMakeProblem`.
  - `TestRecoveryClearsProblem`.
  - `TestStatusUnknownBeforeFirstCheck`.
  - `TestSupervisorProblemOnlyWithInstalledApps`.
- [ ] **Step 2:** run, implement, `go test ./...`.
- [ ] **Step 3:** Commit `feat(apps): Erreichbarkeit und Gesundheitsmeldungen`.

### Task 6: Core HTTP API for apps

**Files:**
- Create: `internal/api/app_handlers.go` (+ `apps_test.go`).
- Modify: `internal/api/server.go` (routes, `Deps.AppService`).

**Interfaces:**
- **Consumes:** Store, Auth, Manager, Checker.
- **Produces:**
  - `GET /api/v1/apps`: openable apps; fields `id, slug, name, icon, open_mode, status`.
  - `POST /api/v1/apps/{id}/launch`: body `{next?}` returns `{url}`. Cookie sessions only (`requireSession`); API tokens get 403.
  - Admin endpoints:
    - `GET/POST /admin/apps`;
    - `GET/PATCH/DELETE /admin/apps/{id}`; DELETE of an installed app gives 409 `app_installed`;
    - `GET/PUT /admin/apps/{id}/access`;
    - `PUT /admin/apps/order`.
  - Admin responses add `origin` (computed for the request), `port_busy` and `status`.
  - Every change calls `Manager.Reload` and writes audit.
  - Error mapping: ErrInvalid gives 400 `invalid`, ErrConflict gives 409 `conflict`, ErrNotFound gives 404.

- [ ] **Step 1: Write the tests.**
  - `TestListAppsFiltersByAccess`: admin sees all; a user only the allowed one; a disabled user none.
  - `TestLaunchWithoutRight404`.
  - `TestLaunchReturnsTicketURL`: the URL has the app origin and `next` is preserved.
  - `TestLaunchRequiresCookieSession`.
  - `TestAdminAppsNonAdmin403`.
  - `TestAdminCreateValidation`.
  - `TestAdminConflict409`.
  - `TestDeleteInstalled409`.
  - `TestOrder`.
  - `TestAccessPutAudited`.
- [ ] **Step 2:** run, implement, `go test ./...`.
- [ ] **Step 3:** Commit `feat(api): Apps einbinden, öffnen und Rechte vergeben`.

### Task 7: Supervisor – Docker client and catalog

**Files:** Create `internal/supervisor/{docker.go,catalog.go,catalog.json}` (+ `docker_test.go`, `catalog_test.go`, `fakedocker_test.go`).

**Interfaces:**
- **Produces:**
  - `type Docker struct`; `func NewDocker(socketPath string) *Docker`, with HTTP over a Unix dialer and API version path `/v1.41`.
  - Methods:
    - `Version(ctx)`;
    - `Pull(ctx, image) error`: streams and consumes the progress, and fails on an `error` field;
    - `ImageID(ctx, image) (string, error)`;
    - `CreateVolume(ctx, name, labels)`, `RemoveVolume(ctx, name)`;
    - `ListManaged(ctx) ([]Container, error)` with filter `label=smarthome.managed=true`;
    - `Inspect(ctx, id) (Container, error)`;
    - `Create(ctx, name string, spec ContainerSpec) (id string, error)`;
    - `Start`, `Stop`, `Restart`, `Rename`, `Remove`;
    - `Logs(ctx, id, tail int) ([]string, error)`: demultiplexes the 8-byte stream headers.
  - `type Container struct{ ID, Name, State, Image string; Labels map[string]string; HostPort int }`.
  - `type ContainerSpec struct{ Image string; Labels map[string]string; Env []string; WebPort, HostPort int; Volumes map[string]string /*volume→path*/; CapAdd []string; MemoryMB int }`. `Create` always sets CapDrop ALL, no-new-privileges, RestartPolicy unless-stopped and a `127.0.0.1` binding. The spec has no other knobs.
  - `requireManaged(ctx, id) (Container, error)`: inspects and returns `ErrNotManaged` without the label. Every method that takes an existing container ID calls it first.
  - `type CatalogEntry struct{...}` per the constraints.
  - `func LoadCatalog() ([]CatalogEntry, error)`: embedded, strict JSON decode (`DisallowUnknownFields`), validated, sorted by name.
  - `func ValidateEntry(e CatalogEntry) error`.
  - Catalog content per spec §7.3: Uptime Kuma `louislam/uptime-kuma:1`, port 3001, volume `data:/app/data`, `cap_add` `["CHOWN","SETUID","SETGID","DAC_OVERRIDE","FOWNER"]`, 512 MB. Node-RED `nodered/node-red:4.0`, port 1880, volume `data:/data`, no `cap_add`, 512 MB.

- [ ] **Step 1: Write the tests.** The fake Docker engine is an `httptest.Server` on a Unix socket in `t.TempDir()`. It records requests and keeps in-memory containers, images and volumes.
  - `TestCreateRequestShape`: the create JSON has `CapDrop ["ALL"]`, `SecurityOpt ["no-new-privileges"]`, PortBindings to `127.0.0.1`, `RestartPolicy unless-stopped`, Memory, and no `Privileged`, `Binds` or `Devices` keys.
  - `TestForeignContainerNeverTouched` (Review Focus 4): a container named `smarthome-app-uptime-kuma` without the label, so Stop/Remove/Rename/Logs return `ErrNotManaged` and the fake records no mutating call.
  - `TestPullErrorSurfaced`.
  - `TestLogsDemux`.
  - `TestCatalogValid`.
  - `TestCatalogRejectsUnknownField`: e.g. `"privileged": true`.
  - `TestCatalogRejectsCapNotAllowed`: e.g. `SYS_ADMIN`.
- [ ] **Step 2:** run, implement, `go test ./...`.
- [ ] **Step 3:** Commit `feat(supervisor): Docker-Anbindung und Katalog`.

### Task 8: Supervisor – manager, jobs, HTTP API and binary

**Files:**
- Create: `internal/supervisor/{manager.go,jobs.go,server.go}` (+ tests), `cmd/smarthome-supervisor/main.go`.
- Modify: `Makefile` (`build` builds `bin/smarthome-supervisor`).

**Interfaces:**
- **Consumes:** Task 7.
- **Produces:**
  - `type Manager struct`; `func NewManager(d *Docker, catalog []CatalogEntry) *Manager`.
  - `Installed(ctx) ([]Installed, error)`: sorted by name, with `catalog_id, name, state, image, host_port, update_available`. `update_available` follows spec §7.4: the label image differs from the catalog image, or the last update pull saw a new ID.
  - Operations: `Install(ctx, catalogID)`, `Start`, `Stop`, `Restart`, `Update`, `Remove(ctx, catalogID, deleteData bool)`. Each runs as a job through `Jobs`.
  - Install follows spec §7.4. On failure it removes the containers created in this job and keeps the volumes.
  - Update follows spec §7.4: a same image ID gives job result `up_to_date`. Otherwise it stops the old container, renames it to `-old`, creates and starts the new one, then removes the old. On failure it removes the new one, renames the old back and starts it.
  - Host port: the lowest of `18100-18199` not used by managed containers.
  - `type Jobs struct`: `Start(appKey, step func(ctx, setStep func(string)) (result string, err error)) (jobID string, err error)`. It returns `ErrBusy` while a job for `appKey` runs, and keeps finished jobs for 1 h. `Get(id) (Job, bool)`, with `Job{ID, State running|done|failed, Step, Result, Error}`.
  - `func NewServer(m *Manager, j *Jobs) http.Handler`: the routes from spec §7.2. Strict JSON decoding; 404 unknown catalog id; 409 `busy` or `already_installed`; `tail` clamped to 1..1000.
  - `cmd/smarthome-supervisor`:
    - flags `--socket` (default `/run/smarthome-supervisor/supervisor.sock`) and `--docker` (default `/var/run/docker.sock`);
    - env `SMARTHOME_CORE_GID` (default 10000);
    - creates the directory 0750 and the socket 0660 with group = core GID, removing a stale socket;
    - logs with slog; shuts down gracefully on SIGTERM.

- [ ] **Step 1: Write the tests** (fake Docker from Task 7).
  - `TestInstallCreatesAndStarts`.
  - `TestInstallFailureCleansContainerKeepsVolume`.
  - `TestSecondInstall409`.
  - `TestUpdateUpToDate`.
  - `TestUpdateReplacesContainer`.
  - `TestUpdateRollsBack` (Review Focus 5): the fake fails start of the new container.
  - `TestRemoveKeepsDataByDefault`.
  - `TestRemoveDeleteData`.
  - `TestJobBusy409`.
  - `TestJobsExpireAfterHour`.
  - `TestServerRejectsUnknownFields`.
  - `TestLogsTailClamped`.
  - `TestHostPortAllocation`.
  - `TestSocketPermissions` (Linux-only build tag or skipped when not root for chown; mode check always).
- [ ] **Step 2:** run, implement, `go test ./...`, `make build`.
- [ ] **Step 3:** Commit `feat(supervisor): Verwaltung, Aufträge und lokale API`.

### Task 9: Core supervisor client, admin endpoints, reconciliation

**Files:**
- Create: `internal/apps/supervisor/client.go` (+ test), `internal/apps/reconcile.go` (+ test).
- Modify: `internal/api/app_handlers.go`, `internal/app/app.go`, `internal/paths` (`Layout.SupervisorSocket()` = `<data>/supervisor/supervisor.sock`).

**Interfaces:**
- **Consumes:** the supervisor HTTP API (Task 8; JSON shapes from `internal/supervisor`). Import its exported types, not handlers.
- **Produces:**
  - `type Client struct`; `func NewClient(socketPath string) *Client`.
  - `Available(ctx) bool`, true when the socket exists and `/v1/status` answers.
  - `Status`, `Catalog`, `Installed`, `Install`, `Start`, `Stop`, `Restart`, `Update`, `Remove(ctx, id, deleteData)`, `Logs(ctx, id, tail)`, `Job(ctx, id)`.
  - `ErrUnavailable` when the socket is missing or the dial fails.
  - `func (s *Store) Reconcile(ctx, installed []supervisor.Installed, catalog []supervisor.CatalogEntry) (changed bool, err error)`:
    - creates a missing `installed` app per spec §7.5;
    - updates `upstream_url` when the host port changed;
    - deletes installed-app records whose container is gone, but only after a successful `Remove` job, never just because the supervisor is unreachable.
  - Reconcile runs at start (when Available) and after each finished job (the API handler polls the job until it ends, then reconciles, then calls `Manager.Reload`).
  - Admin endpoints per spec §8, each audited:
    - install: `app.install`;
    - start, stop, restart: `app.start|stop|restart`;
    - update: `app.update_image`;
    - remove: `app.remove`.

    Without the supervisor they return 503 `supervisor_unavailable`.
  - Wire `Checker.SetSupervisorProbe`.

- [ ] **Step 1: Write the tests.**
  - `TestClientAgainstServer`: a real `supervisor.NewServer` with fake Docker on a temp socket.
  - `TestClientUnavailableWithoutSocket`.
  - `TestReconcileCreatesInstalledApp`: access is empty, so admins only.
  - `TestReconcileUpdatesPort`.
  - `TestReconcileKeepsAppsWhenSupervisorDown`.
  - `TestAdminSupervisor503WithoutSocket`.
  - `TestAdminInstallAudited`.
- [ ] **Step 2:** run, implement, `go test ./...`.
- [ ] **Step 3:** Commit `feat(apps): Supervisor-Anbindung und Abgleich installierter Apps`.

### Task 10: Deployment and docs

**Files:**
- Modify: `deploy/compose.yaml`, `deploy/Dockerfile`, `deploy/install.sh`, `e2e/install-test.sh` if it asserts the compose content, `docs/betrieb.md`, `README.md`.

**Interfaces:**
- **Dockerfile:** builds `/out/smarthome-supervisor` and copies it to `/usr/local/bin/`.
- **compose:** service `supervisor`:
  - same image, `entrypoint: ["/usr/local/bin/smarthome-supervisor"]`;
  - volumes `/var/run/docker.sock:/var/run/docker.sock` and `./data/supervisor:/run/smarthome-supervisor`;
  - `restart: unless-stopped`, `read_only: true`, `security_opt: [no-new-privileges:true]`, `cap_drop: [ALL]`;
  - `cap_add: [CHOWN, FOWNER]` only if needed for the socket chown, determined like the core's (start from none and add until it runs; document which).
- **Core service:** `environment` comment for `SMARTHOME_APP_PORTS`.
- **install.sh:** writes the supervisor service (it is a Docker installer, so Docker is always there). Keep the `install.sh` copy of the options in sync with `compose.yaml`; shellcheck passes.
- **docs/betrieb.md:** a section "Apps":
  - embedding with port or hostname;
  - reverse proxy example for the hostname mode;
  - `apps.platform_url`;
  - the supervisor and its security boundary;
  - the cookie-tossing residual risk;
  - app data not in backups.
- **README:** a feature line.

- [ ] **Step 1:** `make build`, `make shellcheck`, `docker compose -f deploy/compose.yaml config` (with `SMARTHOME_IMAGE=x`) succeed; `make docker` builds.
- [ ] **Step 2:** Commit `build(deploy): Supervisor-Dienst und Doku Apps`.

### Task 11: UI – user side (navigation and app page)

**Files:**
- Create: `web/src/lib/apps.ts` (+ test), `web/src/routes/apps/[slug]/+page.svelte` (+ `+page.ts` if needed).
- Modify: the navigation component under `web/src/lib/components/nav/`, i18n de/en.

**Interfaces:**
- **Consumes:** Task 6 API.
- **Produces:**
  - `listApps(): Promise<AppItem[]>`.
  - `launchApp(id, next?): Promise<string>`.
  - `safeNext(s): string`: the same rule as the backend.
  - Navigation shows an "Apps" section after the dashboards, only if the list is non-empty, with icon and status dot (up green, down red, unknown grey), keeping the API order.
  - `/apps/[slug]`:
    - **frame:** a full-area iframe (`src` = launch URL), a thin top bar with the name, "In neuem Tab öffnen" (launches a fresh ticket) and Neu laden.
    - **tab:** `window.open(launchUrl)`, with a fallback button when blocked.
    - It honours `?next=`. Without the right or for an unknown slug it shows "nicht gefunden".
    - The iframe has `allow="clipboard-write; fullscreen"`, no `sandbox`; it is a different origin by construction.

- [ ] **Step 1: Write the tests** (Vitest).
  - `safeNext` cases.
  - `listApps` mapping.
  - A nav test: section hidden when empty, order kept.
  - An app page test: frame vs tab, not found.
- [ ] **Step 2:** `cd web && npm test && npm run check` (0 errors).
- [ ] **Step 3:** Commit `feat(web): Apps in Navigation und Rahmenansicht`.

### Task 12: UI – admin (apps, access, supervisor, settings, health texts)

**Files:**
- Create: `web/src/routes/admin/apps/+page.svelte`, `web/src/lib/components/admin/AccessEditor.svelte`.
- Modify: `web/src/routes/admin/dashboards/+page.svelte` (use AccessEditor, behaviour unchanged), the admin sections list, `web/src/routes/admin/settings/+page.svelte` (`apps.platform_url` field with hint), health texts for `app_unreachable` and `supervisor_unreachable` (`web/src/lib/admin/health.ts` + i18n), `web/src/lib/apps.ts` (admin calls).

**Interfaces:**
- **AccessEditor:** extracted unchanged from the dashboards page. Props `entries`, `users`, `roles`, `onsave`; same markup and texts, so the dashboards page behaves identically.
- **Admin apps page:**
  - a table sorted like the API with status, kind, origin link, mode, port or hostname, and "Port belegt" when `port_busy`;
  - up and down buttons that call `PUT /admin/apps/order`;
  - a create/edit dialog with the fields from spec §9;
  - delete with confirmation; an installed app shows "über Supervisor entfernen";
  - the access dialog.
- **Section "Installieren":**
  - Shown only when `GET /admin/supervisor` returns 200; on 503 it shows a hint linking to the docs.
  - Catalog cards sorted by name.
  - An installed table with state and the actions start, stop, restart, update (highlighted when `update_available`) and remove (dialog with "Daten auch löschen", unchecked).
  - A log viewer (200 lines, reload).
  - A running job shows its step and polls every 1 s until it ends, then reloads both lists.

- [ ] **Step 1: Write the tests.**
  - The AccessEditor test: add/remove entries, user beats role display.
  - The dashboards page still passes its existing tests.
  - An apps admin test: validation messages and the order buttons.
  - A supervisor section test: hidden or hinted on 503, job polling ends.
  - The health text test covers the new kinds.
- [ ] **Step 2:** `cd web && npm test && npm run check`.
- [ ] **Step 3:** Commit `feat(web): Verwaltung von Apps, Rechten und Supervisor`.

### Task 13: End-to-end

**Files:**
- Create: `cmd/fake-app/main.go`, `e2e/apps.spec.ts`.
- Modify: `e2e/run.sh` (build fake-app like fake-z2m and start it in the Playwright container on `127.0.0.1:18200`; the platform container shares the network namespace), `e2e/helpers.ts` if needed.

**Interfaces:**
- **fake-app:**
  - `/` serves an HTML page with `<h1>Fake App</h1>`;
  - `/ws` is a WebSocket echo;
  - `/whoami-cookies` echoes the received `Cookie` header as text;
  - `/redirect` redirects to `http://127.0.0.1:18200/`;
  - `/set-platform-cookie` sets `sh_session=evil`.
- **Spec:**
  1. Admin creates app "Fake" (upstream `http://127.0.0.1:18200`, port mode).
  2. A second user does not see it in the nav, and `/apps/fake` shows not found.
  3. Admin grants the user's role.
  4. The user opens it and the iframe shows "Fake App".
  5. Inside the frame, `/whoami-cookies` contains no `sh_`.
  6. `/redirect` lands on the app origin.
  7. After `/set-platform-cookie` the platform session still works.
  8. Admin revokes; after ≤ 11 s a reload of the app origin redirects to the platform, which shows not found.
  9. A direct visit to `http://127.0.0.1:8100/` without a cookie redirects to the platform login.

- [ ] **Step 1:** `make docker && make e2e-ui`: all specs pass (existing ones included).
- [ ] **Step 2:** Commit `test(e2e): Apps einbinden, freigeben und sperren`.
