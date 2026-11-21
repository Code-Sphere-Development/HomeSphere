# Teilprojekt 2 (Zigbee, Matter, Hue): Entscheidungen und offene Punkte

Stand 2026-11-21, Branch `teilprojekt-2-zigbee-matter`. Collin hat die Rückfragen abbestellt; alle Entscheidungen unten hat Claude getroffen und sind von Collin zu prüfen.

## Aufgaben für Collin

- Vor dem ersten echten Lauf: eigenen MQTT-Benutzer im Mosquitto-Add-on von HA anlegen; damit `zigbee2mqtt/bridge/devices` einmal mitschneiden (nur lesen), damit die Abbildung gegen die echten 25 Geräte getestet werden kann (Fixtures sind von Hand geschrieben).
- Zigbee-Plugin im Modus `external`, Stufe `control` gegen das Zigbee2MQTT in HA testen; nichts in HA ändert sich außer dem MQTT-Benutzer.
- Matter: einzelne Geräte in HA über „Teilen“ mit der Plattform koppeln (Testrechner im Heimnetz mit IPv6 nötig, nicht Docker Desktop auf dem Mac).
- Hue: Bridge koppeln (Link-Taste).

## Entscheidungen (Rulings)

- Ruling A: mqtt tables in 0017_mqtt.sql; 0016_tp2.sql only reason column — matches task text; table row is a summary slip — cost: none.
- Ruling B: T6 activate-zigbee returns 404 plugin_not_found if no zigbee manifest is discovered; its test uses a testdata manifest dir — cost: small.
- Ruling C: T6 app wiring reads SMARTHOME_HARDWARE_SERIAL_DIR and SMARTHOME_HARDWARE_SYSFS into DetectorOptions — cost: none.
- Security fix re-review: Fixed. Ruling: empty-vs-NULL test gap not Important — both read back identically, no behaviour depends on it — cost if wrong: none. Deferred minors: pre-truncate before trim can empty a whitespace-padded reason; Cf/bidi chars (U+202E) not stripped (final review: consider).
- Ruling: upgrade Minor "closed persistent session takeover via client id" to Important — inherits inflight QoS msgs without ACL, security-relevant on lock channel — cost: a few lines.
- Ruling: "Extra" ExecLauncher Setpgid/group-kill stays — controller requested it in the dispatch (Z2M children must not leak in dev mode) — cost: none.
- Ruling: upgrade to fix round: serial GID 0/non-chardev filtering, ancestor-dir trust walk for node, supervisor NodePath only for ExecLauncher, base_topic validation (also security-review finding) — security-relevant or same defect class — cost: small.
- Ruling: paho.mqtt.golang instead of autopaho accepted — already a dep, pure Go, features covered — cost: none.
- Ruling: include in fix round: null state → no on key (not off); clamped color_temp memo stores clamped kelvin — cheap correctness — cost: small.
- mochi race fix landed inside b7e44b2 (Task 8 agent's git add -A swept it in). Ruling: keep history (local branch, no value in rewriting) — cost: commit message mismatch. Process ruling: never run two implementers concurrently again.
- Ruling: patch mochi topics.go (retainPath read under particle lock) in a vendored copy third_party/mochi-mqtt via go.mod replace, remove the guard; additionally cap keepalive server-side and set per-write deadlines; refuse $-prefixed patterns for external accounts — removes the race at its source without a global lock — cost: maintaining a vendored fork until upstream fixes (document in THIRD_PARTY/README of the copy).
- Ruling: upgrade minor "unparseable configuration.yaml renamed .broken → new pan_id = new network" to Important (silent loss of all pairings) — fix: log + refuse to start, coordinator_offline. Also include: Level excluded from restart key; coordinator_offline on EnvData/writeZ2MConfig error paths — cheap.
- Ruling (Task 10 plan defect): core waits 10 s for actions, network_map needs up to 120 s → network_map becomes start-and-poll (network_map_refresh starts in background, network_map returns last map + {state: idle|running|failed, at}); other long requests keep ≤9 s and report timeout honestly — cost: page polls (already the design for progress).
- Ruling: include minor "missing LQI → false weak_link" (honest hints are the point of §7.7) — cheap.
- Task 11: dispatched (base 631c439, implementer a640d6c67ac4c85de, sonnet). Ruling: automatic restore only at level manage (control must not write to devices) — cost: Collin's external Z2M in control mode gets no auto-restore, logged.
- Task 11: review Approved. Ruling: upgrade minors 1-3 to fix round — they defeat the core promise "settings are not lost" (failed interview blocks snapshots forever; nothing-attempted restore clears pending; below-manage auto mode lets defaults become newest snapshot) — cost: small. Also verify restore_settings config validation.
- Task 12: complete (commits f8c9acb..2e5110d, review clean). Deferred minors: pollOTA re-renders whole device page (loses unsaved form edits); DeviceSources loads all devices per request; raw keys for unknown interview/type values; h2 stale after rename; err key family not test-enforced; pairing stops polling on "Weiter". Ruling: 404 (not 403) for hidden page assets accepted — reveals nothing, existing core behaviour.
- Ruling: ⚠️ lock cached state on reconnect added to fix round (security: must not claim locked from pre-outage cache before priming report). Include cheap minors: success message lost on refresh; serial display case; battery cap only if value present at mapping; document/silence expected test warnings.
- Task 14: dispatched (base cd41124, implementer a9d01e53b0865e300, sonnet). Ruling: pair start-and-poll (core 10 s limit).
- Task 14: review → Needs fixes. Ruling on plan-mandated CN-only pin: replace with SPKI-SHA256 pin learnt at pairing (TOFU, CN must also match); mismatch → certificate_mismatch, admin re-pairs; NO embedded Signify CA (can't verify the CA cert reliably from memory) — cost: re-pair after a rare bridge cert rotation. Relocation persisted only after pinned verification. Bounded eventstream reader. Duplicate cap keys for multi-service devices. Idle reconnect: grace (offline only if reconnect fails) — avoids false mass_outage. Shared colour math/seqGen → internal/pluginutil (zigbee+hue). Include minors: IPv6 bracket, unpair/pairing race, battery cap without battery_level.
- Task 16 concerns → FINAL WAVE: (a) pairing step 3 rename doesn't set core device name — Ruling: page also PATCHes the core device name (spec: name+area in wizard); (b) mass_outage text shows plugin id, use display name; (c) hardware mDNS reports false coordinators/border router at own IP — investigate/filter self.
- Ruling: final review split into 3 parallel opus reviewers by area (core / zigbee / matter+hue+sdk+deploy) — 1.1 MB filtered diff exceeds one reviewer's read — cost: cross-area issues need a stitch-up pass (controller checks the cross-task list).
- Ruling: A4 fix = overlap rejection of mqtt_topics/base_topic across plugins now; 'builtin' derived from fixed image dir deferred to TP6 (third-party plugins arrive with the marketplace) — cost: until TP6 a root-installed manifest can still claim builtin.
- Final fix wave done: a1f56b9..0db608d (6 commits). Ruling: overlapping mqtt_topics reject both plugins (fail closed) — accepted; a root-installed hostile manifest can block zigbee but cannot break isolation — cost: DoS by root only. Ruling: pre-auth connection semaphore skipped (needs mochi patch); 10 s CONNECT deadline + MaximumPacketSize + 256 cap suffice for now — cost: many idle pre-auth sockets for 10 s.

## Zurückgestellte Kleinigkeiten und geparkte Befunde

- Task 1: complete (commits 76a3708..5f18f5d, review clean). Deferred minors: no session pass-through test for reason; no REST/WS JSON test for availability_reason.
- Task 2: complete (commits 5f18f5d..6d0f77b, review clean). Deferred minors: silent drop of non-int seq; seq lost when a later report omits it (carry to Task 8/13/14: plugins send event caps only {event,seq}, monotonic seq); DeviceEvent.At not normalized to UTC.
- Security fix re-review: Fixed. Ruling: empty-vs-NULL test gap not Important — both read back identically, no behaviour depends on it — cost if wrong: none. Deferred minors: pre-truncate before trim can empty a whitespace-padded reason; Cf/bidi chars (U+202E) not stripped (final review: consider).
- Task 3: complete (commits 3ff56b8..a2df70e, review clean). ⚠️ restart case verified by controller: host.go:159 sets all caps unknown at core start (since=now), later unavailable reports/MarkPluginUnavailable stamp fresh since → within window. Deferred minors: observeOutages/retain lack direct tests; problemKey in admin/health.ts includes changing detail (row churn); per-device unavailable problems not grouped under mass_outage (TP4 notifications follow-up).
- Task 4: minor (deferred): Start goroutine per ctx never exits; MaximumMessageExpiryInterval raises queue expiry too; UpdateAccount not atomic; UNIQUE substring duplicate detection; LAN listener plain TCP (TLS later, TP8); no RED run recorded.
- Task 4: fix round 1/5 (4 addressed, 1 new open — per-IP block locks out session accounts on 127.0.0.1; commits 335b969..8546784)
- Task 4: minor (deferred): wipeSession delete-by-id race (microseconds); per-username limit allows targeted lockout of external accounts (document); MaximumClients doesn't cap pre-auth connections.
- Task 4: fix round 2/5 (1 addressed, 0 open; commits 8546784..870b3b3)
- Task 5: minor (deferred): group SIGKILL after Wait may hit reused PGID (tiny window); rootUID mutable test hook.
- Task 5: fix round 1/5 (5 addressed, 0 open; commits e5717f0..9646df6)
- Task 5: complete (commits 870b3b3..9646df6, review clean after 1 round). Deferred minors: weak non-root TestSerialGroups assertion; misleading SMARTHOME_NODE comment in launcherNode (never passed to fork).
- Task 6: complete (commits 9646df6..772206b, review clean). Deferred minors: /dev/../ path not cleaned in activate-zigbee; errors.plugin_not_found i18n missing (admin.hardware.no_plugin unused); browseMDNS goroutine outlives ctx up to 3 s; i18n audit area block reorder churn.
- Task 7: complete (commits 772206b..007f1a7, review clean). Deferred minors: null command args → invalid_args (Go gives {}); last log/results may not flush before process.exit (relevant for Matter plugin); EnvData literal; engines >=20.11 for import.meta.dirname; panic code plugin_panic vs plugin_error.
- OPEN (from Task 8): mochi v2.7.9 data race retainPath (wildcard SUBSCRIBE vs retained PUBLISH) — if map → fatal concurrent map access can crash core. Needs fix in internal/mqtt (upgrade or serialize). Dispatch after Task 8 review.
- Task 8: minor (deferred): stale reconnect callbacks (generation counter); TestColorConversions xy loop no assertion; weak conditional assert events_test; unsupported fixture should use Z2M auto-generated definition; fake auto-reconnect untested; fixtures hand-authored.
- Task 8: fix round 1/5 (3 addressed, 0 open; commits a681544..a29bab3)
- Task 8: fix round 2/5 (4 addressed, 0 open; commits a29bab3..b7e44b2). Task 8 final: complete (007f1a7..b7e44b2).
- mochi race fix v2 (36ad1a0) re-review: freeze fixed; Important open: write timeout doesn't close conn (QoS1 publishers stall on cl.Lock; partial write corrupts stream). Sent back to a08b098b5c24f0b2e.
- Task 9 rulings: pnpm (Z2M 2.x) instead of npm ci accepted; merge-not-overwrite of configuration.yaml accepted (overwrite would regenerate network) — both forced by upstream — cost: none.
- Task 9: fix rounds 1-2/5 (4 addressed, 0 open; commits 5f3d750..fbe8173)
- Task 9: complete (commits 430a0ac..fbe8173). Deferred minors: unset-data-dir branch untested; Z2M not polled if installed later; udevadm missing → autodetect off (documented); German log line among English.
- Task 10: minor (deferred): hint sort case-sensitive; IEEE-like friendly names not rejected; settings step unvalidated; h.ctx read without lock.
- Task 10: fix round 1/5 (4 addressed, 0 open; commits 83faf97..631c439)
- Task 11: minor (deferred): stale set_settings expectation; sleep-based negative tests; comment drift.
- Task 11: fix round 1/5 (4 addressed, 0 open; commits 7257571..f8c9acb)
- Task 11: complete (commits 631c439..f8c9acb). Deferred minors: retry-on-interview behaviour undocumented; AfterFunc timers not stopped on stop.
- Task 12: complete (commits f8c9acb..2e5110d, review clean). Deferred minors: pollOTA re-renders whole device page (loses unsaved form edits); DeviceSources loads all devices per request; raw keys for unknown interview/type values; h2 stale after rename; err key family not test-enforced; pairing stops polling on "Weiter". Ruling: 404 (not 403) for hidden page assets accepted — reveals nothing, existing core behaviour.
- Task 13 rulings: commission start-and-poll + commission_status accepted (core 10 s limit); takeover_candidates returns serials accepted; ServerNode+ControllerBehavior API (0.18 has no CommissioningController) accepted; esbuild single-file bundle accepted.
- Task 13: minor (deferred): decommission of dead node impossible; error_code via regex on matter.js messages; fan turn_on → High.
- Task 13: fix round 1/5 (4 addressed + async-init bug fixed, 0 open; commits 33eff02..cd41124)
- Task 13: complete (commits 2e5110d..cd41124). Deferred minors: allSettled swallows failed peer load silently; decommission of dead node; error_code regex; fan turn_on High.
- FINAL REVIEW: cross-task check — Matter plugin reports all caps unavailable/no_response at every start until subscriptions live → may open a false mass_outage (Task 3) on each plugin/core restart. Decide: report Unknown during startup, or detector grace period after plugin (re)connect.
- Task 14: minor (deferred): sink calls under b.mu; no JS test for hue-page; fixtures hand-written.
- Task 14: fix round 1/5 (7 addressed, 0 open; commits c8be423..b0bd732)
- Task 14: complete (commits cd41124..b0bd732). Deferred minors (final review candidates): tlsConfig falls back to CN-only on empty pin (defensive refusal); runtime certificate_mismatch text says "Koppeln abgelehnt"; unpair with removeCredentials failure leaves inconsistent state; button key order unsorted.
- Task 15: complete (commits b0bd732..969dfa0, review clean). Deferred minors (final wave): make build lacks matter/sdk-ts; SMARTHOME_TTY file re-read per stick; missing "# devices:" header in mixed accept/decline; ask prompt to stderr; docs claim Hue key "verschlüsselt" — verify (stored plain 0600 in plugin dir).
- FINAL WAVE: install.sh by-id device names → allowlist [A-Za-z0-9._-] (+ scapes as udev emits?) and quote YAML entries (security review; udev escapes most chars, hardening).
- Task 16 concerns → FINAL WAVE: (a) pairing step 3 rename doesn't set core device name — Ruling: page also PATCHes the core device name (spec: name+area in wizard); (b) mass_outage text shows plugin id, use display name; (c) hardware mDNS reports false coordinators/border router at own IP — investigate/filter self.
- Task 16: complete (commits 969dfa0..a1f56b9, review clean). Deferred minors (final wave): playwright file order comment/dependency; loosen mass-outage text assertion; hardware row key may still collide; adapter column blank; fake-z2m control accepts any content-type.
- Final re-review: all findings ADDRESSED, no new Critical/Important. Parked minors: hue errPin text also for missing pin; old persisted grace → immediate no_response (by design); zigbee-map Promise.all coupling; builtin Z2M restart inside a ready plugin may still trip mass outage if long; unseeded Matter node gets no reports; core pluginLog doesn't strip control chars.
