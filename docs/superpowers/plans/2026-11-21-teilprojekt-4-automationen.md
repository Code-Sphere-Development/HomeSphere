# Teilprojekt 4: Automationen und Benachrichtigungen – Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A reliable automation engine (event and state rules, modes, presence, scripts) with notifications (in-app center, Web Push, Telegram) and an HA migration assistant.

**Architecture:** A core-internal device source `helpers` provides modes and presence as virtual devices. `internal/automations` stores rules, validates them, and runs an engine fed by the event bus and a clock; every command goes through `devices.Registry.Execute` with the rule owner as actor. `internal/notify` routes notifications with dedupe/flap guard, levels, quiet hours and rights filtering to the in-app center, Web Push and Telegram. The UI gets an automation editor with dry run and traces.

**Tech Stack:** Go 1.27.4 (CGO_ENABLED=0), SQLite, goja (pure-Go JS), Web Push (VAPID + RFC 8291, pure Go), SvelteKit 2, Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-11-21-teilprojekt-4-automationen-design.md` (parent: `docs/superpowers/specs/2026-11-20-smart-home-plattform-design.md` §9, Grundregel Policy-Engine).

## Global Constraints

- Every device read/command by an automation goes through `devices.Registry` with `policy.Actor{Kind: ActorUser, UserID: owner}`; never `ActorSystem` for rule actions.
- Security-relevant capabilities: only rules with `allow_security: true` (set by admins) may command them (Execute with Confirm); PIN-protected capabilities never.
- `state` triggers never fire on transitions from `unknown`/`unavailable`; `availability` triggers exist for that.
- Condition on an unavailable/unknown capability → `undetermined` (rule does not run, trace says why) unless the condition sets `on_undetermined: true|false`.
- Run modes `single | restart | queued | parallel`, default `queued`, queue limit 10; dropped runs counted and traced.
- Manual override: a user/token command on a capability locks automation commands on it; per rule `override: {kind: minutes|until_time|until_mode|never, value}`, default 60 minutes.
- Flapping: same capability commanded in opposite directions by ≥2 rules more than 6 times in 10 min → those rules paused + health `automation_flapping`.
- Presence debounce default 3 min; unavailable sources never count as absent.
- Notifications: levels `info | warning | critical`; dedupe window 10 min per key; flap guard > 4 changes in 15 min → summary + 30 min pause; critical repeats every 5 min up to 6 times until acknowledged; quiet hours suppress push for info/warning only.
- A notification referencing capabilities is delivered only to recipients with ≥ view on all referenced capabilities.
- Script limits: 2 s execution, no require/fs/net, fresh runtime per run.
- Traces: keep 30 days or last 200 runs per rule.
- Secrets (VAPID private key, Telegram token) only via the existing secrets store; never returned by the API.
- All texts de + en; every list/table explicit default sort; audit entries for admin changes (`automation.*`, `mode.*`, `person.*`, `notify.*`).
- Commit once per task, repo style, ending with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`; stage only own paths; no push.

## Review Focus

1. **Core restart with persisted states `on` and plugins reconnecting** (`unknown → on` transitions): no event rule fires, state rules reconcile once without toggling. → Task 6 (`TestRestartNoFalseTriggers`, `TestStateRuleReconcileOnceAfterStart`).
2. **Owner loses rights or is deleted/disabled while a rule exists**: actions refused, trace + health problem, rule not silently "working". → Task 4 (`TestOwnerWithoutRightRefused`), Task 11 (`TestOwnerGoneHealthProblem`).
3. **Burst of events during `wait`/`delay`** (button pressed 3× while a run waits): nothing lost in `queued`, visible drop in `single`. → Task 4 (`TestQueuedKeepsEventsDuringWait`, `TestSingleDropsVisibly`).
4. **Notification about a device sent to a role containing a guest without view right**: guest receives nothing, others do. → Task 8 (`TestNotifyFiltersByViewRight`).
5. **DST change and time triggers** (02:30 on spring-forward day, 02:30 twice on fall-back): fires exactly once per day. → Task 5 (`TestTimeTriggerDST`).

---

## File Structure

