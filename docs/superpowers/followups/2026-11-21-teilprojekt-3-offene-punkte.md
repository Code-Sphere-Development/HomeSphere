# Teilprojekt 3 (Oberfläche und Dashboards): Entscheidungen und offene Punkte

Stand 2026-11-21, Branch `teilprojekt-3-oberflaeche`. Collin hat Rückfragen abbestellt; das Darstellungs-Brainstorming entfiel. Alle Entscheidungen unten hat Claude getroffen; Collin prüft sie.

## Für Collin zu prüfen

- Das Aussehen selbst: bisher nur in Tests geprüft, nicht von einem Menschen angesehen (Dunkelmodus, Dichte der Kacheln, Handy-Größen).
- Kamera-Livebild auf dem iPhone (Safari, ManagedMediaSource) testen.
- Kiosk-Modus auf dem Wanddisplay (Raspi/iPad) ausprobieren.
- Design-Entscheidungen aus dem Design-Dokument (alle mit [Vorschlag] markiert).

## Entscheidungen (Rulings)

- Ruling D: T2 creates the shared fixtures dir web/src/lib/layout/fixtures/*.json with its Go test; T4's Vitest consumes the same files — cost: none.
- Ruling E: T2 creates web/src/lib/widgets/builtin-specs.json with all built-in widget types/sizes/bindings from the spec (tile, light, climate, cover, lock, media, value, graph, group, area, health_summary, health_list, camera, clock, text, spacer); T5/T6 consume and may only extend it — cost: none.
- Task 2: review → Needs fixes. Important: unbounded W/H/x/y → Place OOM before size check. Ruling: include minors area-id leak, t.Run naming, ABA revision (per-dashboard counter), doc code — cheap; deferred: config refs (host-side binding in T5/T8), AreaExists O(n·areas).
- Task 2: fix rounds 1-2/5 (6 addressed, 0 open; commits 60cdd7c..1329c6b). Ruling: admins see all existing areas in layouts (editor save-back must not lose titles) — cost: none.
- Ruling (carry to T4/T5): own dashboards viewed by users who can't see some tiles get holes → client view mode compacts vertically (remove empty rows/close gaps upward) when not in edit mode — cost: viewer layout differs slightly from admin's.
- Task 3: complete (commits 1329c6b..6a2b7c8, review clean). Ruling: climate sections per area (no area widget) — matches 'group by area' test — cost: none. Deferred minors: string literals vs constants; test naming; group device in template validity test.
- Task 4: fix rounds 1-2 (reflow order, compact jump, NaN guard; commits f980737..60a9e39). Round-2 re-review waived: test-only + 1-line guard, implementer proved discrimination by reverting — Ruling: accept — cost: tiny.
- Task 7: complete (commits 89e8e49..228b5b4, review clean). Ruling: dead refs dropped on GET = acceptable cleanup (PUT rejects them anyway) — cost: admin not told; FINAL WAVE: hidden count for admins + notice. FINAL WAVE: partial-save stale view (savedOnce); scoped-token admin layout PUT → refuse; ConfigPanel type list explicit sort. Deferred: inherited preview uses server source; dirty() JSON cost; drag geometry untested; EditMode size.
- Task 11: review → Needs fixes (forwardLog drain). Ruling: include security-review findings (URL in errors/logs), minors 1-4,6 (startup race, watchAccess join, audit after Accept, init segment kept, mode request limit); 404 for no-view accepted (matches snapshot). Deferred: path-segment tokens in logs (doc note).
- ALL TASKS COMPLETE. Ruling: final review split in 2 opus reviewers (core / web+plugins+e2e+docs) — 810 KB diff — cost: stitch-up by controller.
- Fix-wave re-review: 19/19 ADDRESSED. New Important N1 (closed stream handles never removed from OwnedHost.streams → kiosk leak). Ruling: targeted mini-fix (not a second wave) — load-bearing for wall displays, ~5 lines + test — cost: one extra small commit. Include N4 contract doc note + N5 e2e comment. Parked: N2 go2rtc orphan if core exits during ≤10 s start; N3 DELETE to dead endpoint after crash (harmless).

## Zurückgestellte Kleinigkeiten, Übergaben und geparkte Befunde

- Task 1: complete (commits 0361208..a6ed51a, review clean). Deferred minors: UpdateProfile+SetUserTheme non-transactional; profile save turns null theme into auto; sidebar toggle aria-label; window Escape also folds sidebar under dialog; non-text contrast untested; global reduced-motion stops spinners; backup lacks client settings incl theme. Visual check pending (Task 12/13).
- Recurring flake TestPluginCrashRestartsWithBackoff (internal/plugins) — fix in final wave.
- Task 2: review → Needs fixes. Important: unbounded W/H/x/y → Place OOM before size check. Ruling: include minors area-id leak, t.Run naming, ABA revision (per-dashboard counter), doc code — cheap; deferred: config refs (host-side binding in T5/T8), AreaExists O(n·areas).
- Task 2: complete (commits a6ed51a..1329c6b). Deferred: config refs filtering (host-side in T5/T8); AreaExists O(n·areas); floor table not in backup.
- Ruling (carry to T4/T5): own dashboards viewed by users who can't see some tiles get holes → client view mode compacts vertically (remove empty rows/close gaps upward) when not in edit mode — cost: viewer layout differs slightly from admin's.
- Task 3: complete (commits 1329c6b..6a2b7c8, review clean). Ruling: climate sections per area (no area widget) — matches 'group by area' test — cost: none. Deferred minors: string literals vs constants; test naming; group device in template validity test.
- Task 4: review → Needs fixes: reflow back-fill breaks reading order. Include compact order minor. Deferred: NaN guards, MAX dup.
- Task 5: complete (commits 60a9e39..074ffc0, review clean). Carry to Task 8: CommandFlow overwritten confirm request never settles (foreign widgets await command) — settle as cancelled + teardown; host.locale fixed at creation → getter. Deferred minors: Light slider no snap-back / climate float noise; overlay+tile pending not shared; tile-level PIN test; event tile formatEvent test. Visual check of dark-mode on-fill pending (T12/13).
- Task 6: complete (commits 074ffc0..89e8e49, review clean). ⚠️ resolved by controller: health server-side filtering exists since TP1 (non-admin device problems only); host binding for snapshotUrl/stream verified in Task 5 review (all 7 methods). Carry to Task 11: Camera live mode must render the stream and hide stale snapshot; reflect unavailable state. Deferred: Area empty bound renders nothing; Graph not live-refreshed; failed-state test.
- Task 7: complete (commits 89e8e49..228b5b4, review clean). Ruling: dead refs dropped on GET = acceptable cleanup (PUT rejects them anyway) — cost: admin not told; FINAL WAVE: hidden count for admins + notice. FINAL WAVE: partial-save stale view (savedOnce); scoped-token admin layout PUT → refuse; ConfigPanel type list explicit sort. Deferred: inherited preview uses server source; dirty() JSON cost; drag geometry untested; EditMode size.
- Task 8: review → Needs fixes. Critical: plugin widget catalog snapshotted before plugin discovery. Important: removal undone by startup recovery. Include: ⚠️ editor save during foreign load must not strip x-/p- tiles; disabled plugin widget script; a.js vs a.js/ dir conflict → 400; i18n only de/en. Deferred: fsync, failed-upload audit, size-lie test path.
- Flaky: cmd/plugin-hue TestPairTimeout under full parallel load — final wave. Deferred: disabled plugin's widget tiles block layout save (unknown_type) until removed/plugin re-enabled.
- Task 8: complete (commits 228b5b4..f53195f). Deferred minors: pluginEnabled lists all plugins per request; case-insensitive file/dir clash; duplicate doc comment ops.ts; foreignWidgetsState idle → broken before loader triggered.
- Task 9: complete (commits f53195f..f6cd453, review clean). ⚠️ verified: Section consumes --tile-row; layout.fit exists in types. Deferred minors: kiosk allows /d/<slug> edit by URL (server enforces rights); acquire() overwrites held wake lock; idle doesn't close overlays on start page; KioskExit untested; CopyClientSettings copies kiosk=true (intended? — keep, document).
- Carry to Task 11: Host.StreamSource has no rights check — stream API must do the camera level check (like SnapshotSource) before calling it.
- Task 10: complete (commits f6cd453..1faef0f, review clean). Carry to Task 11 (hard): view-level check before Host.StreamSource + audit + test (no plugin request without view); expired source → re-ask; URL length cap. Deferred: "not a camera" error code inconsistency; slow mismatch test.
- Task 11: review → Needs fixes (forwardLog drain). Ruling: include security-review findings (URL in errors/logs), minors 1-4,6 (startup race, watchAccess join, audit after Accept, init segment kept, mode request limit); 404 for no-view accepted (matches snapshot). Deferred: path-segment tokens in logs (doc note).
- Task 11: complete (commits 1faef0f..34dcbe2). Deferred minors (final wave): NewRequest error unmasked; long-line test doesn't exercise cutUserinfo; bindVideo listener leak on re-attach; plugin error texts logged unfiltered in default branch.
- Task 12: complete (commits 34dcbe2..aa30728, review clean). FINAL WAVE: undefined --color-surface-sunken (Camera.svelte) define or replace; legacy-token guard also scan plugins/*/ui. Deferred: tables/forms only renamed; raw rgb shadows in Dialog/AuthCard; .ok = accent in plugin UIs.
- Task 13: complete (commits aa30728..1680faf, review clean). Deferred (final wave): widget cleanup in finally; audit assertion tied to this stream; rewrap doc line.
- Fix-wave re-review: 19/19 ADDRESSED. New Important N1 (closed stream handles never removed from OwnedHost.streams → kiosk leak). Ruling: targeted mini-fix (not a second wave) — load-bearing for wall displays, ~5 lines + test — cost: one extra small commit. Include N4 contract doc note + N5 e2e comment. Parked: N2 go2rtc orphan if core exits during ≤10 s start; N3 DELETE to dead endpoint after crash (harmless).
