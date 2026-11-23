# Teilprojekt 6: Marktplatz – Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Admins install, update, roll back and remove plugins, widgets, dashboard templates and apps from signed online sources. Foreign UI code (marketplace plugin pages/widgets, uploaded widget packages) runs in a sandboxed iframe behind a checked message bridge.

**Architecture:**
- **`internal/market`:** Ed25519 index signatures, index format, sources store + periodic fetcher (serial rule, media cache), installer with jobs, restore reconcile, publisher CLI (`smarthome market …`).
- **`internal/pluginpkg`:** safe tar.gz extraction and tree check, shared by core and launcher.
- **Launcher:** new ops `install|rollback|uninstall|purge`; it copies the core's staging dir into root-owned `<data>/market/plugins/<id>` after re-checking it. Plugin host gains `Rescan(id)` and a per-plugin origin.
- **Supervisor:** verifies signed indexes itself against its own trust root (built-in official key + `SMARTHOME_SUPERVISOR_MARKET_KEYS`), installs only digest-pinned market apps.
- **Sandbox:** `/sandbox/<token>/…` serves a frame document, a runtime bundle and the origin's assets under a capability token; the SPA bridges `WidgetHost`/`pluginAction` over a `MessageChannel`.

**Tech Stack:** Go 1.27 (CGO_ENABLED=0, stdlib `crypto/ed25519`, `archive/tar`, `compress/gzip`; no new Go dependency), SQLite, SvelteKit 2 / Svelte 5 runes, Vite (second build for the sandbox runtime), Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-11-23-teilprojekt-6-marktplatz-design.md` (parent: `docs/superpowers/specs/2026-11-20-smart-home-plattform-design.md` §5 „Marktplatz", §7.6, „Marktplatz (Teilprojekt 6)"; TP3 widget contract `web/src/lib/widgets/contract.ts`; TP5 supervisor).

## Global Constraints

- **Keys:** public key text `smarthome-market-v1:<std base64 of 32 bytes>`; secret key text `smarthome-market-secret-v1:<std base64 of 64-byte ed25519 private key>`; key ID = lower hex of the first 8 bytes of SHA-256 over the 32 public bytes (16 chars).
- **Signature:** `index.json.sig` = one line, std base64 of the 64-byte Ed25519 signature over the exact bytes of `index.json` (a trailing `\n` in the .sig file is allowed). Verified before parsing.
- **Index:** `format` must be 1; `serial` must be ≥ the last accepted serial, equal serial with different bytes is an error; index ≤ 8 MiB; ≤ 20 versions per package, sorted descending by SemVer `x.y.z[-pre]`; `type` ∈ `plugin|widget|template|app`; unknown fields ignored; `type`+`id` unique per source.
- **IDs:** plugin `^[a-z][a-z0-9_-]{1,31}$` (= `launcher.PluginIDPattern`); widget = TP3 regex `^[a-z][a-z0-9-]{1,32}$`; template/app `^[a-z][a-z0-9-]{1,31}$`.
- **Platforms:** artifact `platform` ∈ `linux/amd64|linux/arm64|any`; the installer picks `runtime.GOOS+"/"+runtime.GOARCH`, else `any`.
- **Size limits:** plugin artifact ≤ 100 MiB packed, ≤ 300 MiB unpacked, ≤ 5000 entries, names ≤ 255 bytes; widget ≤ 2 MiB (TP3 limits); template ≤ 1 MiB; images PNG/JPEG/WebP only (sniffed), ≤ 1 MiB, ≤ 6 screenshots.
- **Fetch:** every 6 h, first run 1 min after start, timeout 30 s, ≤ 5 redirects; HTTP allowed.
- **Version:** `internal/version.Version`, default `0.6.0-dev`, set via `-ldflags "-X …/internal/version.Version=…"`; for `min_platform` comparison a `-dev` suffix is ignored.
- **Ownership:** an installed package updates only from its `source_id`. IDs colliding with bundled plugins, built-in widgets/templates, embedded catalog apps or a hand-uploaded widget package are refused (`ErrIDTaken`).
- **Market plugins:** manifest `id`/`version` must equal the index entry, `protocol: 1`, `builtin: true` refused (hence no `devices`). Installed root-owned under `<data>/market/plugins/<id>` (dirs 0755, files 0644, manifest executable 0755); previous version in `<id>.prev`; first install leaves the plugin disabled.
- **Launcher protocol:** requests stay `{op, plugin_id}` only; new ops `install`, `rollback`, `uninstall`, `purge`; each refused while the plugin runs. Completion event `{"event":"done","op":"<op>","plugin_id":…}` or `{"event":"error","op":"<op>",…,"message":…}`.
- **Sandbox frame:** `<iframe sandbox="allow-scripts" referrerpolicy="no-referrer">`, never `allow-same-origin`. Token: 32 random bytes, stored hashed, in memory, bound to session, user, kind (`page|widget`), origin ID and (widgets) capability-ID set; valid while the session is, ≤ 12 h; dropped on sign-out / session end. Responses under `/sandbox/` carry `Access-Control-Allow-Origin: null`, `X-Content-Type-Options: nosniff`, frame CSP per spec §10.2. **Every** core response outside `/sandbox/` carries `frame-ancestors 'none'` (in its CSP) and `X-Frame-Options: DENY`.
- **Bridge:** messages `{id, op, args}` → `{id, ok, result|error}`; only via the transferred port; ≤ 64 KiB per message; ≤ 50 messages/s, excess dropped, 5 s sustained overload reloads the frame; `stream()` returns `null` in the frame; page height capped at 20000 px.
- **Sandboxed origins:** market plugin pages + widgets and all widget packages (uploaded or market) are sandboxed; bundled and hand-placed plugins stay in-origin.
- **Supervisor trust:** built-in official key + `SMARTHOME_SUPERVISOR_MARKET_KEYS` (comma-separated public key texts); never accepts keys over its socket; market app image must match `^[a-z0-9./_:-]+@sha256:[a-f0-9]{64}$` (optional tag before `@`); container labels `smarthome.market.source`, `smarthome.market.version`.
- **Jobs:** one market job at a time (else 409 `Es läuft schon eine Installation`); steps `download|verify|extract|activate|done|failed`; jobs kept 1 h in memory.
- **Sorting:** packages default Name A–Z in the user's language (alternatives `rating`: average desc, count desc, name; `updated`: newest version date desc, name); installed: update-available first, then name; sources: official first, then name; template slot pickers: area name, then device/capability name.
- **Audit:** `market.source_add|source_update|source_remove|install|update|rollback|remove|reinstall`, IDs only.
- **WebSocket:** event `market_changed` without payload after every market change.
- **General:** texts de + en; no new Go/npm dependencies; no connection to Collin's real systems in tests; no secrets in files; compose changes mirrored in `deploy/install.sh` and `e2e/run.sh`; commit once per task in repo style ending with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`; stage only own paths; no push.