| Path | Responsibility |
|---|---|
| `internal/helpers/` | modes + presence as virtual devices (source `helpers`), persistence, dispatcher |
| `internal/automations/model.go, validate.go, store.go` | definition types, validation, storage, refs |
| `internal/automations/engine.go, triggers.go, conditions.go, actions.go, runs.go, trace.go` | engine |
| `internal/automations/clock.go, sun.go` | time/sun/interval triggers |
| `internal/automations/state_rules.go, override.go, flapping.go` | state rules, manual override, flapping |
| `internal/automations/script.go` | goja runtime |
| `internal/automations/defaults.go` | default rules |
| `internal/automations/haimport/` | HA translation |
| `internal/notify/` | center, routing, dedupe, levels, quiet hours, channels (webpush, telegram) |
| `internal/api/{automation,helper,notify}_handlers.go` | APIs |
| `cmd/plugin-hass/automations.go` | `list_automations` action |
| `web/src/routes/admin/automations/**`, `admin/helpers`, `admin/notifications`, `admin/ha-import` | admin UI |
| `web/src/lib/components/notify/` | bell + center; `web/src/service-worker.ts` | push |
| `e2e/automations.spec.ts` | end-to-end |

---

### Task 1: Helper source – modes as virtual devices

**Files:** Create `internal/helpers/{helpers.go,modes.go,dispatch.go}` (+ tests), migration `00NN_helpers.sql` (tables `helper_modes(id, name, kind switch|select, options_json, value_json, created_at)`), `internal/api/helper_handlers.go` (+ test), `web/src/routes/admin/helpers/+page.svelte` (modes part), sections entry, i18n; modify app wiring and the registry `Dispatcher` used by `devices.Registry` (wrap: plugin `helpers` → helpers service, others → plugin host).

**Interfaces:**
- Plugin ID `helpers` reserved (plugin discovery rejects a manifest with this id).
- `type Service struct`; `func New(db *store.DB, reg *devices.Registry, bus *events.Bus) *Service`; `Start(ctx)` upserts one device per mode via `reg.UpsertFromPlugin(ctx, "helpers", …)` (external id `mode:<id>`, capability type `switch` or `select` with `attributes.options`) and reports state via `ApplyStateFromPlugin` (available, `{"on":bool}` / `{"option":string}`).
- `Dispatch(ctx, extCapID, cmd)` applies turn_on/turn_off/toggle/select_option, persists, reports state.
- `CreateMode(ctx, name, kind, options, initial) (Mode, error)`, `UpdateMode`, `DeleteMode` (removes the device), `Modes(ctx)` sorted by name, `ModeValue(ctx, id)`.
- Admin API `GET/POST /api/v1/admin/modes`, `PATCH/DELETE /api/v1/admin/modes/{id}`; audit `mode.create|update|delete`.
- [ ] Step 1 tests: `TestModeIsADevice` (device + capability exist, state reported), `TestModeCommandPersists` (switch via Registry.Execute as a user with control → persisted, survives Service restart), `TestModeRightsApply` (user without grant cannot switch), `TestHelpersPluginIDReserved`, API admin-only + audit.
- [ ] Steps 2–4 (`go test ./...`, web tests); Step 5 commit `feat(helpers): Modi als virtuelle Geräte`.

### Task 2: Presence

**Files:** Create `internal/helpers/presence.go` (+ test), migration (tables `helper_persons(id, name, user_id NULL, debounce_seconds, created_at)`, `helper_person_sources(person_id, capability_id)`), extend admin API (`/api/v1/admin/persons`), admin page (persons part).

**Interfaces:** device `presence` (external id `presence`) with one `binary_sensor` capability per person (`person:<id>`, display hint `presence`) plus `anyone` ("Jemand zu Hause"). Person state: `on` if any source `on`; `off` only when all available sources are `off` continuously for the debounce; sources unavailable → keep last state and add `"uncertain": true` to reported state. Recomputed on `events.KindState` for source capabilities; debounce timers use an injectable clock. Persist last state; on start report persisted state with `uncertain: true` until sources report.
- [ ] Step 1 tests: `TestPresenceDebounce` (off for 2 min then on → stays present; off 3 min → absent), `TestPresenceUnavailableSourceNotAbsent`, `TestAnyoneHome`, `TestPresenceSurvivesRestartUncertain`, API admin-only.
- [ ] Steps 2–4; Step 5 commit `feat(helpers): Anwesenheit mit Entprellung`.

