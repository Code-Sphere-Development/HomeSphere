# Teilprojekt 7b: Kalender – Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** CalDAV accounts (iCloud, Nextcloud, generic) and ICS subscriptions as calendar sources, a local copy expanded into occurrences, per-calendar rights (view/edit), writing one-off events, automation trigger `calendar_event` and condition `calendar_active`, widgets `calendar_agenda`/`calendar_month`, chip `info_calendar`, standard dashboard „Kalender“, Verwaltung › Kalender, export.

**Architecture:** New package `internal/calendar` with sub-package `internal/calendar/ical` (pure iCalendar reader/writer + RRULE expansion) and `internal/calendar/caldav` (HTTP client: discovery, fetch, write, ICS fetch). `internal/calendar` holds store, access, occurrence materialisation, sync service, event writing, automation trigger source and condition. A reusable fake server lives in `internal/calendar/caldavtest` (used by Go tests and by the e2e fake server binary). API in `internal/api/calendar_handlers.go`. Web: a calendar store, two widgets, one chip, an event dialog, admin pages.

**Tech Stack:** Go 1.27 (no new deps; `time/tzdata` embedded), SQLite, chi; SvelteKit 2 / Svelte 5 runes, Vitest; Playwright e2e in Docker.

**Spec:** `docs/superpowers/specs/2026-11-24-teilprojekt-7b-kalender-design.md`

## Global Constraints

- Migration `internal/store/migrations/0040_calendars.sql` with exactly the tables of spec §4 (incl. `calendar_trigger_log` with `fire_at` in the primary key).
- Window: 30 days back, 400 days forward; re-expansion after every sync and daily at 03:30 platform time. Limits: ≤ 1000 occurrences per event, ≤ 5000 objects per calendar, ≤ 20 sources, ≤ 50 calendars; response ≤ 10 MiB; request timeout 30 s; ≤ 5 redirects, never HTTPS→HTTP; Basic auth over plain HTTP only to local addresses (private IP ranges, loopback, `.local`, `localhost`); ≤ 3 concurrent source syncs, one per source.
- Sync interval default 15, range 5–1440 minutes.
- `occ_key`: one-off = UID; recurring instance = `UID/` + original start in UTC (`20261124T080000Z`) or date (`20261124`) for all-day.
- Error classes exactly: `auth`, `not_found`, `unreachable`, `timeout`, `too_large`, `bad_response`, `secret_missing`. Never store or return server text.
- Problems: `rrule_unsupported`, `tz_unknown`, `truncated` (object level). Health problem `calendar_sync_failed` per source when the last sync failed and the last success is older than 3 intervals.
- Levels `view` < `edit`; admin = edit; disabled user = none; user entry beats role entries; highest role wins; default none; no access → 404. Private events (`CLASS:PRIVATE|CONFIDENTIAL`) for viewers below `edit` on that calendar: title „Privater Termin“/„Private event“ (i18n key on the client; the server sends `private: true` and empty title/location/description), masking done on the server.
- Events API range ≤ 92 days, `to` exclusive. Event sort: start, all-day first on the same day, title, calendar name. Calendars and admin pickers sorted by name (natural, case-insensitive); sources by name.
- Writing: only one-off events (single object, single VEVENT, no RRULE/RDATE/RECURRENCE-ID) in `writable` CalDAV calendars, level `edit`; create `PUT` + `If-None-Match: *`, UID `<ulid>@homesphere`; update keeps all other lines, bumps `SEQUENCE`, `If-Match`; delete `If-Match`; 412 → `409 calendar_conflict` + immediate sync; several objects with the UID → `409 calendar_ambiguous`; no moving between calendars.
- Trigger: `edge` start|end, `offset_min` −1440…1440, optional `calendar_ids`, `match` (case-insensitive substring of title); all-day = 00:00–24:00 platform time; catch-up only ≤ 5 minutes after restart; log entry written only when actually fired; private events match only triggers/conditions without `match` unless the owner has `edit`; variables `event.title|calendar|start|end|location|all_day` (title empty for private without edit).
- Passwords: sealed with `secrets.Box`; write-only; responses carry `has_secret`; never in logs, audit, export, errors.
- Audit names `calendar_source.create|update|delete|sync`, `calendar.update|access`, `calendar_event.create|update|delete` (IDs only).
- WebSocket `calendars_changed` with `calendar_ids`, filtered per session like `tasks_changed` (incl. the before-access snapshot for deleted calendars and replaced access).
- Time zone: one per installation from `automations.SettingsGeo`.
- Tests never contact real servers; only `httptest`/the fake.
- Navigation: Verwaltung area „Kalender“ after „Aufgaben“ (tree in `web/src/lib/admin-nav.ts` + `web/src/lib/admin/sections.ts`), drill-down, no control; no new sidebar entries.
- Texts de + en; states never only by colour; no new dependencies; commit per task (German subject, trailer `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`), no push. App not deployed: no upgrade notes.