## Review Focus

1. **Malicious archive.** A plugin tar.gz with `../x`, an absolute path, a symlink to `/etc`, a hardlink, a device node, a 10 GiB sparse file or 100k entries must fail in the core *and* in the launcher's re-check, leaving no file outside staging. → Task 2 `TestExtractRejects*`, Task 5 `TestInstallRejectsTamperedStaging`.
2. **Sandboxed code reaching the session.** Code in the frame reads `document.cookie`, calls `fetch('/api/v1/me')`, navigates itself to `/api/v1/admin/users`, or posts forged messages on `window`. It must get no session data. → Task 11 `TestNonSandboxResponsesDenyFraming`, Task 12 `bridge ignores window messages`, Task 14 e2e.
3. **Source takeover and rollback.** A second source offering the same `type/id` with a higher version, or the original source serving an older serial, must not change what is installed. → Task 4 `TestSerialRollbackRejected`, Task 7 `TestUpdateOnlyFromOwningSource`.
4. **Compromised core vs. supervisor.** The core sends an index signed with a key not in the supervisor's trust root, or an app entry with a tag-only image. The supervisor refuses. → Task 9 `TestImportRejectsUnknownKey`, `TestMarketAppRequiresDigest`.
5. **Update of a running plugin fails.** The new version crashes; the previous one must stay restorable with one click and config/data must be untouched. → Task 7 `TestRollbackRestoresPrevious`.

---

## File Structure

| Path | Responsibility |
|---|---|
| `internal/version/version.go` | platform version + comparison |
| `internal/market/sign.go, index.go` | keys, signatures, index parse/validate, SemVer |
| `internal/pluginpkg/extract.go` | safe tar.gz extraction + tree check (core and launcher) |
| `internal/market/cli.go`, `cmd/smarthome` | `smarthome market keygen|pack|index|sign|verify` |
| `internal/store/migrations/0033_market.sql` | `market_sources`, `market_installed` |
| `internal/market/sources.go, fetch.go, media.go, catalog.go` | sources CRUD, fetch loop, image cache, merged package view |
| `internal/launcher/install_linux.go` (+ protocol/server) | install/rollback/uninstall/purge |
| `internal/plugins/install.go, host.go` | `PluginInstaller` (launcher client + exec fallback), `Host.Rescan`, origins |
| `internal/market/installer.go, jobs.go, restore.go` | install/update/rollback/remove, jobs, restore reconcile |
| `internal/dashboards/mtemplates.go` | template format, slot apply, export |
| `internal/supervisor/market.go`, `internal/apps/supervisor/client.go` | supervisor trust root + import; core client |
| `internal/api/market_handlers.go` | admin market API |
| `internal/api/sandbox.go` | tokens, `/sandbox/` routes, framing headers |
| `web/src/lib/sandbox/{runtime.ts,bridge.ts}`, `web/vite.sandbox.config.ts`, `web/src/lib/components/SandboxFrame.svelte` | sandbox runtime + bridge |
| `web/src/routes/admin/market/**`, `web/src/lib/market.ts` | marketplace UI |
| `cmd/fake-market/main.go`, `e2e/market.spec.ts` | e2e source + tests |

---

### Task 1: Version, keys, signatures and the index format

**Files:** Create `internal/version/version.go`, `internal/market/{sign.go,index.go}` (+ tests).

**Interfaces:**
- **Produces:**
  - `version.Version string`; `version.Compare(a, b string) (int, error)` (SemVer incl. pre-release ordering, `-dev` stripped); `version.Valid(s string) bool`.
  - `type PublicKey struct{ Key ed25519.PublicKey }`; `ParsePublicKey(s string) (PublicKey, error)`; `(PublicKey) String() string`; `(PublicKey) ID() string`.
  - `type SecretKey struct{ Key ed25519.PrivateKey }`; `ParseSecretKey(s string) (SecretKey, error)`; `GenerateKey() (SecretKey, PublicKey, error)`; `(SecretKey) String()`; `(SecretKey) Public() PublicKey`.
  - `Sign(sk SecretKey, data []byte) string` (base64 line); `Verify(pk PublicKey, data []byte, sig string) error` (`ErrBadSignature`).
  - `type Index struct{ Format int; Serial int64; Generated time.Time; Name string; Packages []Package }`, `Package{Type, ID string; Name, Summary, Description map[string]string; Author, License, Homepage string; Icon *Media; Screenshots []Media; Rating *Rating; Requires []Ref; Versions []Version}`, `Media{URL, SHA256 string; Size int64}`, `Rating{Average float64; Count int; URL string}`, `Ref{Type, ID string}`, `Version{Version, Released, MinPlatform string; Changelog map[string]string; Artifacts []Artifact; App json.RawMessage}`, `Artifact{Platform, URL, SHA256 string; Size int64}`.
  - `ParseIndex(data []byte) (Index, error)` validating every rule of Global Constraints/spec §4.2 (an `app` version needs `App` and no artifacts; others need artifacts and no `App`; `rating.average` 0–5; screenshots ≤ 6; media/artifact sha256 64 lower hex, size > 0 and within limits per type).
  - `VerifyIndex(pk PublicKey, data []byte, sig string) (Index, error)` = Verify then ParseIndex.
  - `(Package) Latest(prerelease bool) (Version, bool)`; `(Version) ArtifactFor(platform string) (Artifact, bool)` (exact, else `any`).