### Task 3: Automation model, validation, storage, API

**Files:** Create `internal/automations/{model.go,validate.go,store.go}` (+ tests), migration (tables `automations(id, name, description, kind, enabled, owner_user_id, run_mode, queue_limit, allow_security, override_json, definition_json, origin, origin_ref, created_at, updated_at, revision)`, `automation_traces(id, automation_id, started_at, finished_at, trigger_json, steps_json, result, error)`), `internal/api/automation_handlers.go` (+ test), merge hook (rewrite capability/device refs like dashboards).

**Interfaces:**
- Definition v1 (JSON, snake_case): `{"version":1,"triggers":[…],"conditions":[…],"actions":[…]}` for `event`; `{"version":1,"condition":{…},"target":{…},"else_target":{…}|null,"delay_seconds":int}` for `state`. Trigger/condition/action node: `{"type":"state"|…, …}` with the fields from spec §5 (state: `capability_id, from?, to?, key?, op?(eq|ne|gt|lt|ge|le), value?, for_seconds?`; event: `capability_id, events[]`; time: `at "HH:MM", weekdays[]`; sun: `event sunrise|sunset, offset_minutes`; interval: `minutes`; mode: `mode_id, to?`; presence: `person_id|"anyone", to present|absent`; health: `kind, capability_id?, plugin_id?`; availability: `capability_id, to available|unavailable`; conditions add `time_window{from,to}`, `weekday[]`, `and/or/not{items}`, `script{source}`, `on_undetermined?`; actions: `command{capability_id, name, args}`, `set_mode{mode_id, value}`, `notify{…}` (Task 8 shape), `delay{seconds}`, `wait{until: condition|event-trigger, timeout_seconds}`, `if{condition, then[], else[]}`, `choose{options:[{condition, actions}], default[]}`, `script{source}`, `stop{}`).
- `func Validate(a Automation, refs RefChecker) error` with codes (`unknown_type`, `missing_field`, `unknown_ref`, `invalid_value`, `too_deep` (nesting > 10), `too_many` (> 100 nodes), `security_not_allowed` (command on a security-relevant cap without allow_security), `pin_protected`).
- Store CRUD with revision (409 on stale like layouts), `ListAutomations` sorted by name.
- API (admin): `GET/POST /api/v1/admin/automations`, `GET/PATCH/DELETE /api/v1/admin/automations/{id}`, `POST …/{id}/enable|disable`, `GET …/{id}/traces` (newest first, paginated). Audit `automation.create|update|delete|enable|disable`.
- [ ] Step 1 tests: validation per code; `TestMergeRewritesAutomationRefs`; API admin-only, 409 conflict, audit.
- [ ] Steps 2–4; Step 5 commit `feat(automations): Regelmodell, Prüfung, Speicher und API`.

### Task 4: Event-rule engine

**Files:** Create `internal/automations/{engine.go,triggers.go,conditions.go,actions.go,runs.go,trace.go}` (+ tests); app wiring.

**Interfaces:** `func NewEngine(deps EngineDeps) *Engine` (`EngineDeps{Store, Registry, Bus, Helpers, Notifier, Clock, Policy/Users lookup, Audit}`), `Start(ctx)`, `Reload(ctx, automationID)` (called after store changes), `DryRun(ctx, id, simulatedTrigger) (Trace, error)`. Engine subscribes the bus with its own buffer (state, device_event, health, mode/presence via state); per rule a run queue honouring run mode and limit; runs execute actions sequentially with ctx; `wait` buffers matching events that arrive during the wait; `for_seconds` handled with timers cancelled on contrary change. Commands via `Registry.Execute(ctx, ownerActor, capID, cmd, ExecOptions{Confirm: rule.AllowSecurity})`; results/skips into the trace. Trace written at run end.
- [ ] Step 1 tests (simulator-backed registry + fake clock): `TestStateTriggerFromTo`, `TestStateTriggerFor`, `TestEventTriggerDoublePress`, `TestConditionUndeterminedOnUnavailable`, `TestOnUndeterminedOverride`, `TestOwnerWithoutRightRefused` (Review Focus 2), `TestSecurityCapRequiresAllowSecurity`, `TestQueuedKeepsEventsDuringWait`, `TestSingleDropsVisibly` (Review Focus 3), `TestRestartModeCancels`, `TestDryRunSendsNothing`, `TestTraceRecordsSteps`.
- [ ] Steps 2–4 (`go test -race ./internal/automations/`); Step 5 commit `feat(automations): Engine für Ereignisregeln`.