## Review Focus

1. **Rights leak:** a user without an entry asks for events with that calendar id, an event uid in it, receives `calendars_changed`, or sees a private title in the chip — must get nothing/masked. → Task 5 `TestCalendarAPIHidesForeignCalendars`, `TestCalendarAPIMasksPrivate`.
2. **Password leak:** password in API response, audit row, slog output, YAML export, or `last_error`. → Task 5 `TestCalendarSecretNeverReturned`, Task 7 `TestExportOmitsCalendarSecret`.
3. **Recurrence and time zones:** weekly 9:00 Europe/Berlin across the DST change stays 9:00 local; monthly `BYDAY=-1FR`; `BYMONTHDAY=31`; Feb 29 yearly; EXDATE in a different TZID notation; override moved to another day; all-day across month end. → Task 1 `TestExpand*`.
4. **Double or missed firing:** restart within 5 minutes after the fire time, sync replacing occurrences right before the fire time, event moved after firing, offset edited. → Task 6 `TestCalendarTrigger*`.
5. **Hostile or broken server responses:** 50 MiB body, XML bomb-ish nesting, a redirect from HTTPS to HTTP, a redirect to an unrelated host with credentials, garbage ICS. → Task 3 `TestClient*`.

---

### Task 1: iCalendar reader/writer and expansion (`internal/calendar/ical`)

**Files:** Create `internal/calendar/ical/{parse.go,time.go,rrule.go,expand.go,write.go,windows_zones.go}` + tests; add `import _ "time/tzdata"` in `internal/calendar/ical/time.go`.

**Interfaces (produces):**
- `type Prop struct{ Name, Value string; Params map[string][]string }`, `type Component struct{ Name string; Props []Prop; Children []*Component }`, `Parse(r io.Reader) (*Component, error)` (unfolding, max line 1 MiB, max depth 8, max 20000 components; errors never panic).
- `type Event struct{ UID, Summary, Location, Description string; Start, End time.Time; AllDay, Private, Cancelled bool; RRule *RRule; RDates, ExDates []time.Time; RecurrenceID *time.Time; Sequence int; Problem string }`; `Events(c *Component, platform *time.Location) []Event` (resolves TZID via IANA, windows table, floating → platform; unknown → platform + `tz_unknown`; `DURATION` support; unescape text).
- `type RRule struct{...}`, `ParseRRule(s string, dtstart time.Time) (*RRule, error)` (unsupported parts → `ErrUnsupported`).
- `type Occurrence struct{ Key string; Start, End time.Time; AllDay bool; Event *Event; Recurring bool }`; `Expand(events []Event, from, to time.Time) ([]Occurrence, problem string)` — groups events by UID (master + overrides), applies RDATE/EXDATE/overrides, skips cancelled, caps 1000 per UID (`truncated`), unsupported RRULE → only DTSTART occurrence (`rrule_unsupported`), occ_key per Global Constraints.
- `BuildEvent(e NewEvent, loc *time.Location, now time.Time) string` (VCALENDAR with PRODID `-//HomeSphere//Calendar//DE`), `Patch(raw string, p EventPatch, now time.Time) (string, error)` (changes only SUMMARY/DTSTART/DTEND/LOCATION/DESCRIPTION present in the patch, drops DURATION when DTEND is set, bumps SEQUENCE, refreshes DTSTAMP and LAST-MODIFIED, keeps every other line byte-for-byte); escaping and folding at 75 octets.
- [ ] Tests: `TestParseUnfoldEscapes`, `TestParseRejectsHugeOrDeep`, `TestEventsTimeForms` (DATE, Z, TZID, floating, Windows zone, unknown TZID), `TestExpandWeeklyAcrossDST`, `TestExpandMonthlyLastFriday`, `TestExpandMonthday31`, `TestExpandYearlyFeb29`, `TestExpandCountUntil`, `TestExpandExdateOtherNotation`, `TestExpandOverrideMoved`, `TestExpandCancelledOverride`, `TestExpandAllDayMultiDay`, `TestExpandUnsupportedRule`, `TestExpandCap`, `TestBuildEventRoundTrip`, `TestPatchKeepsForeignLines`.
- [ ] `go test -count=1 ./internal/calendar/...` green; commit `Kalender: iCalendar lesen, schreiben und Wiederholungen auflösen`.