- [ ] **Step 1: Write the tests.** `TestKeyRoundTrip` (string → parse → same ID), `TestKeyIDKnownVector` (fixed 32 bytes → fixed ID computed in test via sha256), `TestVerifyRejects` (wrong key, flipped data byte, truncated sig, non-base64), `TestSigTrailingNewline`, `TestParseIndexRejects` (format 2, duplicate type/id, bad id per type, 21 versions, unsorted versions, app version with artifacts, plugin without artifacts, rating 5.5, 7 screenshots, uppercase sha), `TestParseIndexIgnoresUnknownFields`, `TestLatestSkipsPrerelease`, `TestArtifactForFallsBackToAny`, `TestVersionCompare` (`1.0.0-rc.1 < 1.0.0`, `0.6.0-dev == 0.6.0`, `1.10.0 > 1.9.0`).
- [ ] **Step 2:** Tests fail, implement, `go test ./internal/version/... ./internal/market/...` passes.
- [ ] **Step 3:** Commit `feat(market): Schlüssel, Signaturen und Index-Format`.

### Task 2: Safe package extraction

**Files:** Create `internal/pluginpkg/{extract.go,tree.go}` (+ tests).

**Interfaces:**
- **Produces:**
  - `type Limits struct{ MaxPacked, MaxUnpacked int64; MaxEntries, MaxName int }`; `PluginLimits = Limits{100<<20, 300<<20, 5000, 255}`.
  - `ExtractTarGz(r io.Reader, dst string, l Limits) error`: `dst` must be an empty existing directory; uses `os.Root` on `dst`; accepts only `tar.TypeReg` and `tar.TypeDir`; rejects absolute names, `..` segments, names longer than `MaxName`, duplicate names, and running totals over the limits (counted from bytes actually written, not headers); file modes written as 0644/0755 (dirs) regardless of the header; packed size counted on the raw reader.
  - `CheckTree(root string, l Limits) error`: walks without following links (`os.Lstat`), allows only regular files and directories, enforces entries/size/name limits. Used by the launcher.
  - Errors wrap `ErrUnsafe` with a German-free English reason (shown in logs).
- [ ] **Step 1: Write the tests** (tar built in-memory): `TestExtractOK` (nested dirs, modes normalized), `TestExtractRejectsTraversal`, `TestExtractRejectsAbsolute`, `TestExtractRejectsSymlink`, `TestExtractRejectsHardlink`, `TestExtractRejectsDevice`, `TestExtractRejectsTooManyEntries`, `TestExtractRejectsUnpackedSize` (header size small, body large is impossible in tar — instead: total of real files over limit), `TestExtractRejectsLongName`, `TestExtractRejectsDuplicate`, `TestExtractNeedsEmptyDst`, `TestCheckTreeRejectsSymlink`, `TestCheckTreeRejectsFifo` (skip on non-unix).
- [ ] **Step 2:** Implement; `go test ./internal/pluginpkg/...` passes.
- [ ] **Step 3:** Commit `feat(pluginpkg): Sicheres Entpacken von Plugin-Paketen`.

### Task 3: Publisher CLI

**Files:** Create `internal/market/cli.go` (+ `cli_test.go`); modify `cmd/smarthome/main.go` (subcommand `market`).

**Interfaces:**
- **Consumes:** Task 1 keys/index, Task 2 limits; `widgets` package validation (export a `widgets.CheckPackage(data []byte) (id, version string, err error)` if none exists), plugin manifest parser `plugins.ParseManifest` (or the existing loader), template validation is added in Task 8 — until then `pack --type template` checks JSON + `format:1` + id only.
- **Produces:** `func RunCLI(args []string, stdout, stderr io.Writer, env func(string) string, httpc *http.Client) int`:
  - `keygen`: secret on stdout, public on stderr; writes no file.
  - `pack <dir> --type plugin|widget|template --out <file>`: plugin → tar.gz of the dir content (validated with `pluginpkg.CheckTree` + manifest, `builtin` refused); widget → zip; template → the JSON file copied. Prints `sha256 size`.
  - `index <packages.yaml> --out <dir>`: YAML has `name` and `packages` in index shape but artifacts/media only with `url` (+ optional local `file` to hash instead of downloading); computes sha256/size, sets `generated`, `serial` = existing `<dir>/index.json` serial + 1 (else 1); writes `index.json` (2-space indent, trailing newline) after `ParseIndex` succeeds.
  - `sign <dir>`: needs `SMARTHOME_MARKET_KEY`, else exit 2 with message; writes `index.json.sig`.
  - `verify <url|dir> --key <public>`: fetch/read both files, `VerifyIndex`, print serial and package count.
