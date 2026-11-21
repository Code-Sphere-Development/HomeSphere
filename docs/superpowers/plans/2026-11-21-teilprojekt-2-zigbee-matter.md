# Teilprojekt 2: Zigbee, Matter, Hue – Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Zigbee (via Zigbee2MQTT), Matter (via matter.js) and Hue built into the platform, managed from its own UI, testable without hardware.

**Architecture:** The core gains an event capability type, availability reasons, mass-outage detection, an embedded MQTT broker (mochi-mqtt), hardware detection and three manifest extensions (`runtime`, `needs`, `devices`). Three new built-in plugins: `zigbee` (Go, drives Zigbee2MQTT over MQTT, optionally runs it as a child process), `matter` (TypeScript on the new TS SDK, matter.js controller), `hue` (Go, CLIP v2). Plugin UIs are plain Web Components calling plugin actions through the existing core API.

**Tech Stack:** Go 1.27.4 (CGO_ENABLED=0), mochi-mqtt v2, paho.golang (autopaho), a pure-Go mDNS library, SQLite (modernc), SvelteKit 2 (existing), TypeScript + @grpc/grpc-js + ts-proto (buf), matter.js, Zigbee2MQTT 2.x, Node 22 in the runtime image, Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-11-21-teilprojekt-2-zigbee-matter-design.md` (parent: `docs/superpowers/specs/2026-11-20-smart-home-plattform-design.md`). Earlier rulings: `docs/superpowers/followups/2026-11-20-fundament-offene-punkte.md`.

## Global Constraints

- Go core and Go plugins: `CGO_ENABLED=0`; new Go dependencies must be pure Go.
- Plugins are separate processes; a plugin never reads core data or other plugins' data. The privileged launcher accepts only `{op, plugin_id}` from the core; anything else a plugin process gets (args, groups) comes from the root-owned, trusted manifest.
- Timestamps in SQLite via `store.FormatTime`/`store.ParseTime` (fixed-width UTC, `2006-01-02T15:04:05.000000000Z`).
- New migrations continue the numbering in `internal/store/migrations` (next: `0016_…`).
- Every user-visible text exists in German and English (`web/src/lib/i18n/{de,en}.json`, plugin `i18n/{de,en}.json`).
- Every list/table has an explicit default sort order (UI rule from the user's CLAUDE.md); default is by name unless the task says otherwise.
- All plugin management actions and pages: `min: admin`.
- Capability type `event`: view only, no commands, display type compatible only with itself.
- Event state keys: `{"event": "<name>", "seq": <int>}`; unified names `press`, `double_press`, `triple_press`, `long_press`, `long_release`; vendor actions passed through unchanged.
- Availability reasons: `no_response`, `left_network`, `battery_empty`, `coordinator_offline`, `bridge_offline`, `interview_failed`, or free text.
- Mass outage: ≥ 30 % of a plugin's devices (min. 5 devices) unavailable within 5 minutes → problem `mass_outage`; resolved when ≥ 90 % available again.
- MQTT broker: default listener `127.0.0.1:1883`; optional LAN listener; authentication always required; retained messages persisted in SQLite.
- Matter plugin opens no listening socket other than what Matter itself needs (operational UDP port, mDNS). No HTTP/WebSocket server.
- Zigbee level config `read_only | control | manage`; default `manage` for mode `builtin`, `control` for mode `external`.
- Zigbee settings restore config `restore_settings: auto | ask | off`, default `auto`.
- Zigbee2MQTT and matter.js versions: current stable, at least two weeks old, pinned exactly. Base images digest-pinned.
- Commit once per task (authorized), message in the repo's style (`feat(scope): …`, German or English as the surrounding history), ending with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. No push.

## Review Focus

1. **Zigbee2MQTT sends partial/unknown payloads** (device without `definition`, unsupported device, interview in progress, exposes with unknown types): the plugin must skip unknown exposes, still report the device (as `generic` if nothing maps), never crash. → test in Task 8 (`TestMapUnsupportedDevice`, `TestMapInterviewingDevice`).
2. **Broker or Zigbee2MQTT restarts while the plugin runs**: the plugin reconnects, re-reads retained `bridge/devices`, marks devices `bridge_offline` meanwhile and recovers without duplicates. → Task 8 (`TestReconnectAfterBrokerRestart`).
3. **Same button pressed twice quickly** (identical event names): two distinct updates with increasing `seq`, both reach the WebSocket and history. → Task 2 (`TestEventSameNameTwice`), Task 13 (`MultiPress twice`).
4. **Non-admin calls a management action or opens a plugin page directly by URL**: 403, nothing executed, nothing revealed. → Task 12 (`TestZigbeeActionsAdminOnly` in `internal/api`), Task 13/14 manifest tests.
5. **Renaming to a friendly_name that already exists or contains `/`, `#`, `+`** (MQTT topic characters): rejected with a clear error before anything is sent. → Task 10 (`TestRenameRejectsTopicChars`, `TestRenameDuplicate`).

---

## File Structure

| Path | Responsibility |
|---|---|
| `proto/plugin/v1/plugin.proto` | + `StateUpdate.availability_reason`, `Welcome.mqtt` (`MqttAccess`) |
| `internal/devices/captypes.go`, `state.go`, `types.go` | event type, reason storage, `DeviceEvent` |
| `internal/store/migrations/0016_tp2.sql` | reason column, mqtt tables |
| `internal/events/bus.go` | `KindDeviceEvent` |
| `internal/health/outage.go` | mass outage detection |
| `internal/mqtt/` | embedded broker (server, auth/ACL, retained store, accounts) |
| `internal/hardware/` | coordinator/Matter detection |
| `internal/plugins/manifest.go`, `launcher.go`, `session.go`; `internal/launcher/server.go`, `launcher_linux.go` | `runtime`, `needs`, `devices` |
| `internal/api/mqtt_handlers.go`, `hardware_handlers.go` | admin APIs |
| `web/src/routes/admin/hardware/`, `web/src/routes/admin/mqtt/` | admin pages |
| `pkg/pluginsdk/` | `TypeEvent`, `StateWithReason`, `Client.MQTT()` |
| `sdk/typescript/` | TS plugin SDK |
| `cmd/plugin-zigbee/`, `plugins/zigbee/` | Zigbee plugin + manifest, schema, i18n, ui |
| `cmd/fake-z2m/`, `internal/testkit/fakez2m/` | Zigbee2MQTT fake (tests + e2e) |
| `plugins-src/matter/` → built to `plugins/matter/` | Matter plugin |
| `cmd/plugin-hue/`, `plugins/hue/` | Hue plugin |
| `deploy/Dockerfile`, `deploy/install.sh`, `THIRD_PARTY.md`, `docs/betrieb.md`, `README.md`, `Makefile` | image, installer, docs |
| `web/e2e/` | Playwright cases |

---

### Task 1: Availability reason and MQTT access in the protocol

**Files:**
- Modify: `proto/plugin/v1/plugin.proto`, regenerate `internal/pluginpb/*` (`make proto`)
- Create: `internal/store/migrations/0016_tp2.sql` (only the reason column in this task; later tasks append their own migrations `0017_…`, `0018_…`)
- Modify: `internal/devices/state.go`, `internal/devices/types.go`, `internal/plugins/session.go`, `pkg/pluginsdk/sdk.go`, `pkg/pluginsdk/doc.go`, `internal/api` state JSON (wherever `CapState` is serialized), `web/src/lib/devices.ts`
- Test: `internal/devices/state_test.go`, `pkg/pluginsdk/sdk_test.go`, `internal/plugins` session test