### Task 2: Migration, store, access, occurrence materialisation

**Files:** Create `internal/store/migrations/0040_calendars.sql`, `internal/calendar/{model.go,store.go,access.go,occurrences.go}` + tests.

**Interfaces:**
- Consumes: Task 1 `ical.Parse`, `ical.Events`, `ical.Expand`; `secrets.Box`; `policy.Subject` (as used by `internal/tasks/access.go`).
- Produces: `type Level string` (`LevelNone`, `LevelView`, `LevelEdit`) with `AtLeast`; `type Source`, `type Calendar`, `type AccessEntry` mirroring the tables (Source has `HasSecret bool`, never the plaintext); `type Occurrence` (API shape of spec §9 plus `Private bool`).
- `NewStore(db *store.DB, box *secrets.Box, clock func() time.Time) *Store`; Source CRUD (`ListSources`, `GetSource`, `CreateSource(ctx, s Source, password *string, calendars []RemoteCalendar)`, `UpdateSource(ctx, id, patch SourcePatch)` (password `nil` = keep, `""` = clear), `DeleteSource`); `SourceSecret(ctx, id) (string, error)` (internal use by sync only); Calendar list/get/update (name 1–80, color `#rrggbb` or empty); `SetCalendars(ctx, sourceID, []RemoteCalendar)` (add/remove); `Access`, `SetAccess`, `AllAccess`; `LevelFor(ctx, sub, calID)`, `VisibleCalendars(ctx, sub)`.
- `ReplaceObjects(ctx, calID string, objs []Object, ctag string)` and `Materialize(ctx, calID string, loc *time.Location)` (re-parse objects, expand into the window, replace `calendar_occurrences` in one transaction, store per-object problem); `MaterializeAll(ctx, loc)`.
- `Occurrences(ctx, sub, from, to time.Time, calIDs []string) ([]Occurrence, error)` — filtered by level, private masking, sorted per Global Constraints.
- Limits 20 sources / 50 calendars → `ErrLimit`.
- [ ] Tests: `TestSourceSecretSealed` (DB column is not plaintext, `HasSecret`), `TestLevelDecision`, `TestCalendarLimits`, `TestMaterializeWindowAndProblems`, `TestOccurrencesFilterAndMask`, `TestOccurrencesSortOrder`, `TestDeleteSourceCascades`.
- [ ] Commit `Kalender: Datenmodell, Rechte und Vorkommen`.

### Task 3: CalDAV/ICS client and fake server

**Files:** Create `internal/calendar/caldav/{client.go,discover.go,fetch.go,write.go,httprules.go}` + tests; `internal/calendar/caldavtest/fake.go` (configurable fake: principal/home/calendars, ctag, objects, write support with ETags, optional cross-host home like iCloud, ICS endpoint, failure modes).