- [ ] **Step 1: Write the tests** using a temp dir and `httptest.Server`: `TestKeygenWritesNoFile`, `TestSignNeedsKeyEnv`, `TestIndexSignVerifyRoundTrip` (pack a tiny plugin dir + widget zip, index from YAML with `file:` entries, sign, verify OK), `TestIndexIncrementsSerial`, `TestVerifyDetectsTamper`, `TestPackRefusesBuiltin`.
- [ ] **Step 2:** Implement; `go test ./internal/market/... ./cmd/smarthome/...` passes.
- [ ] **Step 3:** Commit `feat(market): Werkzeug für Herausgeber`.

### Task 4: Sources, fetching and media cache

**Files:** Create `internal/store/migrations/0033_market.sql` (exact DDL from spec §5), `internal/market/{sources.go,fetch.go,media.go,catalog.go}` (+ tests).

**Interfaces:**
- **Produces:**
  - `const OfficialID = "official"`; package vars `OfficialURL, OfficialKey string` (both empty → official source not seeded).
  - `type Source struct{ ID, Name, URL, PublicKey string; Enabled, Prerelease bool; Serial int64; FetchedAt, CheckedAt *time.Time; LastError string; Official bool }`.
  - `type Sources struct`; `NewSources(db *store.DB, httpc *http.Client, mediaDir string, clock func() time.Time) *Sources`; `Seed(ctx)` inserts the official source if the constants are set and it is missing.
  - `List(ctx) ([]Source, error)` (official first, then lower(name)); `Add(ctx, name, url, key string) (Source, error)` — fetches and verifies first, stores only on success; `Update(ctx, id, Patch)`; `Remove(ctx, id)` → `ErrInUse` if `market_installed` references it, `ErrOfficial` for the official one.
  - `Refresh(ctx, id) error`, `RefreshAll(ctx)`; `Run(ctx)` loop: first after `FirstDelay=1m`, then every `Interval=6h` (fields overridable in tests).
  - Refresh rules: fetch `<url>/index.json.sig` then `<url>/index.json` (URL joined with a single `/`); limits from Global Constraints; serial rule; on success store bytes, sig, serial, `fetched_at`, clear error; on failure set `checked_at` + `last_error` and keep the old index. After success call the optional hook `OnIndex func(src Source, data []byte, sig string)` (Task 9 uses it) and prefetch media (icons + screenshots) into `mediaDir/<sha256>` (verified, sniffed type, ≤ 1 MiB; failures only logged).
  - `Index(ctx, sourceID) (Index, []byte, string, error)` — the stored verified index.
  - `Media(sourceID, sha string) (path, contentType string, err error)` — only hashes present in that source's index.
  - `type PackageView struct{ SourceID, SourceName string; Package Package; Latest Version; Compatible bool; Incompatible string /* reason key */; Installed *Installed; UpdateAvailable bool }` and `Catalog(ctx, filter Filter, lang string) ([]PackageView, error)` with `Filter{Type, Query, Sort string}` and the sort rules of Global Constraints. `Installed` comes from `market_installed` (`type Installed struct{ Type, PackageID, SourceID, Version, PreviousVersion, SHA256, State, Error string; InstalledAt, UpdatedAt time.Time }`, `ListInstalled(ctx)`, `GetInstalled(ctx, type, id)` live in `sources.go` too). Compatibility: `min_platform` ≤ `version.Version` and an artifact for the platform (apps: always compatible).
- [ ] **Step 1: Write the tests** with `httptest.Server` and keys from Task 1: `TestAddVerifiesBeforeStoring` (bad sig → error, nothing stored), `TestSerialRollbackRejected` (serial 5 then 4 → error kept, index still 5), `TestSameSerialDifferentBytesRejected`, `TestRefreshKeepsOldIndexOnError`, `TestRemoveInUse`, `TestOfficialSeededOnlyWithConstants`, `TestMediaOnlyKnownHashes`, `TestMediaRejectsSVG`, `TestCatalogSortDefaultNameThenRating`, `TestCatalogIncompatibleMinPlatform`, `TestCatalogMarksUpdateAvailable`, `TestRunFirstDelay` (fake clock/short intervals).
- [ ] **Step 2:** Implement; `go test ./internal/market/... ./internal/store/...` passes.
- [ ] **Step 3:** Commit `feat(market): Quellen, Abruf und Bild-Cache`.

### Task 5: Launcher install operations

**Files:** Modify `internal/launcher/{protocol.go,server.go,launcher_linux.go,launcher_other.go}`, create `internal/launcher/install_linux.go` (+ `install_linux_test.go`); modify `cmd/smarthome/isolation.go` (trusted dir `<data>/market/plugins`), `internal/paths` (`MarketPluginsDir()`, `MarketStagingDir()` = `<data>/core/market/staging`); `internal/plugins/launcher_client.go`.

**Interfaces:**
- **Produces:**
  - Ops `OpInstall="install"`, `OpRollback="rollback"`, `OpUninstall="uninstall"`, `OpPurge="purge"`; event `EventDone="done"`; `Event.Op string json:"op,omitempty"` (error events of the new ops carry `Op`; start errors keep `Op` empty).
  - Launcher creates `<data>/market/plugins` (root, 0755) at start and treats it as a trusted plugin dir after the image dirs.
  - `install`: refuse if running; `pluginpkg.CheckTree(staging/<id>, PluginLimits)`; parse `plugin.yaml` (id must equal, `builtin` must be false); copy into `<id>.new` (root, dirs 0755, files 0644, executable from manifest 0755; for `runtime: node` the script stays 0644); remove old `<id>.prev`; rename `<id>`→`<id>.prev` if present; rename `<id>.new`→`<id>`; fsync dir.
  - `rollback`: swap `<id>` and `<id>.prev` (via `<id>.swap`); error if no `.prev`.
  - `uninstall`: remove `<id>`, `<id>.prev`, `<id>.new`. `purge`: remove `<data>/plugins/<id>` and drop its UID from `uids.json`. Both refused while running.
  - Core: `func (c *LauncherClient) Install|Rollback|Uninstall|Purge(ctx, id string) error` — sends the op, waits for the matching `done`/`error` event (by op+id), timeout 2 min.