**Interfaces:**
- Produces:
  - proto: `StateUpdate { … string availability_reason = 5; }`; `message MqttAccess { string url = 1; string username = 2; string password = 3; }`; `Welcome { … MqttAccess mqtt = 3; }` (unset when the plugin has no `needs: [mqtt]`).
  - `devices.CapState.AvailabilityReason string` (JSON `availability_reason`, omitted when empty).
  - `func (r *Registry) ApplyStateFromPlugin(ctx, pluginID, extCapID string, avail Availability, reason string, reported json.RawMessage, at time.Time) error` (new `reason` parameter; reason is cleared when avail is `available`; stored in `capability_state.availability_reason TEXT`).
  - Go SDK: `func (c *Client) StateWithReason(extCapID string, avail Availability, reason string, reported any) error`; `func (c *Client) MQTT() (url, username, password string, ok bool)`; constants `ReasonNoResponse = "no_response"`, `ReasonLeftNetwork = "left_network"`, `ReasonBatteryEmpty = "battery_empty"`, `ReasonCoordinatorOffline = "coordinator_offline"`, `ReasonBridgeOffline = "bridge_offline"`, `ReasonInterviewFailed = "interview_failed"`.

- [ ] **Step 1: Write failing tests**
  - `TestApplyStateStoresReason`: unavailable + `"no_response"` → `State().AvailabilityReason == "no_response"`; then available with no reason → reason `""`.
  - `TestApplyStateReasonKeepsValue`: unavailable with reason and nil reported keeps the last reported value.
  - `TestSDKStateWithReason` (pluginsdk, against the existing fake core in `sdk_test.go`): the received `StateUpdate.AvailabilityReason == "bridge_offline"`.
  - `TestSDKMQTTFromWelcome`: Welcome with `Mqtt{Url:"mqtt://127.0.0.1:1883",Username:"u",Password:"p"}` → `MQTT()` returns them and `ok == true`; without → `ok == false`.
- [ ] **Step 2: Run** `go test ./internal/devices/ ./pkg/pluginsdk/ ./internal/plugins/` — expect FAIL (compile errors).
- [ ] **Step 3: Implement** proto change, `make proto`, migration `ALTER TABLE capability_state ADD COLUMN availability_reason TEXT;`, registry/session/SDK changes; update all callers of `ApplyStateFromPlugin` (pass `u.GetAvailabilityReason()` in `session.go`); document the reason values in `doc.go`; the frontend type gets `availability_reason?: string`.
- [ ] **Step 4: Run** `go test ./...` — PASS.
- [ ] **Step 5: Commit** `feat(plugins): Grund für Nichtverfügbarkeit und MQTT-Zugang im Protokoll`

### Task 2: Capability type `event`

**Files:**
- Modify: `internal/devices/captypes.go`, `internal/devices/state.go` (publish), `internal/events/bus.go`, `internal/devices/types.go`, `pkg/pluginsdk/sdk.go`, `pkg/pluginsdk/doc.go`, `internal/api/ws.go` (forward), `web/src/lib/components/DeviceCard.svelte` (or the control component that renders by type), i18n
- Test: `internal/devices/captypes_test.go`, `internal/devices/state_test.go`, `internal/api/ws_test.go`, a Vitest for the rendering helper

**Interfaces:**
- Produces:
  - `devices.CapEvent CapType = "event"`; `Commands(CapEvent) == nil`; display type `event` compatible only with `event`, and `event` cannot be chosen for any other type.
  - `events.KindDeviceEvent = "device_event"`; payload `devices.DeviceEvent{CapabilityID, DeviceID, Event string; Seq int64; At time.Time}`. Published by `ApplyStateFromPlugin` for capabilities of type `event` when the reported JSON has an `event` string and a `seq` different from the previously stored `seq` (first report counts).
  - WebSocket message type `device_event` with `{capability_id, device_id, event, seq, at}`, filtered exactly like `state` messages (needs `view` on the capability).
  - Go SDK `TypeEvent = "event"`, constants `EventPress = "press"`, `EventDoublePress = "double_press"`, `EventTriplePress = "triple_press"`, `EventLongPress = "long_press"`, `EventLongRelease = "long_release"`; doc.go state-key table gains `event string, seq number — event`.
  - Frontend: `formatEvent(state, t): string` in `web/src/lib/devices.ts` → e.g. `"Zuletzt: Doppelt gedrückt, 10:31"`; unknown event names shown raw.

- [ ] **Step 1: Failing tests**
  - `TestEventTypeHasNoCommands`, `TestEventDisplayCompat` (setting display type `light` on an event cap → `ErrInvalid`; setting `event` on a switch → `ErrInvalid`).
  - `TestEventPublishesDeviceEvent`: report `{"event":"double_press","seq":1}` → one `KindDeviceEvent` with `Event=="double_press"`, `Seq==1`.
  - `TestEventSameNameTwice`: `seq` 1 then 2 with same name → two DeviceEvents; repeating `seq` 2 → no third event.
  - `TestWSDeviceEventFiltered`: user without view on the cap receives no `device_event`; user with view receives it.
  - Vitest `formatEvent` for `press`, `long_press`, unknown `rotate_left`.
- [ ] **Step 2: Run** — FAIL.
- [ ] **Step 3: Implement.** Previous seq: read `json_extract(reported,'$.seq')` before the update inside the existing transaction.
- [ ] **Step 4: Run** `go test ./... && (cd web && npm test)` — PASS.
- [ ] **Step 5: Commit** `feat(devices): Fähigkeitstyp Ereignis für Tasten`

### Task 3: Health – reasons and mass outage

**Files:**
- Create: `internal/health/outage.go`, `internal/health/outage_test.go`
- Modify: `internal/health/devices.go` (reason into `Detail["reason"]` of `unavailable` problems), `internal/health/service.go` (wire detector, publish), `internal/health/platform.go` (kind constant), `web/src/lib/admin/health.ts` + i18n (texts for reasons and `mass_outage`)

**Interfaces:**
- Consumes: `CapState.AvailabilityReason` (Task 1), `events.KindState`.
- Produces:
  - `health.KindMassOutage = "mass_outage"` (platform problem, severity problem, `PluginID` set, `Detail{"unavailable": n, "total": m}`).
  - `type OutageDetector struct` with `func NewOutageDetector(now func() time.Time) *OutageDetector`, `func (d *OutageDetector) Observe(pluginID, deviceID string, available bool, at time.Time)`, `func (d *OutageDetector) SetTotals(totals map[string]int)` (devices per plugin), `func (d *OutageDetector) Problems() []Problem`. Window 5 min, threshold 30 %, min 5 devices, resolve at ≥ 90 % available.
  - Bus: when a mass outage opens, `events.KindHealth` with payload `health.MassOutage{PluginID string; Unavailable, Total int}`.

- [ ] **Step 1: Failing tests** (`outage_test.go`, injected clock):
  - `TestMassOutageOpens`: 12 devices, 10 become unavailable within 3 min → one problem, `Detail["unavailable"]==10`.
  - `TestMassOutageNeedsMinimumDevices`: 4 devices, all unavailable → none.
  - `TestMassOutageSpreadOverTime`: 10 of 12 unavailable but spread over 20 min → none.
  - `TestMassOutageResolves`: after 11 of 12 available again → no problem.
  - `TestUnavailableProblemCarriesReason` (devices_test.go): `Detail["reason"]=="no_response"`.
