# Dashboard-Zonen Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Every dashboard has three zones: a header (title, tabs, actions), a subheader (info chips) and the content (the grid). Dashboards can have several tabs.

**Architecture:**
- Layout version 3 holds `tabs[]`; each tab has a `subheader` and `sections`.
- Tab titles and order live in a new table `dashboard_tabs`.
- Old layouts (v0–v2) convert on read to a single tab `main`.
- Info widgets are built-in types with zone `subheader`. Counting and averaging happen in the browser over the viewer's visible devices.
- Standard dashboards generate their subheader.

**Tech Stack:** Go 1.27, SQLite migrations, chi; SvelteKit 2 / Svelte 5 runes, Vitest; Playwright e2e in Docker.

**Spec:** `docs/superpowers/specs/2026-11-24-dashboard-zonen-design.md`

## Global Constraints

- **Layout JSON:** `{"version":3,"fit":bool,"tabs":[{"id","subheader":[SubWidget],"sections":[SectionV2]}]}`.
- **SubWidget:** `{id, type, capability_id?, device_id?, area_id?, config?}`. No x/y/w/h. At most 12 per tab.
- **Info types** (zone `subheader`): `info_value` (binding capability), `info_count` (config `display_type`, optional `area_id`), `info_average` (config `display_type` ∈ temperature|humidity|air_quality, optional `area_id`), `info_tasks`, `info_health` (binding none).
  - Info types are only allowed in a subheader. All other types are only allowed in sections.
- **"Active" table:** light/switch → on; door/window → open; motion → detected; water → wet; lock → unlocked; media_player → playing.
- **Tabs:**
  - Table `dashboard_tabs(dashboard_id, id, title, icon, position)`.
  - No rows means one implicit tab `main` with no title.
  - Tab ids match `[a-z0-9-]{1,32}` and are unique. Titles are 1–40 characters. At most 12 tabs.
- **API:**
  - `GET /dashboards/{slug}` adds `tabs:[{id,title,icon}]`.
  - `PUT /admin/dashboards/{id}/tabs` takes `{tabs:[…]}`. A removed tab prunes its content from all stored layouts and bumps their revision in one transaction. Audit `dashboard.tabs.put`.
  - `PUT …/layouts/{ff}` accepts v3, and v2 (converted).
- **Route:** `/d/<slug>` opens the first tab, `/d/<slug>/<tab-id>` a specific one.
- **Kiosk:** hides the title but keeps the tab bar.
- **Standard subheaders:**
  - climate: avg temperature, avg humidity
  - security: count window, count door, first alarm `info_value`
  - lighting: count light
  - todo: `info_tasks` (if any list is visible)
  - health: `info_health`
  - media: count media_player

  Only chips with matching visible capabilities appear.
- **User texts:** German plus English (i18n). Tables and lists need an explicit sort.
- **Commits:** one per task, ending with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. No push.
- **Shared JSON:** `internal/dashboards/builtin-specs.json` must stay identical to `web/src/lib/widgets/builtin-specs.json`; a Go test enforces this.

## Review Focus

1. **Old data:** a v2 layout from storage, a backup or a marketplace template must open as one tab with nothing lost. Covered by Go tests with fixtures.
2. **Rights leaks:** an `info_count`/`info_average` chip must count only capabilities the viewer may see. This covers a restricted user and a hidden device. Covered by a web test.
3. **Removing a tab:** content is pruned in every form factor, the revisions bump, and an open editor with an old revision gets 409 instead of resurrecting the tab. Covered by a Go test.
4. **Unknown tab in the URL:** falls back to the first tab, with no error page.
5. **Phone width:** the chips wrap and the tab bar scrolls horizontally. Nothing overflows the page.

---

### Task 1: Layout v3 model (Go + shared specs)