**Interfaces (produces):**
- `type Client struct` built by `New(baseURL, username, password string, opts Options) (*Client, error)`; `Options{ HTTP *http.Client /* tests */; UserAgent string }`.
- `Discover(ctx) ([]RemoteCalendar, error)` with `RemoteCalendar{ URL, Name, Color string; Writable bool }` sorted by name; accepts a direct calendar URL.
- `CTag(ctx, calURL) (string, error)`; `FetchEvents(ctx, calURL string, from, to time.Time) ([]Object, error)` with `Object{ Href, ETag, ICS string }`.
- `Put(ctx, calURL, href, ics, ifMatch string, create bool) (etag string, err error)`; `Delete(ctx, href, ifMatch string) error`; `ErrPreconditionFailed`.
- `FetchICS(ctx, url, username, password, etag, lastModified string) (body string, newETag, newLM string, changed bool, err error)` (`webcal://` → `https://`).
- Errors map to `ErrorClass(err) string` with exactly the classes of the Global Constraints.
- HTTP rules of the Global Constraints in one place (`httprules.go`): body limit, timeout, redirect policy, credential host allow-list (configured host + hosts named by the server during discovery), plain-HTTP Basic-auth refusal for non-local hosts.
- [ ] Tests (all against `caldavtest`): `TestClientDiscoverWellKnown`, `TestClientDiscoverCrossHostLikeICloud`, `TestClientDirectCalendarURL`, `TestClientCTagUnchangedSkipsFetch` (fake counts REPORTs; the skip itself lives in Task 4, here only CTag/Fetch), `TestClientAuthError`, `TestClientBodyTooLarge`, `TestClientRefusesHTTPSDowngrade`, `TestClientNoCredentialsToForeignRedirect`, `TestClientRefusesPlainBasicAuthPublic`, `TestClientPutCreateAndConflict`, `TestClientFetchICSConditional`, `TestClientGarbageResponse`.
- [ ] Commit `Kalender: CalDAV- und ICS-Client`.

### Task 4: Sync service and event writing

**Files:** Create `internal/calendar/{sync.go,write.go,problems.go}` + tests.

**Interfaces:**
- Consumes: Tasks 2 + 3; `events.Bus`; `automations.Clock` (fake clock in tests); `automations.SettingsGeo` via a `func() *time.Location`.
- Produces: `NewService(st *Store, bus *events.Bus, clock automations.Clock, loc func() *time.Location, newClient ClientFactory) *Service`; `Run(ctx)` (per-source schedule by `interval_min`, ≤ 3 concurrent, one per source, daily 03:30 `MaterializeAll`, daily trigger-log prune > 3 days); `SyncNow(ctx, sourceID) error`; `Discover(ctx, kind, url, username, password string) ([]caldav.RemoteCalendar, int /* ICS event count */, error)`.
- Sync: CalDAV per calendar — CTag unchanged → nothing; else fetch window, `ReplaceObjects`, `Materialize`; ICS — conditional GET, parse, objects keyed by UID. Success clears `last_error`, sets `last_sync_at`; failure sets the class and keeps the copy. Publishes `events.KindCalendarsChanged` with `calendar.ChangedEvent{CalendarIDs, Before}` when occurrences changed.
- `CreateEvent(ctx, sub, calID string, e ical.NewEvent) (uid string, err error)`, `UpdateEvent(ctx, sub, calID, uid string, p ical.EventPatch) error`, `DeleteEvent(ctx, sub, calID, uid string) error` with the rules of the Global Constraints; errors `ErrNotFound`, `ErrForbidden`, `ErrReadOnly`, `ErrRecurring`, `ErrConflict`, `ErrAmbiguous`; validation: title 1–200, location ≤ 200, description ≤ 4000, end after start (all-day: end date ≥ start date, stored exclusive).
- `Problems(ctx) []health.Problem` (`calendar_sync_failed`, admin-only, as `internal/automations/problems.go` does).
- [ ] Tests: `TestSyncSkipsUnchangedCTag`, `TestSyncReplacesAndAnnounces`, `TestSyncFailureKeepsCopy`, `TestSyncSecretMissing`, `TestSyncConcurrencyLimit`, `TestDailyRematerialize`, `TestCreateEventWritesAndSyncs`, `TestUpdateEventConflict`, `TestUpdateRecurringRefused`, `TestWriteNeedsEdit`, `TestProblemAfterThreeIntervals`.
- [ ] Commit `Kalender: Abgleich und Termine schreiben`.

