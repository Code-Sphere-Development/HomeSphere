# Fundament (Teilprojekt 1) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Die erste lauffähige Version der Smart-Home-Plattform: Go-Kern mit Rechtesystem, Gerätemodell,
Plugin-System (Simulator + Home-Assistant-Brücke), Gesundheit, Dashboards, Svelte-PWA und
Docker-Installation per Einzeiler.

**Architecture:** Ein Go-Prozess (Kern) mit eingebetteter SQLite, In-Process-Event-Bus und einer
Policy-Engine, durch die jeder Gerätezugriff läuft. Plugins sind eigene Prozesse, die per gRPC über
einen Unix-Socket pro Plugin angebunden sind und von einem kleinen privilegierten Launcher unter
eigenen Benutzern gestartet werden. Das Svelte-Frontend wird als statischer Build in die Binary
eingebettet und spricht ausschließlich die öffentliche REST-/WebSocket-API.

**Tech Stack:** Go (≥ 1.25, `CGO_ENABLED=0`), `modernc.org/sqlite`, `github.com/go-chi/chi/v5`,
`github.com/coder/websocket`, `google.golang.org/grpc` + protobuf (Codegen mit `buf` via `go run`),
`golang.org/x/crypto/argon2`, `github.com/pquerna/otp`, `gopkg.in/yaml.v3`,
`github.com/prometheus/client_golang`, `github.com/santhosh-tekuri/jsonschema/v6`;
Frontend: SvelteKit (Svelte 5, TypeScript, `@sveltejs/adapter-static`), Vitest, Playwright,
`@mdi/js`; npm als Paketmanager.

**Spec:** `docs/superpowers/specs/2026-11-20-smart-home-plattform-design.md` (Abschnitt 7 = dieses
Teilprojekt; 7.14 gilt überall).

## Global Constraints

- Go-Modulpfad: `smarthome` (Platzhalter, bis Collin einen Projektnamen festlegt). Binary: `smarthome`.
- `CGO_ENABLED=0`; Ziele `linux/amd64`, `linux/arm64`; Entwicklung auf macOS muss `go test ./...` grün haben (Linux-only-Tests per Build-Tag `linux`).
- Kein externer Dienst nötig (keine separate DB, kein Broker, keine Cloud).
- Jeder Gerätezugriff (lesen, steuern, Ereignisse, Snapshots) läuft über `devices.Registry` → `policy.Engine`. Kein anderer Pfad.
- Standard ist „verboten": keine passende Freigabe → `LevelNone`.
- Admins legen alles an; Nicht-Admins ändern nur persönliche Einstellungen (Passwort, 2FA, PIN, Sprache, Navigation/Start-Dashboard pro Endgerät).
- Alle sichtbaren Texte über Übersetzungsschlüssel, Sprachen `de` (Standard) und `en`. API-Fehler liefern `{"error":{"code":"<snake_case>","message":"<en>"}}`.
- Jede Liste/Tabelle (API und UI) hat eine explizite Standardsortierung; nie implizite DB-Reihenfolge.
- Namen sind nur Anzeige; alle Verweise über IDs (ULIDs, `github.com/oklog/ulid/v2`).
- Geheimnisse nie in Logs, Exporten, API-Antworten an den Browser; verschlüsselt (AES-256-GCM, Schlüssel `/data/secret.key`, 0600, nur Kern-Benutzer lesbar).
- Keine Konfigurationsänderung erfordert einen Neustart.
- Nichts außer `/api/v1/auth/*`, `/manifest.webmanifest`, statischen Login-Assets wird ohne Anmeldung ausgeliefert.
- Collins Home Assistant wird nicht verändert; HA-Brücke startet im Modus „nur lesen".
- Git: privates Projekt auf GitHub (kein Gerrit). Collin hat einen Commit je abgeschlossener Aufgabe freigegeben; Branch `main`; gepusht wird nur auf Collins Anweisung.
- Datenverzeichnis: `/data` (Container) bzw. `--data-dir` (Flag, Standard `./data` im Dev-Betrieb).
- Port: `8080` (Flag `--listen`, Standard `:8080`).

## Review Focus