- [ ] **Step 2: Run** `go test ./internal/health/` — FAIL.
- [ ] **Step 3: Implement**; device→plugin and totals come from the registry queries the service already uses.
- [ ] **Step 4: Run** `go test ./internal/health/ && (cd web && npm test)` — PASS.
- [ ] **Step 5: Commit** `feat(health): Grund der Nichtverfügbarkeit und Massenausfall`

### Task 4: Embedded MQTT broker

**Files:**
- Create: `internal/mqtt/broker.go`, `internal/mqtt/auth.go`, `internal/mqtt/retained.go`, `internal/mqtt/accounts.go`, tests alongside; migration `internal/store/migrations/0017_mqtt.sql`
- Create: `internal/api/mqtt_handlers.go` (+ test), `web/src/routes/admin/mqtt/+page.svelte`, sections entry, i18n
- Modify: `internal/app/app.go` (start/stop broker), `internal/settings` (keys), `internal/health` (ProblemSource), `internal/health/metrics.go`

**Interfaces:**
- Produces:
  - Settings: `mqtt.enabled` (bool, default true), `mqtt.lan_enabled` (bool, default false), `mqtt.lan_port` (int, default 1883). Local listener fixed `127.0.0.1:1883`, overridable by env `SMARTHOME_MQTT_LISTEN` (tests use `127.0.0.1:0`).
  - `func New(db *store.DB, opts Options) (*Broker, error)`; `Options{LocalAddr string; LANAddr string /* "" = off */; Logger *slog.Logger}`; `func (b *Broker) Start(ctx context.Context) error`; `func (b *Broker) Close() error`; `func (b *Broker) LocalURL() string` (e.g. `mqtt://127.0.0.1:1883`); `func (b *Broker) Connections() int`.
  - Session accounts: `func (b *Broker) IssueSessionAccount(pluginID string, topicPrefixes []string) (username, password string, revoke func())`. Username `plugin-<id>-<random8>`, password 32 random bytes base64url; read/write allowed only on `<prefix>/#` and `<prefix>` for each prefix, read on `$SYS/#`.
  - External accounts (table `mqtt_accounts(id TEXT PK, username TEXT UNIQUE, password_hash TEXT, acl_json TEXT, created_at TEXT)`), passwords hashed with the same hasher the identity package uses for user passwords. ACL JSON: `[{"pattern":"zigbee2mqtt/#","read":true,"write":false}]`. `func (b *Broker) Accounts(ctx) ([]Account, error)` sorted by username; `CreateAccount(ctx, username, password string, acl []ACLRule) (Account, error)`; `UpdateAccount(ctx, id string, password *string, acl []ACLRule) error`; `DeleteAccount(ctx, id string) error`.
  - Retained messages table `mqtt_retained(topic TEXT PK, payload BLOB, qos INTEGER, updated_at TEXT)`, loaded on start.
  - Admin API: `GET/POST /api/v1/admin/mqtt/accounts`, `PATCH/DELETE /api/v1/admin/mqtt/accounts/{id}`, `GET /api/v1/admin/mqtt/status` → `{enabled, local_url, lan_enabled, lan_port, connections}`. All changes audited (`mqtt.account.create|update|delete`). Password never returned.
  - Health ProblemSource: `mqtt_broker_down` (problem) when enabled but not listening.
  - Metrics: `smarthome_mqtt_connections`, `smarthome_mqtt_messages_received_total`.

- [ ] **Step 1: Failing tests** (paho client against a broker on `127.0.0.1:0`):
  - `TestBrokerRejectsAnonymous`, `TestBrokerRejectsWrongPassword`.
  - `TestSessionAccountACL`: account with prefix `zigbee2mqtt` may publish/subscribe `zigbee2mqtt/x`, gets no message on `other/x` and its publish to `other/x` is dropped.
  - `TestSessionAccountRevoked`: after `revoke()` a new connect fails and the open connection is closed.
  - `TestExternalAccountACL`: read-only rule → subscribe works, publish dropped.
  - `TestRetainedSurvivesRestart`: publish retained, close, new broker on same DB → subscriber receives it.
  - `TestLANListenerOffByDefault`.
  - API: `TestMQTTAccountsAdminOnly` (non-admin 403), `TestMQTTAccountPasswordNeverReturned`, list sorted by username.
- [ ] **Step 2: Run** `go test ./internal/mqtt/ ./internal/api/` — FAIL.
- [ ] **Step 3: Implement** with `github.com/mochi-mqtt/server/v2` (auth via a custom hook implementing `OnConnectAuthenticate` and `OnACLCheck`; retained via a custom storage hook writing to SQLite). Admin page: account list (sorted by username), create form, delete with the existing confirm dialog, status box.
- [ ] **Step 4: Run** `go test ./... && (cd web && npm test && npm run check)` — PASS.
- [ ] **Step 5: Commit** `feat(mqtt): eingebetteter MQTT-Broker mit Konten und ACL`

### Task 5: Manifest `runtime`, `needs`, `devices`

**Files:**
- Modify: `internal/plugins/manifest.go` (+ test), `internal/plugins/launcher.go`, `internal/plugins/session.go`, `internal/plugins/host.go`, `internal/launcher/server.go`, `internal/launcher/launcher_linux.go`, `internal/launcher/trust.go` if needed, `cmd/smarthome` wiring of `Resolve`, `pkg/pluginsdk/doc.go`

**Interfaces:**
- Consumes: `Broker.IssueSessionAccount` (Task 4), `Welcome.mqtt` (Task 1).
- Produces:
  - Manifest fields: `Runtime string yaml:"runtime"` (`""` or `"node"`; anything else invalid), `Needs []string yaml:"needs"` (only `"mqtt"` valid), `Devices []string yaml:"devices"` (only `"serial"` valid; only allowed with `builtin: true`), `MQTTTopics []string yaml:"mqtt_topics"` (default topic prefixes; the config key `base_topic` overrides the first one at session time if present in the plugin config).
  - `launcher.Target{Exe string; Args []string; ExtraGroups []uint32}`; `Config.Resolve func(id string) (Target, error)`. For `runtime: node`: `Exe` = absolute node path (env `SMARTHOME_NODE`, else `exec.LookPath("node")`, must be root-owned when isolation is on), `Args = [<trusted script path>]`. For `devices: [serial]`: ExtraGroups = GIDs of the targets of `/dev/serial/by-id/*` plus the `dialout` group if it exists.
  - `plugins.LaunchSpec` gains `Args []string` (ExecLauncher passes them).
  - Session: when the manifest has `needs: [mqtt]` and the broker runs, the Welcome carries `MqttAccess{Url: broker.LocalURL(), Username, Password}`; revoke on session end. If the broker is disabled, Welcome has no mqtt and the plugin log shows why.

- [ ] **Step 1: Failing tests**
  - `TestManifestRuntimeNode`, `TestManifestRejectsUnknownRuntime`, `TestManifestRejectsUnknownNeeds`, `TestManifestDevicesRequiresBuiltin`.
  - `TestResolveNodeTarget` (temp dir with fake node executable via `SMARTHOME_NODE`).
  - `TestSessionWelcomeCarriesMQTT` (host test with a broker on port 0; plugin manifest with `needs: [mqtt]` gets credentials that can connect; after session end they cannot).
  - Linux-only (`launcher_linux_test.go`, runs in `make test-linux`): `TestSpawnExtraGroups` — spawned process's `/proc/self/status` `Groups:` contains the given GID.