### Task 5: HTTP API, audit, WebSocket, wiring

**Files:** Create `internal/api/calendar_handlers.go` + `calendar_handlers_test.go`; modify `internal/api/server.go` (routes, deps), `internal/api/ws.go` (filter `calendars_changed` like `tasks_changed`), `internal/events` (new kind), `internal/app` wiring (store, service, `Run`, health problem source), `internal/calendar/caldav` user agent from `internal/version`.

**Interfaces:** routes and payloads exactly as spec §9; error codes `calendar_conflict`, `calendar_ambiguous`, `calendar_read_only`, `calendar_recurring`, `calendar_limit`, `invalid_input`; 404 for no access.
- [ ] Tests: `TestCalendarAPIHidesForeignCalendars`, `TestCalendarAPIMasksPrivate`, `TestCalendarSecretNeverReturned` (responses, audit rows, captured slog), `TestCalendarEventsRangeLimit`, `TestCalendarAdminOnly`, `TestCalendarDiscoverDoesNotPersist`, `TestCalendarWSFiltered` (incl. access removal → old viewer still told once), `TestCalendarEventCRUD`.
- [ ] Commit `Kalender: Schnittstelle, Audit und WebSocket`.

### Task 6: Automations – trigger and condition

**Files:** Create `internal/calendar/automation.go` + tests; modify `internal/automations/{engine.go,model.go,validate.go,conditions.go,refs.go}` (trigger type `calendar_event`, condition `calendar_active`, interface `CalendarConditions{ CalendarActive(ctx, owner policy.Actor, calIDs []string, match string, now time.Time) (bool, error) }` in `EngineDeps`, ref/owner checks like `task_due`), app wiring (`TriggerSources` + `Calendar` dep).

**Interfaces:** trigger node fields `edge`, `offset_min`, `calendar_ids`, `match`; `TriggerInfo` variables per Global Constraints; validation on save (owner needs `view` on every listed calendar; unknown calendar → invalid) and at run time; scheduling recomputed on `calendars_changed`, on automation change (re-Arm) and at least hourly; log written only on fire.
- [ ] Tests (fake clock): `TestCalendarTriggerStartOffset`, `TestCalendarTriggerEndAllDay`, `TestCalendarTriggerNoDoubleAfterRestart`, `TestCalendarTriggerNoDoubleAfterSync`, `TestCalendarTriggerNoCatchUpAfterFiveMinutes`, `TestCalendarTriggerMovedFiresAtNewTime`, `TestCalendarTriggerCancelledDropped`, `TestCalendarTriggerPrivateMatchNeedsEdit`, `TestCalendarTriggerOwnerLostView` (no fire, no log), `TestCalendarActiveCondition`, `TestValidateCalendarRefs`.
- [ ] Commit `Kalender: Auslöser und Bedingung für Automationen`.

### Task 7: Export and import

**Files:** Modify `internal/backup/{export.go,import.go}` + tests.
- `calendars.yaml`: sources (id, kind, name, url, username, interval_min — no secret), calendars (id, source_id, remote_url, name, color, writable) with access entries, sorted by id. Import upsert by id; new source → `last_error = secret_missing`; changed url/username → secret cleared, `secret_missing`, ctags reset; objects/occurrences not exported.
- [ ] Tests: `TestExportOmitsCalendarSecret`, `TestCalendarRoundTrip`, `TestImportChangedURLDropsSecret`.
- [ ] Commit `Kalender: Export und Import`.

### Task 8: Web – store, widgets, chip, event dialog, standard dashboard

