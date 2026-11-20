# Fundament – Entscheidungen und offene Punkte

Stand: 2026-11-20, Branch `fundament` (bis 721f0f5). Aus dem Umsetzungs-Ledger übernommen, damit nichts verloren geht.

## Entscheidungen (Rulings)

- Ruling 1: Task 7 ruft einen `PINFailureHook func(ctx, userID)` (no-op Standard) auf; Task 13 verdrahtet ihn mit der Sperre — Plan-Reihenfolge lässt nichts anderes zu — falls falsch: kleine Nacharbeit in 13.
- Ruling 2: Task 14 implementiert den Nachrichtentyp `health` und leitet `KindHealth`-Ereignisse weiter; Inhalte liefert Task 17 — billig — kein Risiko.
- Ruling 3: Task 1 liefert zusätzlich `internal/settings` (`settings.New(db)`, typisierte `Get*`/`Set` mit Registry bekannter Schlüssel + Standardwerte; unbekannte Schlüssel → Fehler). Spätere Tasks registrieren ihre Schlüssel dort — Spec 7.14 „kein Neustart" verlangt zentrale, laufzeitänderbare Settings — falls falsch: Umbau eines kleinen Pakets.
- Ruling 4: Manueller HA-Test (Task 11 Step 5) wird nicht vom Implementer ausgeführt, sondern am Ende Collin übergeben — braucht Collins Token, sicherheitsrelevant — kostet nur Verzögerung des Praxistests.
- Ruling 5: Beides gehört in Task 9 (dort setzt der Kern ohnehin Dateirechte auf DB*, secret.key, backups). Task-9-Dispatch muss enthalten: Datenverzeichnis 0700, DB-Dateien 0600 nach Open, secret.key per Lstat prüfen (reguläre Datei, kein Symlink, Owner = aktuelle UID, Modus ≤ 0600 sonst verweigern bzw. bei zu weiten Rechten verweigern), O_NOFOLLOW — vor Task 9 gibt es keine fremden Plugin-Prozesse, das Risiko ist bis dahin nicht ausnutzbar — falls falsch: früher Härtung.
- Security review (auto, f09353a): settings hält Mutex während DB-Zugriff. Ruling 6: nicht ausnutzbar — lokale SQLite mit busy_timeout 5s, Cache-Miss nur einmal je registriertem Schlüssel, Set nur durch Admins; als deferred minor geführt (Option: alle Settings beim Start vorladen, dann entfällt der DB-Zugriff unter Lock) — falls falsch: kurze Stalls bei Admin-Änderungen.
- Ruling 7 (Task 4): Disabled users → LevelNone even if admin; ListAll target-name sort deferred to Task 5 (areas/devices tables missing) — placeholder sort by target_id — costs: Task 5/14 must finish sort.
- Ruling 8 (Task 4 concerns): nil token scope → None is the safe default, keep (Task 13 always stores a scope). Engine.Level reads user per call → ListVisible over ~1900 caps would do 1900 DB reads; Task 5 adds `(*Engine).Evaluator(ctx, a Actor) (func(CapRef) Level, error)` (loads subject once, uses cached grants) and uses it in ListVisible. Engine.Run must be started in serve (wire when API task builds Deps, Task 12/14).
- Ruling 9: Task 5 (touches policy for Evaluator) also adds `if s.Disabled {return LevelNone}` at top of Resolve (+table case) and `t.ID != ""` guard in Scope.Clamp for device/capability — defense in depth on security core, cheap.
- Ruling 10: Two load-bearing items move into Task 6 (heavy transactional ingest/merge): (a) store: DSN `_txlock=immediate`, escape path via url.URL, Tx rollback on panic (Task 1 deferred minor; Review Focus 3); (b) policy.Store gets `DeleteByTargetTx(ctx, *sql.Tx, kind, id)` + publish after commit; devices DeleteDevice/DeleteArea/capability removal and Task 6 merge rewrite grants in the SAME tx (fixes orphan-grant window, Review Focus 4/5) — costs little, removes a real consistency gap.
- Ruling 11 (Task 6): merge across areas also converts applicable area grants of from's area into capability grants for moved caps (unless more specific grant decides) — spec 'Rechte bleiben exakt'; plan only mentioned device grants — cost if wrong: extra capability grants visible in admin list.
- Security review (auto, 55dd1d9): plugin display_hint not compatibility-gated (lock could display as light). Ruling 12: Task 7 adds displayCompat map[DisplayType][]CapType; plugin hints AND admin overrides accepted only if compatible, unknown hints ignored; security CapTypes (lock/alarm/camera) never map to non-security display types. Confirmation still keyed on security_relevant, so not exploitable for unlocking, but UI spoofing is real.
- Ruling 13: merge fail-closed — never materialize role rights into user grants; only lowering shields; remaining decreases reported (MergeResult.ReducedAccess) + logged — security over exactness; spec updated — cost: admins may need to re-grant after a merge.
- Ruling 14: identifiers validated per kind; ambiguous strong match → suggestion; no shields on rule-3 attach (device rights inherit by design).
- Task 6: fix round 1 result 1eeee4d; display-type restriction for lock → Task 7 per Ruling 12; spec edit committed by controller
- Ruling 15: carried into Task 7 (touches devices): wellFormed rejects placeholder identifiers (mac 000000000000/ffffffffffff, serial in {unknown,none,0000…,n/a,default} case-insensitive / all-same-char); unknown identifier kinds dropped+logged instead of failing the whole report (forward compatibility, plugins untrusted).
- Ruling 16: group `extras` leak folded into finding 1; export Registry.CapabilityLevel (group-aware) now for Task 14; ErrConfirmationRequired not audited = accepted (UI prompt, no action).
- Ruling 17: variable-width timestamps (flaky TestAcceptSuggestionMerges) → fixed-width UTC nanos everywhere, no migration (nothing deployed); dispatched to Task 7 implementer as extra commit in fix round 1.
- Ruling 18: Start sets `unknown` for all plugins' caps, `unavailable` on failure; MarkPluginUnavailable batched in one tx (HA scale) — folded into round 1.
- Task 9: implementer DONE_WITH_CONCERNS 40170ef. Ruling 19: data dir 0711 with isolation accepted (traverse-only, sensitive files 0600/0700, tested).
- Ruling 20: also fold minor 3 (socket chown via O_PATH fd) and minor 5 (root-owned plugin dir/exe check) into round 1 — root/plugin-uid primitives on the security core.
- Ruling 21: layout change — with isolation <data> root 0711, core state in <data>/core (0700 core-owned: db, secret.key, backups); same layout without isolation; single path helper for Tasks 14/18. Also hardlink check in chownForCore, refuse setuid exes (+no_new_privs if feasible).
- Security review (auto, bcf9460): plugin assets (svg) served same-origin → script execution. Ruling 22: Task 14 route adds `Content-Security-Policy: sandbox; default-src 'none'` for non-JS asset types (svg/png/json/css...) — cheap. Broader design risk acknowledged: plugin UI JS runs in the core origin by design (plan Task 20). Acceptable in Fundament (only bundled plugins or admin-placed ones); BEFORE marketplace (TP6) plugin UI must move into a sandboxed iframe/separate origin with a postMessage bridge — report to Collin at the end and record in spec §9.
- Ruling 23: fold in exclude_domains (default list), ghost-device removal via persisted sent-ID set, reject URL userinfo, importing before subscribe.
- Ruling 24: Task 12 does the full serve wiring (Deps: store via internal/paths, settings + RegisterSettings of all packages, bus, identity, policy Store+Engine.Run, devices Registry (+PINChecker), audit, plugins Host with paths.PluginSockets/Plugins + launcher), graceful shutdown order. Task 14 adds remaining handlers.
- Ruling 25: fold in origin scheme/port match, DNS-rebinding guard for /auth/setup (IP/localhost/.local/allowed_origins), srv.Close after shutdown timeout + hook for WS, split auth_handlers.go.
- Ruling 26: unlock via admin endpoint + CLI `smarthome unlock`, throttled-IP failures don't count; fold in lock re-check after verification, IPv6 /64 limiter keys, audit gaps, bad token scope not 500.
- Task 13: fix round 1/5 (7 addressed, 2 new open — Critical lockout bypass via throttled IgnoreFailures (caused by my Ruling 26c), Important CLI arg order; commits 14754cb..354b37c)
- Ruling 27 (replaces 26c): throttled clients rejected outright (429, no verification); all failures count; DoS mitigation = trusted Endgerät bypass (valid sh_client of that user with prior full login skips account lock, failures still count). Also CheckPIN lock re-check.
- Ruling 28: trusted-client bypass needs separate sh_trust secret (hashed), trust reset on TOTP enroll/replace/reset and password change — sent as round-2 addendum before re-review.
- Ruling 29: group state per actor over visible members (admins full), drop skipped_hidden from API; fold in fullSince fix + slow-consumer test, immediate policy re-eval, plugin_ code prefix, duration strings + minimums, partial admin write audit.
- Ruling 30: residual group side channels (reported_at, first WS message) + adminPatchGroup upfront validation → round 2.
- Security review (auto, b578690) ws.go: (1) up to 5000 group seeds per subscribe frame, each DB query → batch/cap; (2) failed group seed still subscribes → treat as rejected. Ruling 31: both carried into Task 17 dispatch (touches WS health message) — authenticated-only DoS / DB-error-only leak, low risk until then.
- Ruling 32: device-scoped tokens may list dashboard titles the user can open (content still filtered) — accepted.
- Task 17: review 527f2cf — Needs fixes: no grace after offline window. Ruling 33: fold in null/trailing offline_windows, WS health re-arm on visibility change, battery/signal only when available, test noise.
- Ruling 34: template dashboards matched by template; username collision → error; plugin config via plugins validation/sealing; reuse domain validators; fold in re-import keeps passwordless users disabled, sqlite error codes, manual backups to target + writability check.
- Ruling 35: imported non-writable backup_target_dir → imported empty + 'skipped' entry (not whole-import refusal); addendum sent before re-review.
- Task 20: implementer DONE_WITH_CONCERNS f97960d. Accepted GET /api/v1/plugins. Ruling 36 (pending review): API should expose server-side OfferedCommands per capability in device views (Registry.OfferedCommands exists) instead of UI mirroring commandTable — groups need extras.
- Ruling 37: commands exposed via API (leaves Commands(type), groups OfferedCommands); fold in plugin page full reload on leave, %2e, dialog focus trap/Escape, slider timeout + pointer test, plugin_id keys, nav prefs reset per scope.
- Ruling 38: config-schema endpoint returns plugin translations; fold in translations of audit/merge/backup strings, confirms for plugin disable + admin/disabled toggles, audit ts sort, masked secret clear, password clear, comment placement + ConfigSchema test.
- Ruling 39: placeholder image fail-fast; keep get.docker.com (spec-mandated, consent) with --proto https --tlsv1.2 + apt alternative in docs (reverses my earlier note to user — tell Collin); stick message; cap_drop/no-new-privileges; docs fixes; e2e hygiene; §7.12 e2e cases.
- Ruling 40: area deletion preserves rights via PreserveOnMoveTx (devices move from area A to no area, fail-closed, ReducedAccess logged) rather than refusing; CLI import refuses while server running (lock/pidfile); also fold cheap T3 dummyHash sync.Once and T15 restrictToVisible DeviceID filter.