**Files:**
- Modify:
  - `internal/dashboards/layoutv2.go`: rename to `layout.go` if it reads better.
    - `LayoutVersion = 3`.
    - Add types `TabV3` and `SubWidget`. `LayoutV2` gains `Tabs` and the old `Sections` drops out.
  - `internal/dashboards/generate.go` (`restrictToVisible`).
  - `internal/dashboards/dashboards.go`: `ParseLayout`, `SetLayout` and `HandleDeviceMerged` iterate over tabs.
  - `internal/dashboards/builtin-specs.json` and `web/src/lib/widgets/builtin-specs.json`: add the five info types with `"zone":"subheader"` and their `config_schema`. Grid types get no zone; the default is `grid`.
  - `widgetspecs.go` (`Zone` field).
  - `web/src/lib/layout/fixtures/*.json` and the Go/TS fixture tests.
- Test: `internal/dashboards/layoutv2_test.go` (or `layout_test.go`) and `generate_test.go`.

**Interfaces:**
- Produces:
  - `type SubWidget struct{ID, Type, CapabilityID, DeviceID, AreaID string; Config json.RawMessage; ReadOnly bool}`
  - `type TabV3 struct{ID string; Subheader []SubWidget; Sections []SectionV2}`
  - `LayoutV2{Version int; Fit bool; Tabs []TabV3}` (keep the type name to limit churn, or rename it to `Layout` consistently).
  - `ConvertLayout(raw []byte) (LayoutV2, error)` reads v0/1/2/3. v0–v2 become one tab `main`.
  - `Validate` checks the zones, subheader ≤ 12 per tab, ids unique across tabs and bindings of sub widgets.
  - `Place` per tab.

- [ ] **Step 1: Write the failing tests.**
  - A v2 fixture converts to v3 with one tab `main`, the same sections and an empty subheader.
  - A v3 layout with `info_count` in a section fails with `CodeZone` (new code `wrong_zone`).
  - A `tile` in the subheader fails the same way.
  - 13 sub widgets fail with `too_many_widgets`.
  - Duplicate ids across two tabs fail.
  - `restrictToVisible` drops an `info_value` whose capability is not visible.
- [ ] **Step 2: Implement until the tests pass.**
  - Run: `go test ./internal/dashboards/...`. Expected: PASS.
- [ ] **Step 3: Adjust callers and run the whole suite.**
  - Callers: API handlers, backup, market. Keep them compiling; behaviour comes in later tasks.
  - Run: `go vet ./... && go test ./...`. Expected: PASS.
- [ ] **Step 4: Commit.** Message: `Dashboards: Layout Version 3 mit Tabs und Subheader`.

### Task 2: Tabs storage and API

**Files:**
- Create: `internal/store/migrations/0038_dashboard_tabs.sql`.
- Modify:
  - `internal/dashboards/dashboards.go`:
    - `Tabs(ctx,id) ([]Tab, error)`
    - `SetTabs(ctx,id,tabs) error` with pruning plus revision bump in one transaction.
    - Normalization in `LayoutFor`/`StoredLayout`.
  - `internal/api/dashboard_handlers.go`: GET adds `tabs`; new route `PUT /admin/dashboards/{id}/tabs` in `server.go`.
  - `internal/backup/export.go` and `import.go`: `tabs` per dashboard in `dashboards.yaml`; imported layouts go through `ConvertLayout` on read, as before.
- Test: `internal/dashboards/dashboards_test.go`, `internal/api/dashboard_layout_test.go` (or a new `dashboard_tabs_test.go`) and `internal/backup/export_test.go`.

**Interfaces:**
- Produces:
  - `type Tab struct{ID, Title, Icon string}`
  - JSON `{"id","title","icon"}`
  - Errors map to 400 `invalid` with field details.

- [ ] **Step 1: Write the failing tests.**
  - `SetTabs` with `[{main,"Übersicht"},{og,"Obergeschoss"}]` and then GET returns both, in order.
  - Removing `og` deletes the `og` content from the desktop and phone layouts. Both revisions grow by 1. A PUT with the old revision gets `ErrLayoutConflict`.
  - An invalid id `"Ober Geschoss"` gives 400.
  - 13 tabs give 400.
  - An empty list means one implicit `main`.
  - A layout carrying an unknown tab id drops it on read.
  - Backup round trip keeps the tabs.