### Task 5: Time, sun and interval triggers

**Files:** Create `internal/automations/{clock.go,sun.go}` (+ tests); settings keys `location.latitude`, `location.longitude`, `location.timezone` (default system TZ) with admin settings UI fields.

**Interfaces:** `type Clock interface { Now() time.Time; AfterFunc(d, f) Timer }`; scheduler computes next fire per trigger in the configured location; `SunTimes(date, lat, lon, loc) (sunrise, sunset time.Time, ok bool)` (NOAA algorithm; polar day/night → ok=false, trigger skipped and traced once per day).
- [ ] Step 1 tests: `TestTimeTriggerDST` (Europe/Berlin spring-forward 02:30 fires once (at 03:00 or skipped per documented choice — choose: fire at the next valid minute), fall-back 02:30 once) (Review Focus 5); `TestSunTimesBerlin` (known date ±2 min), `TestIntervalTrigger`, `TestWeekdays`, `TestPolarSunSkipped`.
- [ ] Steps 2–4; Step 5 commit `feat(automations): Zeit-, Sonnen- und Intervall-Auslöser`.

### Task 6: State rules, startup reconcile, manual override, flapping

**Files:** Create `internal/automations/{state_rules.go,override.go,flapping.go}` (+ tests); hook into Registry command audit/bus to learn manual commands (find where executed commands are audited — `Registry.Execute` knows the actor; publish an `events.KindCommand` with actor kind and capability if not present).

**Interfaces:** state rule evaluator: on relevant changes and after startup readiness (all plugins referenced by the rule `ready` and their caps reported, max 2 min), compute desired target; send only if the reported state differs; delay_seconds debounces. Override store (in memory + persisted): `Lock(capID, until)`, `Locked(capID, now) bool`; lock applied when a command's actor is a user/token (not automation/system). Flapping detector per capability over a sliding window.
- [ ] Step 1 tests: `TestRestartNoFalseTriggers` + `TestStateRuleReconcileOnceAfterStart` (Review Focus 1), `TestStateRuleNoCommandWhenAlreadyRight`, `TestManualOverrideLocksUntil` (minutes, until_time, until_mode, never), `TestFlappingPausesRules` (+ health problem), `TestStateRuleDelayDebounces`.
- [ ] Steps 2–4; Step 5 commit `feat(automations): Zustandsregeln, Vorrang für manuelle Bedienung, Hin-und-her-Erkennung`.

### Task 7: Scripts

**Files:** Create `internal/automations/script.go` (+ test); add dependency `github.com/dop251/goja` (pinned).