- [ ] **Step 2: Run** — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./... && make test-linux` — PASS.
- [ ] **Step 5: Commit** `feat(plugins): Manifest-Felder runtime, needs und devices`

### Task 6: Hardware detection

**Files:**
- Create: `internal/hardware/detect.go`, `internal/hardware/known.go` (VID/PID table), `internal/hardware/matter.go`, tests; `internal/api/hardware_handlers.go` (+ test); `web/src/routes/admin/hardware/+page.svelte`, sections entry, i18n

**Interfaces:**
- Produces:
  - `type Coordinator struct{ Path, Adapter, Name, Kind string }` (`Kind`: `serial` | `network`; `Adapter`: `zstack` | `ember` | `deconz` | `zigate` | `""` for unknown; `Path` e.g. `/dev/serial/by-id/usb-…` or `tcp://192.168.1.5:6638`).
  - `type MatterCheck struct{ IPv6, Multicast, ThreadRoute bool; BorderRouters []string; Notes []string }`.
  - `type Report struct{ Coordinators []Coordinator; Matter MatterCheck; CheckedAt time.Time }`.
  - `type Detector struct` with `func NewDetector(opts DetectorOptions) *Detector` (`DetectorOptions{SerialDir string /* default /dev/serial/by-id */; SysfsRoot string /* default /sys */; Browse func(ctx, service string) ([]string, error) /* mDNS; nil = real */; Interfaces func() ([]net.Interface, error)}`), `func (d *Detector) Run(ctx context.Context) Report`, `func (d *Detector) Last() Report`; background refresh every 60 s started by the app.
  - Known table (`known.go`): `10c4:ea60` + name containing "Sonoff" → `zstack`; `10c4:ea60` + "SkyConnect" or "ZBT-1" → `ember`; `1a86:55d4` → `ember`; `1cf1:0030` → `deconz`; `0403:6015` + "ZiGate" → `zigate`. mDNS services `_slzb-06._tcp`, `_zig_star_gw._tcp`, `_tubeszb._tcp` → network coordinator `tcp://<ip>:6638`. Border routers: `_meshcop._udp`.
  - API: `GET /api/v1/admin/hardware` → Report (coordinators sorted by path); `POST /api/v1/admin/hardware/refresh`; `POST /api/v1/admin/hardware/activate-zigbee {path, adapter}` → writes the zigbee plugin config (`mode: builtin`, `serial_port`, `adapter`, keeping other keys) and enables the plugin; audited `hardware.activate_zigbee`.
  - Page: Zigbee box (found coordinators with "Zigbee aktivieren" button, or the "kein Koordinator" hint mentioning `devices:` in compose and "vorhandenes Zigbee2MQTT nutzen" linking to the zigbee plugin config), Matter box (one line per check with plain-text explanation), refresh button.

- [ ] **Step 1: Failing tests** (fake sysfs tree and serial dir in `t.TempDir()`):
  - `TestDetectSonoffP`: symlink `usb-ITead_Sonoff_Zigbee_3.0_USB_Dongle_Plus_…-if00-port0` → ttyUSB0, sysfs idVendor `10c4` idProduct `ea60` → `Adapter=="zstack"`.
  - `TestDetectUnknownSerial`: unknown VID/PID → listed, `Adapter==""`.
  - `TestDetectNetworkCoordinator`: Browse stub returns `192.168.1.5` for `_slzb-06._tcp` → `tcp://192.168.1.5:6638`.
  - `TestMatterCheckNoIPv6`: interfaces without IPv6 → `IPv6==false` and a note.
  - API: `TestActivateZigbeeWritesConfig`, `TestHardwareAdminOnly`.
- [ ] **Step 2: Run** — FAIL.
- [ ] **Step 3: Implement** (pure-Go mDNS library of your choice; behind the `Browse` seam).
- [ ] **Step 4: Run** `go test ./... && (cd web && npm test && npm run check)` — PASS.
- [ ] **Step 5: Commit** `feat(hardware): Erkennung von Zigbee-Koordinatoren und Matter-Voraussetzungen`

### Task 7: TypeScript plugin SDK

**Files:**
- Create: `sdk/typescript/{package.json,tsconfig.json,README.md,src/index.ts,src/client.ts,src/run.ts,src/types.ts,src/gen/…}`, `sdk/typescript/test/*.test.ts`, `buf.gen.ts.yaml` (or a second plugin entry in the existing buf config), `cmd/sdk-testcore/main.go` (minimal Go core for the integration test, reusing `internal/plugins` session code or the fake core from `pkg/pluginsdk/sdk_test.go` moved into `internal/testkit/fakecore`)
- Modify: `Makefile` (`sdk-ts`, `sdk-ts-test`)

**Interfaces:**
- Consumes: proto incl. Task 1 fields; event constants (Task 2).
- Produces (package `@smarthome/plugin-sdk`, ESM, Node ≥ 20):
  - `export function run(id: string, handler: Handler): void`
  - `export interface Handler { start(ctx: Context, client: Client, config: unknown): Promise<void>; command(ctx: Context, extCapId: string, name: string, args: Record<string, unknown>): Promise<void>; action(ctx: Context, action: string, payload: unknown): Promise<unknown>; snapshot?(ctx: Context, extCapId: string): Promise<{ image: Uint8Array; contentType: string }>; configChanged(ctx: Context, config: unknown): Promise<void>; }`
  - `export class Client { upsertDevice(d: Device): Promise<void>; removeDevice(extId: string): Promise<void>; state(extCapId: string, avail: Availability, reported?: object): Promise<void>; stateWithReason(extCapId: string, avail: Availability, reason: string, reported?: object): Promise<void>; ready(): Promise<void>; log(level: 'debug'|'info'|'warn'|'error', msg: string): void; get locale(): string; get dataDir(): string; }`
  - `export class PluginError extends Error { constructor(code: string, message: string) }`; `export const ErrUnavailable: PluginError` (code `unavailable`).
  - `Device`, `Capability`, `Identifier`, `Availability` (`'available'|'unavailable'|'unknown'`), type constants (`TypeSwitch` … `TypeEvent`), event and reason constants with the same string values as the Go SDK. `Context` carries an `AbortSignal`.
  - Same behaviour as Go: Hello → Welcome → `start` → Ready (unless `ready()` was called), 10 s answer budget per request is the core's, errors mapped to `error_code`, SIGTERM/Shutdown → clean exit.
- [ ] **Step 1: Failing tests** (Vitest; integration spawns `go run ./cmd/sdk-testcore` with a temp socket):
  - `hello and ready`: core sees Hello with `plugin_id`, then Ready after `start` resolves.
  - `upsert and state`: device with one switch cap arrives; `stateWithReason` arrives with reason.
  - `command error code`: handler throws `new PluginError('busy','x')` → CommandResult `error_code=='busy'`; throws `ErrUnavailable` → `unavailable`.
  - `action payload roundtrip`.
  - `shutdown exits`.