- [ ] **Step 2: Implement until the tests pass.**
  - Run: `go test ./internal/dashboards/... ./internal/api/... ./internal/backup/...`. Expected: PASS.
- [ ] **Step 3: Run the whole suite.**
  - Run: `go test -race ./internal/dashboards ./internal/api && go test ./...`. Expected: PASS.
- [ ] **Step 4: Commit.** Message: `Dashboards: Tabs speichern und ausliefern`.

### Task 3: Marketplace templates and Convert/Create with tabs

**Files:**
- Modify:
  - `internal/dashboards/mtemplates.go`:
    - `tmplLayout` accepts version 2 and 3.
    - Template `tabs:[{id,title{de,en}}]` (optional).
    - Slots allowed in sub widgets.
    - `Export` writes v3 plus tabs.
  - `CreateFromTemplate` creates the tabs in the viewer's language.
  - `Convert` keeps a single tab.
  - `internal/market/installer.go` only if the parse signature changes.
- Test: `internal/dashboards/mtemplates_test.go` and `internal/api/dashboard_templates_test.go`.

- [ ] **Step 1: Write the failing tests.**
  - The existing v2 template fixture still applies (one tab).
  - A v3 template with two tabs and an `info_value` slot in a subheader applies: tabs are created, the slot is filled and an optional empty slot drops the chip.
  - Export of a two-tab dashboard round-trips through `ParseTemplate`/`Apply`.
- [ ] **Step 2: Implement until the tests pass.**
  - Run: `go test ./internal/dashboards/... ./internal/market/... ./internal/api/...`. Expected: PASS.
- [ ] **Step 3: Commit.** Message: `Marktplatz-Vorlagen: Tabs und Subheader`.

### Task 4: Generated subheaders of standard dashboards

**Files:**
- Modify: `internal/dashboards/generate.go` (`Generate` builds tab `main` with its subheader).
- Test: `internal/dashboards/generate_test.go`.

- [ ] **Step 1: Write the failing tests, one per template, with the exact chips from the Global Constraints.**
  - Climate with a temperature sensor and no humidity sensor gets only the avg-temperature chip.
  - Security picks the alarm of the first device by name.
  - Todo without lists has no chip; with a list it has `info_tasks`.
  - Health always has `info_health`.
  - Media with no player has no chip.
  - Ids are stable: `i1`, `i2`, …
- [ ] **Step 2: Implement until the tests pass.**
  - Run: `go test ./internal/dashboards/...`. Expected: PASS.
- [ ] **Step 3: Commit.** Message: `Standard-Dashboards: Subheader mit Kennzahlen`.

### Task 5: Web – model, header, tabs, subheader, info chips

**Files:**
- Modify:
  - `web/src/lib/layout/types.ts`, `web/src/lib/dashboards.ts` (v3 types, `tabs`, `putTabs(id, tabs)`).
  - Move `web/src/routes/d/[slug]/+page.svelte` (and its test) to `web/src/routes/d/[slug]/[[tab]]/`.
  - `Grid.svelte` renders the sections of one tab. Callers pass the tab.
- Create:
  - `web/src/lib/components/dashboard/DashboardHeader.svelte` (title, tab bar as links with `aria-current="page"`, actions slot).
  - `web/src/lib/components/dashboard/Subheader.svelte`.
  - `web/src/lib/widgets/aggregate.ts` (`isActive(displayType, state): boolean`, `average(values: number[]): number | null`) with `aggregate.test.ts`.
  - Built-in info chip components under `web/src/lib/widgets/builtin/` (`InfoValue`, `InfoCount`, `InfoAverage`, `InfoTasks`, `InfoHealth`), registered with zone `subheader`.
- Modify i18n `de`/`en`: chip labels, e.g. „Lichter an“, „Fenster offen“, „Türen offen“, „Ø Temperatur“, „Ø Luftfeuchte“, „heute fällig“, „überfällig“, „Probleme“, „Medien aktiv“, and the tab bar `aria-label` „Ansichten“.

