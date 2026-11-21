# Teilprojekt 3: Oberfläche und Dashboards – Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A distinct look & feel, dense tile dashboards with per-form-factor grid layouts, an in-place editor, a widget contract usable by built-in, plugin and uploaded widgets, kiosk mode and camera live view.

**Architecture:** Core: layout model v2 (versioned JSON with x/y/w/h tiles), validation, write endpoints, template layouts per form factor, widget package storage, go2rtc-based stream proxy with a new plugin `StreamRequest`. Frontend: design tokens + theme preference, a TS layout engine (auto-placement, inheritance reflow, overlap checks), a widget registry with a typed contract and per-instance host API, built-in Svelte widgets, a custom-element adapter for foreign widgets, the editor on the dashboard page, kiosk mode.

**Tech Stack:** Go 1.27.4 (CGO_ENABLED=0), SQLite, SvelteKit 2 + Svelte 5, plain CSS, Vitest + happy-dom + @testing-library/svelte, Playwright, `@mdi/js`, go2rtc (bundled binary), protobuf/buf, TS SDK.

**Spec:** `docs/superpowers/specs/2026-11-21-teilprojekt-3-oberflaeche-design.md` (parent: `docs/superpowers/specs/2026-11-20-smart-home-plattform-design.md` §7.13). Open Fundament points: `docs/superpowers/followups/2026-11-20-fundament-offene-punkte.md` (dashboard items at line ~79).

## Global Constraints