- [ ] **Step 2: Run** `make sdk-ts-test` — FAIL.
- [ ] **Step 3: Implement** (ts-proto with `outputServices=grpc-js`, `@grpc/grpc-js` dialing `unix:<socket>`).
- [ ] **Step 4: Run** `make sdk-ts-test` — PASS.
- [ ] **Step 5: Commit** `feat(sdk): TypeScript-Plugin-SDK`

### Task 8: Zigbee plugin – devices, states, commands (both modes' MQTT side)

**Files:**
- Create: `cmd/plugin-zigbee/{main.go,config.go,mqtt.go,mapping.go,events.go,commands.go}` + tests; `cmd/plugin-zigbee/testdata/*.json` (real Zigbee2MQTT 2.x `bridge/devices` definitions for: Aqara H1 double rocker no-neutral `WXKG17LM`/`QBKG…`, Aqara H2 `lumi.switch.agl009`, Aqara FP300, Aqara temperature/humidity `WSDCGQ11LM`, Aqara door `MCCGQ11LM`, Aqara E1 thermostat `SRTS-A01`, IKEA INSPELNING plug, IKEA BILRESA scroll wheel, a Hue color bulb, an unsupported device, a device still interviewing); `internal/testkit/fakez2m/fakez2m.go` (+ test); `cmd/fake-z2m/main.go`; `plugins/zigbee/{plugin.yaml,schema.json,i18n/de.json,i18n/en.json}`; `Makefile` build line

**Interfaces:**
- Consumes: SDK `StateWithReason`, `MQTT()`, `TypeEvent`, event/reason constants; manifest `needs: [mqtt]`, `mqtt_topics: [zigbee2mqtt]`.
- Produces:
  - Config (schema.json): `mode` (`builtin`|`external`, default `builtin`), `level` (`read_only`|`control`|`manage`, default per Global Constraints), `base_topic` (default `zigbee2mqtt`), external: `mqtt_url`, `mqtt_username`, `mqtt_password` (`format: password`); builtin: `serial_port`, `adapter`, `channel` (default 11), `restore_settings` (default `auto`).
  - `func mapDevice(d z2mDevice) (pluginsdk.Device, []binding)` — `binding` links each capability external ID (`<ieee>/<property>` or `<ieee>/action` / `<ieee>/action_<button>`) to the Z2M property for state and commands.
  - Event mapping `func mapAction(action string) (capSuffix, event string)`: `single`→`press`, `double`→`double_press`, `triple`→`triple_press`, `hold`/`long`→`long_press`, `release`→`long_release`; `<button>_single` etc. → suffix `<button>`; anything else passed through with suffix `""`. Seq per capability, in memory, starting at the time of the plugin start in Unix ms to stay monotonic across restarts.
  - `battery` and `linkquality` added to the reported state of every capability of the device and as own `sensor` caps.
  - Availability: `<base>/<name>/availability` `{"state":"offline"}` → unavailable `no_response`; `bridge/state` offline or MQTT disconnect → all `bridge_offline`; `bridge/event` `device_leave` → `left_network`; interview failed → `interview_failed`.
  - Commands: light/switch/lock/cover/climate/fan per SDK state keys → `<base>/<name>/set` payloads (`{"state":"ON"}`, `{"brightness": round(v*2.54)}`, `{"color_temp": round(1e6/kelvin)}`, `{"color":{"hex":"#rrggbb"}}`, `{"state":"LOCK"}`, `{"position":v}`, `{"system_mode":…}`, `{"occupied_heating_setpoint":v}` or `current_heating_setpoint` per expose). `read_only` → every command fails `read_only`.
  - Fake: `fakez2m.New(brokerURL, user, pass, base string, fixtures ...[]byte) *Fake` with `Start(ctx)`, `Stop()`, `SetAvailability(name string, online bool)`, `Press(name, action string)`, `Report(name string, state map[string]any)`, `Requests() []Request` (recorded `bridge/request/*` and `/set` messages), `FailNext(topicSuffix string, err string)`, `Delay(topicSuffix string, d time.Duration)`; it answers `bridge/request/*` like Zigbee2MQTT 2.x (`{"data":…,"status":"ok"|"error","error":…,"transaction":…}`) and echoes `/set` as state. `cmd/fake-z2m` wraps it with flags `-url -user -pass -base -fixtures dir`.
- [ ] **Step 1: Failing tests**
  - `TestMapH1DoubleRocker`: two switch caps (`state_left`, `state_right`), event caps `action_left`/`action_right` with `events` attribute containing `press`, `double_press`.
  - `TestMapFP300`, `TestMapE1Thermostat` (climate with target temperature), `TestMapColorBulb` (light with brightness/color_temp/color), `TestMapINSPELNING` (switch + power/energy sensors).
  - `TestMapUnsupportedDevice` → device reported with a `generic` cap, no panic; `TestMapInterviewingDevice` → reported later when definition arrives, no duplicate.
  - `TestActionDoubleBecomesDoublePress`, `TestActionSameTwiceIncrementsSeq`.
  - `TestAvailabilityReasons` (offline → `no_response`, bridge offline → `bridge_offline`).
  - `TestCommandPayloads` table for every command above; `TestReadOnlyRejectsCommands`.
  - `TestReconnectAfterBrokerRestart` (fake + embedded broker restarted on the same port → devices back available, still one device each).
  - Device identity: `TestDeviceHasIEEEIdentifier` (kind `ieee`, value normalized like the core does).
- [ ] **Step 2: Run** `go test ./cmd/plugin-zigbee/ ./internal/testkit/fakez2m/` — FAIL.
- [ ] **Step 3: Implement** with `github.com/eclipse/paho.golang` (autopaho). External mode uses config credentials, builtin uses `MQTT()`.
- [ ] **Step 4: Run** `go test ./...` — PASS.
- [ ] **Step 5: Commit** `feat(zigbee): Zigbee-Plugin mit Geräten, Zuständen und Befehlen`

### Task 9: Zigbee builtin mode – Zigbee2MQTT as child process

**Files:**
- Create: `cmd/plugin-zigbee/z2mprocess.go`, `cmd/plugin-zigbee/z2mconfig.go` + tests
- Modify: `plugins/zigbee/plugin.yaml` (`devices: [serial]`), `deploy/Dockerfile` (Node 22 runtime + Zigbee2MQTT under `/opt/zigbee2mqtt`), `THIRD_PARTY.md` (create), `docs/betrieb.md`

**Interfaces:**
- Produces:
  - `func writeZ2MConfig(dataDir string, c config, mqttURL, user, pass string) (path string, err error)` writes `<data>/z2m/configuration.yaml` with: `mqtt.server`, `mqtt.user`, `mqtt.password`, `mqtt.base_topic`, `serial.port` (`serial_port`), `serial.adapter`, `advanced.channel`, `advanced.network_key` (16 random bytes generated once, stored in `<data>/z2m/secret.yaml` and referenced as `!secret.yaml network_key`), `advanced.pan_id: GENERATE`, `advanced.ext_pan_id: GENERATE`, `availability.enabled: true`, `frontend.enabled: false`, `homeassistant.enabled: false`, `advanced.log_output: [console]`. Existing network key is kept on rewrite.
  - `type z2mProcess struct` with `func startZ2M(ctx context.Context, dir string, logf func(level, msg string)) *z2mProcess` — runs `node <Z2M_DIR>/index.js` with `ZIGBEE2MQTT_DATA=<data>/z2m`, `Z2M_DIR` = env `SMARTHOME_Z2M_DIR` or `/opt/zigbee2mqtt`; restarts with backoff 1 s … 5 min; stdout/stderr lines → plugin log; stopped with the plugin context. Missing Z2M dir → plugin log error `"Zigbee2MQTT nicht gefunden: <dir>"` and all devices `coordinator_offline`.