- [ ] **Step 1: Write the tests** (Linux, root-only tests skip otherwise, like the existing launcher tests; plus protocol tests on all platforms): `TestDecodeNewOps`, `TestInstallCopiesRootOwnedModes`, `TestInstallKeepsPrevious`, `TestRollbackSwaps`, `TestInstallRefusedWhileRunning`, `TestInstallRejectsTamperedStaging` (symlink in staging, id mismatch, builtin: true), `TestUninstallKeepsDataPurgeRemoves`, core `TestLauncherClientInstallWaitsForDone` (fake conn).
- [ ] **Step 2:** Implement; `go test ./internal/launcher/... ./internal/plugins/... ./cmd/smarthome/...` passes (and in Docker: `make docker` builds).
- [ ] **Step 3:** Commit `feat(launcher): Marktplatz-Plugins ablegen, zurückdrehen und entfernen`.

### Task 6: Plugin host – installer abstraction, rescan and origins

**Files:** Create `internal/plugins/install.go` (+ test); modify `internal/plugins/{host.go,manifest.go,launcher.go}`, `internal/api` plugin list JSON, `internal/app/app.go` (plugin dirs incl. market dir).

**Interfaces:**
- **Consumes:** Task 5 client methods; `paths.MarketPluginsDir()`.
- **Produces:**
  - `type PluginInstaller interface{ Install, Rollback, Uninstall, Purge(ctx context.Context, id string) error }`; `LauncherClient` implements it; `ExecInstaller{MarketDir, StagingDir, DataDir string}` does the same steps as the launcher without chown (dev/macOS).
  - `type Origin string` = `OriginBundled|OriginManual|OriginMarket` (`"bundled"|"manual"|"market"`); HostConfig gets `BundledDirs, ManualDirs []string, MarketDir string` (existing `--plugin-dir` values: the image dir `/opt/smarthome/plugins` and the repo `./plugins` count as bundled — decide by an explicit `HostConfig.BundledDirs` filled from the first `--plugin-dir`; further `--plugin-dir` values are manual).
  - `Discover` returns origin per manifest; a market manifest with `builtin: true` is skipped with a log line.
  - `(*Host) Rescan(ctx, id string) error`: stops the plugin if running, re-reads its manifest from the dirs in order (bundled, manual, market), adds/replaces/removes the in-memory plugin, keeps DB config/enabled, starts it if enabled. Removing marks its devices unavailable (existing `markUnavailable`).
  - `(*Host) Origin(id) (Origin, bool)`; `PluginStatus` gains `Origin`; `(*Host) Stopped(ctx, id) error` (stop and wait, used before installer ops); `(*Host) RecentCrashes(id string, window time.Duration) int`.
  - `(*Host) HasBundled(id string) bool` (for ID-collision checks).
- [ ] **Step 1: Write the tests:** `TestDiscoverOrigins`, `TestDiscoverSkipsMarketBuiltin`, `TestRescanAddsPlugin`, `TestRescanReplacesKeepsConfig`, `TestRescanRemovesMarksUnavailable`, `TestExecInstallerInstallRollback` (temp dirs).
- [ ] **Step 2:** Implement; `go test ./internal/plugins/... ./internal/api/... ./internal/app/...` passes.
- [ ] **Step 3:** Commit `feat(plugins): Neu einlesen, Herkunft und Installations-Schnittstelle`.

### Task 7: Installer, jobs and restore (plugins and widgets)

**Files:** Create `internal/market/{installer.go,jobs.go,restore.go}` (+ tests); modify `internal/widgets/store.go` (`InstallVerified`, `.prev` keep, `Rollback`, `Origin` field / `IsMarket` via callback).

**Interfaces:**
- **Consumes:** Tasks 1–6; `widgets.Store`.
- **Produces:**
  - `widgets.(*Store) InstallBytes(data []byte, wantID, wantVersion string) (Package, error)` (same checks as upload + id/version match; keeps the previous dir as `<id>.prev`), `Rollback(id) (Package, error)`; uploads also keep `.prev`.
  - `type Installer struct`; `NewInstaller(deps InstallerDeps) *Installer` with `InstallerDeps{DB, Sources *Sources, Plugins PluginHost /* Rescan, Stopped, Origin, HasBundled, RecentCrashes */, PluginOps plugins.PluginInstaller, Widgets *widgets.Store, BuiltinWidget func(type string) bool, Templates TemplateStore /* Task 8, nil-safe until then */, Apps AppInstaller /* Task 9, nil-safe */, StagingDir, DownloadDir string, HTTP *http.Client, Audit, Notify func()}`.
  - `Install(ctx, actor, sourceID, typ, id, version string) (jobID string, err error)`, `Update(ctx, actor, typ, id, version string)` (version "" = latest compatible from owning source), `Rollback(ctx, actor, typ, id)`, `Remove(ctx, actor, typ, id string, purge bool)`; `Job(id) (Job, bool)`; `type Job struct{ ID, Type, PackageID, Step, Error string; Done bool; StartedAt time.Time }`. Errors `ErrBusy`, `ErrIDTaken`, `ErrNotInstalled`, `ErrWrongSource`, `ErrIncompatible`, `ErrNoPrevious`.
  - Pipeline: download artifact to `DownloadDir` with size cap → sha256 check → type step (plugin: empty staging, `pluginpkg.ExtractTarGz`, manifest check, `Plugins.Stopped`, `PluginOps.Install`, `Plugins.Rescan`, restart if previously running; widget: `InstallBytes`) → upsert `market_installed` (`state`, `version`, `previous_version`, `sha256`) → audit → `Notify()`.
  - `Restore(ctx)`: for every `installed` row whose files are missing (plugin dir / widget dir / template file / app via `Apps`), reinstall the stored version from its source; missing version → `state=failed`, `error="version_gone"`. Called once at start after sources are loaded.