- Columns per form factor: phone 4, tablet 8, desktop 12. Inheritance phone → tablet → desktop (existing `FallbackOrder`), inherited layouts reflowed proportionally.
- Layout JSON `"version":2`; v1 read and converted on read, only v2 written.
- Layout limits: ≤ 500 widgets, ≤ 256 KB JSON, no overlap after auto-placement, sizes within the grid, widget types must be registered, config valid against the widget's schema.
- Widget package upload: ≤ 2 MB zip, `widget.yaml` + ES module (+ optional `i18n/de.json`, `i18n/en.json`), stored under `<data>/widgets/<id>/`, type namespace `x-<id>`, no path traversal, admin only, audited.
- Widgets only reach capabilities bound to them and visible to the viewer; commands go through the existing confirm/PIN path.
- States never by colour alone (text/symbol/fill); WCAG AA contrast for text tokens in light and dark; keyboard-operable editor; `prefers-reduced-motion` respected.
- Theme: `light | dark | auto`, default `auto`, per user and per client with client → user → default inheritance.
- Kiosk: per client; idle return default 5 min; Wake Lock where available.
- Stream: go2rtc bound to 127.0.0.1 on a random port, never exposed; per-viewer rights check (`view` on the camera capability), audit entry per stream start, stream removed 30 s after the last viewer; fallback snapshot refresh every 2 s while visible.
- All texts de + en; every list/table has an explicit default sort.
- New npm/Go dependencies only when necessary, pinned exactly, ≥ 2 weeks old; no UI component library.
- Commit once per task (authorized), repo message style, ending with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`; stage only own paths (never `git add -A`). No push.

## Review Focus

1. **A widget asks for a capability that is not bound to it or not visible to the viewer** (e.g. a foreign widget calls `host.command` with another id): refused, nothing executed, nothing revealed. → Task 5 (`hostRejectsUnboundCapability`), Task 8 (custom element variant).
2. **An inherited layout on a narrower grid** (desktop 12 cols → phone 4 cols) with wide tiles: no tile wider than the grid, no overlap, order preserved. → Task 4 (`reflow 12→4 keeps order and fits`).
3. **Layout saved with references to deleted or merged devices/capabilities**: viewers see the rest; editor marks the broken tile; saving a layout with unknown refs is rejected with a clear error. → Task 2 (`TestPutLayoutRejectsUnknownRefs`), Task 7 (broken tile shown).
4. **Concurrent edits by two admins**: the second save must not silently overwrite — optimistic concurrency via a layout revision (`If-Match`/`revision` field → 409). → Task 2 (`TestPutLayoutConflict`), Task 7 (conflict message).
5. **Malicious widget package** (zip slip `../`, symlinks, huge entries, non-JS module, oversize): rejected, nothing written outside the widget dir. → Task 8 (`TestWidgetPackageRejects*`).

---

## File Structure

| Path | Responsibility |
|---|---|
| `internal/dashboards/layoutv2.go` (+ test) | v2 types, v1→v2 conversion, validation, auto-placement (Go side, authoritative) |
| `internal/dashboards/generate.go`, `templates.go` | template layouts per form factor with sizes |
| `internal/dashboards/dashboards.go` | SetLayout with revision, DeleteLayout, Convert |
| `internal/store/migrations/00NN_layout_revision.sql` | `revision` column, client theme/kiosk prefs |
| `internal/api/dashboard_handlers.go` | layout PUT/DELETE, convert |
| `internal/widgets/` (+ test) | widget package store (upload, list, delete, serve assets) |
| `internal/api/widget_handlers.go` | admin widget package API, public widget catalog |
| `internal/stream/` (+ test) | go2rtc manager, stream sessions, rights, cleanup |
| `internal/api/stream_handlers.go` | `GET /api/v1/capabilities/{id}/stream` WebSocket |
| `proto/plugin/v1/plugin.proto`, `pkg/pluginsdk`, `sdk/typescript` | StreamRequest/StreamResult |
| `cmd/plugin-simulator`, `cmd/plugin-hass` | stream sources |
| `web/src/lib/theme/` | tokens.css, theme store |
| `web/src/lib/layout/` | TS layout engine (place, reflow, overlap, inherit) |
| `web/src/lib/widgets/` | contract.ts, registry.ts, host.ts, adapter for custom elements, built-in widgets |
| `web/src/lib/components/dashboard/` | Grid, Section, Tile frame, DetailsOverlay |
| `web/src/lib/components/editor/` | edit mode, toolbar, palette, config panel, undo stack |
| `web/src/routes/admin/widgets/` | widget package admin page |
| `web/src/lib/kiosk.ts` | kiosk behaviour |
| `deploy/Dockerfile`, `THIRD_PARTY.md` | go2rtc binary |
| `e2e/dashboard.spec.ts` | end-to-end |

---

### Task 1: Design tokens, theme preference, shell restyle

**Files:** Create `web/src/lib/theme/tokens.css`, `web/src/lib/theme/theme.ts` (+ test); modify `web/src/routes/+layout.svelte` (move global styles to tokens; sidebar icon-only on tablet with expand toggle), `web/src/lib/components/nav/*`, settings page (theme select), core: migration adding `theme` to user prefs and client prefs (find where `form_factor_override` lives — same table/pattern), `PATCH /api/v1/me` / `PATCH /api/v1/me/clients/{id}` accept `theme`, `GET /api/v1/me` returns resolved `theme`.

**Interfaces:** Produces CSS custom properties (names below are binding for all later tasks): `--color-bg, --color-surface, --color-surface-raised, --color-text, --color-text-muted, --color-accent, --color-accent-text, --color-on, --color-on-text, --color-warn, --color-problem, --color-border, --color-focus, --space-1..--space-6 (4px steps: 4,8,12,16,24,32), --radius-s/m/l, --shadow-1/2, --font-size-s/m/l/xl, --tile-row (row height), --tile-gap`. `theme.ts`: `resolveTheme(userTheme?: Theme, clientTheme?: Theme): Theme` and `applyTheme(t: Theme)` (sets `data-theme` on `<html>`; `auto` follows `prefers-color-scheme`). Old variable names (`--bg`, `--surface`, … from the Fundament) stay as aliases until Task 12.

- [ ] Step 1 tests: `resolveTheme` (client beats user beats `auto`); a token contrast test parsing tokens.css for both themes asserting WCAG AA (≥ 4.5:1) for `--color-text`/`--color-text-muted` on `--color-bg`/`--color-surface` and `--color-on-text` on `--color-on`; Go: `TestThemePreferenceInheritance` (client override, user value, default auto; invalid value → 400).
- [ ] Step 2 run → FAIL. Step 3 implement. Step 4 `go test ./... && (cd web && npm test && npm run check)` → PASS.
- [ ] Step 5 commit `feat(web): Design-Tokens, Hell/Dunkel/Automatisch, neue Shell`.

### Task 2: Layout model v2 in the core

**Files:** Create `internal/dashboards/layoutv2.go` (+ `layoutv2_test.go`), migration adding `revision INTEGER NOT NULL DEFAULT 0` to `dashboard_layouts`; modify `dashboards.go` (`SetLayout`, new `DeleteLayout`, `Convert`), `access.go` (`restrictToVisible`: also filter device-only widgets — Fundament open point), merge hook (`HandleDeviceMerged`: report unmarshal errors instead of swallowing), `internal/api/dashboard_handlers.go`, `server.go` routes, fix Fundament items `listDashboards` race and `adminListDashboards` N+1 if they touch these paths.

**Interfaces:**
- Go types: `type LayoutV2 struct{ Version int; Fit bool; Sections []SectionV2 }`, `type SectionV2 struct{ ID, Title, AreaID string; Collapsible bool; Widgets []WidgetV2 }`, `type WidgetV2 struct{ ID, Type string; X, Y *int; W, H int; CapabilityID, DeviceID, AreaID string; Config json.RawMessage }` (JSON names snake_case as in the spec).
- `func Columns(ff FormFactor) int` (4/8/12); `func ConvertV1(raw json.RawMessage) (LayoutV2, error)` (v1 widget → `tile` 2×1, `group` → `group` 2×1, health kinds → `health_summary` 4×1 / `health_list` 4×3, placeholder kept as `text`); `func Place(l LayoutV2, cols int) LayoutV2` (fills missing x/y row-major per section, first fit); `func Validate(l LayoutV2, cols int, known WidgetCatalog, refs RefChecker) error` (limits from Global Constraints; errors carry a code: `too_many_widgets`, `too_large`, `overlap`, `out_of_grid`, `unknown_type`, `unknown_ref`, `invalid_config`).
- `WidgetCatalog` interface: `Lookup(type string) (WidgetSpec, bool)`; `WidgetSpec{ MinW, MinH, MaxW, MaxH int; Binding string; ConfigSchema json.RawMessage }`. Built-in specs are declared in Go (`internal/dashboards/widgetspecs.go`) mirroring Task 5's TS registry (same type names and sizes; a Go test and a Vitest read the same JSON file `web/src/lib/widgets/builtin-specs.json` so both stay in sync); foreign specs come from `internal/widgets` (Task 8) and plugin manifests.
- API: `PUT /api/v1/admin/dashboards/{id}/layouts/{form_factor}` body `{revision:int, layout:LayoutV2}` → 200 `{revision}`; stale revision → 409 `layout_conflict`; `DELETE …/layouts/{form_factor}` → 204; `POST /api/v1/admin/dashboards/{id}/convert` → 200 dashboard (template cleared, generated layouts for all 3 form factors stored). `GET /dashboards/{slug}` returns `layout` as v2 plus `revision` and `inherited_from` (form factor whose layout is used, `null` if own).
- [ ] Step 1 tests: `TestConvertV1`, `TestPlaceFillsGaps`, `TestValidate*` (one per error code), `TestPutLayoutRejectsUnknownRefs`, `TestPutLayoutConflict`, `TestDeleteLayoutInherits`, `TestConvertTemplate` (template becomes own, template offered again in `/dashboards/templates`), `TestRestrictToVisibleDeviceOnlyWidget`, `TestLayoutAdminOnly`, audit entries for put/delete/convert.
- [ ] Step 2 FAIL → Step 3 implement → Step 4 `go test ./...` PASS.
- [ ] Step 5 commit `feat(dashboards): Layout-Modell Version 2, Speichern, Umwandeln`.

### Task 3: Template layouts per form factor

**Files:** Modify `internal/dashboards/generate.go`, `templates.go` (+ tests).

**Interfaces:** `Generate` returns `LayoutV2` per form factor: lighting → `light` widgets (phone 2×1, tablet 2×1, desktop 3×1) grouped by area sections; climate → per area an `area`-less section with `climate` (phone 4×2, tablet 4×2, desktop 4×2) and `value` tiles (1×1 / 2×1 / 2×1) for temperature/humidity/air quality; security → `lock` (2×1), `camera` (phone 4×2, tablet 4×3, desktop 6×3), binary sensors as `tile` 2×1 (phone) / 2×1 / 2×1; media → `media` (phone 4×2, tablet 4×2, desktop 4×2); health → `health_summary` full width ×1, `health_list` full width ×4. All placed with `Place`.
- [ ] Step 1 tests: per template and form factor, `Validate` passes, no tile exceeds the grid; `TestGenerateClimateGroupsByArea`; a fixture with 20 lights produces ≤ N rows on desktop (no needless empty space: assert packing density ≥ 80 % of cells in full rows).
- [ ] Steps 2–4; Step 5 commit `feat(dashboards): Standard-Dashboards mit Layouts je Endgerät`.

### Task 4: TS layout engine

**Files:** Create `web/src/lib/layout/{types.ts,place.ts,reflow.ts,overlap.ts,index.ts}` + tests.

**Interfaces:** TS mirrors of Task 2 types (`LayoutV2`, `SectionV2`, `WidgetV2`); `columns(ff: FormFactor): number`; `place(l: LayoutV2, cols: number): LayoutV2` (same algorithm as Go — share fixtures: `web/src/lib/layout/fixtures/*.json` used by both a Vitest and a Go test via relative path); `reflow(l: LayoutV2, fromCols: number, toCols: number): LayoutV2` (scale x/w by toCols/fromCols, clamp w to [min, toCols], then re-place preserving reading order); `findOverlaps(l, cols): Array<[string,string]>`; `move(l, widgetId, x, y, cols): LayoutV2` and `resize(l, widgetId, w, h, cols, spec): LayoutV2` (push-down collision resolution).
- [ ] Step 1 tests: `place` parity with Go fixtures; `reflow 12→4 keeps order and fits` (Review Focus 2); `move pushes colliding tiles down`; `resize respects min/max`; `findOverlaps` none after place.
- [ ] Steps 2–4 (`cd web && npm test && npm run check`); Step 5 commit `feat(web): Layout-Engine für das Kachelraster`.

### Task 5: Widget contract, registry, host API, core built-in widgets, details overlay

**Files:** Create `web/src/lib/widgets/{contract.ts,registry.ts,host.ts,builtin-specs.json}`, `web/src/lib/widgets/builtin/{Tile,Light,Climate,Cover,Lock,Media,Value,Group,Text,Clock,Spacer}.svelte`, `web/src/lib/components/dashboard/{Grid.svelte,Section.svelte,TileFrame.svelte,DetailsOverlay.svelte}`; modify `web/src/routes/d/[slug]/+page.svelte` (render v2 via Grid; reuse existing `CapabilityControl` inside DetailsOverlay; keep live subscriptions per visible widget).

**Interfaces:**
- `contract.ts`: `interface WidgetSpec { type: string; title: Record<'de'|'en',string>; icon: string; sizes: { min:{w,h}; max:{w,h}; default: Record<FormFactor,{w,h}> }; binding: 'capability'|'device'|'group'|'area'|'none'; displayTypes?: string[]; configSchema?: object }`; `interface WidgetProps { config: Record<string,unknown>; bound: BoundCapability[]; size:{w,h}; formFactor: FormFactor; readOnly: boolean; host: WidgetHost }`; `interface WidgetHost { state(capId): CapState|undefined; subscribe(capIds: string[], cb: (capId, state)=>void): () => void; command(capId, name, args?): Promise<void>; history(capId, range: '1h'|'24h'|'7d'): Promise<HistoryPoint[]>; snapshotUrl(capId): string; stream(capId): StreamHandle|null; openDetails(capId): void; t(key: string, params?): string; locale: string }`.
- `host.ts`: `createHost(bound: BoundCapability[], deps): WidgetHost` — every method rejects capability ids not in `bound` with `Error('not_allowed')` (Review Focus 1); `command` goes through the existing run path (confirm/PIN/pending).
- `registry.ts`: `registerBuiltin(spec, component)`, `getWidget(type)`, `listWidgets(filter?: {displayType?: string})` sorted by title; `builtin-specs.json` is the single source of sizes/bindings for built-ins (Go reads it in Task 2).
- Tiles: text state ("An · 60 %"), active fill + symbol, pending spinner, unavailable with reason (uses `availability_reason` from TP2), event tiles show `formatEvent`. Tap = primary action (switch/toggle/lock with confirm), "…" button = DetailsOverlay. No navigation away.
- [ ] Step 1 tests (Vitest, happy-dom): `hostRejectsUnboundCapability`; registry lists sorted; `Tile` renders state text and an active marker independent of colour (assert text + aria-pressed/attribute); `Lock` requires confirmation; DetailsOverlay opens/closes with Escape and focus trap; Grid renders tiles at x/y/w/h (CSS grid-area) and collapses sections.
- [ ] Steps 2–4; Step 5 commit `feat(web): Widget-Vertrag, eingebaute Widgets und Kachelraster`.

### Task 6: Data widgets: graph, area, health, camera (snapshot)

**Files:** Create `web/src/lib/widgets/builtin/{Graph,Area,HealthSummary,HealthList,Camera}.svelte`; extend `builtin-specs.json`; history API client (find the existing history endpoint from the Fundament: `internal/api/history_handlers.go`).

**Interfaces:** `Graph` config `{range: '1h'|'24h'|'7d', show_min_max: boolean}` draws an SVG line from `host.history`; `Area` binding `area`, shows counts (lights on, open windows/doors, temperature, humidity) from the viewer's visible capabilities in that area, tap → DetailsOverlay listing the area's capabilities; `Camera` shows snapshot refreshed every 2 s while visible (IntersectionObserver), switches to live when `host.stream` returns a handle (Task 11).
- [ ] Step 1 tests: Graph renders path for points and an empty state; Area counts only visible caps; Camera stops refreshing when hidden.
- [ ] Steps 2–4; Step 5 commit `feat(web): Verlauf, Raum, Gesundheit und Kamera als Widgets`.

### Task 7: Editor

**Files:** Create `web/src/lib/components/editor/{EditMode.svelte,Toolbar.svelte,Palette.svelte,ConfigPanel.svelte,undo.ts}` (+ tests); modify `d/[slug]/+page.svelte` (admin-only "Bearbeiten"), `web/src/lib/dashboards.ts` (API calls: put/delete layout, convert).

**Interfaces:** `undo.ts`: `createHistory<T>(initial: T, limit = 100)` with `push`, `undo`, `redo`, `canUndo`, `canRedo`. Editor state per form factor kept in memory until save; toolbar shows own/inherited (`inherited_from`), "Eigenes Layout anlegen" (copies `reflow`ed inherited layout), "Eigenes Layout entfernen", undo/redo, discard, save (sends `revision`; 409 → message "Jemand anderes hat dieses Dashboard geändert – neu laden?"). Drag via Pointer Events; keyboard: focus tile, arrows move, Shift+arrows resize, Delete removes, Enter opens config. Palette: search over devices/capabilities/groups/areas/widget types (sorted by name), suggests widget type by display type. ConfigPanel: form from `configSchema` (reuse the admin SchemaForm component if present). Broken tiles (unknown ref) shown with a warning and removable (Review Focus 3). "Umwandeln" button on template dashboards. Kiosk/fit warning when content exceeds viewport height.
- [ ] Step 1 tests: undo/redo; keyboard move/resize updates layout via the engine; save sends revision and handles 409; palette suggestion for `light` display type → `light` widget; non-admin sees no edit button.
- [ ] Steps 2–4; Step 5 commit `feat(web): Dashboard-Editor`.

### Task 8: Foreign widgets: plugin widgets, uploaded widget packages, custom-element adapter

**Files:** Create `internal/widgets/{store.go,package.go}` (+ tests), `internal/api/widget_handlers.go` (+ test), `web/src/lib/widgets/{adapter.ts,loader.ts}` (+ tests), `web/src/routes/admin/widgets/+page.svelte`; modify plugin manifest parsing (`internal/plugins/manifest.go`: `ui.widgets`), `GET /api/v1/plugins` output, sections nav, i18n.

**Interfaces:**
- Manifest: `ui.widgets[{type, title{de,en}, icon, element, script, sizes{min,max,default}, binding, display_types?, config_schema?}]`; type must match `^[a-z][a-z0-9-]{1,40}$` and is namespaced `p-<plugin>-<type>`.
- Package `widget.yaml`: `{id, version, title{de,en}, icon, element, module, sizes, binding, display_types?, config_schema?}`; `id` `^[a-z][a-z0-9-]{1,32}$` → type `x-<id>`.
- `internal/widgets`: `func (s *Store) Install(ctx, zip io.ReaderAt, size int64, actor string) (Package, error)` (limits; reject absolute paths, `..`, symlinks/non-regular entries, files other than `widget.yaml`, `*.js`, `i18n/*.json`; atomic install into `<data>/widgets/<id>/` via temp dir + rename; same id = update), `List(ctx) ([]Package, error)` sorted by title, `Remove(ctx, id, actor)`, `Asset(id, path) (io.ReadSeeker, contentType, error)`.
- API: admin `POST /api/v1/admin/widgets` (multipart, field `package`), `GET /api/v1/admin/widgets`, `DELETE /api/v1/admin/widgets/{id}`; all users `GET /api/v1/widgets` → catalog of foreign widget specs (plugin + packages) with `script_url`; `GET /api/v1/widgets/{id}/assets/*` (session required, `Content-Type: text/javascript`, same CSP as plugin assets). Audit `widget.install|update|remove`.
- `loader.ts`: imports the script (same-origin check like `pageScript`), waits for `customElements.whenDefined(element)` ≤ 10 s, registers the spec. `adapter.ts`: `CustomWidget.svelte` creates the element and sets properties `config`, `bound`, `size`, `formFactor`, `readOnly`, `host` (the same `WidgetHost` from Task 5) and re-sets them on change.
- Go `WidgetCatalog` (Task 2) is extended with plugin and package specs.
- [ ] Step 1 tests: `TestWidgetPackageRejectsZipSlip`, `…Symlink`, `…Oversize`, `…UnknownFile`, `…BadManifest`, `TestWidgetPackageInstallUpdateRemove`, `TestWidgetAdminOnly`, manifest `ui.widgets` validation; Vitest: a test custom element registered in happy-dom receives props and can `host.command` its bound capability but gets `not_allowed` for another id (Review Focus 1, custom variant); loader rejects cross-origin URLs.
- [ ] Steps 2–4; Step 5 commit `feat(widgets): Plugin-Widgets und hochgeladene Widget-Pakete`.

### Task 9: Kiosk mode

**Files:** Create `web/src/lib/kiosk.ts` (+ test); modify client prefs (migration: `kiosk BOOLEAN`, `kiosk_idle_minutes INTEGER`, `kiosk_dim_from TEXT`, `kiosk_dim_to TEXT` on the client prefs table), `PATCH /api/v1/me/clients/{id}`, settings page, `+layout.svelte`.

**Interfaces:** `kiosk.ts`: `startKiosk(opts: {idleMinutes: number; startPath: string; dim?: {from: string; to: string}; now?: () => Date}): () => void` — idle timer resets on pointer/key; on idle navigates to startPath; requests `navigator.wakeLock` when available (re-acquire on visibilitychange); dim overlay within the time window; exit via long press (2 s) top-left corner + confirm dialog (sets kiosk off for this client via API).
- [ ] Step 1 tests: idle return with fake timers; dim window across midnight (22:00–06:00); wake lock requested if supported, no error if not; Go: kiosk fields validated (idle 1–120, HH:MM).
- [ ] Steps 2–4; Step 5 commit `feat(web): Kiosk-Modus für Wanddisplays`.

### Task 10: Stream sources in the plugin protocol

**Files:** `proto/plugin/v1/plugin.proto` (+ `make proto`, `make proto-ts`), `pkg/pluginsdk` (`Handler` optional interface `Streamer { Stream(ctx, extCapID string) (StreamSource, error) }`), `sdk/typescript` (optional `stream` handler method), `internal/plugins/session.go` (request/response plumbing, 10 s timeout), `cmd/plugin-simulator` (MJPEG test stream served by the plugin on 127.0.0.1 random port), `cmd/plugin-hass` (HA `camera/stream` WebSocket command → HLS URL with token).

**Interfaces:** proto `StreamRequest{request_id, external_capability_id}` in CoreMessage; `StreamResult{request_id, url, kind, expires_at (Timestamp), error_code}` in PluginMessage; kinds `rtsp|hls|mjpeg|webrtc-whep`. Core: `func (h *Host) StreamSource(ctx, capID string) (StreamSource, error)` (`StreamSource{URL, Kind string; ExpiresAt time.Time}`); plugins without support → error `unsupported`. URL validation in the core: scheme must match kind (`rtsp://`, `http(s)://` for hls/mjpeg/whep); hosts not restricted (plugins are trusted with network access) but the URL is never sent to the browser.
- [ ] Step 1 tests: SDK roundtrip (Go + TS); host returns `unsupported` for plugins without the method; simulator source URL serves `multipart/x-mixed-replace`; hass mapping of the `camera/stream` reply (recorded message fixture) to an absolute HLS URL; URL/kind mismatch rejected.
- [ ] Steps 2–4; Step 5 commit `feat(plugins): Stream-Quellen für Kameras`.

### Task 11: go2rtc stream proxy and camera live view

**Files:** Create `internal/stream/{manager.go,session.go}` (+ tests with a go2rtc test double), `internal/api/stream_handlers.go` (+ test); modify app wiring, `deploy/Dockerfile` (go2rtc pinned with sha256 per arch into `/usr/local/bin/go2rtc`, root-owned), `THIRD_PARTY.md`, Camera widget (Task 6) live mode, docs.

**Interfaces:** `Manager` starts go2rtc lazily (`SMARTHOME_GO2RTC` path or `/usr/local/bin/go2rtc`) with a generated config: API and WebRTC listeners on 127.0.0.1 random ports only, no RTSP server, no UI exposure. `func (m *Manager) Open(ctx, capID, viewerID string) (Session, error)` — rights checked by the caller; fetches the source via `Host.StreamSource`, registers a temporary stream (`PUT /api/streams?name=<random>&src=<url>` on go2rtc's local API), returns a session; `Session.Proxy(ws)` pipes go2rtc's MSE WebSocket (`/api/ws?src=<name>`) to the client; last viewer leaves → removal after 30 s. `GET /api/v1/capabilities/{id}/stream` (WebSocket upgrade; requires `view` on the camera capability; audit `camera.stream`; origin check like the existing WS). Missing go2rtc → 503 `stream_unavailable` (widget falls back to snapshots). Health ProblemSource: go2rtc crash loop.
- [ ] Step 1 tests: rights (viewer without view → 403, nothing opened); cleanup after 30 s (fake clock); two viewers share one stream; go2rtc config binds only 127.0.0.1; missing binary → 503; audit entry.
- [ ] Steps 2–4 (+ `make docker`, check `/usr/local/bin/go2rtc --version` in the image); Step 5 commit `feat(stream): Kamera-Livebild über go2rtc`.

### Task 12: Apply the look to all pages

**Files:** `web/src/routes/**` (admin and settings pages: replace old variable names by tokens, consistent tables/forms), remove the Fundament aliases from Task 1, `plugins/{zigbee,matter,hue,simulator}/ui/*.js` (use `var(--color-…)` tokens with fallbacks), devices list page uses Tile widgets.

- [ ] Step 1 test: a Vitest that greps `web/src` for the removed old variable names (fails if any remain); plugin UI manifest tests still pass.
- [ ] Steps 2–4; Step 5 commit `feat(web): einheitliches Erscheinungsbild für alle Seiten`.

### Task 13: End-to-end and docs

**Files:** `e2e/dashboard.spec.ts` (+ harness additions), `docs/betrieb.md` (Dashboards, Editor, Widgets, Kiosk, Kamera), `README.md`.

- [ ] Step 1 tests (Playwright): admin creates a dashboard, adds two tiles, moves and resizes one, saves; reload shows the same; creates a phone layout (viewport 390×844) that differs while tablet (820×1180) inherits from desktop; converts "Beleuchtung" and edits it; guest sees only allowed tiles; kiosk on a client hides navigation and returns to start after idle (shortened via settings); simulator camera shows a live image (canvas/video has frames) or snapshot fallback; dark mode toggle changes `data-theme`; uploaded widget package appears in the palette.
- [ ] Step 2 `make docker && make e2e-ui` — new cases fail before, all (old + new) pass after.
- [ ] Step 3 docs in German.
- [ ] Step 4 commit `test(e2e): Dashboards, Editor, Widgets, Kiosk, Kamera; Doku`.