- [ ] **Step 1: Failing tests**
  - `TestZ2MConfigContents` (yaml parsed back; frontend off, availability on, credentials set).
  - `TestZ2MConfigKeepsNetworkKey` (two writes → same key).
  - `TestZ2MProcessRestarts` using a fake "node" script via `SMARTHOME_NODE`/`SMARTHOME_Z2M_DIR` that exits immediately → started ≥ 2 times within the test window (backoff injectable).
  - `TestZ2MMissingDir` → error logged, no panic.
- [ ] **Step 2: Run** — FAIL.
- [ ] **Step 3: Implement**; Dockerfile: copy Node 22 from a digest-pinned `node:22-bookworm-slim`, `npm ci --omit=dev` Zigbee2MQTT at a pinned version into `/opt/zigbee2mqtt` (multi-arch), root-owned; `THIRD_PARTY.md` lists Zigbee2MQTT (GPL-3.0, source URL and version) and matter.js (Apache-2.0).
- [ ] **Step 4: Run** `go test ./... && docker buildx build -f deploy/Dockerfile --load -t smarthome:tp2 .` and `docker run --rm --entrypoint node smarthome:tp2 /opt/zigbee2mqtt/index.js --version` (or `cat /opt/zigbee2mqtt/package.json`) — PASS / prints version.
- [ ] **Step 5: Commit** `feat(zigbee): Zigbee2MQTT als mitgelieferter Kindprozess`

### Task 10: Zigbee management actions, OTA, network map

**Files:**
- Create: `cmd/plugin-zigbee/{actions.go,ota.go,networkmap.go,hints.go,requests.go}` + tests
- Modify: `plugins/zigbee/plugin.yaml` (actions), `internal/testkit/fakez2m` (responses for every request used)

**Interfaces:**
- Produces (all actions `min: admin`; all except the read-only ones fail with `level_too_low` unless `level == manage`):
  - `requests.go`: `func (p *plugin) request(ctx context.Context, topic string, payload any, timeout time.Duration) (json.RawMessage, error)` with a `transaction` ID; Z2M `status:error` → `*pluginsdk.Error{Code:"z2m_error", Message:<error>}`; timeout → code `timeout`.
  - Actions and payloads:
    - `list_devices {}` → `[{ieee, name, model, vendor, type, power_source, linkquality, battery, last_seen, ota, interview}]` sorted by name (read-only, allowed at any level).
    - `coordinator {}` → `{type, ieee, firmware, channel, pan_id}` (read-only).
    - `permit_join {seconds, via_ieee?}` (1–254, default 120); `stop_join {}`; `pairing_status {}` → `{open, remaining, joined: [{ieee, name, stage: "joined"|"interviewing"|"done"|"failed", known: bool, model?}]}` (stages from `bridge/event`; `known` = IEEE has a settings backup, Task 11).
    - `rename {ieee, name}` — rejects empty names, names with `/ # +`, leading/trailing spaces, and names already used by another device (`invalid_name`, `name_taken`) before sending; external mode response includes `{"warning":"ha_affected"}`.
    - `remove {ieee, force?}`, `reconfigure {ieee}`, `interview {ieee}`.
    - `get_settings {ieee}` → `{fields: [{property, type, label, unit?, min?, max?, step?, values?, value}]}` from exposes with `category: config` and access write; `set_settings {ieee, values: {property: value}}`.
    - `ota_check {ieee}`, `ota_update {ieee}`, `ota_status {ieee?}` → per device `{state: not_supported|up_to_date|available|updating|failed|unknown, version?, progress?, reason?, at?}`. `not_supported` when the definition reports no OTA support; check timeout → `failed` with `reason: "no_response"`; failed stays until the next successful check. State persisted in `<data>/ota.json`.
    - `network_map {}` → `{nodes:[{ieee,name,type: Coordinator|Router|EndDevice, linkquality?}], links:[{source,target,linkquality,relationship}], hints:[{kind, ieee?, params}]}`; Z2M request `bridge/request/networkmap` with `{"type":"raw","routes":false}`, timeout 120 s.
    - `coordinator_backup {}` → `{filename, base64}`.
  - `hints.go`: `func meshHints(m networkMap) []hint` — `few_routers` (routers < 3 and devices > 10), `weak_link` (end device link LQI < 30, params parent), `coordinator_overloaded` (> 20 direct children), `missing_from_map` (known device without link). Sorted by kind then name.
- [ ] **Step 1: Failing tests** (against fakez2m):
  - `TestRenameRejectsTopicChars`, `TestRenameDuplicate`, `TestRenameExternalWarns`.
  - `TestManageActionsNeedManageLevel` (`control` → `level_too_low`, nothing sent to fake).
  - `TestPairingStatusStages` (fake emits `device_joined`, `device_interview started`, `successful`).
  - `TestOTANotSupported`, `TestOTATimeoutStaysFailed` (fake delays response > timeout; status `failed`/`no_response` survives plugin restart via `ota.json`), `TestOTAAvailable`.
  - `TestMeshHintsFewRouters` (fixture: 1 router, 14 end devices), `TestMeshHintsWeakLink`, `TestMeshHintsOverloaded`.
  - `TestSettingsFieldsFromExposes` (FP300 fixture: config exposes appear, non-config do not).