- [ ] **Step 1: Write the tests** (fake plugin host + ExecInstaller in temp dirs, httptest source): `TestInstallPluginEndToEnd`, `TestInstallRejectsHashMismatch`, `TestInstallRefusesBundledID`, `TestInstallRefusesUploadedWidgetID`, `TestUpdateOnlyFromOwningSource`, `TestRollbackRestoresPrevious` (config row untouched), `TestRemoveKeepsDataUnlessPurge`, `TestOneJobAtATime`, `TestRestoreReinstallsMissing`, `TestRestoreVersionGone`, `TestWidgetInstallAndRollback`.
- [ ] **Step 2:** Implement; `go test ./internal/market/... ./internal/widgets/...` passes.
- [ ] **Step 3:** Commit `feat(market): Installieren, Aktualisieren, Zurückdrehen und Wiederherstellen`.

### Task 8: Dashboard templates

**Files:** Create `internal/dashboards/mtemplates.go` (+ test); modify `internal/dashboards/{dashboards.go,templates.go}`, `internal/api/dashboard_handlers.go`, `internal/market/installer.go` (template type).

**Interfaces:**
- **Produces:**
  - `type MarketTemplate struct{ Format int; ID string; Title map[string]string; Icon string; Slots []Slot; Layout json.RawMessage }`, `Slot{ID, Kind, CapabilityType string; Label map[string]string; Optional bool}`; `ParseTemplate(data []byte, knownWidget func(string) bool, capTypes func(string) bool) (MarketTemplate, error)`: format 1, id regex, kinds `capability|device|area`, layout parses as LayoutV2 with `slot` on widgets/sections and **no** `capability_id|device_id|area_id` (`ErrRealID`), every slot used exists, widget types known.
  - `TemplateStore` with `Dir string`: `Put(id string, data []byte) error`, `Remove(id)`, `List() []MarketTemplate`, `Get(id)`. Files `<data>/core/market/templates/<id>.json`.
  - `Apply(t MarketTemplate, assign map[string]string) (LayoutV2, error)`: replaces slots by IDs; missing required → `ErrSlotMissing`; optional empty → widget dropped; result checked with the existing `RefChecker`.
  - `Export(l LayoutV2, names func(kind, id string) string) (MarketTemplate, error)`: every distinct ref becomes a slot (`s1`, `s2`, … in first-use order, label = current name, capability_type from the registry).
  - API: `GET /dashboards/templates` items gain `source: "builtin"|"market"` and `slots` for market ones; `POST /dashboards` accepts `template` + `slots` map; `GET /dashboards/{id}/template` (admin) returns the export JSON with `Content-Disposition: attachment`.
- [ ] **Step 1: Write the tests:** `TestParseTemplateRejectsRealID`, `TestParseTemplateUnknownSlot`, `TestParseTemplateUnknownWidget`, `TestApplyRequiredMissing`, `TestApplyOptionalDropped`, `TestApplyChecksRefs`, `TestExportRoundTrip` (export → parse → apply with original IDs → same layout refs), API `TestCreateDashboardFromMarketTemplate`, installer `TestInstallTemplate`.
- [ ] **Step 2:** Implement; `go test ./internal/dashboards/... ./internal/api/... ./internal/market/...` passes.
- [ ] **Step 3:** Commit `feat(dashboards): Vorlagen aus dem Marktplatz anwenden und exportieren`.

### Task 9: Supervisor market apps

**Files:** Create `internal/supervisor/market.go` (+ test); modify `internal/supervisor/{catalog.go,manager.go,server.go,docker.go}`, `cmd/smarthome-supervisor/main.go`, `internal/apps/supervisor/client.go`, `internal/apps/reconcile.go`, `internal/market/installer.go` (app type, `OnIndex` push), `deploy/compose.yaml` (commented env example).

**Interfaces:**
- **Produces (supervisor):**
  - `type TrustRoot map[string]market.PublicKey` (key ID → key); `LoadTrustRoot(official string, env string) (TrustRoot, error)`.
  - `PUT /v1/market/{keyid}` body `{"index": "<base64 bytes>", "sig": "…"}`: keyid must be in the trust root, `market.VerifyIndex`, serial ≥ stored, every `app` version entry validated with the embedded-catalog validator plus the digest rule; stores `<state>/market/<keyid>.json|.sig` (0640) and keeps them in memory; reloads + re-verifies at start. Response 204; errors 400/403/409 with code.
  - `GET /v1/market` lists imported key IDs + serials.
  - `POST /v1/apps` accepts optional `source`, `version`; market apps resolved from the imported index (`id` must not collide with the embedded catalog); labels `smarthome.market.source|version`; update accepts `version`.