- [ ] **Step 1: Write the failing tests.**
  - `aggregate.test.ts`: the active table for every listed display type, `average([])` is null, `average([20,22])` is 21.
  - `InfoCount` counts only lights in the device list the viewer gets (a light absent from the list is not counted) and only those that are on.
  - The page with two tabs shows a tab bar. `/d/x/og` shows the `og` content. An unknown tab shows the first tab. One tab shows no tab bar.
  - Kiosk hides the title but not the tab bar.
  - An empty subheader renders no element.
- [ ] **Step 2: Implement until the tests pass.**
  - Run: `cd web && npx vitest run && npm run check`. Expected: all pass, 0 errors.
- [ ] **Step 3: Commit.** Message: `Dashboard-Seite: Header mit Tabs, Subheader mit Info-Chips`.

### Task 6: Editor – tabs and subheader

**Files:**
- Modify:
  - `web/src/lib/components/editor/EditMode.svelte`, `drafts.svelte.ts`, `ops.ts`, `Palette.svelte`/`palette.ts` (info entries go only to the subheader), `WidgetSettings.svelte` (works for sub widgets), `Toolbar.svelte` if needed.
  - i18n `de`/`en`: „Tab hinzufügen“, „Tab umbenennen“, „Tab löschen“ (confirmation: „Der Tab „{title}“ wird mit seinem Inhalt in allen Gerätetypen gelöscht.“), „Info hinzufügen“.

**Interfaces:**
- Consumes `putTabs` from Task 5.
- Save order: tabs first, then the layouts (desktop, tablet, phone).

- [ ] **Step 1: Write the failing tests in `editor.test.ts`.**
  - Add a tab, add a chip to it, then save: `putTabs` is called before `putLayout`, with the chip in that tab.
  - Delete a tab after confirmation: the tab disappears from the draft of every form factor.
  - The palette in the subheader lists only info types. The palette in a section lists no info types.
  - Chips can be reordered with the move buttons.
- [ ] **Step 2: Implement until the tests pass.**
  - Run: `cd web && npx vitest run && npm run check`. Expected: all pass, 0 errors.
- [ ] **Step 3: Commit.** Message: `Editor: Tabs und Subheader bearbeiten`.

### Task 7: e2e, docs, update note