**Interfaces:** `func RunScript(ctx, src string, api ScriptAPI, limit time.Duration) (goja.Value, error)`; `ScriptAPI` exposes `state, command, mode, setMode, present, notify, log, now, trigger` (command via the engine's owner path). Interrupt after 2 s; `require`, `eval` of new code via Function constructor allowed but sandboxed (no host objects); errors include line numbers. Script condition must return boolean (else `invalid_value` at runtime → undetermined).
- [ ] Step 1 tests: `TestScriptCommandAsOwner` (refused without right), `TestScriptTimeout` (`while(true){}` stops ≤ 2.5 s), `TestScriptNoHostAccess` (no `require`, no `process`, no fs), `TestScriptConditionBoolean`, `TestScriptErrorLine`.
- [ ] Steps 2–4; Step 5 commit `feat(automations): Skripte in abgeschottetem JavaScript`.

### Task 8: Notifications core and in-app center

**Files:** Create `internal/notify/{notify.go,router.go,dedupe.go,store.go}` (+ tests), migration (`notifications(id, user_id, level, title, body, key, capability_ids_json, created_at, read_at, acked_at, count)`, `notify_prefs(user_id, quiet_from, quiet_to)`), `internal/api/notify_handlers.go` (+ test), WebSocket message `notification`, `web/src/lib/components/notify/{Bell.svelte,Center.svelte}` in the shell, settings (quiet hours).

**Interfaces:** `type Notification struct{ Level, Title, Body, Key string; CapabilityIDs []string; Recipients Recipients{UserIDs, RoleIDs []string; AllUsers bool} }`; `func (n *Notifier) Send(ctx, msg Notification, origin string) (SendResult, error)` — resolves recipients, filters by view right on all referenced capabilities (Review Focus 4), dedupe/flap guard by key, stores center entries, hands to channels (Task 9/10) respecting quiet hours and level; critical repeats until `Ack`. API (session): `GET /api/v1/me/notifications` (newest first, paginated), `POST /api/v1/me/notifications/{id}/read|ack`, `POST /api/v1/me/notifications/read-all`, `GET/PUT /api/v1/me/notify-prefs`. Automation action `notify` uses Send with origin `automation:<id>`.
- [ ] Step 1 tests: `TestNotifyFiltersByViewRight`, `TestDedupeWithinWindow` (count increments), `TestFlapGuard`, `TestQuietHoursSuppressPushNotCritical`, `TestCriticalRepeatsUntilAck` (fake clock), API own-only (a user can't read others'), WS delivery filtered per user.
- [ ] Steps 2–4; Step 5 commit `feat(notify): Benachrichtigungen mit Mitteilungszentrale`.

### Task 9: Web Push

**Files:** Create `internal/notify/webpush/{vapid.go,encrypt.go,send.go}` (+ tests), migration (`push_subscriptions(id, user_id, client_id, endpoint, p256dh, auth, created_at, last_ok_at, failures)`), API `POST/DELETE /api/v1/me/push-subscriptions`, `GET /api/v1/push/vapid-public-key`, `web/src/service-worker.ts` (push + notificationclick → open app at the referenced dashboard/center), settings UI per client (subscribe/unsubscribe, test push).

**Interfaces:** VAPID keypair (P-256) generated on first start, private key in the secrets store; `Encrypt(payload, p256dh, auth) ([]byte, error)` per RFC 8291 (aes128gcm); `Send(ctx, sub, payload, urgency, ttl)` with VAPID JWT (ES256, `aud` = endpoint origin, `exp` ≤ 12 h, `sub` = `mailto:` from settings or `https://localhost`); 404/410 → delete subscription; other failures counted. Endpoint URLs must be https and not resolve to private/loopback addresses (SSRF guard).
- [ ] Step 1 tests: `TestEncryptRFC8291Vector` (RFC test vector), `TestVAPIDJWT`, `TestSendDeletesGoneSubscription` (httptest 410), `TestEndpointSSRFGuard`, subscription API own-only; Vitest for the SW message handling (pure function).
- [ ] Steps 2–4; Step 5 commit `feat(notify): Web-Push`.

### Task 10: Telegram

**Files:** Create `internal/notify/telegram/` (+ tests against httptest fake Bot API), settings (bot token as secret), API `POST /api/v1/me/telegram/link` (returns one-time code, 10 min) and polling of `getUpdates` to bind `chat_id` when the code arrives; unlink; settings UI.

**Interfaces:** long-poll loop with backoff; only bound chats receive; message text escaped for Telegram MarkdownV2 (or plain text mode); critical messages with `disable_notification:false`.
- [ ] Step 1 tests: `TestTelegramLinkByCode`, `TestTelegramSendEscapes`, `TestTelegramTokenNeverReturned`, `TestTelegramBackoffOnError`.
- [ ] Steps 2–4; Step 5 commit `feat(notify): Telegram`.

### Task 11: Default rules and health problems

**Files:** Create `internal/automations/defaults.go` (+ test); health ProblemSource for automations.

**Interfaces:** default rules created disabled once (flag table like dashboards): water leak → critical notify to admins; device stale; battery low; mass outage; door/window open while `anyone` absent. Health problems: `automation_broken_reference`, `automation_flapping`, `automation_owner_missing` (owner deleted/disabled → rule paused), `automation_events_dropped`, `automation_failing` (≥ 3 failed runs in 1 h).
- [ ] Step 1 tests: `TestDefaultsCreatedOnceDisabled`, `TestOwnerGoneHealthProblem` (Review Focus 2), `TestBrokenReferenceProblem`, `TestFailingRuleProblem`.
- [ ] Steps 2–4; Step 5 commit `feat(automations): Standard-Regeln und Gesundheitsprobleme`.

### Task 12: Automation editor UI

**Files:** Create `web/src/routes/admin/automations/{+page.svelte,[id]/+page.svelte}`, `web/src/lib/components/automations/{TriggerEditor,ConditionEditor,ActionEditor,StateRuleEditor,TraceView,ScriptField,CapabilityPicker,DurationInput}.svelte`, `web/src/lib/automations.ts` (+ tests); API `POST /api/v1/admin/automations/{id}/dry-run` (or `/admin/automations/dry-run` for unsaved definitions) wired to `Engine.DryRun`; modes/persons page completion; notifications admin page (channels status, default rules list).

**Interfaces:** typed editors per node type (value inputs per capability type and display type; key/op for numeric comparisons), immediate validation (mirror Go codes, server is authoritative), dry run panel, trace list (newest first) with expandable steps, run mode/override/allow_security settings (allow_security only visible to admins and requires confirmation).
- [ ] Step 1 tests (Vitest/happy-dom): building a state trigger produces the exact definition JSON; validation messages for missing fields; dry-run result rendering; trace view expands steps; CapabilityPicker sorted by name and filtered by type.
- [ ] Steps 2–4; Step 5 commit `feat(web): Automations-Editor mit Probelauf und Ablaufprotokoll`.

### Task 13: HA migration assistant

**Files:** Create `cmd/plugin-hass/automations.go` (+ test with recorded `config/automation/config/*` fixtures), `internal/automations/haimport/{translate.go,mapping.go}` (+ tests), API `GET /api/v1/admin/ha-import/automations`, `POST /api/v1/admin/ha-import/automations/{haid}` (creates a disabled rule), `web/src/routes/admin/ha-import/+page.svelte`.

**Interfaces:** hass action `list_automations` (admin, read-only; uses HA WS `config/automation/config` per id from `automation.*` states) returns raw configs + enabled state. `Translate(cfg, resolver) (Automation, []Gap)` where resolver maps HA entity ids to platform capability ids via the HA bridge's capability external ids. Supported: triggers state/numeric_state/time/sun/device(event)/homeassistant start (→ note), conditions state/numeric_state/time/sun/and/or/not, actions service calls (light/switch/cover/climate/lock/media_player/notify → notify action with gap note on target), delay, wait_for_trigger, wait_template (gap), choose, if, condition. Gaps listed per node path. Automations without actions that are only toggled by others → suggestion "als Modus anlegen".
- [ ] Step 1 tests: fixtures for 5 representative HA automations (presence-switch pattern, motion light with delay, button double press, sun-based cover, notify on leak) → expected definitions and gaps; created rule disabled with origin `ha_import`; API admin-only.
- [ ] Steps 2–4; Step 5 commit `feat(automations): Umzugsassistent für HA-Automationen`.

### Task 14: End-to-end and docs

**Files:** `e2e/automations.spec.ts` (+ harness), `docs/betrieb.md` (Automationen, Modi & Anwesenheit, Benachrichtigungen incl. Web-Push-Voraussetzungen (HTTPS über Reverse Proxy, iOS Homescreen-App), Telegram, HA-Umzug), README.

- [ ] Step 1 tests: admin creates a mode and a rule "Taste doppelt → Modus Kino an" in the editor, dry run shows the action, simulator double press triggers it, trace shows the run; state rule with simulator presence keeps a lamp off and manual on is respected; critical notification appears in the center and is acknowledged; guest without view on the lamp gets no notification about it.
- [ ] Step 2 `make docker && make e2e-ui` — all projects pass.
- [ ] Step 3 docs; Step 4 commit `test(e2e): Automationen und Benachrichtigungen; Doku`.