- **Produces (core):** client `ImportMarket(ctx, keyID string, index []byte, sig string) error`, `Install(ctx, id, source, version string)`, `Update(ctx, id, version string)`; `Sources.OnIndex` hook pushes indexes containing apps; on supervisor reconnect (existing health/reconcile loop) re-push all. Installer app type: `Apps.Install/Update/Remove` + `market_installed`; rollback = update to `previous_version`.
- [ ] **Step 1: Write the tests** (fake docker engine from TP5): `TestImportRejectsUnknownKey`, `TestImportRejectsBadSignature`, `TestImportSerialRollback`, `TestMarketAppRequiresDigest`, `TestMarketAppIDCollision`, `TestInstallMarketAppLabels`, `TestImportPersistsAndReloads`, core `TestIndexPushedOnRefresh`, `TestInstallerAppInstallUpdate`.
- [ ] **Step 2:** Implement; `go test ./internal/supervisor/... ./internal/apps/... ./internal/market/...` passes.
- [ ] **Step 3:** Commit `feat(supervisor): Signierte Marktplatz-Apps mit Digest`.

### Task 10: Core market API and wiring

**Files:** Create `internal/api/market_handlers.go` (+ test); modify `internal/api/{server.go,ws.go}`, `internal/app/app.go` (construct Sources/Installer, `Seed`, `Run`, `Restore`, shutdown order), `internal/api/widget_handlers.go` + plugin list (show market origin).

**Interfaces:**
- **Produces:** routes per spec §12 under `/api/v1/admin/market` (admin): `GET/POST /sources`, `PATCH/DELETE /sources/{id}`, `POST /sources/{id}/refresh`, `POST /refresh`, `GET /packages?type=&q=&sort=`, `GET /packages/{source}/{type}/{id}`, `GET /media/{source}/{sha256}` (`Cache-Control: private, max-age=86400`, `Content-Security-Policy: sandbox; default-src 'none'`), `GET/POST /installed`, `POST /installed/{type}/{id}/update|rollback`, `DELETE /installed/{type}/{id}?purge=`, `GET /jobs/{id}`. Error mapping: `ErrBusy`→409 `busy`, `ErrIDTaken`→409 `id_taken`, `ErrWrongSource`→409, `ErrIncompatible`→422, not found→404, validation→400. Package JSON includes `source_key_id`, `insecure_http`. Install confirmation for plugins: the index cannot describe pages/actions, so `POST /installed` with `"dry_run": true` runs download → verify → extract into staging and returns the manifest summary (pages, widgets, actions with `min`, `mqtt_topics`, `runtime`) without activating; the following real install reuses the staged files when the sha256 matches.
  - WebSocket `market_changed`; audit names per Global Constraints.
  - Widget admin list and plugin admin list include `origin` and `market_source`.
- [ ] **Step 1: Write the tests:** `TestMarketRoutesAdminOnly`, `TestAddSourceBadKey400`, `TestInstallBusy409`, `TestDryRunReturnsManifestSummary`, `TestMediaHeaders`, `TestMarketChangedEvent`, `TestPackagesDefaultSort`.
- [ ] **Step 2:** Implement; `go test ./...` passes.
- [ ] **Step 3:** Commit `feat(api): Marktplatz-API`.

### Task 11: Sandbox backend

**Files:** Create `internal/api/sandbox.go` (+ test); modify `internal/api/{middleware.go,server.go,plugin_handlers.go,widget_handlers.go}`, `internal/web/embed.go` (serve `_sandbox/runtime.js` and `frame.html` from the embedded build; placeholder for tests).