**Files:** Create `web/src/lib/calendar/{api.ts,store.svelte.ts,format.ts}`, `web/src/lib/widgets/builtin/{CalendarAgenda.svelte,CalendarMonth.svelte,InfoCalendar.svelte}`, `web/src/lib/components/calendar/EventDialog.svelte` + vitests; modify `web/src/lib/widgets/builtin/index.ts`, the widget picker/settings (calendar multi-select sorted by name), i18n de/en; Go: `internal/dashboards/generate.go` (template `calendar` as special case like `todo`, subheader `info_calendar`, content agenda 14 days + month; visible to viewers with ≥ 1 calendar), widget registry/validation for `calendar_agenda`, `calendar_month` (zone grid) and `info_calendar` (zone subheader) + Go tests.
- Store reloads on `calendars_changed`, reconnect, rights change and local midnight.
- Agenda: groups „Heute“/„Morgen“/weekday date, time or „Ganztägig“, „jetzt“ label, colour dot + calendar name, „+ Termin“ when any writable calendar with `edit`.
- Month: Mon–Sun grid, ≤ 3 lines per day then „+N weitere“, prev/next/„Heute“, day click → list; narrow → dots + list.
- Dialog: fields per spec §11, description shown as text only, calendar select only on create (writable + edit, sorted by name), recurring/ICS → read-only with „In der Kalender-App bearbeiten“; error texts for `calendar_conflict`, `calendar_ambiguous`.
- [ ] Vitests: `agenda groups and sorts`, `agenda shows private label`, `month grid spans month borders and multi-day events`, `month shows +N more`, `dialog validates end after start`, `dialog offers only writable calendars`, `dialog read-only for recurring`, `chip shows next event or Heute frei`, `store reloads on calendars_changed`; Go: `TestGenerateCalendarDashboard`, `TestCalendarWidgetZones`.
- [ ] `cd web && npx vitest run && npm run check`; visual check on an own dev server (port 8799, short scratch data dir, fake server from `caldavtest` via a tiny test binary or the e2e fake of Task 10 if already present — otherwise seed occurrences through the API) with Playwright screenshots of agenda, month (desktop + phone width) and dialog.
- [ ] Commit `Kalender: Widgets, Infozeile und Standard-Dashboard`.

### Task 9: Verwaltung › Kalender and automation editor

**Files:** Create `web/src/routes/admin/calendars/+page.svelte`, `web/src/routes/admin/calendars/sources/[id]/+page.svelte`, `web/src/routes/admin/calendars/[id]/+page.svelte` (exact routes may follow the existing tasks admin pattern) + vitests; modify `web/src/lib/admin-nav.ts`, `web/src/lib/admin/sections.ts` (area „Kalender“ after „Aufgaben“), the automation editor (trigger `calendar_event`, condition `calendar_active`, preview text), i18n.
- Source table sorted by name with kind, calendar count, last sync, status text; add flow kind → address/credentials → „Verbindung prüfen“ → calendar checkboxes → save; ICS preview with event count; source detail with password „gesetzt“/new, interval, „Jetzt abgleichen“, error text, calendar list with problem hints; calendar detail with name, colour, access table in the existing share-dialog style.
- [ ] Vitests: `sources sorted by name`, `add flow discovers and saves selected calendars`, `password never prefilled`, `error class shown as text`, `access table saves`, `trigger editor preview`.
- [ ] Commit `Verwaltung: Kalender und Automations-Editor`.

### Task 10: e2e fake server, e2e case, docs

**Files:** Create `e2e/fakecaldav/main.go` (serves `caldavtest` fake over HTTP on a port with seeded events: one one-off today+1 10:00, one weekly, one all-day; ICS feed at `/feed.ics`), hook it into `e2e/run.sh` / the e2e Docker setup; `e2e/calendar.spec.ts`; `docs/betrieb.md` note (iCloud needs an app-specific password; ICS subscriptions are read-only; passwords are sealed, not in the YAML export).
- [ ] e2e: admin adds CalDAV source (fake), picks a calendar, grants `view` to a role and `edit` to another user; user with view sees the seeded events on the Kalender dashboard; editor creates an event and it appears after sync and on the fake; user without access does not see the calendar.
- [ ] Verify: `go vet ./... && go test -count=1 ./... && (cd web && npm run check && npx vitest run) && make build && make docker && make e2e-ui`; report counts.
- [ ] Commit `e2e und Doku: Kalender`.