1. **Grant läuft während einer offenen WebSocket-Sitzung ab** (Zeitfenster „Blumengießen" endet) → ab Ablauf keine Ereignisse und keine Befehle mehr für diese Geräte, ohne Neuverbinden. Test in Task 14.
2. **HA nicht erreichbar beim Start / Verbindungsabbruch** → Kern startet trotzdem in Sekunden, HA-Geräte stehen auf `unknown` bzw. `unavailable`, automatische Wiederverbindung mit Backoff, kein Absturz. Test in Task 11.
3. **Flut von Zustandsänderungen** (HA: ~250 000/Tag, Spitzen > 100/s) → Schalten bleibt unter 200 ms, Historie schreibt gebündelt, WebSocket koalesziert pro Fähigkeit. Test in Task 18 (Historie) und Task 14 (Koaleszieren).
4. **Löschen von Rolle, Benutzer, Gerät oder Raum, auf die Freigaben/Dashboards verweisen** → keine verwaisten Freigaben, die plötzlich etwas anderes erlauben; Verweise werden mitgelöscht bzw. umgehängt. Test in Task 3 und Task 6.
5. **Zusammenführen eines Geräts, auf das Gerätefreigaben zeigen** → Rechte bleiben exakt gleich (Gerätefreigaben auf B werden zu Fähigkeitsfreigaben auf B's Fähigkeiten). Test in Task 6.

---

## Dateistruktur

```
go.mod
cmd/smarthome/main.go                 # Unterbefehle: serve, launcher, restore, export, import
cmd/plugin-simulator/main.go
cmd/plugin-hass/main.go
proto/plugin/v1/plugin.proto
buf.yaml, buf.gen.yaml
internal/store/                       # SQLite öffnen, Migrationen (embed *.sql), Tx-Helfer
internal/store/migrations/NNNN_*.sql
internal/ids/                         # ULID-Erzeugung
internal/secrets/                     # AES-GCM, Schlüsseldatei
internal/events/                      # Bus
internal/identity/                    # Benutzer, Rollen, Passwörter, Sitzungen, Endgeräte, TOTP, Tokens, Einladungen, Sperre
internal/policy/                      # Grants, Resolve, Engine, Token-Scope
internal/devices/                     # Räume, Geräte, Fähigkeiten, Typen, Zustand, Gruppen, Zusammenführen, Execute
internal/audit/
internal/history/
internal/plugins/                     # Manifest, Host, gRPC-Server, Supervisor, Launcher-Client, UI-Assets
internal/launcher/                    # privilegierter Startprozess (linux)
internal/health/
internal/dashboards/                  # Dashboards, Zugriffslisten, Layouts, Vorlagen, Navigation
internal/backup/                      # Sicherung, Wiederherstellung, Export/Import
internal/api/                         # Router, Middleware, Handler je Bereich, WebSocket
internal/web/                         # embed des Frontend-Builds
pkg/pluginsdk/                        # Go-SDK für Plugins
plugins/simulator/plugin.yaml, ui/…   # Manifest + UI-Seite des Simulators
plugins/hass/plugin.yaml, schema.json
web/                                  # SvelteKit-App
deploy/Dockerfile, deploy/entrypoint.sh, deploy/compose.yaml, deploy/install.sh
e2e/                                  # Playwright-Abnahmetests
```

---

## Meilenstein A – Kern ohne Netzwerk

### Task 1: Projektgerüst, Store, Migrationen, Secrets

**Files:**
- Create: `go.mod`, `cmd/smarthome/main.go`, `internal/store/store.go`, `internal/store/migrate.go`, `internal/store/migrations/0001_init.sql`, `internal/ids/ids.go`, `internal/secrets/secrets.go`, `Makefile`, `.gitignore`
- Test: `internal/store/store_test.go`, `internal/secrets/secrets_test.go`

**Interfaces:**
- Produces:
  - `store.Open(path string) (*store.DB, error)` – WAL, `foreign_keys=ON`, `busy_timeout=5000`; `*store.DB` bettet `*sql.DB` ein.
  - `(*store.DB).Tx(ctx, func(*sql.Tx) error) error`
  - `store.Migrate(db *store.DB) error` – wendet `migrations/*.sql` in Namensreihenfolge an, Tabelle `schema_migrations(version TEXT PRIMARY KEY, applied_at TEXT)`.
  - `ids.New() string` (ULID)
  - `secrets.LoadOrCreate(path string) (*secrets.Box, error)`; `(*Box).Seal([]byte) (string, error)`; `(*Box).Open(string) ([]byte, error)` – Format `v1:<base64(nonce|ciphertext)>`; Datei 0600, 32 Byte.
  - `main`: Unterbefehl `serve` mit Flags `--data-dir`, `--listen`, `--dev` (Dev: kein Launcher, Isolation aus).

- [ ] **Step 1: Write failing tests**

```go
func TestMigrateIsIdempotent(t *testing.T)   // Migrate zweimal → kein Fehler, schema_migrations hat genau 1 Zeile je Datei
func TestOpenEnablesWALAndFK(t *testing.T)   // PRAGMA journal_mode == "wal", foreign_keys == 1
func TestSecretsRoundTrip(t *testing.T)      // Open(Seal(x)) == x; zweimal Seal → verschiedene Strings
func TestSecretsKeyFileMode(t *testing.T)    // Datei-Modus 0600; zweites LoadOrCreate liest denselben Schlüssel
func TestSecretsRejectsTampered(t *testing.T)// verändertes Byte → Fehler
```

- [ ] **Step 2: Run** `go test ./internal/store/... ./internal/secrets/...` – Expected: FAIL (Pakete fehlen).
- [ ] **Step 3: Implement** obige Signaturen. `0001_init.sql` legt nur `settings(key TEXT PRIMARY KEY, value TEXT NOT NULL)` an; weitere Tabellen bringen die jeweiligen Tasks als eigene Migrationsdateien mit. `Makefile`-Ziele: `test`, `build`, `proto`, `web`, `lint` (`go vet ./...`).
- [ ] **Step 4: Run** `go test ./...` – Expected: PASS.
- [ ] **Step 5: Commit** `feat(core): Projektgerüst, SQLite-Store, Migrationen, Secrets`

---

### Task 2: Event-Bus

**Files:**
- Create: `internal/events/bus.go`
- Test: `internal/events/bus_test.go`

**Interfaces:**
- Produces:
  - `type Event struct { Kind string; Payload any; At time.Time }`
  - Kinds (Konstanten): `KindState = "state"`, `KindDeviceChanged = "device_changed"`, `KindPolicyChanged = "policy_changed"`, `KindPluginStatus = "plugin_status"`, `KindHealth = "health"`, `KindDashboardChanged = "dashboard_changed"`.
  - `events.New() *Bus`; `(*Bus).Publish(Event)` (nie blockierend); `(*Bus).Subscribe(buffer int, kinds ...string) (<-chan Event, func())` – bei vollem Puffer wird das Ereignis für diesen Abonnenten verworfen und `(*Bus).Dropped(subscriberID)`-Zähler erhöht.

- [ ] **Step 1: Write failing tests**

```go
func TestPublishReachesMatchingSubscribers(t *testing.T) // Kind-Filter wirkt
func TestSlowSubscriberDoesNotBlockPublish(t *testing.T) // Puffer 1, 1000 Publishes < 50ms, Dropped > 0
func TestUnsubscribeClosesChannel(t *testing.T)
```

- [ ] **Step 2: Run** `go test ./internal/events/...` – FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** – PASS.
- [ ] **Step 5: Commit** `feat(core): In-Process-Event-Bus`

---

### Task 3: Identität – Benutzer, Rollen, Passwörter

**Files:**
- Create: `internal/identity/users.go`, `internal/identity/roles.go`, `internal/identity/password.go`, `internal/store/migrations/0002_identity.sql`
- Test: `internal/identity/users_test.go`, `internal/identity/password_test.go`

**Interfaces:**
- Produces:
  - Tabellen: `users(id, username UNIQUE COLLATE NOCASE, display_name, kind TEXT CHECK(kind IN ('person','service')), password_hash, pin_hash, locale TEXT DEFAULT 'de', is_admin INTEGER, disabled INTEGER, created_at)`, `roles(id, name UNIQUE, require_2fa INTEGER, created_at)`, `user_roles(user_id REFERENCES users ON DELETE CASCADE, role_id REFERENCES roles ON DELETE CASCADE, PRIMARY KEY(user_id, role_id))`.
  - `identity.HashPassword(pw string) (string, error)` – Argon2id, m=64 MiB, t=3, p=2, 16-Byte-Salt, PHC-Format `$argon2id$v=19$m=65536,t=3,p=2$<salt>$<hash>`.
  - `identity.VerifyPassword(hash, pw string) (bool, error)` – konstante Zeit.
  - `type User struct { ID, Username, DisplayName, Kind, Locale string; IsAdmin, Disabled bool; RoleIDs []string; CreatedAt time.Time }`
  - `type Role struct { ID, Name string; Require2FA bool }`
  - `identity.NewService(db *store.DB, bus *events.Bus) *Service` mit `CreateUser(ctx, NewUser) (User, error)`, `GetUser`, `ListUsers(ctx) ([]User, error)` (sortiert `display_name COLLATE NOCASE, username`), `UpdateUser`, `DeleteUser`, `SetPassword`, `SetPIN`, `CheckPIN(ctx, userID, pin) (bool, error)`, `CreateRole`, `ListRoles` (sortiert `name COLLATE NOCASE`), `UpdateRole`, `DeleteRole`, `SetUserRoles(ctx, userID string, roleIDs []string) error`, `Authenticate(ctx, username, pw) (User, error)`.
  - Rollen-/Benutzeränderungen publizieren `events.KindPolicyChanged`.
  - Fehler: `identity.ErrNotFound`, `ErrDuplicate`, `ErrInvalidCredentials`, `ErrLastAdmin` (letzten aktiven Admin löschen/entmachten/deaktivieren verboten).

- [ ] **Step 1: Write failing tests**

```go
func TestHashAndVerifyPassword(t *testing.T)        // korrekt → true; falsch → false; Hash beginnt mit "$argon2id$v=19$m=65536,t=3,p=2$"
func TestUsernameCaseInsensitiveUnique(t *testing.T) // "Collin" dann "collin" → ErrDuplicate
func TestCannotRemoveLastAdmin(t *testing.T)        // Delete/Disable/IsAdmin=false des einzigen Admins → ErrLastAdmin
func TestDeleteRoleRemovesMemberships(t *testing.T) // user_roles leer nach DeleteRole
func TestServiceAccountCannotPasswordLogin(t *testing.T) // kind=service → Authenticate = ErrInvalidCredentials
func TestListUsersSorted(t *testing.T)              // Reihenfolge nach display_name, dann username
func TestRoleChangePublishesPolicyChanged(t *testing.T)
```

- [ ] **Step 2: Run** `go test ./internal/identity/...` – FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** – PASS.
- [ ] **Step 5: Commit** `feat(identity): Benutzer, Rollen, Argon2id`

---

### Task 4: Policy-Engine

**Files:**
- Create: `internal/policy/policy.go`, `internal/policy/resolve.go`, `internal/policy/engine.go`, `internal/policy/scope.go`, `internal/store/migrations/0003_grants.sql`
- Test: `internal/policy/resolve_test.go`, `internal/policy/engine_test.go`, `internal/policy/scope_test.go`

**Interfaces:**
- Consumes: `identity.User`, Bus.
- Produces:
  - `type Level int` mit `LevelNone=0, LevelView=1, LevelControl=2`.
  - `type TargetKind string` mit `TargetAll="all", TargetArea="area", TargetDevice="device", TargetCapability="capability"`.
  - `type Grant struct { ID, UserID, RoleID string; Target TargetKind; TargetID string; Level Level; ValidFrom, ValidUntil *time.Time }` (genau eines von `UserID`/`RoleID` gesetzt; `TargetID` leer bei `TargetAll`).
  - Tabelle `grants(...)` mit FKs auf `users`/`roles` `ON DELETE CASCADE`; Ziel-Verweise auf Räume/Geräte/Fähigkeiten werden von Task 5/6 beim Löschen bereinigt (`policy.Store.DeleteByTarget(ctx, kind, id)`).
  - `type Subject struct { UserID string; RoleIDs []string; IsAdmin bool }`
  - `type CapRef struct { CapabilityID, DeviceID, AreaID string }`
  - `policy.Resolve(s Subject, c CapRef, grants []Grant, now time.Time) Level` – rein, ohne I/O.
  - `type TokenScope struct { ReadOnly bool; Targets []ScopeTarget; Metrics bool }`, `type ScopeTarget struct { Kind TargetKind; ID string }`; `(TokenScope).Clamp(l Level, c CapRef) Level`.
  - `type Actor struct { Kind ActorKind; UserID, TokenID string; Subject Subject; Scope *TokenScope }`, `ActorKind`: `ActorUser`, `ActorToken`, `ActorSystem` (System = Plugins-intern, Wartung; darf alles, nie aus der API erzeugbar).
  - `policy.NewEngine(store *Store, users UserLookup, clock func() time.Time) *Engine`; `(*Engine).Level(ctx, a Actor, c CapRef) (Level, error)`; `(*Engine).NextBoundary(ctx, userID string) (time.Time, bool)` – nächster Zeitpunkt, an dem eine Freigabe des Benutzers beginnt/endet (für Task 14).
  - Grants-CRUD: `(*Store).Create/Update/Delete/ListForSubject/ListAll` (ListAll sortiert: Subjekt-Name, Ziel-Art in Reihenfolge all/area/device/capability, Ziel-Name); jede Änderung publiziert `KindPolicyChanged`.
  - Engine cached Grants im Speicher und invalidiert bei `KindPolicyChanged`.

**Resolve-Algorithmus (Spec 7.3, exakt so):**

```
if s.IsAdmin { return LevelControl }
cands := grants where (g.UserID==s.UserID || g.RoleID ∈ s.RoleIDs) && valid(now)   // ValidFrom<=now<ValidUntil, nil = offen
for spec in [capability(c.CapabilityID), device(c.DeviceID), area(c.AreaID) if c.AreaID!="", all]:
    m := cands matching spec
    if len(m)==0 { continue }
    if any user-grant in m { return max(level of user-grants in m) }   // Benutzer vor Rolle
    return max(level of role-grants in m)                               // höchste Rollenstufe
return LevelNone
```

- [ ] **Step 1: Write failing table test** `TestResolve` mit mindestens diesen Fällen (Rollen R1, R2; Benutzer U; Gerät D in Raum A mit Fähigkeiten C1, C2):

```go
{"kein grant → none", nil, C1, LevelNone},
{"admin → control", adminSubject, nil, C1, LevelControl},
{"all view", []Grant{role(R1, all, View)}, C1, LevelView},
{"raum control schlägt all view", []Grant{role(R1, all, View), role(R1, area(A), Control)}, C1, LevelControl},
{"gerät none schlägt raum control (Kamera-Fall)", []Grant{role(R1, area(A), Control), role(R1, device(D), None)}, C1, LevelNone},
{"fähigkeit schlägt gerät (Auto: Standort nein)", []Grant{role(R1, device(D), Control), role(R1, cap(C2), None)}, C2, LevelNone},
{"fähigkeitsausnahme betrifft andere fähigkeit nicht", same, C1, LevelControl},
{"benutzer vor rolle gleiche spezifität, auch wenn niedriger", []Grant{role(R1, device(D), Control), user(U, device(D), View)}, C1, LevelView},
{"mehrere rollen: höchste", []Grant{role(R1, device(D), View), role(R2, device(D), Control)}, C1, LevelControl},
{"spezifischere rolle schlägt allgemeinere benutzerfreigabe", []Grant{user(U, all, Control), role(R1, device(D), None)}, C1, LevelNone},
{"abgelaufen ignoriert", []Grant{role(R1, device(D), Control).until(now-1s)}, C1, LevelNone},
{"noch nicht gültig ignoriert", []Grant{role(R1, device(D), Control).from(now+1s)}, C1, LevelNone},
{"ValidUntil exklusiv", []Grant{...until(now)}, C1, LevelNone},
{"gerät ohne raum: raumfreigaben greifen nicht", []Grant{role(R1, area(A), Control)}, CapRef{C1, D, ""}, LevelNone},
{"fremde rolle zählt nicht", []Grant{role(R3, all, Control)}, C1, LevelNone},
```

- [ ] **Step 2: Write failing tests** `TestScopeClamp` (ReadOnly: Control→View; Targets beschränken: Fähigkeit außerhalb → None; Targets leer = keine Ziel-Einschränkung), `TestEngineInvalidatesOnPolicyChanged`, `TestNextBoundary` (liefert frühestes zukünftiges `ValidFrom`/`ValidUntil`), `TestDeleteUserCascadesGrants`, `TestDeleteByTarget`.
- [ ] **Step 3: Run** `go test ./internal/policy/...` – FAIL.
- [ ] **Step 4: Implement.**
- [ ] **Step 5: Run** – PASS.
- [ ] **Step 6: Commit** `feat(policy): Freigaben und deterministische Rechteauflösung`

---

### Task 5: Geräteregister – Räume, Geräte, Fähigkeiten, Zustand, Darstellungsart

**Files:**
- Create: `internal/devices/types.go`, `internal/devices/captypes.go`, `internal/devices/areas.go`, `internal/devices/registry.go`, `internal/devices/state.go`, `internal/store/migrations/0004_devices.sql`
- Test: `internal/devices/registry_test.go`, `internal/devices/captypes_test.go`, `internal/devices/state_test.go`

**Interfaces:**
- Consumes: Bus, `policy.Engine`, `policy.Store.DeleteByTarget`.
- Produces:
  - Tabellen: `areas(id, name, position INTEGER, created_at)`, `devices(id, name, area_id REFERENCES areas ON DELETE SET NULL, manufacturer, model, category, is_group INTEGER, area_from_import INTEGER, created_at)`, `capabilities(id, device_id REFERENCES devices ON DELETE CASCADE, key, name, type, display_override, security_relevant INTEGER, confirms_state INTEGER, require_pin INTEGER, expected_offline INTEGER, offline_windows TEXT /*JSON*/, stale_after_seconds INTEGER NULL, attributes TEXT /*JSON*/, position INTEGER)`, `capability_state(capability_id PRIMARY KEY REFERENCES capabilities ON DELETE CASCADE, availability TEXT CHECK(availability IN ('available','unavailable','unknown')), reported TEXT, reported_at, desired TEXT, desired_at, last_seen_at)`, `capability_sources(capability_id REFERENCES capabilities ON DELETE CASCADE, plugin_id, external_device_id, external_capability_id, PRIMARY KEY(plugin_id, external_capability_id))`.
  - `type CapType string`: `switch, light, lock, cover, climate, fan, vacuum, alarm, sensor, binary_sensor, number, select, camera, media_player, button, generic` (Spec 7.2).
  - `devices.Commands(t CapType) []CommandSpec` – Tabelle in `captypes.go`:
    - `switch`: `turn_on`, `turn_off`, `toggle`
    - `light`: wie switch + `set_brightness{value:0..100}`, `set_color_temp{kelvin:1500..9000}`, `set_color{rgb:"#rrggbb"}`
    - `lock`: `lock`, `unlock`
    - `cover`: `open`, `close`, `stop`, `set_position{value:0..100}`
    - `climate`: `set_mode{mode}`, `set_target_temperature{value}`
    - `fan`: `turn_on`, `turn_off`, `set_percentage{value:0..100}`
    - `vacuum`: `start`, `stop`, `pause`, `return_home`
    - `alarm`: `arm_home`, `arm_away`, `arm_night`, `disarm`
    - `number`: `set_value{value}`; `select`: `select_option{option}`
    - `media_player`: `turn_on`, `turn_off`, `play`, `pause`, `next`, `previous`, `set_volume{value:0..100}`
    - `button`: `press`
    - `sensor`, `binary_sensor`, `generic`, `camera`: keine Befehle
  - `devices.DefaultSecurityRelevant(t CapType) bool` – `lock`, `alarm`, `camera` = true.
  - `type DisplayType string` (z. B. `light`, `outlet`, `door`, `window`, `motion`, `water`, `temperature`, `humidity`, `heating`, …); effektive Darstellungsart: `capability.display_override` → `device.category`-Abbildung (falls passend zum Typ) → Plugin-Hinweis (`attributes.display_hint`) → `CapType`.
  - `type Availability string`: `available`, `unavailable`, `unknown` – niemals Teil von `reported`.
  - `type CapState struct { Availability Availability; Reported json.RawMessage; ReportedAt *time.Time; Desired json.RawMessage; DesiredAt *time.Time; Pending bool }` – `Pending` = desired gesetzt und noch nicht durch reported bestätigt.
  - `devices.NewRegistry(db, bus, engine, policyStore) *Registry` mit
    - Räume: `CreateArea`, `UpdateArea`, `DeleteArea` (Geräte → ohne Raum; Raumfreigaben via `DeleteByTarget`), `ListAreas` (sortiert `position, name`).
    - Geräte (Admin-Sicht): `GetDevice`, `UpdateDevice(ctx, id, DevicePatch)` (Name, Raum, Kategorie), `DeleteDevice` (bereinigt Freigaben auf Gerät und Fähigkeiten), `UpdateCapability(ctx, id, CapabilityPatch)` (Name, Darstellungsart, `RequirePIN`, `ExpectedOffline`, `OfflineWindows`, `StaleAfter`, `SecurityRelevant`).
    - Benutzer-Sicht: `ListVisible(ctx, a policy.Actor) ([]DeviceView, error)` – nur Geräte mit ≥ 1 Fähigkeit ≥ View, darin nur diese Fähigkeiten, je Fähigkeit `Level`; sortiert nach Raum (`position, name`, „ohne Raum" zuletzt), dann Gerätename (`COLLATE NOCASE`).
    - Plugin-Seite: `ApplyStateFromPlugin(ctx, pluginID, extCapID string, avail Availability, reported json.RawMessage, at time.Time) error` – setzt `last_seen_at`; wenn `reported` den Wunschzustand erfüllt → `desired=NULL`; publiziert `KindState` (Payload `StateEvent{CapabilityID, DeviceID, State CapState}`).
  - Umbenennen ändert nur `name`; keine weiteren Seiteneffekte.

- [ ] **Step 1: Write failing tests**

```go
func TestCommandsTableMatchesSpec(t *testing.T)       // stichprobenartig: light hat set_brightness, sensor hat keine Befehle
func TestEffectiveDisplayType(t *testing.T)           // switch ohne Override → "switch"; Override "light" → "light"; Kategorie "lamp" auf switch → "light"; Fähigkeits-Override schlägt Kategorie
func TestUnavailableIsNeverOff(t *testing.T)          // ApplyState(unavailable, nil) behält letztes reported, Availability=unavailable
func TestDesiredClearedWhenReportedMatches(t *testing.T)
func TestListVisibleFiltersCapabilities(t *testing.T) // Gerät mit C1 View, C2 None → nur C1 sichtbar; Gerät ohne Recht fehlt
func TestListVisibleSortOrder(t *testing.T)
func TestDeleteAreaKeepsDevicesAndDropsAreaGrants(t *testing.T)
func TestDeleteDeviceDropsGrants(t *testing.T)        // Review Focus 4
func TestRenameDoesNotChangeIDs(t *testing.T)
```

- [ ] **Step 2: Run** `go test ./internal/devices/...` – FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** – PASS.
- [ ] **Step 5: Commit** `feat(devices): Räume, Geräte, Fähigkeiten, Zustandsmodell, Darstellungsart`

---

### Task 6: Plugin-Geräte aufnehmen und Zusammenführen

**Files:**
- Create: `internal/devices/ingest.go`, `internal/devices/merge.go`, `internal/store/migrations/0005_merge.sql`
- Test: `internal/devices/ingest_test.go`, `internal/devices/merge_test.go`

**Interfaces:**
- Consumes: Task 5.
- Produces:
  - Tabellen: `device_identifiers(plugin_id, external_device_id, kind, value, PRIMARY KEY(plugin_id, external_device_id, kind, value))`, `plugin_devices(plugin_id, external_device_id, device_id REFERENCES devices ON DELETE CASCADE, PRIMARY KEY(plugin_id, external_device_id))`, `manual_assignments(plugin_id, external_capability_id, device_id REFERENCES devices ON DELETE CASCADE, PRIMARY KEY(plugin_id, external_capability_id))`, `merge_suggestions(id, device_a, device_b, reason, status CHECK(status IN ('open','accepted','rejected')), created_at, UNIQUE(device_a, device_b))`.
  - `type PluginDevice struct { ExternalID, Name, Manufacturer, Model, SuggestedArea string; Identifiers []Identifier; Capabilities []PluginCapability }`
  - `type Identifier struct { Kind, Value string }` – starke Arten: `mac`, `ieee`, `serial`, `matter`; schwache: `name`, `ip`. Werte normalisiert (MAC/IEEE kleingeschrieben, ohne Trennzeichen).
  - `type PluginCapability struct { ExternalID, Key, Name string; Type CapType; DisplayHint string; ConfirmsState bool; Attributes map[string]any }`
  - `(*Registry).UpsertFromPlugin(ctx, pluginID string, d PluginDevice) error` – Regeln in Reihenfolge:
    1. Fähigkeit mit `manual_assignments` → dorthin (immer).
    2. `plugin_devices` kennt das externe Gerät → dessen Gerät.
    3. Starke Kennung stimmt mit einem Gerät eines **anderen** Plugins überein → an dieses Gerät anhängen (automatisch).
    4. Sonst neues Gerät; `SuggestedArea` → passender Raum per Name (sonst neuer Raum), nur bei Neuanlage, `area_from_import=1`.
    5. Danach: schwache Kennung (gleicher normalisierter Name oder gleiche IP) mit Gerät eines anderen Plugins → `merge_suggestions` (`open`), außer Paar ist `rejected`.
    6. Fähigkeiten, die das Plugin nicht mehr meldet → entfernen; Gerät ohne Fähigkeiten und ohne andere Quellen → löschen.
  - `(*Registry).RemoveFromPlugin(ctx, pluginID, externalDeviceID string) error` – entfernt nur dessen Fähigkeiten (Regel 6).
  - `(*Registry).MergeDevices(ctx, intoID, fromID string) error` – verschiebt Fähigkeiten, `plugin_devices`, legt `manual_assignments` für die verschobenen Fähigkeiten an; **Gerätefreigaben auf `fromID` werden in Fähigkeitsfreigaben auf jede verschobene Fähigkeit umgeschrieben** (Rechte bleiben exakt); Dashboard-Verweise per Hook `(*Registry).OnDeviceMerged(func(ctx, fromID, intoID string) error)` (Task 15 registriert sich); löscht `fromID`.
  - `(*Registry).AssignCapability(ctx, capabilityID, deviceID string) error` (manuell, schreibt `manual_assignments`), `(*Registry).SplitCapability(ctx, capabilityID string) (newDeviceID string, error)`.
  - `(*Registry).ListSuggestions(ctx) ([]Suggestion, error)` (sortiert `created_at DESC`), `AcceptSuggestion(ctx, id)` (= Merge), `RejectSuggestion(ctx, id)`.

- [ ] **Step 1: Write failing tests**

```go
func TestFritzSwitchMergesIntoHueBridgeByMAC(t *testing.T) // Plugin "hass" meldet Hue Bridge mit mac AA:BB:..; Plugin "fritz" meldet Schalter mit mac aa-bb-.. → ein Gerät, 2 Quellen
func TestSamePluginStrongIdentifierDoesNotAutoMerge(t *testing.T)
func TestWeakIdentifierCreatesSuggestionOnly(t *testing.T)
func TestRejectedSuggestionNeverReturns(t *testing.T)      // Reject, erneuter Upsert → keine neue offene Suggestion
func TestManualAssignmentSurvivesReimport(t *testing.T)    // Assign, Upsert erneut → bleibt
func TestSuggestedAreaOnlyOnCreate(t *testing.T)           // Raum manuell geändert, erneuter Import mit anderem SuggestedArea → bleibt
func TestRemoveFromPluginKeepsDeviceWithOtherSources(t *testing.T)
func TestMergePreservesEffectiveRights(t *testing.T)       // Review Focus 5: vor/nach Merge gleiche Resolve-Ergebnisse für alle Fähigkeiten
func TestSplitCapabilityCreatesDevice(t *testing.T)
```

- [ ] **Step 2: Run** – FAIL.
- [ ] **Step 3: Implement** (alles in einer Transaktion je Aufruf).
- [ ] **Step 4: Run** – PASS.
- [ ] **Step 5: Commit** `feat(devices): Plugin-Ingest und Zusammenführen mit Kennungen`

---

### Task 7: Befehlsweg, Gruppen, Protokoll

**Files:**
- Create: `internal/devices/execute.go`, `internal/devices/groups.go`, `internal/audit/audit.go`, `internal/store/migrations/0006_groups_audit.sql`
- Test: `internal/devices/execute_test.go`, `internal/devices/groups_test.go`, `internal/audit/audit_test.go`

**Interfaces:**
- Consumes: Tasks 4–6.
- Produces:
  - `type Dispatcher interface { Dispatch(ctx, pluginID, extCapID string, cmd Command) error }` – implementiert von Task 8; im Test ein Fake.
  - `type Command struct { Name string; Args map[string]any }`
  - `type ExecOptions struct { Confirm bool; PIN string }`
  - `(*Registry).Execute(ctx, a policy.Actor, capabilityID string, cmd Command, opt ExecOptions) (ExecResult, error)`:
    1. Level < Control → `ErrForbidden` (bei Level None ununterscheidbar von `ErrNotFound`: es wird `ErrNotFound` zurückgegeben, damit ein Gast nichts über Existenz erfährt).
    2. Befehl nicht in `Commands(type)` oder Argument außerhalb des Bereichs → `ErrInvalidCommand`.
    3. `security_relevant` und `!opt.Confirm` → `ErrConfirmationRequired`; `require_pin` und PIN falsch → `ErrPINInvalid` (über `identity.CheckPIN`, Fehlversuche zählen in die Sperre aus Task 13).
    4. Availability `unavailable` → `ErrUnavailable`.
    5. `desired` setzen, Dispatch, Audit-Eintrag (immer, auch bei Fehler), `ExecResult{Pending: true}`.
    6. Bestätigungsfrist (Standard 10 s, `settings.command_confirm_timeout`): kommt kein passendes `reported`, `KindHealth`-Ereignis `command_unconfirmed` und `desired` bleibt zur Anzeige stehen bis zum nächsten reported. Für `confirms_state=0` keine Frist.
  - Gruppen: Gerät mit `is_group=1` und genau einer Fähigkeit; Tabelle `group_members(group_capability_id, member_capability_id, position, PRIMARY KEY(...))`, Mitglieder dürfen Gruppen-Fähigkeiten sein, Zyklen → `ErrGroupCycle`.
    - `CreateGroup(ctx, name, areaID, displayType string, memberIDs []string) (Device, error)`, `UpdateGroupMembers`, gelöscht wie Geräte.
    - Typ der Gruppe: `light`, wenn alle Mitglieder (rekursiv) als Licht dargestellt sind, sonst `switch`. Befehle: Schnittmenge `turn_on/turn_off/toggle`; zusätzliche Befehle (`set_brightness`, `set_color_temp`, `set_color`) werden angeboten, wenn mindestens ein Mitglied sie kann, und nur an diese gesendet.
    - Zustand: `{"on": <mind. eines an>, "on_count": n, "member_count": m}`; Availability `available`, wenn mindestens ein Mitglied verfügbar.
    - Sichtbarkeit: Gruppe sichtbar, wenn ≥ 1 Mitglied ≥ View; Gruppen-Freigaben gibt es nicht (Spec: „nie ein Weg an der Rechteprüfung vorbei").
    - `Execute` auf Gruppe: pro Mitglied eigener `Execute`-Aufruf mit demselben Actor; `ExecResult.Skipped []string` für Mitglieder ohne Steuerrecht oder nicht verfügbar; Gruppe mit 0 steuerbaren Mitgliedern → `ErrForbidden`.
  - Audit: Tabelle `audit_log(id, ts, actor_kind, actor_id, actor_name, action, target_kind, target_id, target_name, details TEXT, result, security_relevant INTEGER)`, Index `(ts DESC)`, `(target_id, ts DESC)`, `(actor_id, ts DESC)`.
    - `audit.New(db) *Log`; `(*Log).Record(ctx, Entry) error`; `(*Log).List(ctx, Filter{ActorID, TargetID, From, To, SecurityOnly; Limit, Cursor}) ([]Entry, next string, error)` sortiert `ts DESC`; `(*Log).Prune(ctx, now)` – 365 Tage für `security_relevant=1`, 90 Tage sonst (Settings `audit_retention_security_days`, `audit_retention_days`).
    - Verwaltungsänderungen (Benutzer, Rollen, Freigaben, Geräte-Patch, Merge, Tokens, Einladungen, Plugin-Konfiguration) rufen `Record` auf – die API-Schicht (Task 12) ist dafür zuständig; dieser Task liefert `audit.Entry`-Konstruktoren je Aktion.

- [ ] **Step 1: Write failing tests**

```go
func TestExecuteForbiddenLooksLikeNotFound(t *testing.T)      // Level None → ErrNotFound; Level View → ErrForbidden
func TestExecuteRequiresConfirmForLock(t *testing.T)          // unlock ohne Confirm → ErrConfirmationRequired; mit Confirm → Dispatch aufgerufen
func TestExecuteRequiresPINWhenConfigured(t *testing.T)
func TestExecuteRejectsOutOfRangeArgs(t *testing.T)           // set_brightness 101 → ErrInvalidCommand
func TestExecuteUnavailable(t *testing.T)
func TestExecuteWritesAuditEvenOnFailure(t *testing.T)
func TestUnconfirmedCommandEmitsHealthEvent(t *testing.T)     // Fake-Uhr, kein reported nach 10s → KindHealth command_unconfirmed
func TestTokenScopeReadOnlyCannotExecute(t *testing.T)
func TestGroupMixedLightAndOutlet(t *testing.T)               // 2 light + 1 switch dargestellt als light → Typ light; set_brightness nur an die 2
func TestGroupSkipsMembersWithoutRight(t *testing.T)          // Abnahme 7.11: 2 von 3 steuerbar → 2 Dispatches, Skipped=1
func TestGroupCycleRejected(t *testing.T)
func TestGroupStateCounts(t *testing.T)
func TestAuditPruneRetention(t *testing.T)
func TestAuditListSortedNewestFirst(t *testing.T)
```

- [ ] **Step 2: Run** – FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** – PASS.
- [ ] **Step 5: Commit** `feat(devices): Befehlsweg mit Rechte-/Bestätigungsprüfung, Gruppen, Protokoll`

---

## Meilenstein B – Plugins

### Task 8: Plugin-Protokoll, Go-SDK, Plugin-Host

**Files:**
- Create: `proto/plugin/v1/plugin.proto`, `buf.yaml`, `buf.gen.yaml`, `internal/plugins/manifest.go`, `internal/plugins/host.go`, `internal/plugins/session.go`, `internal/plugins/supervisor.go`, `internal/plugins/config.go`, `pkg/pluginsdk/sdk.go`, `internal/store/migrations/0007_plugins.sql`
- Test: `internal/plugins/manifest_test.go`, `internal/plugins/host_test.go`, `internal/plugins/supervisor_test.go`, `pkg/pluginsdk/sdk_test.go`

**Interfaces:**
- Consumes: `devices.Registry` (`UpsertFromPlugin`, `RemoveFromPlugin`, `ApplyStateFromPlugin`), `secrets.Box`, Bus.
- Produces:
  - Proto (`package smarthome.plugin.v1`), Dienst `Core { rpc Session(stream PluginMessage) returns (stream CoreMessage); }` – der **Kern** ist gRPC-Server auf einem eigenen Unix-Socket je Plugin (`<data>/run/plugins/<id>.sock`, Besitzer = Plugin-Benutzer, 0600); das Plugin wählt sich ein.
    - `PluginMessage` oneof: `Hello{protocol_version=1, plugin_id}`, `UpsertDevice{device}`, `RemoveDevice{external_device_id}`, `StateUpdate{external_capability_id, availability, reported_json, at}`, `CommandResult{request_id, ok, error_code, message}`, `ActionResult{request_id, ok, payload_json, error_code}`, `SnapshotResult{request_id, image (≤ 4 MiB), content_type, error_code}`, `Log{level, message}`, `Ready{}`.
    - `CoreMessage` oneof: `Welcome{config_json, locale}`, `Command{request_id, external_capability_id, name, args_json}`, `ActionRequest{request_id, action, payload_json}`, `SnapshotRequest{request_id, external_capability_id}`, `ConfigChanged{config_json}`, `Shutdown{}`.
    - `Device`/`Capability`/`Identifier`-Nachrichten spiegeln `devices.PluginDevice`.
  - Manifest `plugin.yaml`:
    ```yaml
    id: simulator                # ^[a-z][a-z0-9_-]{1,31}$
    name: {de: Simulator, en: Simulator}
    version: 0.1.0
    protocol: 1
    executable: plugin-simulator # relativ zum Plugin-Verzeichnis
    config_schema: schema.json   # optional, JSON Schema 2020-12
    builtin: true
    ui:
      pages:   [{id: control, title: {de: Steuerpult, en: Control}, icon: "mdi:flask", element: sim-control-page, script: ui/control.js}]
      actions: [{id: trigger_event, min: admin}]   # min: admin | control | view
    translations: i18n           # optional, i18n/de.json, i18n/en.json
    ```
    `plugins.LoadManifest(dir string) (Manifest, error)` validiert Felder; unbekannte Felder → Fehler.
  - Tabelle `plugins(id PRIMARY KEY, enabled INTEGER, config_json TEXT, secret_fields TEXT, uid INTEGER, status, last_error, restarts_24h INTEGER, updated_at)`.
  - `plugins.NewHost(cfg HostConfig, reg *devices.Registry, box *secrets.Box, bus *events.Bus, launcher Launcher) *Host`; `HostConfig{PluginDirs []string; RunDir, DataDir string; Dev bool}`.
    - `(*Host).Start(ctx)` – entdeckt Manifeste, startet aktivierte Plugins **parallel**, wartet nicht auf sie.
    - Implementiert `devices.Dispatcher`; Befehl an nicht verbundenes Plugin → `devices.ErrUnavailable`; Antwortfrist 10 s.
    - `(*Host).Action(ctx, pluginID, action string, payload json.RawMessage) (json.RawMessage, error)` (Rechte prüft die API anhand `min`).
    - `(*Host).Snapshot(ctx, pluginID, extCapID string) ([]byte, string, error)`.
    - `(*Host).List(ctx) []PluginStatus` (sortiert: Name in Benutzersprache), `Enable/Disable(ctx, id)`, `SetConfig(ctx, id, json.RawMessage) error` – validiert gegen Schema; Felder mit `"format":"password"` werden mit `secrets.Box` versiegelt gespeichert, in `GetConfig` als `"********"` maskiert, bei Übergabe von `"********"` unverändert gelassen; sendet `ConfigChanged`.
    - Plugin meldet sich nicht binnen 30 s mit `Hello`/`Ready` oder Prozess endet → Neustart mit Backoff 1 s, 2 s, 4 s … max 5 min; Zähler `restarts_24h`; Status-Ereignis `KindPluginStatus`.
    - Bei Plugin-Trennung: alle Fähigkeiten dieses Plugins → `unavailable`.
  - `type Launcher interface { Start(ctx, spec LaunchSpec) (Process, error) }`; `LaunchSpec{PluginID, Executable, Dir, DataDir, Socket string; Env []string}`; `Process{Wait() error; Kill() error}`. Dev-Implementierung `plugins.ExecLauncher` (gleicher Benutzer, `exec.CommandContext`); echte Isolation in Task 9.
  - Go-SDK `pluginsdk`:
    ```go
    type Handler interface {
        Start(ctx context.Context, c *Client, config json.RawMessage) error
        Command(ctx context.Context, extCapID, name string, args map[string]any) error
        Action(ctx context.Context, action string, payload json.RawMessage) (json.RawMessage, error)
        Snapshot(ctx context.Context, extCapID string) ([]byte, string, error)
        ConfigChanged(ctx context.Context, config json.RawMessage) error
    }
    func Run(id string, h Handler) // liest SMARTHOME_PLUGIN_SOCKET, verbindet, Hello, ruft Start, beendet bei Shutdown/Signal
    func (c *Client) UpsertDevice(d Device) error
    func (c *Client) RemoveDevice(extID string) error
    func (c *Client) State(extCapID string, avail Availability, reported any) error
    func (c *Client) Ready() error
    func (c *Client) Logf(level, format string, args ...any)
    ```

- [ ] **Step 1: Write failing tests**

```go
func TestManifestValidation(t *testing.T)            // ungültige id, protocol != 1, unbekanntes Feld → Fehler; Beispiel oben → ok
func TestHostEndToEndWithFakePlugin(t *testing.T)    // Testplugin (go build aus testdata/fakeplugin) registriert Gerät, sendet State → Registry hat Zustand; Execute → Plugin erhält Command
func TestPluginCrashRestartsWithBackoff(t *testing.T)// Fake-Plugin beendet sich → Neustart, Fähigkeiten zwischenzeitlich unavailable, restarts_24h = 1
func TestCoreKeepsRunningWhenPluginHangs(t *testing.T) // Plugin antwortet nie auf Command → Execute-Fehler nach Frist, Host bleibt bedienbar
func TestSecretConfigMasked(t *testing.T)            // SetConfig mit password-Feld → DB enthält "v1:...", GetConfig "********", SetConfig mit "********" ändert nichts
func TestConfigSchemaRejectsInvalid(t *testing.T)
func TestPluginsStartInParallel(t *testing.T)        // zwei Plugins, eins hängt beim Start → anderes ist trotzdem bereit
```

- [ ] **Step 2: Run** `make proto && go test ./internal/plugins/... ./pkg/...` – FAIL.
- [ ] **Step 3: Implement** (`make proto` = `go run github.com/bufbuild/buf/cmd/buf@<fixe Version> generate`; generierter Code nach `internal/pluginpb`, eingecheckt).
- [ ] **Step 4: Run** – PASS.
- [ ] **Step 5: Commit** `feat(plugins): gRPC-Plugin-Protokoll, Host, Supervisor, Go-SDK`

---

### Task 9: Plugin-Isolation (Launcher)

**Files:**
- Create: `internal/launcher/launcher_linux.go`, `internal/launcher/launcher_other.go`, `internal/launcher/protocol.go`, `internal/plugins/launcher_client.go`
- Modify: `cmd/smarthome/main.go` (Unterbefehl `launcher`, `serve` startet bei root den Launcher und senkt Rechte)
- Test: `internal/launcher/launcher_linux_test.go` (Build-Tag `linux`, läuft im Docker-Testlauf aus Task 22), `internal/launcher/protocol_test.go`

**Interfaces:**
- Consumes: `plugins.Launcher`, `plugins.LaunchSpec`.
- Produces:
  - Ablauf bei Start als root (Container): `smarthome serve` forkt `smarthome launcher` (bleibt root, kein Netzwerk-Listener), dann wechselt der Kern selbst zu UID/GID `smarthome` (Standard 10000) und spricht mit dem Launcher über ein geerbtes `socketpair`.
  - Launcher-Protokoll (JSON-Zeilen): `{"op":"start","plugin_id":"…"}` → Launcher liest Manifest **selbst** aus den festen Plugin-Verzeichnissen (nimmt keine Pfade vom Kern an), vergibt UID `20000 + n` (persistente Zuordnung in `<data>/launcher/uids.json`, nur root lesbar), legt `<data>/plugins/<id>/` mit Besitzer = Plugin-UID, 0700 an, erzeugt Socket-Verzeichnis-Eintrag mit passendem Besitzer, startet den Prozess mit `SysProcAttr.Credential{Uid,Gid}`, `Setpgid`, leerer Umgebung bis auf `SMARTHOME_PLUGIN_SOCKET`, `SMARTHOME_PLUGIN_DATA`, `HOME`, `LANG`; `{"op":"stop","plugin_id":"…"}`; Ereignis `{"event":"exit","plugin_id":"…","code":n}`.
  - Dateirechte, die der Kern beim Start setzt: `<data>/smarthome.db*`, `<data>/secret.key`, `<data>/backups/` → Besitzer `smarthome`, 0600/0700.
  - Nicht-root-Start (macOS, `--dev`, Binary ohne root): `ExecLauncher`, Gesundheitswarnung `plugin_isolation_disabled` (Task 17).

- [ ] **Step 1: Write failing tests**

```go
func TestLauncherRejectsUnknownPlugin(t *testing.T)        // op start mit id ohne Manifest → Fehler
func TestLauncherIgnoresPathsFromCore(t *testing.T)        // zusätzliche Felder executable/dir werden abgelehnt
// linux, als root im Container:
func TestPluginRunsAsOwnUID(t *testing.T)                  // Testplugin meldet os.Getuid() via Log → 20000+n, ≠ Kern-UID
func TestPluginCannotReadDatabaseOrKey(t *testing.T)       // Testplugin versucht open(<data>/smarthome.db) und secret.key → EACCES
func TestPluginCannotReadOtherPluginData(t *testing.T)
```

- [ ] **Step 2: Run** `go test ./internal/launcher/...` (macOS: nur Protokolltests) – FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** – PASS (Linux-Tests in Task 22 im Container).
- [ ] **Step 5: Commit** `feat(plugins): privilegierter Launcher, eigene UID je Plugin`

---

### Task 10: Simulator-Plugin mit eigener UI-Seite

**Files:**
- Create: `cmd/plugin-simulator/main.go`, `cmd/plugin-simulator/devices.go`, `plugins/simulator/plugin.yaml`, `plugins/simulator/schema.json`, `plugins/simulator/ui/control.js`, `plugins/simulator/i18n/de.json`, `plugins/simulator/i18n/en.json`, `internal/plugins/assets.go`
- Test: `cmd/plugin-simulator/devices_test.go`, `internal/plugins/assets_test.go`

**Interfaces:**
- Consumes: `pluginsdk`, Host-Actions.
- Produces:
  - Simulierte Geräte (Spec 7.7, feste externe IDs, damit Tests stabil sind): `sim-lamp` (light, dimmbar, Farbtemperatur), `sim-double-switch` (2× switch), `sim-plug` (switch, `display_hint: outlet`), `sim-lock` (lock), `sim-camera` (camera; Snapshot = eingebettetes PNG 640×360), `sim-temp` (sensor °C + sensor Batterie %), `sim-door` (binary_sensor door), `sim-thermostat` (climate), `sim-tv` (media_player, im Standardzustand aus/unavailable für „erwartet offline"-Tests). Kennungen: `sim-lamp` hat `mac=02:00:00:00:00:01` (für Merge-Tests mit HA-Fixtures).
  - Konfiguration (`schema.json`): `{"failure_mode": "none"|"no_confirm"|"unavailable", "event_interval_seconds": 0..3600}` – `no_confirm`: Befehle werden angenommen, aber kein `StateUpdate` (Health-Tests).
  - Actions: `trigger_event{external_capability_id, reported}` (setzt beliebigen Zustand), `set_failure_mode{mode}`.
  - UI-Seite `sim-control-page`: Web Component (reines JS, kein Framework), listet Simulator-Geräte und löst `trigger_event` aus; spricht nur `window.smarthome.pluginAction(pluginId, action, payload)` (wird vom Frontend bereitgestellt, Task 20).
  - `internal/plugins/assets.go`: `(*Host).ServeAsset(w, r, pluginID, path)` – liefert nur Dateien, die im Manifest unter `ui.pages[].script` oder im Verzeichnis `ui/` liegen, mit `Content-Type` nach Endung, `Cache-Control: no-cache`; Pfade mit `..` → 404.

- [ ] **Step 1: Write failing tests**

```go
func TestSimulatorLampFollowsCommands(t *testing.T) // turn_on → State on=true; set_brightness 40 → brightness 40
func TestSimulatorNoConfirmMode(t *testing.T)       // failure_mode no_confirm → kein State nach Command
func TestAssetPathTraversalRejected(t *testing.T)   // "../plugin.yaml" → 404
func TestAssetOnlyFromUIDir(t *testing.T)
```

- [ ] **Step 2: Run** – FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** – PASS.
- [ ] **Step 5: Commit** `feat(plugins): Simulator-Plugin mit Steuerpult-Seite`

---

### Task 11: Home-Assistant-Brücke

**Files:**
- Create: `cmd/plugin-hass/main.go`, `cmd/plugin-hass/client.go`, `cmd/plugin-hass/mapping.go`, `cmd/plugin-hass/services.go`, `plugins/hass/plugin.yaml`, `plugins/hass/schema.json`, `cmd/plugin-hass/testdata/*.json`
- Test: `cmd/plugin-hass/mapping_test.go`, `cmd/plugin-hass/client_test.go`

**Interfaces:**
- Consumes: `pluginsdk`.
- Produces:
  - Konfiguration: `{"url": "http://192.168.178.44:8123" (format uri, Pflicht), "token": (format password, Pflicht), "mode": "read_only"|"control" (Standard "read_only")}`.
  - WebSocket-Ablauf gegen `<url>/api/websocket`: `auth` → `config/area_registry/list`, `config/device_registry/list`, `config/entity_registry/list`, `get_states` → `subscribe_events` (`state_changed`, `device_registry_updated`, `entity_registry_updated` → neu einlesen, entprellt 2 s). Bibliothek `github.com/coder/websocket`.
  - Abbildung (`mapping.go`, rein und testbar): `func MapRegistry(areas, devices, entities, states) []pluginsdk.Device`
    - HA-Gerät → Gerät (`ExternalID = device_id`), Entitäten ohne Gerät → je eigenes Gerät (`ExternalID = "entity:" + entity_id`); deaktivierte Entitäten (`disabled_by != null`) ausgelassen; versteckte (`hidden_by`) übernommen.
    - Domain → CapType: `light, switch, lock, cover, climate, fan, vacuum, sensor, binary_sensor, camera, media_player, button, number, select` 1:1; `alarm_control_panel → alarm`; `scene, script → button`; `input_boolean → switch`; `input_number → number`; `input_select → select`; alles andere → `generic`.
    - `device_class`/`original_device_class` → `DisplayHint` (`outlet`, `door`, `window`, `motion`, `moisture→water`, `temperature`, `humidity`, `battery` …).
    - Kennungen: `connections` `["mac", v]` → `mac`; `identifiers` mit Präfix `zigbee2mqtt_0x…` oder `["zha", ieee]` → `ieee`; `["matter", …]` → `matter`; `serial_number` → `serial`; `name_by_user || name` → `name`.
    - `SuggestedArea`: Raumname aus Entität-Area, sonst Geräte-Area.
    - Zustand → `reported`: `state` + relevante Attribute je Typ (light: `on`, `brightness` 0..100 (aus 0..255 gerundet), `color_temp_kelvin`, `rgb`; lock: `locked`; climate: `mode`, `target_temperature`, `current_temperature`, `hvac_action` falls vorhanden; sensor: `value`, `unit`; …); `unavailable` → Availability unavailable, `unknown` → unknown.
    - `ConfirmsState=false` für `climate` ohne `hvac_action`-Attribut, `button`, `scene`, `script`.
  - Befehle → `call_service` (`services.go`, Tabelle je CapType/Befehl, z. B. `light.set_brightness{value}` → `light.turn_on{brightness_pct}`, `lock.unlock` → `lock.unlock`, `button.press` → je Domain `button.press`/`scene.turn_on`/`script.turn_on`). Im Modus `read_only` → `CommandResult{ok:false, error_code:"read_only"}`.
  - Snapshot: `GET <url>/api/camera_proxy/<entity_id>` mit Bearer-Token.
  - Verbindung: Abbruch → alle Fähigkeiten `unavailable`, Wiederverbindung 1 s … max 60 s; HA beim Start nicht erreichbar → Plugin meldet `Ready` trotzdem (Geräte aus letztem Lauf bleiben im Kern mit `unknown`), versucht weiter.
  - Größenordnung: Collins Instanz (≈ 220 Geräte, ≈ 1 900 Entitäten) – Initialimport < 10 s, kein Zustandsupdate wird pro Entität einzeln an die DB geschrieben, sondern über den Kern-Pfad aus Task 5/18.

- [ ] **Step 1: Write failing tests** (Fixtures in `testdata/` aus anonymisierten Registry-Dumps: FRITZ!-Gerät mit `connections mac`, Hue Bridge mit gleicher MAC, Z2M-Gerät, Matter-Schloss, Entität ohne Gerät, deaktivierte Entität, `unavailable`-Zustand)

```go
func TestMapDomainToCapType(t *testing.T)
func TestMapIdentifiers(t *testing.T)            // mac normalisiert, zigbee2mqtt_0x00158d… → ieee 00158d…
func TestDisabledEntitiesSkipped(t *testing.T)
func TestStandaloneEntityBecomesDevice(t *testing.T)
func TestUnavailableMapsToAvailability(t *testing.T)
func TestBrightnessScaling(t *testing.T)         // 255 → 100, 128 → 50
func TestReadOnlyModeRejectsCommands(t *testing.T)
func TestServiceCallMapping(t *testing.T)        // light set_brightness 40 → {"domain":"light","service":"turn_on","service_data":{"brightness_pct":40},"target":{"entity_id":…}}
func TestReconnectAfterDrop(t *testing.T)        // Fake-HA-Server (httptest + websocket) schließt Verbindung → Fähigkeiten unavailable → neu verbunden → available (Review Focus 2)
func TestStartsWhileHAUnreachable(t *testing.T)  // Ready wird gesendet, Wiederverbindungsversuche laufen
func TestInitialImportPerformance(t *testing.T)  // synthetische 220 Geräte / 1900 Entitäten → MapRegistry < 500 ms
```

- [ ] **Step 2: Run** – FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** – PASS.
- [ ] **Step 5: Manueller Test gegen Collins HA (nur lesen):** Collin legt in HA einen eigenen Benutzer + Long-Lived-Token an (einzige Änderung an HA, Spec 3). Kern lokal mit `--dev` starten, Plugin konfigurieren (`mode: read_only`), prüfen: Geräteanzahl ≈ 219, FRITZ!-Internetschalter hängen an den echten Geräten, Zustände live. Ergebnis im Plan-Fortschritt notieren.
- [ ] **Step 6: Commit** `feat(plugins): Home-Assistant-Brücke (nur lesen/steuern)`

---

## Meilenstein C – API

### Task 12: HTTP-Server, Anmeldung, Sitzungen, Endgeräte, Middleware

**Files:**
- Create: `internal/api/server.go`, `internal/api/errors.go`, `internal/api/middleware.go`, `internal/api/auth_handlers.go`, `internal/identity/sessions.go`, `internal/identity/clients.go`, `internal/identity/setup.go`, `internal/store/migrations/0008_sessions.sql`
- Test: `internal/api/auth_test.go`, `internal/api/middleware_test.go`, `internal/identity/sessions_test.go`

**Interfaces:**
- Consumes: Identity, Settings.
- Produces:
  - Router `chi`, Präfix `/api/v1`, JSON überall, `api.NewServer(deps Deps) http.Handler`; `Deps` bündelt alle Services (wird in späteren Tasks erweitert).
  - Fehlerformat (Global Constraints); Codes u. a. `unauthenticated`, `forbidden`, `not_found`, `invalid_input`, `confirmation_required`, `pin_invalid`, `unavailable`, `account_locked`, `totp_required`, `rate_limited`, `conflict`.
  - Tabellen: `clients(id, user_id REFERENCES users ON DELETE CASCADE, name, user_agent, form_factor_override TEXT NULL CHECK(... IN ('phone','tablet','desktop')), created_at, last_seen_at, revoked INTEGER)`, `sessions(id_hash PRIMARY KEY, user_id, client_id REFERENCES clients ON DELETE CASCADE, created_at, last_seen_at, expires_at, mfa_passed INTEGER)`.
  - Cookies: `sh_session` (zufällig 32 Byte, in DB nur SHA-256, HttpOnly, SameSite=Lax, Secure wenn Anfrage HTTPS laut Proxy), Laufzeit 30 Tage gleitend; `sh_client` (Client-ID, HttpOnly, 400 Tage).
  - Endpunkte:
    - `GET /auth/state` → `{setup_required, authenticated, user?, mfa_pending}`
    - `POST /auth/setup` `{username, password, display_name, locale}` – nur wenn keine Benutzer existieren; legt Admin an; danach 2FA-Einrichtung erzwungen (Task 13).
    - `POST /auth/login` `{username, password}` → Sitzung; `mfa_pending`, falls 2FA aktiv.
    - `POST /auth/logout`
    - `GET /me`, `PATCH /me` (`display_name`, `locale`), `POST /me/password` `{current, new}` (min. 10 Zeichen), `POST /me/pin` `{password, pin}` (4–8 Ziffern).
    - `GET /me/clients` (sortiert `last_seen_at DESC`), `PATCH /me/clients/{id}` (`name`, `form_factor_override`), `DELETE /me/clients/{id}` (widerruft Sitzungen), `POST /me/clients/{id}/copy-settings-to/{target}`; Admin: `GET /admin/users/{id}/clients`, `DELETE …`.
  - Middleware (Reihenfolge): `RealIP` (nur aus `X-Forwarded-For`, wenn Remote-Adresse in `settings.trusted_proxies` – CIDR-Liste, Standard leer) → Sicherheitsheader (`Content-Security-Policy: default-src 'self'; img-src 'self' data: blob:; …`, `X-Content-Type-Options`, `Referrer-Policy: same-origin`, `Frame-Options` nur für Kern-Seiten) → `Origin`-Prüfung für alle nicht-GET-Methoden und WebSocket-Upgrade (Origin muss Host entsprechen oder in `settings.allowed_origins`) → Authentifizierung (Sitzung oder `Authorization: Bearer`) → `RequireAdmin` für `/admin/*`.
  - Auth-Kontext: `api.ActorFrom(ctx) policy.Actor`.

- [ ] **Step 1: Write failing tests**

```go
func TestSetupOnlyOnce(t *testing.T)                 // zweites /auth/setup → 409 conflict
func TestLoginSetsHttpOnlyCookie(t *testing.T)
func TestSessionStoredHashed(t *testing.T)           // DB enthält nicht das Cookie-Token
func TestUnauthenticatedGets401(t *testing.T)        // /api/v1/devices ohne Sitzung → 401 unauthenticated
func TestPostWithForeignOriginRejected(t *testing.T) // Origin: https://evil.example → 403
func TestRealIPOnlyFromTrustedProxy(t *testing.T)    // XFF ignoriert ohne trusted_proxies; mit 192.168.178.0/24 → Client-IP aus XFF
func TestNonAdminCannotAccessAdmin(t *testing.T)
func TestRevokeClientEndsSession(t *testing.T)
func TestPasswordMinLength(t *testing.T)
```

- [ ] **Step 2: Run** `go test ./internal/api/... ./internal/identity/...` – FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** – PASS.
- [ ] **Step 5: Commit** `feat(api): HTTP-Server, Anmeldung, Sitzungen, Endgeräte, Sicherheits-Middleware`

---

### Task 13: Sicherheitspaket – 2FA, Sperre, Tokens, Einladungen

**Files:**
- Create: `internal/identity/totp.go`, `internal/identity/lockout.go`, `internal/identity/tokens.go`, `internal/identity/invites.go`, `internal/api/security_handlers.go`, `internal/store/migrations/0009_security.sql`
- Test: `internal/identity/totp_test.go`, `internal/identity/lockout_test.go`, `internal/identity/tokens_test.go`, `internal/api/security_test.go`

**Interfaces:**
- Consumes: Task 12, `policy.TokenScope`, `secrets.Box`.
- Produces:
  - TOTP (`pquerna/otp`, SHA1, 6 Ziffern, 30 s, ±1 Schritt), Geheimnis versiegelt in `users.totp_secret`; 10 Wiederherstellungscodes (Argon2id-Hashes, einmalig).
  - 2FA-Pflicht: Admins immer; Benutzer mit einer Rolle `require_2fa=1`. Ohne eingerichtete 2FA erlaubt eine solche Sitzung nur `/auth/*`, `/me/totp/*`.
  - Endpunkte: `POST /me/totp/begin` → `{secret, otpauth_url}`; `POST /me/totp/confirm` `{code}` → `{recovery_codes}`; `POST /auth/mfa` `{code | recovery_code}`; Admin: `POST /admin/users/{id}/totp/reset`.
  - Sperre: 5 Fehlversuche (Passwort, TOTP oder PIN) pro Konto in 15 min → Konto 15 min gesperrt (`account_locked`); zusätzlich 10 Anmeldeversuche/min pro Client-IP (`rate_limited`). Erfolgreiche Anmeldung setzt Kontozähler zurück. Werte in Settings.
  - Tokens: Tabelle `api_tokens(id, user_id REFERENCES users ON DELETE CASCADE, name, token_hash, scope_json, expires_at NULL, created_at, last_used_at)`; Format `sh_<32 Byte base62>`, nur einmal angezeigt; `Authorization: Bearer` → `Actor{Kind: ActorToken, Scope: &scope}`; Endpunkte nur Admin: `GET /admin/tokens` (sortiert `created_at DESC`), `POST /admin/tokens` `{user_id, name, scope, expires_at}`, `DELETE /admin/tokens/{id}`. Dienstkonten = Benutzer mit `kind=service` (über `/admin/users`).
  - Einladungen: Tabelle `invites(id, token_hash, role_ids_json, expires_at, created_by, used_at, used_by)`; `POST /admin/invites` `{role_ids, expires_in_hours (1..720)}` → `{url}` (`/invite/<token>`); `GET /admin/invites` (sortiert `created_at DESC`); `DELETE …`; öffentlich: `GET /auth/invite/{token}` → `{valid, require_2fa}`, `POST /auth/invite/{token}` `{username, display_name, password}` → Konto + Sitzung, Einladung verbraucht.

- [ ] **Step 1: Write failing tests**

```go
func TestAdminMustEnrollTOTP(t *testing.T)            // Admin-Login ohne 2FA → nur /me/totp/* erlaubt, /devices → 403 totp_required
func TestTOTPLoginFlow(t *testing.T)                  // korrekter Code → mfa_passed; falscher → Fehler, zählt in Sperre
func TestRecoveryCodeSingleUse(t *testing.T)
func TestAccountLockAfterFiveFailures(t *testing.T)   // 5 falsche Passwörter → 6. (auch korrekt) = account_locked; nach 15 min (Fake-Uhr) ok
func TestIPRateLimit(t *testing.T)
func TestTokenShownOnceAndHashed(t *testing.T)
func TestReadOnlyTokenCannotControl(t *testing.T)
func TestExpiredTokenRejected(t *testing.T)
func TestInviteCreatesUserWithRoles(t *testing.T)
func TestInviteSingleUseAndExpiry(t *testing.T)
```

- [ ] **Step 2: Run** – FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** – PASS.
- [ ] **Step 5: Commit** `feat(security): TOTP, Kontosperre, eingeschränkte Tokens, Einladungen`

---

### Task 14: Geräte-API, Verwaltungs-API, WebSocket

**Files:**
- Create: `internal/api/device_handlers.go`, `internal/api/admin_handlers.go`, `internal/api/plugin_handlers.go`, `internal/api/ws.go`
- Test: `internal/api/devices_test.go`, `internal/api/admin_test.go`, `internal/api/ws_test.go`

**Interfaces:**
- Consumes: Tasks 3–13.
- Produces:
  - Benutzer: `GET /devices` → `[]DeviceView` (Task 5), `GET /devices/{id}`, `POST /capabilities/{id}/command` `{name, args, confirm, pin}` → `{pending, skipped}`, `GET /capabilities/{id}/snapshot` (Kamera: Level ≥ View, Proxy über Host, `Cache-Control: no-store`), `GET /areas` (nur Räume mit sichtbaren Geräten).
  - Admin (alle schreibenden Aufrufe → `audit.Record`):
    - `/admin/users` (CRUD, `role_ids`), `/admin/roles` (CRUD), `/admin/grants` (CRUD; `GET` mit Filter `user_id|role_id|target_id`), `GET /admin/users/{id}/effective` → je sichtbarem Gerät/Fähigkeit aufgelöste Stufe **und** welche Freigabe gewirkt hat (`{capability_id, level, via: {grant_id, target, subject}}`) – Spec 7.8 „was darf Benutzer X?".
    - `/admin/areas` (CRUD, `position`), `GET /admin/devices` (alle, inkl. `unassigned_only=true` für „ohne Raum", Spec 7.14), `PATCH /admin/devices/{id}`, `DELETE /admin/devices/{id}`, `PATCH /admin/capabilities/{id}`, `POST /admin/devices/{id}/merge` `{from_id}`, `POST /admin/capabilities/{id}/assign` `{device_id}`, `POST /admin/capabilities/{id}/split`, `GET /admin/merge-suggestions`, `POST …/{id}/accept|reject`, `/admin/groups` (CRUD).
    - `GET /admin/audit` (Filter, Cursor, sortiert `ts DESC`).
    - Plugins: `GET /admin/plugins`, `POST /admin/plugins/{id}/enable|disable`, `GET|PUT /admin/plugins/{id}/config`, `GET /plugins/{id}/manifest-ui` (Seiten/Actions, die der Benutzer sehen darf), `POST /plugins/{id}/actions/{action}` (prüft `min`), `GET /plugins/{id}/assets/*`.
    - Settings: `GET|PATCH /admin/settings` (`trusted_proxies`, `allowed_origins`, Fristen, Aufbewahrungen, Backup-Plan; unbekannte Schlüssel → 400).
  - WebSocket `GET /api/v1/ws` (Sitzung oder Token): Nachrichten Client→Server `{"id":1,"type":"subscribe","capability_ids":[…]}`, `{"id":2,"type":"unsubscribe","capability_ids":[…]}`; Server→Client `{"type":"state","capability_id","device_id","availability","reported","desired","pending"}`, `{"type":"access_changed"}` (Client lädt `/devices` neu), `{"type":"device_changed","device_id"}`, `{"type":"health","summary":…}`, `{"type":"ack","id"}`, `{"type":"error","id","code"}`.
    - Abonnieren nur von Fähigkeiten mit Level ≥ View (andere stillschweigend verworfen und in `ack.rejected` gezählt, ohne IDs zu bestätigen).
    - Die sichtbare Menge pro Verbindung wird neu berechnet bei `KindPolicyChanged`, `KindDeviceChanged` und zum Zeitpunkt `Engine.NextBoundary` (Timer) – danach `access_changed` (Review Focus 1).
    - Koaleszieren: pro Fähigkeit höchstens 1 Nachricht je 100 ms, letzter Zustand gewinnt (Review Focus 3).
    - Ping alle 30 s; langsamer Client (Sendepuffer voll > 5 s) wird getrennt.

- [ ] **Step 1: Write failing tests**

```go
func TestGuestScenarioAPI(t *testing.T)            // Abnahme 7.11: Rolle Gast control auf sim-lock, keine Kamera; GET /devices ohne Kamera; snapshot → 404; unlock ohne confirm → confirmation_required; mit confirm → 200; Audit-Eintrag vorhanden
func TestCapabilityExceptionHiddenEverywhere(t *testing.T) // Abnahme 7.11 Funktions-Ausnahme: fehlt in /devices, WS-subscribe abgelehnt
func TestEffectiveRightsShowsWinningGrant(t *testing.T)
func TestAdminWritesAreAudited(t *testing.T)
func TestPluginActionRespectsMin(t *testing.T)     // Nicht-Admin → 403 für min: admin
func TestWSRejectsInvisibleSubscriptions(t *testing.T)
func TestWSStopsAfterGrantExpires(t *testing.T)    // Review Focus 1: Fake-Uhr, Grant endet → access_changed, danach keine state-Nachrichten
func TestWSAccessChangedOnRoleChange(t *testing.T)
func TestWSCoalescesBursts(t *testing.T)           // 100 States in 50 ms → ≤ 2 Nachrichten, letzte = letzter Zustand
func TestUnknownSettingRejected(t *testing.T)
```

- [ ] **Step 2: Run** – FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** – PASS.
- [ ] **Step 5: Commit** `feat(api): Geräte-, Verwaltungs-, Plugin-API und gefilterter WebSocket`

---

## Meilenstein D – Dashboards, Gesundheit, Betrieb

### Task 15: Zugriffslisten (Dashboards/Apps) und Dashboards

**Files:**
- Create: `internal/dashboards/access.go`, `internal/dashboards/dashboards.go`, `internal/dashboards/templates.go`, `internal/dashboards/generate.go`, `internal/dashboards/nav.go`, `internal/api/dashboard_handlers.go`, `internal/store/migrations/0010_dashboards.sql`
- Test: `internal/dashboards/access_test.go`, `internal/dashboards/generate_test.go`, `internal/dashboards/nav_test.go`, `internal/api/dashboards_test.go`

**Interfaces:**
- Consumes: Registry (`ListVisible`, `OnDeviceMerged`), Identity (Clients).
- Produces:
  - Tabellen: `access_entries(resource_kind CHECK(... IN ('dashboard','app')), resource_id, user_id NULL, role_id NULL, allowed INTEGER)`, `dashboards(id, slug UNIQUE, title, icon, nav_icon NULL, show_in_sidebar INTEGER, position INTEGER, template TEXT NULL, created_at)`, `dashboard_layouts(dashboard_id REFERENCES dashboards ON DELETE CASCADE, form_factor CHECK(... IN ('phone','tablet','desktop')), layout_json, PRIMARY KEY(dashboard_id, form_factor))`, `nav_prefs(user_id, client_id NULL, dashboard_id, visible INTEGER, position INTEGER)`, `start_prefs(user_id, client_id NULL, dashboard_id)`.
  - `dashboards.CanOpen(ctx, kind, id string, s policy.Subject) bool` – Admin immer; Benutzereintrag schlägt Rolleneintrag; Rollen: erlaubt, wenn eine erlaubt; Standard nein (Spec 7.3).
  - Vorlagen (`templates.go`, Reihenfolge = Spec-Liste): `lighting` (Beleuchtung, `mdi:lightbulb-group`), `energy`, `todo`, `calendar`, `media` (`mdi:television-play`), `security` (`mdi:shield-home`), `climate` (Raumklima, `mdi:thermostat`), `health` (Wartung/Health, `mdi:heart-pulse`). `energy`, `todo`, `calendar` sind im Fundament `available=false` (nicht anlegbar, Spec 7.13).
    - Zuordnung über effektive Darstellungsart (Spec 7.13): lighting = Darstellungsart `light` (inkl. Gruppen); media = `media_player`; security = `lock`, `alarm`, `camera`, Darstellungsarten `door`, `window`, `motion`, `water`; climate = `climate`, `fan`, Darstellungsarten `temperature`, `humidity`, `air_quality`, `heating`; health = Sonderseite (Task 17-Daten).
  - Erster Start: lege `lighting`, `media`, `security`, `climate`, `health` an, Zugriff: Rolle-unabhängig nur Admins (Admin vergibt danach Zugriff).
  - `GET /dashboards/templates` → alle Vorlagen inkl. bereits gelöschter (Spec: „immer wieder vorgeschlagen"), Feld `exists`.
  - Layout: `type Layout struct { Sections []Section }`, `Section{Title string; AreaID string; Widgets []Widget}`, `Widget{Kind ("capability"|"group"|"health_summary"|"health_list"|"placeholder"); CapabilityID string; ReadOnly bool}`.
    - `Generate(template string, visible []devices.DeviceView, ff FormFactor) Layout` – rein; Abschnitte je Raum (Raumreihenfolge, „ohne Raum" zuletzt), Widgets nach Gerätename; `ReadOnly = Level < Control`; Fähigkeiten ohne Sichtrecht kommen nicht vor; phone: ein Widget pro Zeile/kompakt markiert (`Section.Compact=true`), tablet/desktop: gleiche Struktur (Frontend ordnet in Spalten).
    - Vorlagen-Dashboards werden zur Laufzeit erzeugt (`template != NULL`); eigene Dashboards (`template = NULL`) haben gespeicherte Layouts; Fallback-Reihenfolge, wenn ein Typ fehlt: phone → tablet → desktop, tablet → desktop, desktop → tablet → phone.
    - Eigene Dashboards im Fundament: anlegbar (leer, Platzhalter-Widget „Editor folgt"), Eigenschaften bearbeitbar; Inhaltseditor folgt in Teilprojekt 3.
  - Endpunkte: Admin `POST /admin/dashboards` `{title, icon, nav_icon, show_in_sidebar, slug?, template?}` (Slug aus Titel, ASCII, eindeutig mit `-2` …), `PATCH`, `DELETE`, `PUT /admin/dashboards/{id}/access` `[{user_id|role_id, allowed}]`; Benutzer `GET /dashboards` (nur öffnbare, sortiert nach effektiver Navigation), `GET /dashboards/{slug}?form_factor=phone` → `{dashboard, layout}` (403 `not_found` wenn nicht öffnbar).
  - Navigation & Start (Spec 7.13): `GET /me/navigation?client_id=` → `{items:[{dashboard_id, title, icon, nav_icon, visible, position}], start_dashboard_id}`; Auflösung je Feld: Endgerät → Benutzer → Dashboard-Vorgabe (`show_in_sidebar`, `position`); Standardreihenfolge: Vorlagen in Spec-Reihenfolge, danach eigene alphabetisch. `PUT /me/navigation` `{client_id|null, items:[{dashboard_id, visible, position}]}`, `PUT /me/start` `{client_id|null, dashboard_id|null}`; Start-Dashboard ohne Zugriff → wird ignoriert (nächstes öffnbares).
  - Merge-Hook: Verweise auf `fromID` in gespeicherten Layouts → `intoID`.

- [ ] **Step 1: Write failing tests**

```go
func TestCanOpenUserBeatsRole(t *testing.T)
func TestDefaultDashboardsCreatedOnce(t *testing.T)
func TestDeletedTemplateStillOffered(t *testing.T)
func TestGenerateLightingIncludesOutletDisplayedAsLight(t *testing.T)
func TestGenerateHidesInvisibleAndMarksReadOnly(t *testing.T)
func TestGenerateSectionOrder(t *testing.T)
func TestLayoutFallbackOrder(t *testing.T)
func TestNavigationResolution(t *testing.T)       // Endgerät-Wert schlägt Benutzer-Wert schlägt Vorgabe; nicht gesetzte Felder erben
func TestStartDashboardWithoutAccessIgnored(t *testing.T)
func TestSlugUniqueness(t *testing.T)             // "Wohnzimmer" zweimal → wohnzimmer, wohnzimmer-2; "Küche" → kueche
func TestDashboardNotOpenableIs404(t *testing.T)
```

- [ ] **Step 2: Run** – FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** – PASS.
- [ ] **Step 5: Commit** `feat(dashboards): Zugriffslisten, Standard-Dashboards, Layouts je Endgeräte-Typ, Navigation`

---

### Task 16: Historie

**Files:**
- Create: `internal/history/writer.go`, `internal/history/query.go`, `internal/store/migrations/0011_history.sql`
- Test: `internal/history/writer_test.go`

**Interfaces:**
- Consumes: Bus (`KindState`).
- Produces:
  - Tabelle `state_history(capability_id, ts, availability, reported)`, Index `(capability_id, ts)`.
  - `history.NewWriter(db, bus, cfg) *Writer`; `Run(ctx)` – sammelt Ereignisse, schreibt alle 1 s oder ab 500 Zeilen in einer Transaktion; überspringt Einträge, deren `reported` und `availability` unverändert sind; Attribute mit Präfix `diag_` (Plugins kennzeichnen Rauschwerte so) werden vor dem Speichern entfernt.
  - Aufbewahrung: Standard 10 Tage, je CapType einstellbar (`settings.history_retention_days`, `history_retention_overrides`), Bereinigung stündlich.
  - `GET /capabilities/{id}/history?from&to` (Level ≥ View, sortiert `ts ASC`, max. 10 000 Punkte).

- [ ] **Step 1: Write failing tests**

```go
func TestWriterBatches(t *testing.T)               // 1 000 Ereignisse → ≤ 3 Transaktionen
func TestWriterSkipsUnchanged(t *testing.T)
func TestWriterStripsDiagAttributes(t *testing.T)
func TestCommandLatencyUnderFlood(t *testing.T)    // Review Focus 3: 200 States/s über 5 s parallel, Execute-Latenz p99 < 200 ms (Fake-Dispatcher)
func TestRetentionPrune(t *testing.T)
```

- [ ] **Step 2–4:** FAIL → Implement → PASS.
- [ ] **Step 5: Commit** `feat(history): gebündelte Historie mit Aufbewahrung`

---

### Task 17: Gesundheit und Metriken

**Files:**
- Create: `internal/health/devices.go`, `internal/health/platform.go`, `internal/health/service.go`, `internal/health/metrics.go`, `internal/api/health_handlers.go`
- Test: `internal/health/devices_test.go`, `internal/health/platform_test.go`, `internal/api/health_test.go`

**Interfaces:**
- Consumes: Registry, Host (`List`), Bus (`KindHealth`, `KindState`, `KindPluginStatus`), Audit (fehlgeschlagene Anmeldungen), `type BackupInfo interface { LastBackup(ctx) (time.Time, bool) }` (hier definiert, in Task 18 von `backup` implementiert und verdrahtet; bis dahin Stub ohne `backup_old`-Prüfung).
- Produces:
  - `type Problem struct { Kind, Severity ("warning"|"problem"), CapabilityID, DeviceID, PluginID, Since time.Time, Detail map[string]any }`.
  - Geräteprüfungen (Spec 7.12), alle 30 s und ereignisgetrieben:
    - `unavailable` (Severity problem) – nach 2 min durchgehend nicht verfügbar.
    - `unresponsive` – letztes `command_unconfirmed` < 24 h; `Detail.failure_rate` = unbestätigte/gesamt der letzten 7 Tage.
    - `stale` – `last_seen_at` älter als `stale_after_seconds` bzw. Standard je Typ: `sensor` 6 h, sonst keine Prüfung.
    - `battery_low` – Batterie-Sensor < 20 % (Warnung), < 10 % (Problem); `signal_weak` – Attribut `linkquality` < 30 (Warnung), falls vorhanden.
    - Ausgenommen: `expected_offline=1` oder aktuelle Zeit in `offline_windows` (`[{"days":[1..7],"from":"22:00","to":"07:00"}]`, über Mitternacht erlaubt, Zeitzone des Servers).
  - Plattformprüfungen: Plugin-Status (`plugin_down`, `plugin_restarting`, letzte Fehlermeldung), HA-Brücke getrennt, `disk_low` (< 10 % frei im Datenverzeichnis), Speicher (RSS aus `/proc/self/status` bzw. `runtime.MemStats`), DB-Größe, `backup_old` (> 48 h), Sicherheit: `admin_without_2fa`, `plugin_isolation_disabled`, `insecure_external_access` (Anfrage kam über Proxy mit `X-Forwarded-Proto: http` von nicht-privater IP), `many_failed_logins` (> 20 in 1 h).
  - Kennzahlen: Anteil verfügbarer Geräte, Probleme je Raum und je Plugin, Tageswerte 30 Tage (Tabelle `health_daily(day, available_ratio, problems)`).
  - Gesamtzustand: `ok` / `warning` / `problem` (schwerstes offenes Problem).
  - Endpunkte: `GET /health` → für Admins alles; für andere nur Geräteprobleme sichtbarer Fähigkeiten, keine Plattform-/Sicherheitsdaten; Probleme sortiert Severity (problem vor warning), dann `Since ASC`; Filter `area_id`, `plugin_id`, `kind`.
  - `GET /metrics` – Prometheus-Format, nur Token mit `scope.metrics=true`; Metriken `smarthome_capabilities{availability}`, `smarthome_plugin_up{plugin}`, `smarthome_plugin_restarts_total{plugin}`, `smarthome_commands_total{result}`, `smarthome_health_problems{kind,severity}`, `smarthome_events_dropped_total` + Go-Laufzeit.
  - Gesundheitsereignisse über den Bus (`KindHealth`) für spätere Automationen.

- [ ] **Step 1: Write failing tests**

```go
func TestUnavailableAfterTwoMinutes(t *testing.T)
func TestExpectedOfflineSuppressed(t *testing.T)      // sim-tv unavailable + expected_offline → kein Problem (Abnahme 7.12)
func TestOfflineWindowAcrossMidnight(t *testing.T)
func TestUnresponsiveFromNoConfirm(t *testing.T)      // Simulator failure_mode no_confirm → unresponsive nach Frist (Abnahme 7.12)
func TestBatteryThresholds(t *testing.T)
func TestPluginCrashVisible(t *testing.T)             // Abnahme 7.12
func TestGuestSeesNoPlatformData(t *testing.T)        // Abnahme 7.12
func TestMetricsRequiresMetricsScope(t *testing.T)
func TestProblemsSortOrder(t *testing.T)
```

- [ ] **Step 2–4:** FAIL → Implement → PASS.
- [ ] **Step 5: Commit** `feat(health): Geräte- und Plattformgesundheit, Prometheus-Metriken`

---

### Task 18: Datensicherung, Wiederherstellung, Export/Import

**Files:**
- Create: `internal/backup/backup.go`, `internal/backup/restore.go`, `internal/backup/export.go`, `internal/backup/import.go`, `internal/api/backup_handlers.go`
- Modify: `cmd/smarthome/main.go` (Unterbefehle `restore <datei>`, `export <verzeichnis>`, `import <verzeichnis> [--dry-run]`)
- Test: `internal/backup/backup_test.go`, `internal/backup/export_test.go`

**Interfaces:**
- Produces:
  - Sicherung: `VACUUM INTO <data>/backups/smarthome-YYYYMMDD-HHMMSS.db`, dazu Plugin-Konfigurationen sind in der DB enthalten; `secret.key` wird **nicht** mitgesichert, sondern einmalig als „Wiederherstellungsschlüssel" in der Oberfläche angezeigt/heruntergeladen (Hinweis in UI). Plan: täglich 03:30, 7 Stück behalten (Settings `backup_schedule`, `backup_keep`, optional `backup_target_dir` für ein eingehängtes Ziel außerhalb des Servers).
  - Wiederherstellen: `POST /admin/backups/{name}/restore` bzw. Upload `POST /admin/backups/upload` → Datei wird nach `<data>/restore-pending.db` gelegt, Kern beendet sich mit Code 75; beim Start: Integritätsprüfung (`PRAGMA integrity_check`), aktuelle DB nach `backups/pre-restore-*.db`, dann ersetzen. Container-Restart-Policy startet neu.
  - `GET /admin/backups` (sortiert neueste zuerst), `POST /admin/backups` (sofort), `GET /admin/backups/{name}/download`, `DELETE`.
  - Export (YAML, `gopkg.in/yaml.v3`, eine Datei je Bereich: `areas.yaml`, `devices.yaml` (Namen, Raum, Kategorie, Darstellungsarten, Schalter wie `require_pin`, manuelle Zuordnungen), `groups.yaml`, `roles.yaml`, `users.yaml` (ohne Passwort-/PIN-/TOTP-Daten), `grants.yaml`, `dashboards.yaml` (inkl. Zugriff, Layouts), `plugins.yaml` (Konfiguration, Geheimnisfelder als `null`), `settings.yaml`); stabile Sortierung nach ID, damit Git-Diffs klein bleiben. `GET /admin/export` liefert ZIP.
  - Import: Upsert nach ID, `--dry-run`/`POST /admin/import?dry_run=true` liefert Änderungsliste; fehlende Geheimnisse bleiben unverändert; neue Benutzer aus Import sind deaktiviert bis Passwort gesetzt.

- [ ] **Step 1: Write failing tests**

```go
func TestBackupIsConsistentWhileWriting(t *testing.T) // parallel schreibender Writer; Backup öffnet sauber, integrity_check ok
func TestBackupRetentionKeepsSeven(t *testing.T)
func TestRestoreReplacesAndKeepsPreRestoreCopy(t *testing.T)
func TestRestoreRejectsCorruptFile(t *testing.T)
func TestExportContainsNoSecrets(t *testing.T)        // kein "v1:"-Präfix, kein argon2, kein totp im Export
func TestExportImportRoundTrip(t *testing.T)          // Export → leere DB → Import → Export identisch
func TestExportDeterministic(t *testing.T)
```

- [ ] **Step 2–4:** FAIL → Implement → PASS.
- [ ] **Step 5: Commit** `feat(backup): Sicherung, Wiederherstellung, YAML-Export/Import`

---

## Meilenstein E – Oberfläche

### Task 19: Frontend-Grundgerüst – i18n, API-Client, Anmeldung, PWA, Einbettung

**Files:**
- Create: `web/package.json`, `web/svelte.config.js`, `web/vite.config.ts`, `web/src/app.html`, `web/src/lib/api.ts`, `web/src/lib/ws.ts`, `web/src/lib/i18n/index.ts`, `web/src/lib/i18n/de.json`, `web/src/lib/i18n/en.json`, `web/src/lib/stores/session.ts`, `web/src/lib/formfactor.ts`, `web/src/routes/+layout.svelte`, `web/src/routes/login/+page.svelte`, `web/src/routes/setup/+page.svelte`, `web/src/routes/invite/[token]/+page.svelte`, `web/src/routes/mfa/+page.svelte`, `web/static/manifest.webmanifest`, `web/static/icons/*`, `internal/web/embed.go`
- Test: `web/src/lib/i18n/i18n.test.ts`, `web/src/lib/api.test.ts`, `web/src/lib/formfactor.test.ts`

**Interfaces:**
- Consumes: API aus Tasks 12–13.
- Produces:
  - SvelteKit mit `adapter-static` (`fallback: 'index.html'`), Ausgabe `web/build`, eingebettet via `//go:embed all:build` in `internal/web`; Kern liefert unbekannte Nicht-API-Pfade mit `index.html` aus.
  - `api.ts`: `request<T>(method, path, body?) : Promise<T>`; wirft `ApiError{code, status}`; schickt `credentials: 'same-origin'`.
  - `ws.ts`: `connect()`, `subscribe(ids: string[])`, `unsubscribe(ids)`, Store `states: Map<capId, CapState>`, automatische Wiederverbindung (1 s … 30 s), bei `access_changed` → Ereignis `onAccessChanged`.
  - `i18n`: `t(key: string, params?: Record<string,string|number>): string`, Sprache aus `me.locale`, Fallback `de`; fehlender Schlüssel in `en` → `de`; Test erzwingt, dass `de.json` und `en.json` dieselben Schlüssel haben. Datums-/Zahlenformat über `Intl` mit Benutzersprache.
  - `formfactor.ts`: `detect(width: number): 'phone'|'tablet'|'desktop'` – `< 600` phone, `< 1024` tablet, sonst desktop; Override aus Endgeräte-Einstellung hat Vorrang.
  - Seiten: Einrichtungsassistent (erster Admin), Anmeldung, 2FA-Eingabe, 2FA-Einrichtung (QR-Code aus `otpauth_url` per `qrcode`-Paket, Wiederherstellungscodes anzeigen), Einladung annehmen.
  - PWA: `manifest.webmanifest` (`display: standalone`, Icons 192/512, `apple-touch-icon`), Theme-Farbe; kein Service-Worker-Caching von API-Antworten.

- [ ] **Step 1: Write failing tests** (Vitest)

```ts
test('de and en have identical keys')
test('t() interpolates params and falls back to de')
test('detect() thresholds: 599 phone, 600 tablet, 1023 tablet, 1024 desktop')
test('request() maps error body to ApiError with code')
```

- [ ] **Step 2: Run** `cd web && npm test` – FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `npm test && npm run build && cd .. && go build ./cmd/smarthome` – PASS.
- [ ] **Step 5: Commit** `feat(web): SvelteKit-Gerüst, i18n, Anmeldung, 2FA, PWA`

---

### Task 20: Bedienoberfläche – Navigation, Dashboards, Geräteliste, Steuerelemente

**Files:**
- Create: `web/src/lib/components/nav/Sidebar.svelte`, `web/src/lib/components/nav/BottomBar.svelte`, `web/src/lib/components/controls/*.svelte` (je CapType), `web/src/lib/components/controls/ConfirmSlider.svelte`, `web/src/lib/components/controls/PinDialog.svelte`, `web/src/lib/components/DeviceCard.svelte`, `web/src/lib/components/DashboardView.svelte`, `web/src/lib/icons.ts`, `web/src/lib/plugins.ts`, `web/src/routes/+page.svelte`, `web/src/routes/d/[slug]/+page.svelte`, `web/src/routes/devices/+page.svelte`, `web/src/routes/p/[plugin]/[page]/+page.svelte`, `web/src/routes/settings/+page.svelte`
- Test: `web/src/lib/components/controls/controls.test.ts`, `web/src/lib/icons.test.ts`

**Interfaces:**
- Consumes: `/me/navigation`, `/dashboards/*`, `/devices`, WS, Plugin-UI-Endpunkte.
- Produces:
  - Navigation: Handy → untere Leiste mit max. 5 sichtbaren Einträgen (`nav_icon` ?? `icon`), Rest unter „Mehr"; Tablet/Desktop → Seitenleiste. Feste Einträge: Geräteliste (`/devices`), Einstellungen; für Admins zusätzlich „Verwaltung" (Task 21). Plugin-Seiten erscheinen unter ihrem Plugin für Benutzer mit passender Stufe.
  - `/` → Start-Dashboard laut `/me/navigation` (sonst erstes öffnbares, sonst Geräteliste).
  - `/d/[slug]` → `DashboardView` rendert `Layout` für den aktuellen Endgeräte-Typ; abonniert per WS nur die angezeigten Fähigkeiten (Spec 7.14 „Echtzeit gezielt").
  - `/devices` → alle sichtbaren Geräte nach Raum, Suche (Name, Raum) und Filter (Darstellungsart, nur Probleme).
  - Steuerelemente je CapType mit Zuständen „wird geschaltet…" (`pending`), „nicht verfügbar" (eigene Darstellung mit Symbol und Text, nicht nur Farbe), schreibgeschützt bei `ReadOnly`.
  - Sicherheitsrelevante Fähigkeiten (`lock`, `alarm`): **nie** Auslösung per einfachem Tippen – `ConfirmSlider` (Wischen) bzw. Bestätigungsdialog; bei `require_pin` zusätzlich `PinDialog`; Anfrage mit `confirm: true`.
  - Gruppen: Anzeige „3 von 5 an"; Hinweis-Toast bei `skipped`.
  - Icons: `icons.ts` bildet `mdi:<name>` auf `@mdi/js`-Pfade ab, Standard-Icon je Darstellungsart.
  - Kamera: Standbild über `/capabilities/{id}/snapshot`, Aktualisieren per Knopf (Livestreams folgen in Teilprojekt 3).
  - Plugin-Seiten `/p/[plugin]/[page]`: lädt `script` aus `/api/v1/plugins/{id}/assets/…` als ES-Modul, rendert `element`; stellt `window.smarthome = { pluginAction(pluginId, action, payload), t(key) }` bereit.
  - Einstellungen (`/settings`): Profil, Sprache, Passwort, PIN, 2FA, „Meine Endgeräte" (Name, fester Endgeräte-Typ, abmelden, Einstellungen kopieren), Navigation und Start-Dashboard – wählbar „für dieses Endgerät" oder „für alle meine Endgeräte"; Reihenfolge per Ziehen.

- [ ] **Step 1: Write failing tests** (Vitest + `@testing-library/svelte`)

```ts
test('lock control never sends command on single tap')          // click → kein request; Slider komplett → request mit confirm:true
test('pin dialog shown when require_pin')
test('unavailable state shows text label, not only color')
test('read-only widget has disabled controls')
test('pending state shows "wird geschaltet…" until reported')
test('group shows "3 von 5 an"')
test('icon mapping: mdi:lightbulb resolves, unknown falls back to display-type default')
```

- [ ] **Step 2: Run** `npm test` – FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** – PASS.
- [ ] **Step 5: Commit** `feat(web): Navigation, Dashboards, Geräteliste, sichere Steuerelemente, Plugin-Seiten`

---

### Task 21: Verwaltungsoberfläche

**Files:**
- Create: `web/src/routes/admin/+layout.svelte`, `web/src/routes/admin/users/+page.svelte`, `…/roles`, `…/grants`, `…/users/[id]/effective`, `…/areas`, `…/devices` (+ `[id]`), `…/groups`, `…/merge`, `…/dashboards`, `…/plugins` (+ `[id]` mit Schema-Formular), `…/tokens`, `…/invites`, `…/audit`, `…/health` (Teil der Health-Seite für Admin-Details), `…/backup`, `…/settings`; `web/src/lib/components/admin/SchemaForm.svelte`, `web/src/lib/components/admin/DataTable.svelte`
- Test: `web/src/lib/components/admin/SchemaForm.test.ts`, `web/src/lib/components/admin/DataTable.test.ts`

**Interfaces:**
- Consumes: Admin-API (Tasks 13–18).
- Produces:
  - `DataTable`: Spalten mit `sortable`, `defaultSort` (Pflichtangabe je Tabelle, Global Constraints), Suche, Pagination per Cursor.
  - Standardsortierungen: Benutzer (Anzeigename), Rollen (Name), Freigaben (Subjekt, Ziel-Art, Ziel-Name), Räume (Position, per Ziehen änderbar), Geräte (Raum, Name; Filter „ohne Raum", „mit Zusammenführungsvorschlag"), Gruppen (Name), Dashboards (Position), Plugins (Name), Tokens/Einladungen/Protokoll/Sicherungen (neueste zuerst).
  - Freigaben-Editor: Subjekt (Benutzer/Rolle) × Ziel (alle/Raum/Gerät/Fähigkeit) × Stufe, optional Zeitraum; Ansicht „Was darf Benutzer X?" aus `/admin/users/{id}/effective` mit Angabe der wirkenden Freigabe.
  - Geräte-Detail: Umbenennen, Raum, Kategorie, je Fähigkeit Darstellungsart („Darstellen als"), sicherheitsrelevant, PIN nötig, erwartet offline + Zeitfenster, Verstummt-Frist; „Fähigkeit zu anderem Gerät verschieben", „abtrennen", „mit Gerät zusammenführen".
  - Zusammenführungsvorschläge: annehmen/ablehnen.
  - Plugins: Status, Neustarts, letzte Fehlermeldung, aktivieren/deaktivieren, Konfiguration über `SchemaForm` (JSON-Schema-Typen string/number/integer/boolean/enum, `format: password` als Passwortfeld mit Maskierung, `format: uri`).
  - Tokens: Anlegen mit Scope (nur lesen, Ziele, Metriken, Ablauf), Token einmalig anzeigen.
  - Einladungen: Rollen wählen, Gültigkeit, Link kopieren.
  - Sicherung: Liste, jetzt sichern, herunterladen, wiederherstellen (mit Bestätigung), Wiederherstellungsschlüssel anzeigen; Export (ZIP) / Import mit Probelauf-Anzeige.
  - Einstellungen: vertrauenswürdige Proxys, erlaubte Origins, Fristen, Aufbewahrungen, Sicherungsplan.

- [ ] **Step 1: Write failing tests**

```ts
test('SchemaForm renders password field masked and keeps "********" untouched')
test('SchemaForm validates required uri')
test('DataTable requires defaultSort and sorts by it initially')
test('DataTable toggles sort direction on header click')
```

- [ ] **Step 2: Run** – FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** – PASS.
- [ ] **Step 5: Commit** `feat(web): Verwaltungsoberfläche`

---

## Meilenstein F – Auslieferung und Abnahme

### Task 22: Container, Installer, Abnahmetests

**Files:**
- Create: `deploy/Dockerfile`, `deploy/entrypoint.sh`, `deploy/compose.yaml`, `deploy/install.sh`, `e2e/package.json`, `e2e/playwright.config.ts`, `e2e/acceptance.spec.ts`, `README.md`, `docs/betrieb.md`
- Modify: `Makefile` (Ziele `docker`, `e2e`, `test-linux`)

**Interfaces:**
- Produces:
  - `Dockerfile` mehrstufig: Node-Stufe baut `web/`, Go-Stufe baut `smarthome`, `plugin-simulator`, `plugin-hass` mit `CGO_ENABLED=0` für `$TARGETARCH`; Laufzeit-Image `debian:stable-slim` mit `tini` (nicht distroless, weil Entrypoint und Launcher Benutzer anlegen bzw. wechseln); Plugins unter `/opt/smarthome/plugins/<id>/`. `docker buildx` für `linux/amd64,linux/arm64`.
  - `entrypoint.sh`: legt Benutzer `smarthome` (10000) an, falls nicht vorhanden, startet `smarthome serve --data-dir /data` als root (Kern senkt selbst die Rechte, Task 9).
  - `compose.yaml`: `network_mode: host` (für Matter ab Teilprojekt 2), Volume `./data:/data`, `restart: unless-stopped` (nötig für Wiederherstellung, Exit-Code 75), auskommentierter `devices:`-Block für `/dev/serial/by-id/…`.
  - `install.sh` (POSIX sh, lesbar, `set -eu`): prüft Linux + root/sudo, installiert Docker über das offizielle Skript nur nach Rückfrage (`--yes` überspringt), legt `/opt/smarthome/{compose.yaml,data}` an, erkennt Zigbee-Sticks unter `/dev/serial/by-id/` und trägt sie ein, `docker compose up -d`, gibt `http://<ip>:8080` aus. Aufruf: `curl -fsSL <url>/install.sh | sh` (URL folgt mit Veröffentlichung).
  - Binary-Betrieb ohne Docker dokumentiert in `docs/betrieb.md` (systemd-Unit-Beispiel, Start als root für Launcher).
  - `make test-linux`: führt `go test -tags linux ./...` als root im Build-Container aus (deckt Task-9-Tests ab).
  - Playwright-Abnahme gegen Container mit Simulator (`e2e/acceptance.spec.ts`), Spec 7.11 + 7.12:
    - Einrichtung → Admin + 2FA.
    - Rolle „Gast": `control` auf `sim-lock`, Gerätefreigabe `none` auf `sim-camera`; Einladung → Gast-Konto; Gast sieht keine Kamera (Liste, Dashboard „Sicherheit"), schließt per Wischen auf; Admin sieht Eintrag im Protokoll.
    - Funktions-Ausnahme: Benutzer `control` auf `sim-temp`-Gerät, Fähigkeit Batterie `none` → fehlt.
    - Gruppe aus `sim-lamp`, `sim-plug` (als Licht) und zweitem Lampen-Simulator; Benutzer mit Recht auf zwei → Hinweis „1 übersprungen".
    - Plugin-Absturz (Testhook: Simulator-Action `crash`) → Gesundheit zeigt Fehler, Plugin wieder bereit.
    - Plugin-Seite „Steuerpult" nur für Admin sichtbar.
    - Admin-Anmeldung verlangt zweiten Faktor; mit `trusted_proxies` und `X-Forwarded-For` steht die echte IP im Protokoll.
    - Frische Installation: `install.sh --yes` in einem leeren `debian:stable`-Container mit Docker-in-Docker startet die Plattform, `/api/v1/auth/state` liefert `setup_required: true`.

- [ ] **Step 1: Write the acceptance spec** (`e2e/acceptance.spec.ts`, Fälle wie oben).
- [ ] **Step 2: Run** `make docker && make e2e` – Expected: FAIL, solange Teile fehlen.
- [ ] **Step 3: Implement** Dockerfile, Entrypoint, Compose, Installer, Simulator-Action `crash` (nur wenn `SMARTHOME_TEST_HOOKS=1`).
- [ ] **Step 4: Run** `make test && make test-linux && make e2e` – Expected: alles PASS.
- [ ] **Step 5: README/`docs/betrieb.md`** – Schnellstart, Parallelbetrieb zu HA (eigener HA-Benutzer, Modus „nur lesen"), Reverse Proxy (Zoraxy: `trusted_proxies` setzen), Datensicherung und Wiederherstellungsschlüssel.
- [ ] **Step 6: Commit** `feat(deploy): Container, Installer, Abnahmetests`