- [ ] **Step 2: Run** — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./...` — PASS.
- [ ] **Step 5: Commit** `feat(zigbee): Verwaltung, ehrliche Firmware-Anzeige und Netzwerkkarte`

### Task 11: Zigbee settings backup and restore

**Files:**
- Create: `cmd/plugin-zigbee/settingsbackup.go` + test
- Modify: `cmd/plugin-zigbee/actions.go` (`settings_backups`, `restore_settings`), pairing flow hook

**Interfaces:**
- Consumes: `get_settings` field model (Task 10).
- Produces:
  - Storage `<data>/settings/<ieee>.json`: `{"ieee":…, "model":…, "history":[{"at":…, "values":{…}}]}`, max 10 entries, newest first; written atomically (temp + rename).
  - Snapshot after every successful `set_settings`, and daily (first run 10 min after start) for every device with config exposes when values changed.
  - On `device_joined` of a known IEEE followed by successful interview: `restore_settings` config `auto` → write the newest snapshot via `set_settings`; `ask` → mark `pending_restore` (visible in `pairing_status` and `settings_backups`); `off` → nothing. Result per property recorded: `{"restored":[…], "rejected":[{"property":…, "error":…}], "at":…}` in `<data>/settings/<ieee>.result.json`.
  - Actions: `settings_backups {ieee}` → history + last result + `pending_restore`; `restore_settings {ieee, at?}` (manual, `manage` level).
- [ ] **Step 1: Failing tests**
  - `TestSnapshotOnSetSettings`, `TestHistoryCappedAtTen`.
  - `TestAutoRestoreOnRejoin` (fake: leave + join + interview of same IEEE → `set` request with snapshot values; result file lists them).
  - `TestRestorePartialRejection` (fake fails one property → listed under rejected, others restored).
  - `TestAskModeMarksPending`, `TestOffModeDoesNothing`.
- [ ] **Step 2: Run** — FAIL. **Step 3: Implement.** **Step 4: Run** `go test ./...` — PASS.
- [ ] **Step 5: Commit** `feat(zigbee): Einstellungen sichern und nach Neukoppeln wiederherstellen`

### Task 12: Zigbee pages

**Files:**
- Create: `plugins/zigbee/ui/{zigbee-overview.js,zigbee-pairing.js,zigbee-device.js,zigbee-map.js,shared.js}`, pairing hint table `plugins/zigbee/ui/pairing-hints.js`
- Modify: `plugins/zigbee/plugin.yaml` (pages), `plugins/zigbee/i18n/*.json`, core device detail page `web/src/routes/admin/devices/[id]/+page.svelte` (link "In Zigbee verwalten" when a source plugin is `zigbee`, to `/p/zigbee/device?ieee=…`), `internal/api` test
- Test: `internal/api/plugins_zigbee_test.go` (manifest-driven access), Vitest for pure helpers in `shared.js` if extracted to an importable module, Playwright in Task 16

**Interfaces:**
- Consumes: actions of Tasks 10/11; `window.smarthome.pluginAction`, `window.smarthome.t` (see `plugins/simulator/ui/control.js` for the pattern); core admin API for areas (`GET /api/v1/admin/areas`) and device patch (`PATCH /api/v1/admin/devices/{id}`) from the pairing page (same-origin session).
- Produces pages (all `min: admin`): `overview` (`zigbee-overview-page`), `pair` (`zigbee-pairing-page`), `device` (`zigbee-device-page`, reads `ieee` from `location.search`), `map` (`zigbee-map-page`).
  - Overview: table sorted by name; sort switch name / signal / battery / last seen / firmware status; coordinator box; buttons "Gerät koppeln", "Netzwerkkarte"; firmware status badge with text, never only color.
  - Pairing: step 1 vendor select (Aqara, IKEA, Philips Hue, Sonoff, Tuya, Andere) with hint text from `pairing-hints.js` (texts in i18n); step 2 opens join for 120 s, countdown, polls `pairing_status` every 1 s, shows stages; "bekanntes Gerät – Einstellungen werden wiederhergestellt" for `known`; step 3 name (→ `rename`) and area (→ core device patch; the core device is found via `GET /api/v1/admin/devices` by identifier `ieee`) → done.
  - Device: settings form generated from `get_settings` fields (number with min/max/step, enum select, binary toggle), save → `set_settings`; firmware section from `ota_status` with check/update buttons and persistent failure reason; signal, battery, last seen; rename, reconfigure, remove (confirm), settings history with restore.
  - Map: SVG, simple force layout written in plain JS (no library), coordinator centered, edges labelled with LQI, colour + dashed style for weak links (not colour alone); hints list beside it.
  - Pages show an explanatory notice instead of buttons when `level != manage`.
- [ ] **Step 1: Failing tests**
  - `TestZigbeeActionsAdminOnly`: with the real `plugins/zigbee/plugin.yaml`, a user with `control` on a zigbee device gets 403 on `POST /api/v1/plugins/zigbee/actions/rename` and on the page assets listing; admin passes.
  - `TestZigbeeManifestPagesValid` (manifest test: four pages, scripts exist, all `min: admin`).
- [ ] **Step 2: Run** — FAIL. **Step 3: Implement.** **Step 4: Run** `go test ./... && (cd web && npm test && npm run check)` — PASS.
- [ ] **Step 5: Commit** `feat(zigbee): Oberfläche für Übersicht, Kopplung, Gerät und Netzwerkkarte`

### Task 13: Matter plugin

**Files:**
- Create: `plugins-src/matter/{package.json,tsconfig.json,src/main.ts,src/controller.ts,src/mapping.ts,src/events.ts,src/actions.ts,src/storage.ts}`, tests `plugins-src/matter/test/*.test.ts`, `plugins-src/matter/test/virtual-devices.ts`; `plugins/matter/{plugin.yaml,schema.json,i18n/de.json,i18n/en.json,ui/matter-page.js}`; `deploy/test-matter.Dockerfile` (or compose service) for the integration run
- Modify: `Makefile` (`matter`: builds to `plugins/matter/dist/main.js`; `test-matter`: integration in Docker with host-independent networking), `deploy/Dockerfile` (build stage for the plugin, copy into the plugin tree with the launcher's ownership rules)

**Interfaces:**
- Consumes: TS SDK (Task 7), event and reason constants, manifest `runtime: node`, `executable: dist/main.js`.
- Produces:
  - Storage: matter.js storage under `<dataDir>/matter`; nothing else written outside the data dir.
  - Actions (`min: admin`): `commission {code}` (11/21-digit manual code or `MT:` QR payload; on-network) → `{node_id, name}`; `decommission {node_id}` (removes only our fabric); `open_commissioning_window {node_id}` → `{manual_code, qr_code, expires_at}`; `list_nodes {}` → `[{node_id, name, vendor, product, serial, reachable, fabrics:[{label, vendor_id}]}]` sorted by name; `interview {node_id}`; `takeover_candidates {}` — returns nothing by itself (the page computes candidates, see below).
  - Mapping (`mapping.ts`): per endpoint and device type, clusters → capabilities as in spec §8; external capability ID `<nodeId>/<endpoint>/<kind>`; device external ID `<nodeId>`; identifiers `serial` (if present) and `matter` = `<vendorId>:<productId>:<uniqueId or serial>`.
  - Events (`events.ts`): Switch cluster `InitialPress`, `LongPress`, `LongRelease`, `MultiPressComplete(totalNumberOfPressesCounted)` → `press` | `double_press` | `triple_press` (count ≥ 3 → `triple_press`, count 1 → `press`), `long_press`, `long_release`; when the device supports MultiPress, a lone `InitialPress` is not reported (the following `MultiPressComplete` is). `seq` = Matter event number. On resubscribe, request events from `lastEventNumber + 1` so missed presses are delivered.
  - Availability: subscription lost → unavailable `no_response`; reconnects automatically.
  - Page `matter` (`matter-page`, `min: admin`): node list (sorted by name), "Gerät hinzufügen" with code field (also accepts a pasted QR text), per node share/remove; takeover assistant: loads `GET /api/v1/admin/devices`, lists devices sourced from `hass` that have an identifier `serial` matching no node's serial and whose model/vendor indicates Matter (HA identifier kind `matter` mapped by the HA bridge) – with the instruction text (HA: Gerät → Teilen → Code hier eingeben).
- [ ] **Step 1: Failing tests**
  - Unit (Vitest): `mapping` for OnOffLight with Level+Color, DoorLock (type `lock`), contact sensor, temperature sensor, generic switch with 2 endpoints (two event caps); `events`: `MultiPressComplete(2)` → `double_press`; `InitialPress` followed by `MultiPressComplete(1)` → exactly one `press`; `MultiPress twice` (two `MultiPressComplete(2)`) → two events, increasing `seq`.
  - Integration (`make test-matter`, Docker): virtual matter.js devices (OnOffLight, DoorLock, GenericSwitch with MultiPress, TemperatureSensor) commissioned by code through the `commission` action of the real plugin under a Go test core; command `turn_on` changes the virtual light; `lock` changes the lock; a simulated double press arrives as `double_press`; after the virtual switch is restarted mid-sequence, presses during the gap arrive after reconnect; `decommission` removes only our fabric.
  - `TestNoListeningSocketsExceptMatter`: after start, the plugin process's listening TCP sockets set is empty and UDP sockets are only the Matter operational port and 5353.
- [ ] **Step 2: Run** `cd plugins-src/matter && npm test` and `make test-matter` — FAIL.
- [ ] **Step 3: Implement** with matter.js (`@matter/main` controller API).
- [ ] **Step 4: Run** both — PASS.
- [ ] **Step 5: Commit** `feat(matter): Matter-Plugin mit Kopplung, Übernahme und zuverlässigen Tasten`

### Task 14: Hue plugin

**Files:**
- Create: `cmd/plugin-hue/{main.go,bridge.go,eventstream.go,mapping.go,pairing.go}` + tests and `testdata/` (recorded CLIP v2 responses: `/clip/v2/resource/device`, `light`, `motion`, `temperature`, `light_level`, `button`, `device_power`, `zigbee_connectivity`, `room`, `scene`, plus an eventstream capture); `plugins/hue/{plugin.yaml,schema.json,i18n/*,ui/hue-page.js}`; Makefile and Dockerfile build lines

**Interfaces:**
- Produces:
  - Config: `bridge_host` (optional; empty = mDNS discovery `_hue._tcp`). App key stored in `<data>/hue.json` `{"bridge_id","host","app_key"}` (0600).
  - TLS: accept the bridge certificate only if its subject CN equals the bridge ID (lowercase), learnt at pairing (`/api/0/config` → `bridgeid`) and stored; mismatch → connection refused, plugin log error.
  - Actions (`min: admin`): `discover {}` → `[{id, host}]` sorted by host; `pair {host}` → polls `POST /api` with `{"devicetype":"smarthome#plugin","generateclientkey":true}` for up to 30 s, error `link_button_not_pressed` on timeout; `status {}` → `{paired, bridge_id, host, connected}`; `unpair {}`.
  - Mapping: device external ID = Hue device id; light → `light` (brightness 0–100, `color_temp` from mirek, `color` hex from xy+brightness), plug (archetype `plug`) → `switch`, motion → `binary_sensor` (`on`), temperature/light_level → `sensor`, button → `event` per button (`initial_press` not reported, `short_release`→`press`, `long_press`→`long_press`, `repeat` ignored, `long_release`→`long_release`), device_power → battery in state + `sensor`; scenes → one `select` per room (`option` = scene name, sorted by name). `suggested_area` = room name. Identifiers: `ieee` from `zigbee_connectivity.mac_address`.
  - Eventstream `GET /eventstream/clip/v2` (SSE, `Accept: text/event-stream`), reconnect with backoff 1 s … 60 s; disconnected → all `bridge_offline`; `zigbee_connectivity.status != connected` → `no_response`.
  - Page `hue` (`hue-page`): discovery list, pair button with "Link-Taste drücken" instruction and 30 s countdown, status.
- [ ] **Step 1: Failing tests** (httptest TLS server with a cert whose CN is the fake bridge ID):
  - `TestPinRejectsWrongCN`, `TestPairWaitsForLinkButton` (fake returns error 101 twice, then the key), `TestPairTimeout`.
  - `TestMapLightColor`, `TestMapPlugIsSwitch`, `TestMapDimmerButtons`, `TestScenesSelectSorted`, `TestHueIEEEIdentifier`.
  - `TestEventstreamUpdatesState`, `TestEventstreamReconnect` (server drops the stream → reconnect → states continue; meanwhile `bridge_offline`).
  - `TestCommandsBrightnessColor` (PUT body checks).
- [ ] **Step 2: Run** — FAIL. **Step 3: Implement.** **Step 4: Run** `go test ./...` — PASS.
- [ ] **Step 5: Commit** `feat(hue): Hue-Plugin direkt an der Bridge`

### Task 15: Image, installer, docs

**Files:**
- Modify: `deploy/Dockerfile` (zigbee, hue binaries; matter plugin; launcher ownership loop over `simulator hass zigbee hue matter`), `deploy/install.sh` (+ its tests), `deploy/compose.yaml`, `README.md`, `docs/betrieb.md` (new section "Zigbee, Matter, Hue": modes, levels, Collin's "vorhandenes Zigbee2MQTT" case with the HA Mosquitto user, Matter sharing from HA, Hue pairing, MQTT broker accounts, LAN listener for variant B), `THIRD_PARTY.md`, `Makefile` (`build` builds zigbee/hue/fake-z2m, `matter`, `sdk-ts`; `test` stays Go-only; `test-all` runs Go, web, sdk-ts, matter unit)
- Test: `deploy` install tests (existing dind/Debian harness)

**Interfaces:**
- Produces: installer behaviour — in interactive mode (TTY), each detected stick under `/dev/serial/by-id/` is offered ("Zigbee-Stick … durchreichen? [J/n]") and on yes written as an active `devices:` entry; non-interactive keeps the commented block (current behaviour).
- [ ] **Step 1: Failing test**: install test `stick offered interactively` (fake `/dev/serial/by-id` via the harness' existing override variable, scripted answer `j`) → compose contains an uncommented `devices:` entry; non-interactive → commented.
- [ ] **Step 2: Run** `make e2e-install` — FAIL. **Step 3: Implement.**
- [ ] **Step 4: Run** `make lint && make e2e-install && docker buildx build -f deploy/Dockerfile --platform linux/amd64,linux/arm64 .` — PASS.
- [ ] **Step 5: Commit** `feat(deploy): Image mit Zigbee2MQTT, Matter und Hue; Installer reicht Sticks durch`

### Task 16: End-to-end

**Files:**
- Create: `web/e2e/zigbee.spec.ts`, `web/e2e/hardware.spec.ts`
- Modify: e2e harness (start the core with the embedded broker on a free port, `cmd/fake-z2m` with fixtures connected to it, zigbee plugin configured `mode: builtin` is not possible without Z2M – use `mode: external` pointed at the embedded broker with an external MQTT account created via the admin API, `level: manage`), `SMARTHOME_HARDWARE_SERIAL_DIR`/`SMARTHOME_HARDWARE_SYSFS` env seam so the hardware page can be tested with a fake stick

**Interfaces:**
- Consumes: everything above.
- [ ] **Step 1: Write tests**
  - `zigbee: pair, name, area, settings, rejoin restores` — admin opens Zigbee page → pairing wizard → fake emits a join of a new FP300 → stages visible → name "Flur Präsenz" and area "Flur" → device appears in the core device list in "Flur"; change a setting; fake simulates leave + rejoin → device page shows "Einstellungen wiederhergestellt".
  - `zigbee: double press reaches the device card` — fake presses `double` → device card shows "Doppelt gedrückt".
  - `zigbee: user without admin cannot open zigbee pages` — guest gets the no-access page.
  - `hardware: fake Sonoff stick → activate zigbee` — page lists the stick with "zstack" and the button writes the plugin config (check via admin API).
  - `health: mass outage` — fake sets 10 of 12 fixture devices offline → health page shows "Massenausfall bei Zigbee".
- [ ] **Step 2: Run** `make e2e` — new cases FAIL before harness changes, PASS after.
- [ ] **Step 3: Implement harness changes.**
- [ ] **Step 4: Run** `make e2e` (all, old and new) — PASS.
- [ ] **Step 5: Commit** `test(e2e): Zigbee-Kopplung, Tasten, Hardware und Massenausfall`