**Interfaces:**
- **Produces:**
  - `type SandboxTokens struct`; `NewSandboxTokens(clock func() time.Time)`; `Issue(t TokenSpec) string` with `TokenSpec{SessionID, UserID, Kind /*page|widget*/, Origin /*plugin:<id> | package:<id>*/, CapIDs []string}`; `Resolve(token string) (TokenSpec, bool)` (checks the session is still valid via the existing session lookup); `DropSession(sessionID)` called on sign-out/session deletion. TTL 12 h.
  - `POST /api/v1/sandbox/tokens` body `{kind, origin, capability_ids?}`: plugin pages need the same right as today's page script; widgets need the widget to be listed for the user and every capability visible to the user; else 404.
  - `GET /sandbox/{token}/frame.html` (frame document: `<!doctype html><meta charset=utf-8><script type=module src="runtime.js"></script>`), `/sandbox/{token}/runtime.js`, `/sandbox/{token}/assets/*` (the origin's assets via the existing asset serving rules), `/sandbox/{token}/snapshot/{capId}` (only `CapIDs`). Headers per Global Constraints; frame CSP per spec §10.2 with the request-derived origin written out.
  - Framing: middleware sets `frame-ancestors 'none'` + `X-Frame-Options: DENY` on every response not under `/sandbox/` (including `/api/v1/plugins/…/assets` and JSON).
  - `GET /widgets` and the plugin pages list gain `sandboxed bool` (market origin or package).
- [ ] **Step 1: Write the tests:** `TestTokenBoundToSession` (other session/sign-out → 404), `TestTokenOriginScope` (assets of another plugin → 404), `TestSnapshotOnlyBoundCaps`, `TestFrameHeaders` (CSP contains `sandbox allow-scripts`, ACAO `null`, no XFO), `TestNonSandboxResponsesDenyFraming` (API JSON, plugin asset, SPA), `TestTokenRequiresRight`, `TestWidgetListSandboxedFlag`.
- [ ] **Step 2:** Implement; `go test ./internal/api/... ./internal/web/...` passes.
- [ ] **Step 3:** Commit `feat(api): Abgeschotteter Rahmen für fremde Oberflächen`.

### Task 12: Sandbox frontend – runtime and bridge

**Files:** Create `web/src/lib/sandbox/{protocol.ts,bridge.ts,runtime.ts}` (+ tests), `web/vite.sandbox.config.ts`, `web/src/lib/components/SandboxFrame.svelte`; modify `web/package.json` (`build`: `vite build && vite build -c vite.sandbox.config.ts`, output `build/_sandbox/runtime.js`, `emptyOutDir: false`), `web/src/lib/widgets/{loader.ts,CustomWidget.svelte}`, `web/src/routes/p/[plugin]/[page]/+page.svelte`, `Makefile`/`deploy/Dockerfile` only if the build output path needs it.

**Interfaces:**
- **Produces:**
  - `protocol.ts`: op names (`state, subscribe, unsubscribe, command, history, snapshotUrl, openDetails, pluginAction, navigate, resize, ready, error`) and per-op argument validators; constants `MAX_MESSAGE = 65536`, `MAX_RATE = 50`, `OVERLOAD_RELOAD_MS = 5000`, `MAX_PAGE_HEIGHT = 20000`.
  - `bridge.ts`: `createBridge(port: MessagePort, handlers: BridgeHandlers, opts?) : { close(), push(op, data) }` — validates, rate-limits, answers `{id, ok, result|error}`; host→frame pushes `props`, `theme`, `state`.
  - `runtime.ts` (frame side): waits for `smarthome:init` (`{kind, script, element, lang, theme}` + port), applies theme variables on `:root`, imports the script from `assets/…`, waits ≤ 10 s for the element, mounts it; widgets: builds a `WidgetHost` proxy (`state` served from pushed state cache, `stream()` → `null`, `snapshotUrl` → `snapshot/<capId>`), sets props on every `props` push; pages: exposes frozen `window.smarthome = { pluginAction, t, navigate }`, reports height via `ResizeObserver`.
  - `SandboxFrame.svelte` props `{ kind, origin, script, element, capabilityIds?, widgetProps?, host?, onError }`: fetches a token, renders the iframe per Global Constraints, sets up `MessageChannel` on `load`, forwards theme changes.
  - Foreign widgets with `sandboxed: true` and plugin pages of sandboxed plugins render via `SandboxFrame`; others unchanged.
- [ ] **Step 1: Write the tests (Vitest):** `bridge rejects unknown op`, `bridge rejects oversized message`, `bridge drops over rate and signals overload`, `bridge ignores window messages` (only port), `bridge command uses host and maps errors`, `runtime sets props on element`, `runtime host.stream returns null`, `runtime applies theme vars`, `SandboxFrame sets sandbox=allow-scripts without allow-same-origin`, `loader picks SandboxFrame for sandboxed widgets`.
- [ ] **Step 2:** Implement; `cd web && npm test && npm run check && npm run build` pass and `build/_sandbox/runtime.js` exists.
- [ ] **Step 3:** Commit `feat(web): Laufzeit und Brücke für den abgeschotteten Rahmen`.

### Task 13: Marketplace UI

**Files:** Create `web/src/lib/market.ts` (+ test), `web/src/routes/admin/market/{+page.svelte,[source]/[type]/[id]/+page.svelte,installed/+page.svelte,sources/+page.svelte}`, `web/src/lib/components/market/*`; modify admin navigation (update counter), `web/src/routes/admin/dashboards` (template picker with slot step, „Als Vorlage exportieren"), `web/src/routes/admin/{plugins,widgets}` (origin label), i18n de/en.

**Interfaces:**
- **Consumes:** Task 10 API, Task 8 template API, `market_changed`.
- **Produces:** `market.ts` API wrappers + `sortPackages(list, sort, lang)` (mirrors server order for client-side re-sort), `followJob(id, signal)` reuse from `apps.ts` pattern; pages per spec §14: browse (type filter, search, sort select default „Name A–Z"), detail (gallery, versions, rating with source, deps with missing links, install confirmation from dry-run summary, update/rollback/remove with „Daten auch löschen"), installed (updates first), sources (add with URL + key, status, toggles, HTTP hint, apps-from-private-source hint). Status badges always with text.
- [ ] **Step 1: Write the tests:** `sortPackages name default/rating/updated`, `installed list puts updates first`, `confirmation lists actions with levels`, `template slot step requires required slots`, `insecure http hint shown`.
- [ ] **Step 2:** Implement; `npm test && npm run check` pass.
- [ ] **Step 3:** Commit `feat(web): Marktplatz-Oberfläche`.

### Task 14: Deployment, docs and end-to-end

**Files:** Create `cmd/fake-market/main.go`, `e2e/market.spec.ts`, e2e fixtures (tiny Node plugin with a page + action and a widget, built and signed at test time with `smarthome market`); modify `e2e/run.sh`, `deploy/{compose.yaml,install.sh,Dockerfile}` (`-ldflags` version, fake-market only in the e2e image path), `Makefile`, `docs/betrieb.md` (section „Marktplatz": sources, keys, official source setup with `op run`, private sources, supervisor keys, sandbox limits), followups doc `docs/superpowers/followups/2026-11-23-teilprojekt-6-offene-punkte.md` is written by the controller later.

**Interfaces:** `fake-market` serves a directory over HTTP (flag `-dir`, `-listen`) and can switch to a tampered copy on `POST /__tamper`.

- [ ] **Step 1: e2e cases:** add source → packages listed; install widget → place on dashboard → renders in iframe and toggles a simulator light; install Node plugin → enable → page in iframe → action works; in-frame probe: `document.cookie === ''` and `fetch('/api/v1/me')` fails or returns 401; update + rollback of the widget; apply a market template with slot assignment; tampered index → source shows error, packages unchanged; bundled Zigbee page still loads in-origin.
- [ ] **Step 2:** `make docker && make e2e-ui` all green; `go test ./...`, `cd web && npm test && npm run check` green.
- [ ] **Step 3:** Commit `test(e2e): Marktplatz Ende-zu-Ende; docs: Betrieb Marktplatz`.
