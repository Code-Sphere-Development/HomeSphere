# Dashboard-Einstellungen Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A pencil next to the dashboard title in edit mode opens a settings dialog with title, icons, sidebar flag and background (preset or own image with dimming).

**Architecture:**
- A new `dashboards.background` JSON column.
- Admin endpoints upload and delete one image per dashboard, stored in the data dir.
- A rights-checked GET serves the image.
- The web renders the background behind the dashboard content. The editor gets a settings dialog.

**Tech Stack:** Go 1.27, SQLite, chi; SvelteKit 2 / Svelte 5, Vitest; Playwright e2e.

**Spec:** `docs/superpowers/specs/2026-11-24-dashboard-einstellungen-design.md`

## Global Constraints

- **Background JSON:** `{"kind":"none"}` | `{"kind":"preset","preset":<id>}` | `{"kind":"image","dim":0..80 step 10}`, default dim 40.
- **Preset ids:** `sand`, `mist`, `sage`, `dusk`, `ocean`, `ember`, `forest`, `night`.
- **Image:**
  - JPEG, PNG or WebP, detected by content.
  - At most 5 MB (5·1024·1024 bytes). Too large → 413, other type → 415.
  - Stored at `<data>/core/dashboards/backgrounds/<dashboard-id>`, mode 0600.
  - Deleted with the dashboard.
- **Endpoints:**
  - `PUT` and `DELETE /admin/dashboards/{id}/background-image` (admin, audit `dashboard.background.put`/`.delete`).
  - `GET /dashboards/{id}/background-image`:
    - Same visibility as the dashboard, else 404.
    - Headers: `nosniff`, `Cache-Control: private, max-age=300`, `ETag`.
  - `PATCH /admin/dashboards/{id}` accepts `background`.
  - `GET /dashboards/{slug}` returns `dashboard.background` (+ `url` with `?v=<hash>` for images).
- **Template dashboards:** no settings dialog on the dashboard page.
- **Kiosk:** shows the background.
- **App state:** not deployed (no upgrade notes needed).
- **Texts:** German plus English. Commits end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. No push.

## Review Focus

1. **Upload validation:** a 6 MB file, an SVG or HTML disguised as `.png`, and an empty body are refused. No path from the request reaches the file system.
2. **Rights:** a user without access to the dashboard gets 404 for its image, and so does an API token without dashboard rights.
3. **Lifecycle:** deleting the dashboard removes the file. Replacing the image changes the `?v=` hash so browsers reload it.
4. **Readability:** text in tiles and chips stays readable on every preset in light and dark, and on a bright image with dim 0.

---

### Task 1: Core – background column, image storage, endpoints, backup

**Files:**
- Create: `internal/store/migrations/0039_dashboard_background.sql`.
- Modify:
  - `internal/dashboards/dashboards.go`: a `Background` type, validation, the Patch field, and file removal in Delete. A small file store goes in its own file, `internal/dashboards/background.go`.
  - `internal/api/dashboard_handlers.go` and `server.go`: new routes.
  - `internal/backup/export.go`/`import.go`: `background` in `dashboards.yaml`. An imported `image` without a file becomes `none`.
- Test: `internal/dashboards/background_test.go`, `internal/api/dashboard_background_test.go`, backup round trip.

- [ ] **Step 1: Write the failing tests for each Global Constraint line.**
  - Upload of a valid PNG, then GET returns the same bytes with `Content-Type: image/png`.
  - 6 MB → 413.
  - An SVG payload with a .png name → 415.
  - A non-admin PUT → 403.
  - A user without access → 404 on GET.
  - PATCH `kind=image` without an image → 400.
  - An unknown preset → 400. A dim of 85 → 400.
  - Deleting the dashboard removes the file.
  - DELETE image sets `kind=none`.
  - The ETag/`v` changes after a replacement.
- [ ] **Step 2: Implement until the tests pass.**
  - Run: `go vet ./... && go test -count=1 ./...`. Expected: PASS.
- [ ] **Step 3: Commit.** Message: `Dashboards: Hintergrund (Farbe/Verlauf/Bild) im Kern`.

### Task 2: Web – background rendering and settings dialog

**Files:**
- Modify:
  - `web/src/lib/dashboards.ts`: types, plus `uploadBackground(id, file)`, `deleteBackground(id)` and `patchDashboard(id, fields)` if not present.
  - The dashboard page `web/src/routes/d/[slug]/[[tab]]/+page.svelte`: background layer behind the content area.
  - `web/src/lib/theme/tokens.css`: tokens `--dash-bg-<id>` in light and dark.
  - The editor (`EditMode.svelte` / `DashboardHeader.svelte`): a pencil next to the title in edit mode, own dashboards only.
- Create: `web/src/lib/components/editor/DashboardSettings.svelte`.
- i18n de/en:
  - „Dashboard-Einstellungen“, „Hintergrund“, „Kein Hintergrund“, „Eigenes Bild“, „Bild hochladen“, „Bild ersetzen“, „Bild entfernen“, „Abdunkeln“.
  - Preset names: Sand, Nebel, Salbei, Abend, Ozean, Glut, Wald, Nacht.
  - Errors: „Das Bild ist zu groß (höchstens 5 MB).“ and „Nur JPEG, PNG oder WebP.“

- [ ] **Step 1: Write the failing vitests.**
  - In edit mode the pencil (`aria-label` „Dashboard-Einstellungen“) is visible next to the title. It is absent outside edit mode and for template dashboards.
  - The dialog saves title, icon and background via PATCH, then reloads the navigation.
  - Picking an image uploads it and shows the preview.
  - A 6 MB file shows the size error without uploading.
  - The page renders a preset background and an image background with the dim overlay.
- [ ] **Step 2: Implement until the tests pass.**
  - Run: `cd web && npx vitest run && npm run check`. Expected: all pass.
  - Visual check on your own dev server (port 8799, scratch data dir under the session scratchpad, short path) with Playwright screenshots of: one preset light, one preset dark, an uploaded image with dim 40, and the dialog.
- [ ] **Step 3: Commit.** Message: `Dashboard-Editor: Einstellungen mit Titel, Icon und Hintergrund`.

### Task 3: e2e and docs

- [ ] **Step 1: Add an e2e case.**
  - An admin opens own dashboard → Bearbeiten → pencil, changes the title, picks the preset „Ozean“ and saves. The heading shows the new title.
  - Then the admin uploads a small PNG fixture. A user with access sees `background-image` loaded (HTTP 200).
- [ ] **Step 2: Add a short `docs/betrieb.md` note.** Background images live under `<data>/core/dashboards/backgrounds` and are not part of the YAML backup.
- [ ] **Step 3: Verify.** Run `go test -count=1 ./... && (cd web && npm run check && npx vitest run) && make build && make docker && make e2e-ui` and report the counts.
- [ ] **Step 4: Commit.** Message: `e2e und Doku: Dashboard-Hintergrund`.