## Zurückgestellte Kleinigkeiten

- Task 1: minor (deferred): store DSN path not escaped (?,#,%)
- Task 1: minor (deferred): Tx deferred BEGIN → SQLITE_BUSY on upgrade; consider _txlock=immediate; Tx no rollback on panic (relevant for Review Focus 3)
- Task 1: minor (deferred): secrets O_EXCL race reread empty file; no fsync; loose perms on existing key not tightened
- Task 1: minor (deferred): no test for settings table existence / serve ping
- Task 1: minor (deferred): --dev only logged (wire in Task 9)
- Task 2: minor (deferred): Subscription C/ch redundant; negative buffer clamped silently; TestConcurrentUse assertion-free (race-only)
- Task 3: minor (deferred): dummyHash at init (64MiB, error discarded) → sync.Once; roles.name not NOCASE; UpdateUser no locale validation; isUnique matches error text; TestListUsersSorted no len check; role-event test discards errors; PHC parse m unbounded
- Task 4: minor (deferred): subscription race at Run start; TestEngineActors conditional; cascade test no engine assert/no concurrent test; sortSlice misplaced; ListForSubject filters in Go; Actor.Subject informational only (document)
- Task 5: minor (deferred): staleVal sub-second→0; OfflineWindows null stored; CreateArea position race (cosmetic); unused keepCap; sort test no len check; State/GetDevice/GetCapability unguarded → API must gate behind admin (Task 14); redundant scope check
- Task 6: minor (deferred): NOCASE ASCII-only for area names (Büro/BÜRO) → Go EqualFold; accepted/rejected suggestions lost via cascade on merge (re-key onto into); mergeTx doesn't reject is_group; loadSubjects includes admins/disabled; store_test t.Fatal in Tx closure; rule-3 gap for devices known via rule 2; d.Name not auto weak identifier (decide in Task 11: hass sends name identifier explicitly)
- Task 6: minor (deferred): ReducedAccess only at merge time (later boundaries silent); Suggestion doc comment outdated; Assign/Split only log ReducedAccess
- Task 7: minor (deferred): restoreDesired loses unconfirmed flag (narrow race); desired_at token at clock resolution; group display override not rechecked on type change; nested group light rule ambiguous; AfterFunc timers not cancelled on shutdown
- Task 8: minor (deferred): socketServer wg race → grpc.WaitForHandlers; no Hello deadline; stopProcess Shutdown+SIGTERM immediately; sendTo may block 5s; identity test weak assertion; plugin log not rate-limited; SDK no per-request cancel
- Task 8: minor (deferred): countPasswordFormats counts literals in default/examples (safe direction)
- Task 9: minor (deferred): plugin gets path strings (core could swap plugins/ dir) → recheck inode or sticky; signalGroup after reap may hit recycled pid (pidfd); dead launcher unnoticed (→ Task 17 health), no PDEATHSIG; serve_linux_test hard-coded port 18089
- Task 9: minor (deferred): root-owned <data>/run from earlier root --dev run not repaired → document in docs/betrieb.md (Task 22)
- Task 9: minor (deferred): legacy check only db/key; tampered launcher/plugins refused not repaired (no startup handshake); backups contents not chowned; no_new_privs needs CGO_ENABLED=0 (release builds must keep it)
- Task 10: minor (deferred): control.js attachShadow twice on reattach; early State before Upsert (dropped); set_failure_mode not persisted; trigger_event default forces available; export devices.DesiredKeys helper to avoid test drift
- Task 11: minor (deferred): attributes from import-time state (unavailable at import → empty); reimport debounce unbounded; no goroutine-leak assertion on reconnect; ⚠️ check pluginsdk maps read_only error code; core accepts zero-capability device?
- Task 11: minor (deferred): known_devices saved only after full import (narrow ghost window); timing-bound test may flake on CI; `_ = b`
- Task 12: minor (deferred): revoke already-revoked client re-audits; tests for concurrent setup / enumeration
- Task 12: minor (deferred): UpdateProfile ErrNotFound → 500 instead of 401
- Task 13: minor (deferred): redundant GetUser in tokenAuth; missing tests pending-session POSTs / concurrent recovery+invite; split security_handlers.go; username enumeration via account_locked (accepted). ⚠️ /admin/users (service accounts) → Task 14; PIN hook end-to-end via devices → Task 14 test.
- Task 13: minor (deferred): stolen trusted client ~9 guesses/15min indefinitely (keep client failure count across lock trigger); SetPassword + trust reset not atomic; limiter eviction can lift throttle; shared NAT inherits throttle
- Task 14: minor (deferred): plugin action enumeration 403 vs 404; coalescing test timing-sensitive; audit test covers 14 actions only; admin_handlers.go 935 lines; dropped bus event → stale coalesced state
- Task 14: minor (deferred): adminPatchArea/Capability no audit if read-back fails; adminCreateUser compensating delete failure unaudited; no deleted-token WS test; KindPolicyChanged burst cost
- Task 14: minor (deferred): UpdateGroup duplicates UpdateDevice name/area logic; recordPartial untested for user/settings
- Task 15: minor (deferred): restrictToVisible keeps widgets without CapabilityID even with DeviceID (fix before TP3 editor); merge hook swallows unmarshal error; listDashboards double List race; getNavigation default client; adminListDashboards N+1; errors.Is in SetStart
- Task 16: minor (deferred): flood test bypasses ApplyStateFromPlugin; COUNT/rows not one snapshot; KnownCapType indirect; dedupe in-memory only
- Task 17: minor (deferred): health_unconfirmed stamped at handling time; TestCheckFast tight; group fan-out slow under race (300 groups) → benchmark in final review; audit count indexes; policy flaky timing test
- Task 17: minor (deferred): stale grace restarts every window end → long-threshold sensors in daily windows never stale (design consequence)
- Task 18: minor (deferred): restore schema not compared to reference sqlite_master; secrets_unreadable never clears at runtime; split import.go
- Task 18: minor (deferred): export may emit nested null secret object import rejects; writability check on unchanged PATCH (UI sends all keys? → Task 21 send only changed); offline import dry-run may create secret.key; TestConstraintErrorsByCode connection reuse; adopted default shown only as create; SyncGroupsTx effects discarded on import
- Task 19: minor (deferred → carried into Task 20 where cheap): retry label key; vacuous unsafe-inline test; manifest test 200|404; embed errors discarded; logout error masking; recovery codes cleared before refresh; no <title>, add connect-src 'self'; fragile i18n test
- Task 20: minor (deferred): dashboard subscribes unrendered caps; device_changed reloads everything; range inputs send per step; untranslated plugin values; plugin translations (spec §7.14) → follow-up in TP2/TP6
- Task 21: minor (deferred): grants target filter lacks capabilities; area reorder N PATCHes non-atomic; no page-level browser test → Task 22 Playwright
- Task 22: minor (deferred): runtime apt packages unpinned
- Task 22: minor (deferred): compose image parse misleading warning; old unhardened compose.yaml not upgraded/documented

## Übergaben (Carry)

- Task 7: implementer DONE_WITH_CONCERNS 40e2bd4. Carry: Task 8/11 plugins must report state keys used by command path (see task-7-report); Task 12/14 reject grants targeting group devices; system actor can't pass PIN.
- Task 8: implementer DONE_WITH_CONCERNS 74b4f1c. Accepted: HostConfig.DB/Settings; List lang via plugins.WithLanguage(ctx) (Task 12 sets it); builtin enabled by default, others disabled. Carry → Task 9: socket ownership to plugin uid (dir traversable not listable); → Task 12/14: PluginError message is plugin-written text — show only to admins, generic code to users.
- Carry → Task 10: plugin asset serving must contain symlinks (os.Root / EvalSymlinks) + fix checkFile comment. Carry → Task 14: snapshot content-type must be image/* (else reject), RunDir default <data>/run/plugins set in serve wiring.
- Carry → Task 11: ingest of one device with 2000 caps ~0.4s (21s under -race); HA spreads over ~220 devices — measure initial import in Task 11.
- Carry → Task 14: RunDir = launcher.RunDir(data), DataDir = launcher.PluginsDir(data), use pl.launcher. → Task 17: launcher-gone / failed start → health problem. → Task 22: --plugin-dir /opt/smarthome/plugins root-owned not group/world-writable. Later: launcher op for deleting plugin data (uninstall, TP6).
- Carry → Tasks 14/18/22: use internal/paths (paths.New(data): DB(), SecretKey(), Backups(), PluginSockets(), Plugins()) — overrides plan text with flat <data>/smarthome.db and <data>/backups.
- Task 12: implementer DONE_WITH_CONCERNS 0332c07. Carry → Task 13: migration 0010_security.sql; tokens on /me/* and admin decided there; mfa_pending wiring. Task 15: copy-settings-to extend to nav/start prefs.
- Carry → Task 13: PATCH /me behind requireSession or scope for tokens; tokenAuth distinguish invalid vs infra errors (500). → Task 14: track hijacked WS conns on shutdown.
- Carry → Task 22 docs: behind TLS proxy set trusted_proxies (or allowed_origins), otherwise browser writes refused.
- Task 13: implementer DONE_WITH_CONCERNS 14754cb. Carry → Task 14: map identity.ErrAccountLocked via errors.Is → account_locked on command path; /admin/users incl. service accounts; /metrics scope check (Task 17). UI (Task 19): pending-MFA session must offer logout/MFA page.
- Carry → Task 22 docs: smarthome unlock must run as DB owner (docker exec -u 10000); recovery paths in task-13-report.
- Task 15: implementer DONE_WITH_CONCERNS a8707c5. Carry → Task 20: frontend passes client_id explicitly to /me/navigation; GET /admin/dashboards exists for admin UI.
- Task 17: implementer DONE_WITH_CONCERNS 527f2cf. Carry → Task 18: wire backup as health.Config.Backup. Flaky: policy.TestEngineInvalidatesOnPolicyChanged timing once under full race load → final review.
- Task 19: implementer DONE_WITH_CONCERNS fbd375d. Node 20 local → kit 2.70.4 pinned (kit 3 needs Node ≥22.17). Carry → Task 22: Docker node stage may use Node 22 but must build the same lockfile; consider upgrading to kit 3 + Node 22 later (ask Collin about brew node@22). No browser smoke yet → do after Task 20.