**Files:**
- Modify:
  - `e2e/dashboard.spec.ts` (`layoutOf` walks `tabs[].sections`), `e2e/market.spec.ts`, `e2e/tasks.spec.ts`: adapt the layout reads and writes to v3.
  - Add one e2e case: an admin creates a dashboard, adds a second tab „Obergeschoss“ and an `info_count` light chip, then saves. A user opening `/d/<slug>/obergeschoss` sees the chip with a number.
  - `docs/betrieb.md`: update note on layout v3 (old backups still import; new backups don't import into older versions).

- [ ] **Step 1: Make the edits above.**
- [ ] **Step 2: Verify.**
  - Run: `go test ./... && (cd web && npm run check && npx vitest run) && make build && make docker && make e2e-ui`. Expected: all pass. Report the counts.
- [ ] **Step 3: Commit.** Message: `e2e und Doku: Dashboard-Zonen`.

### Task 8: No dashboard templates from outside; dashboard order with arrows (added 2026-11-24 at Collin's request)

Collin's decisions:
- Dashboards can't be exported as a template.
- The only templates are the built-in standard dashboards.
- Integrations, plugins and the marketplace never bring dashboards, only widgets. Export may come back later.
- In the Verwaltung dashboard list, the position column and the position field are replaced by ↑/↓ arrow buttons.

**Files:**
- Web:
  - `web/src/routes/admin/dashboards/+page.svelte`:
    - Remove the export link and the marketplace template choice and slot step in the create dialog. Only built-in templates are offered.
    - Remove the position column and field. Add per-row ↑/↓ buttons with `aria-label` „{title} nach oben/unten“. Disable them at the ends.
    - The list is always sorted by position (no user sort on position).
    - A click PATCHes the two swapped positions and reloads.
    - A new dashboard gets max+1 on the server side, or keeps it on the client without showing it.
  - `EditMode.svelte`/`Toolbar.svelte`: remove „Als Vorlage exportieren“.
  - `web/src/lib/market.ts`: drop `templateExportHref` and the template UI helpers that become unused.
  - Market UI: packages of type `template` are not listed.
  - i18n: remove the unused keys.
- Core:
  - Remove the route `GET /dashboards/{id}/template` (`exportDashboardTemplate`).
  - `GET /dashboards/templates` returns only built-in templates.
  - `POST /admin/dashboards` refuses a marketplace template id with 400.
  - The market catalog hides type `template`. The installer refuses installing type `template` with a clear error code `type_not_supported`.
  - Keep the parsing code (`mtemplates.go`, `ParseTemplate`/`Apply`/`Export`) dormant with its unit tests, for later. A comment says it is unused on purpose.
  - Already installed template files stay on disk but are never offered.
- e2e: remove the marketplace template case from `e2e/market.spec.ts` (and its fixture use), keep the rest. Adapt `dashboard.spec.ts` if it uses export or position.

- [ ] Step 1: Write the tests first.
  - Go: templates list without market entries; create with a market id → 400; installer refuses `template`; the catalog hides it; the export route → 404.
  - Vitest: the admin dashboards page has no export link, no position column or field, and the ↑/↓ buttons swap and PATCH; the editor toolbar has no export.
- [ ] Step 2: Implement. Run `go vet ./... && go test ./...` and `cd web && npx vitest run && npm run check`.
- [ ] Step 3: Run `make build && make docker && make e2e-ui` and report the count.
- [ ] Step 4: Commit with the message `Dashboards: keine Vorlagen von außen, Reihenfolge per Pfeilen`.

### Task 9: Device detail page – information first, settings in dialogs (added 2026-11-24 at Collin's request)

Collin's decisions:
- The device detail page uses the full width.
- It shows the device's information first: each capability with its live value, e.g. „100 % Batterie“, „20 °C Temperatur“, a plug's on/off.
- Collin's rule: what comes from the device/entity itself is shown and operated on the page: switch on/off, select (choose option), number (set value), button (press), and the same for other native controls the dashboard tiles already support. What is our application setting goes into the entity's „Einstellungen“ dialog.
- Our application settings move into an „Einstellungen“ dialog per capability (entity): display name, „Darstellen als“, „Sicherheitsrelevant“, „PIN nötig“, „Erwartet offline“, offline windows, „Verstummt nach“ and „Zu anderem Gerät verschieben“.
- The device's own name, room and category dialog stays as it is.

**Files:**
- `web/src/routes/admin/devices/[id]/+page.svelte`
- `web/src/lib/components/admin/CapabilityEditor.svelte`, split into a read-only capability row/card plus a `CapabilityDialog`.
- Reuse the dashboard's state formatting (`web/src/lib/widgets/builtin/describe.ts`) and the existing command path for toggles. That includes security-relevant confirmation and the PIN prompt; a toggle on such a capability must ask exactly as on a dashboard.
- Live states: subscribe exactly the device's capabilities (`createCapabilityWatcher`).
- Layout:
  - Header with name, manufacturer/model and actions („Bearbeiten“, Zigbee link).
  - A responsive grid of capability cards over the full width.
  - Merge section at the end.
- i18n de/en for new labels.

- [ ] Step 1: Write the vitest first.
  - The page shows a capability's formatted value, e.g. battery 100 → „100 %“.
  - A switch capability shows a toggle that sends the command.
  - A security-relevant switch asks for confirmation first.
  - „PIN nötig“ and „Sicherheitsrelevant“ are not visible until the capability's „Bearbeiten“ dialog is opened, and saving there PATCHes as before.
- [ ] Step 2: Implement. Run `cd web && npx vitest run && npm run check`. Do a visual check on your own dev server (port 8799, scratch data dir, Playwright screenshot of a simulator device at 1400 px and 390 px).
- [ ] Step 3: Commit with the message `Geräte-Detailseite: Infos zuerst, Einstellungen im Dialog`.
