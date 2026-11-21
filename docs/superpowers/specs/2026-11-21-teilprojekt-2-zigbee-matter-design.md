# Teilprojekt 2: Zigbee und Matter eingebaut – Design

Stand: 2026-11-21. Gehört zur Gesamtspezifikation
`docs/superpowers/specs/2026-11-20-smart-home-plattform-design.md` (§6 Punkt 2, §9 „Zigbee/Matter").
Markierung wie dort: **[Collin]** = von Collin entschieden, **[Vorschlag]** = meine Entscheidung,
von Collin nicht einzeln bestätigt (er hat am 2026-11-21 gesagt: „Führe das Projekt erstmal durch,
Änderungen fixe ich, wenn der ganze Plan durch ist"). Alle [Vorschlag]-Punkte sind die Liste, die
er am Ende prüft.

## 1. Absicht

Zigbee- und Matter-Geräte sollen sich in der Plattform **besser** einbinden und verwalten lassen
als in Home Assistant. **[Collin]** „Besser" heißt konkret (aus Collins Journal abgeleitet,
**[Vorschlag]**, Collin hat die Liste gesehen und nicht widersprochen):

1. Koppeln, Umbenennen, Einstellungen, Firmware und Netzwerkkarte in der **eigenen Oberfläche**,
   kein eingebettetes Fremd-Frontend.
2. **Geführtes Koppeln:** Assistent mit Anleitung, Live-Fortschritt, direkt Raum und Name vergeben.
3. **Einstellungen gehen nicht verloren:** gesichert und nach Neukoppeln wiederhergestellt (FP300).
4. **Ehrlicher Gerätezustand:** nicht nur „nicht verfügbar", sondern mit Grund; ein Massenausfall
   (bei Collin einmal 252 Entitäten nach Neustart, unbemerkt) wird aktiv gemeldet.
5. **Ehrliche Firmware-Anzeige:** pro Gerät „Update möglich / nicht möglich, weil …"; fehlgeschlagene
   Updates bleiben mit Grund sichtbar (H2-Schalter antworten nicht, FP300 ohne OTA-Cluster).
6. **Netzwerkkarte mit Hinweisen** zu Schwachstellen (Collins Mesh hat kaum Router).
7. **Tasten zuverlässig:** Mehrfach- und Langdrücken als eigene Ereignisse, Zigbee wie Matter
   (ersetzt Collins Eigenbau `matter_switch_live`).
8. **Kein unauthentifizierter Port** für Matter (HA: Port 5580 steuert alles inkl. Schloss).

## 2. Ziele, Nicht-Ziele, Anti-Ziele

**Ziele**
- Zigbee-Plugin auf Basis von Zigbee2MQTT in zwei Betriebsarten: **mitgeliefert** (die Plattform
  betreibt Zigbee2MQTT selbst mit eigenem Stick) und **vorhandenes nutzen** (fremdes Zigbee2MQTT über
  einen fremden Broker). **[Collin]**
- Eingebetteter MQTT-Broker im Kern. **[Collin, Spec]**
- Hardware-Erkennung für Zigbee-Koordinatoren und Matter-Netzvoraussetzungen. **[Collin]**
- Matter-Plugin (matter.js) mit Kopplung per Kopplungscode und Übernahme vorhandener Geräte per
  Multi-Admin. **[Collin]**
- TypeScript-Plugin-SDK (gleicher Vertrag wie das Go-SDK). **[Spec]**
- Hue-Plugin (direkt an der Bridge). **[Spec]**
- Neuer Fähigkeitstyp **Ereignis** (Tasten) im Kern.
- Alles ohne Hardware testbar.

**Nicht-Ziele (dieses Teilprojekt)**
- Umzug von Collins Stick aus der HA-VM (Variante B) – kommt als begleiteter Schritt danach. **[Collin]**
- BLE-Kopplung neuer Matter-Geräte (braucht Bluetooth im Container); neue Thread-Geräte werden
  zuerst in einer Hersteller-App gekoppelt und dann per Code geteilt. **[Vorschlag]**
- Eigener Thread-Border-Router. Thread läuft über vorhandene Border Router (bei Collin: Aqara M3).
- Neugestaltung der Oberfläche. Die neuen Seiten folgen dem schlichten Stil des Fundaments;
  das Design kommt mit Teilprojekt 3. **[Collin: Darstellung später]**
- Automationen auf Tasten-Ereignisse (Teilprojekt 4); hier nur das Ereignis selbst.

**Anti-Ziele**
- Collins HA wird nicht verändert. Im Modus „vorhandenes nutzen" ist **Verwalten** standardmäßig
  aus: ein Umbenennen bei uns würde Zigbee2MQTT und damit HA ändern. **[Vorschlag]**
- Kein Gerät erscheint doppelt (Zigbee-Gerät über HA-Brücke und Zigbee-Plugin wird per IEEE
  zusammengeführt – das Fundament kann das bereits).
- Keine Verwaltungsfunktion ist für Nicht-Admins erreichbar.

## 3. Rahmenbedingungen

- Go-Kern bleibt CGO-frei; neue Go-Abhängigkeiten nur rein in Go.
- Plugins bleiben eigene Prozesse mit eigener UID (Launcher); ein Plugin sieht nur seine Daten.
- Laufzeit-Image enthält künftig **Node.js 22** (für Zigbee2MQTT und Matter-Plugin). **[Vorschlag]**
  Lokale Entwicklung funktioniert weiter mit Node 20 (Zigbee2MQTT 2.x und matter.js laufen darauf).
- Zigbee2MQTT ist GPL-3.0: wird als eigenständiges, unverändertes Programm mitgeliefert, mit Lizenz
  und Quellverweis (`THIRD_PARTY.md`). matter.js ist Apache-2.0.
- Matter braucht IPv6 und mDNS im LAN: im Container Host-Netzwerk (Compose ist schon so).
- Zigbee-Stick: im Container per `devices:` durchgereicht (Installer bereitet das vor).

## 4. Ansätze (entschieden)

**Zigbee** – gewählt: **Zigbee2MQTT als eigenes Programm, vom Go-Plugin über die MQTT-Schnittstelle
(`<base>/bridge/request/*`) gesteuert.** **[Collin]**
- Alternative verworfen: Zigbee-Stack (zigbee-herdsman) direkt einbauen – Vielfaches an Arbeit,
  und Collins vorhandenes Zigbee2MQTT wäre nicht nutzbar.

**Matter** – gewählt: **matter.js als Controller in einem TypeScript-Plugin.** **[Collin]**
- Alternative verworfen: python-matter-server als Unterprogramm – schwer, auf ARM heikel, wird
  abgelöst; für Go gibt es keinen brauchbaren Controller.

**MQTT-Broker** – **mochi-mqtt** (reines Go) im Kern. **[Vorschlag]** Kein Mosquitto im Image.

**Hue** – Go-Plugin gegen die CLIP-v2-API der Bridge. **[Vorschlag]**

## 5. Kern-Erweiterungen

### 5.1 Fähigkeitstyp „Ereignis"
- Neuer Typ `event` (Go-SDK `TypeEvent`, TS-SDK gleich). Nur `sehen`; keine Befehle.
- Zustand: `{"event": "<name>", "seq": <zähler>}`; `seq` steigt pro Ereignis, damit zweimal dasselbe
  Ereignis zwei Updates sind. Attribut `events`: Liste der möglichen Ereignisnamen.
- Einheitliche Namen **[Vorschlag]**: `press` (1×), `double_press`, `triple_press`, `long_press`,
  `long_release`; Hersteller-spezifische Aktionen (z. B. `brightness_move_up`, `rotate_left`)
  werden unverändert durchgereicht.
- Der Kern veröffentlicht es auf dem Event-Bus als `device.event` (zusätzlich zur Zustandsänderung),
  Historie speichert es, WebSocket liefert es gefiltert nach Rechten aus. Darstellung: „Zuletzt:
  Doppelt gedrückt, 10:31".
- Darstellungsart eines Ereignisses kann nicht auf steuerbare Typen umgestellt werden.

### 5.2 Grund für Nichtverfügbarkeit
- `StateUpdate` bekommt das Feld `availability_reason` (string, abwärtskompatibel). Werte:
  `no_response`, `left_network`, `battery_empty`, `coordinator_offline`, `bridge_offline`,
  `interview_failed`, frei sonst (Text). Kern speichert den Grund beim Zustand; Gesundheit zeigt ihn
  übersetzt an („Gerät antwortet nicht seit 3 Tagen"). Go- und TS-SDK: `StateWithReason(...)`.

### 5.3 Massenausfall
- Gesundheit erkennt: werden innerhalb von 5 Minuten ≥ 30 % der Geräte eines Plugins (mindestens 5
  Geräte) nicht verfügbar, entsteht ein Plattform-Problem „Massenausfall bei <Plugin>" mit Anzahl,
  plus Bus-Ereignis `health.mass_outage`. Löst sich auf, wenn ≥ 90 % wieder verfügbar sind.
  **[Vorschlag]**

### 5.4 Eingebetteter MQTT-Broker
- Paket `internal/mqtt`: mochi-mqtt, im Kern gestartet, **abschaltbar** (Einstellung).
- Lauscht standardmäßig nur auf `127.0.0.1:1883`. Optional zusätzlich im LAN (Einstellung, Port
  wählbar) – für Variante B, wenn HA unseren Broker nutzt. **[Vorschlag]**
- **Immer mit Anmeldung.** Zwei Arten von Konten:
  - **Plugin-Konten:** der Kern erzeugt bei jeder Plugin-Sitzung Zufallszugangsdaten für Plugins, die
    im Manifest `needs: [mqtt]` angeben, und übergibt sie im `Welcome` (neues Feld `mqtt` mit url,
    username, password). Umgebungsvariablen scheiden aus: der privilegierte Launcher setzt die
    Umgebung selbst und nimmt vom Kern nur die Plugin-ID entgegen. Die Zugangsdaten verfallen mit
    dem Ende der Sitzung. ACL: das Plugin darf nur unter dem Topic-Präfix, das es in seiner
    Konfiguration als `base_topic` führt (Standard `zigbee2mqtt`), plus `$SYS/#` lesend.
  - **Externe Konten:** vom Admin angelegt (Name, Passwort gehasht, ACL als Topic-Muster mit
    lesen/schreiben). Verwaltung in den Einstellungen; Änderungen im Audit-Protokoll.
- Gesundheit: Broker läuft / Anzahl Verbindungen; Prometheus-Metriken.
- Keine Persistenz von QoS-Nachrichten über Neustarts hinaus; Retained-Nachrichten werden in
  `<data>/core/mqtt-retained.db` (bbolt oder SQLite-Tabelle) gehalten, damit Zigbee2MQTT-Zustände
  einen Kern-Neustart überleben. **[Vorschlag: SQLite-Tabelle in der vorhandenen DB]**

### 5.5 Hardware-Erkennung
- Paket `internal/hardware`, regelmäßig (beim Start und alle 60 s) und auf Knopfdruck:
  - **Serielle Zigbee-Koordinatoren** unter `/dev/serial/by-id/*`, erkannt an USB-VID/PID und Namen
    (Tabelle: Sonoff ZBDongle-P (`10c4:ea60`, „Sonoff Zigbee 3.0 USB Dongle Plus") → `zstack`;
    ZBDongle-E (`1a86:55d4`) → `ember`; ConBee II/III (`1cf1:0030`) → `deconz`; Home Assistant
    SkyConnect/ZBT-1 (`10c4:ea60` mit Namen „SkyConnect"/„ZBT-1") → `ember`; sonst „unbekannter
    serieller Adapter"). Die Tabelle ist eine Datei im Code, leicht erweiterbar.
  - **Netzwerk-Koordinatoren** per mDNS (`_slzb-06._tcp`, `_zig_star_gw._tcp`, `_tubeszb._tcp`)
    → `tcp://<ip>:6638`.
  - **Matter-Voraussetzungen:** Interface mit IPv6 (Link-Local reicht für Wi-Fi/Ethernet-Geräte,
    Thread braucht Routen ins Thread-Netz: Prüfung auf ULA/Global-Präfix bzw. eine Route über einen
    Border Router, gefundene Border Router per mDNS `_meshcop._udp`), Multicast/mDNS funktioniert.
- API `GET /api/v1/admin/hardware` (nur Admin); Seite „Funk & Hardware" in der Verwaltung:
  - „Zigbee-Stick gefunden: Sonoff … → Zigbee aktivieren" (ein Klick: Zigbee-Plugin in Betriebsart
    „mitgeliefert" mit diesem Port/Adapter konfigurieren und einschalten).
  - Kein Stick: „Kein Zigbee-Koordinator gefunden" + Hinweis auf `devices:` im Compose bzw.
    „vorhandenes Zigbee2MQTT nutzen".
  - Matter: Ampel je Voraussetzung, mit Klartext (z. B. „Kein Thread-Border-Router gefunden – Thread-
    Geräte sind nicht erreichbar, WLAN-Geräte schon").
- Aktiviert wird nie automatisch; die Plattform schlägt vor, der Admin entscheidet mit einem Klick.
  Zigbee und Matter sind als Plugins immer vorhanden (Spec). **[Vorschlag]**

### 5.6 Plugin-Host
- Manifest bekommt:
  - `runtime: node` (optional): Host startet `node <executable>`; `node` aus `SMARTHOME_NODE` oder
    `PATH`. Sonst wie bisher eine Binary.
  - `needs: [mqtt]` (optional): Zugangsdaten nach 5.4.
  - `devices: [serial]` (optional): Launcher gibt dem Plugin-Prozess die Gruppe der durchgereichten
    seriellen Geräte (GID von `/dev/serial/by-id/*`-Ziel bzw. `dialout`) als Zusatzgruppe; nur für
    mitgelieferte Plugins. **[Vorschlag]**
- Kindprozesse eines Plugins (Zigbee2MQTT) laufen unter derselben UID im Plugin-Datenverzeichnis und
  enden mit dem Plugin (Prozessgruppe).

## 6. TypeScript-Plugin-SDK

- Ort: `sdk/typescript` (npm-Paket `@smarthome/plugin-sdk`, privat im Repo, nicht veröffentlicht).
- Generiert aus `proto/plugin/v1/plugin.proto` mit `buf` (ts-proto, grpc-js-Ausgabe); Transport
  `@grpc/grpc-js` über `unix:`-Socket.
- Gleiche Semantik wie das Go-SDK (Hello/Welcome/Ready, 30-s-Ready-Frist, Fehlercodes, State-Keys,
  `ErrUnavailable`, Größenlimits), gleiche Typ-Konstanten. API:
  `run(id, handler)`, `Handler { start, command, action, snapshot, configChanged }`,
  `Client { upsertDevice, removeDevice, state, stateWithReason, ready, log, locale }`.
- Doku als README im Paket; Beispielplugin als Test.
- Tests: Vitest; Integrationstest gegen einen kleinen Go-Testkern (gleicher Ablauf wie die
  Go-SDK-Tests).

## 7. Zigbee-Plugin (`plugins/zigbee`, Go, `cmd/plugin-zigbee`)

### 7.1 Betriebsarten
- **mitgeliefert:** Plugin erzeugt `configuration.yaml` für Zigbee2MQTT in seinem Datenverzeichnis
  (Port/Adapter aus Konfiguration, MQTT = eingebetteter Broker mit Plugin-Konto, `availability`
  aktiviert, `frontend` **aus**, `homeassistant` aus, Netzwerk-Schlüssel beim ersten Start zufällig
  erzeugt und im Plugin-Datenverzeichnis gehalten) und startet `node /opt/zigbee2mqtt/index.js` als
  Kindprozess. Neustart bei Absturz mit Backoff; Logausgabe geht ins Plugin-Log.
- **vorhandenes nutzen:** MQTT-URL, Benutzer, Passwort (`format: password`), Basis-Topic aus der
  Konfiguration (Collin: `mqtt://192.168.178.44:1883`, `zigbee2mqtt`). Kein Kindprozess.
- Konfigurationsfeld **Stufe**: `read_only` | `control` | `manage`. Standard: `manage` bei
  mitgeliefert, `control` bei vorhandenem. **[Vorschlag]** `read_only`: keine Befehle;
  `control`: Befehle an Geräte; `manage`: zusätzlich alle Verwaltungsaktionen.

### 7.2 Geräte und Fähigkeiten
- Quelle: `bridge/devices`, `bridge/info`, `bridge/state`, `<base>/<friendly_name>`,
  `<base>/<friendly_name>/availability`, `bridge/event`.
- Gerät: externe ID = IEEE; Kennung `ieee`; Hersteller/Modell aus `definition`; Name = friendly_name.
- Exposes → Fähigkeiten (Tabelle im Code, getestet mit echten Z2M-2.x-Gerätedefinitionen als
  Fixtures, darunter Collins Typen: Aqara H1/H2-Schalter, FP300, Temperatur/Feuchte, Türkontakt,
  E1-Thermostat, IKEA-Stecker INSPELNING, BILRESA):
  `light` (state/brightness/color_temp/color_xy|hs), `switch` (inkl. mehrkanalig: `state_l1`…),
  `lock`, `cover`, `climate`, `fan`; Sensoren `temperature`, `humidity`, `pressure`, `illuminance`,
  `power`, `energy`, `voltage`, `current`, `co2`, `pm25`, `voc`; Binärsensoren `occupancy`,
  `presence`, `contact`, `water_leak`, `smoke`, `vibration`, `tamper`; `action` → Ereignis (5.1,
  Z2M-Aktionen `single`/`double`/`triple`/`hold`/`release`/`*_single` usw. auf die Einheitsnamen
  abgebildet, Kanal-Präfix bleibt als eigene Ereignis-Fähigkeit je Taste).
- `battery` und `linkquality` werden in den Zustand der Hauptfähigkeiten aufgenommen (Gesundheit
  liest diese Keys schon), zusätzlich als eigene Sensor-Fähigkeiten.
- **Einstellungen** (Exposes mit `category: config`, schreibbar) werden **keine** Fähigkeiten,
  sondern laufen über die Plugin-Seite (nur Admin). **[Vorschlag]** Grund: sie gehören nicht auf
  Dashboards und nicht in Benutzerrechte.
- Verfügbarkeit: aus `<name>/availability` (Grund `no_response`), Brücke offline → alle
  `bridge_offline`, Gerät verlässt Netz → `left_network`, Interview fehlgeschlagen → `interview_failed`.

### 7.3 Verwaltung (Plugin-Aktionen, alle `min: admin`, nur in Stufe `manage`)
- `permit_join` (Sekunden, optional über ein bestimmtes Router-Gerät), `stop_join`.
- `rename` (setzt friendly_name; im Modus „vorhandenes" mit Warnhinweis, dass HA mitändert),
  `remove` (mit `force`-Option), `reconfigure`, `interview`.
- `get_settings` / `set_settings` (Einstellungs-Exposes eines Geräts).
- `ota_check`, `ota_update`, `ota_status`.
- `network_map` (Z2M `networkmap` raw), `backup` (Koordinator-Backup herunterladen).
- `settings_backups` / `restore_settings`.
- Jede Aktion steht im Audit-Protokoll (über den vorhandenen Plugin-Aktionspfad).

### 7.4 Seiten (Web Components, `min: admin`)
1. **Zigbee** (Übersicht): Geräteliste, Standard-Sortierung nach Name, umschaltbar nach Signal,
   Batterie, zuletzt gesehen, Firmware-Status; Koordinator-Info; Knopf „Gerät koppeln".
2. **Kopplungsassistent:** Schritt 1 Hinweis (allgemein + herstellerspezifisch aus einer Tabelle:
   Aqara „Reset-Taste 5 s halten, bis die LED blinkt", IKEA „6× aus/an schalten", Hue-Lampen
   „Touchlink/5× aus-an", Sonoff, Tuya, allgemeiner Fallback); Schritt 2 Kopplung offen mit
   Countdown, Live-Liste neuer Geräte mit Interview-Fortschritt (aus `bridge/event`); Schritt 3 Name
   + Raum vergeben (Raum über die Kern-API) – fertig. Bei bekanntem IEEE (Neukopplung): Hinweis
   „Bekanntes Gerät – Einstellungen werden wiederhergestellt".
3. **Gerät** (pro Gerät): Einstellungen als Formular aus den Exposes, Firmware-Bereich,
   Signal/Batterie/zuletzt gesehen, Aktionen (umbenennen, neu konfigurieren, entfernen).
4. **Netzwerkkarte:** Graph (Koordinator, Router, Endgeräte; Kanten mit LQI), Hinweise-Liste.
5. Die Geräteansicht des Kerns verlinkt für Zigbee-Geräte auf die Plugin-Geräteseite.

Live-Fortschritt (Kopplung, Firmware) holen die Seiten per Abfrage einer Status-Aktion im
Sekundentakt; ein Push-Kanal vom Plugin zur Seite ist nicht nötig. **[Vorschlag]**

### 7.5 Einstellungs-Sicherung
- Bei jeder bestätigten Änderung und täglich speichert das Plugin die Einstellungs-Werte je IEEE in
  seinem Datenverzeichnis (JSON-Datei je Gerät mit Historie der letzten 10 Stände).
- Tritt ein bekanntes IEEE neu bei (`device_joined` + erfolgreiches Interview), wird gemäß
  Konfiguration `restore_settings`: `auto` (Standard, Spec §9) | `ask` | `off` der letzte Stand
  zurückgeschrieben; Ergebnis pro Einstellung im Plugin-Log und auf der Geräteseite
  („3 Einstellungen wiederhergestellt, 1 abgelehnt: …").

### 7.6 Firmware ehrlich
- Status pro Gerät: `not_supported` (Definition ohne OTA-Unterstützung / kein OTA-Cluster),
  `up_to_date`, `available` (mit Version), `updating` (Fortschritt), `failed` (Grund + Zeitpunkt,
  bleibt stehen bis zum nächsten erfolgreichen Check), `unknown` (noch nie geprüft).
- Ein `ota_check` mit Zeitüberschreitung ergibt `failed: no_response` mit Hinweis „Gerät antwortet
  nicht auf Update-Anfragen (häufig bei batteriebetriebenen Geräten: vorher aufwecken)".

### 7.7 Netzwerk-Hinweise
- Aus der Netzwerkkarte berechnet **[Vorschlag]**:
  - weniger als 3 Router bei mehr als 10 Geräten → „Wenige Router: netzbetriebene Zigbee-Geräte
    (Stecker, Lampen) verbessern das Netz".
  - Endgerät mit LQI < 30 zum Elternknoten → „Schwache Verbindung: <Gerät> über <Eltern>".
  - Koordinator mit mehr als 20 direkten Kindern → „Koordinator überlastet".
  - Gerät ohne Kante → „nicht in der Karte (schläft oder offline)".

## 8. Matter-Plugin (`plugins/matter`, TypeScript, `plugins-src/matter`)

- matter.js als Controller (`@matter/main`, CommissioningController). Fabric-Daten im
  Plugin-Datenverzeichnis (nur Plugin-UID lesbar; im Backup enthalten, das bereits Plugin-Daten
  verschlüsselt sichert).
- **Kein eigener Netzwerk-Server** außer dem, was Matter selbst braucht (operativer UDP-Port,
  mDNS). Keine WebSocket-/HTTP-Schnittstelle. Steuerung nur über den Plugin-Kanal zum Kern.
- **Kopplung (Aktion `commission`, admin):** Kopplungscode (11/21 Ziffern) oder QR-Inhalt `MT:…`;
  On-Network-Kopplung. Dient zugleich der **Multi-Admin-Übernahme**: Code in HA/Apple Home/Aqara-App
  über „Gerät teilen" erzeugen, bei uns eingeben; das Gerät bleibt dort gekoppelt.
- **Übernahme-Assistent (Seite):** listet Matter-Geräte, die die HA-Brücke kennt, aber das
  Matter-Plugin noch nicht (Abgleich über Seriennummer), mit Anleitung „In HA: Gerät → Teilen →
  Code hier eingeben". Nichts wird automatisch in HA ausgelöst. **[Vorschlag]**
- Weitere Aktionen: `decommission` (nur unsere Fabric entfernen), `open_commissioning_window`
  (Gerät für eine weitere App teilen), `list_fabrics`, `interview`.
- Cluster → Fähigkeiten: OnOff (`switch`/`light` je Gerätetyp), LevelControl, ColorControl (Temp,
  HS/XY → `#rrggbb`), DoorLock (`lock`, sicherheitsrelevant), WindowCovering (`cover`), Thermostat
  (`climate`), Fan (`fan`), TemperatureMeasurement, RelativeHumidityMeasurement,
  IlluminanceMeasurement, OccupancySensing, BooleanState (Kontakt), PowerSource (Batterie %),
  ElectricalPower/EnergyMeasurement; **Switch-Cluster-Ereignisse** `InitialPress`, `LongPress`,
  `LongRelease`, `MultiPressComplete(count)` → Ereignis (`press`, `double_press`, `triple_press`,
  `long_press`, `long_release`), je Endpoint eine Ereignis-Fähigkeit.
- Ereignisse über Matter-Subscriptions mit Event-Nummern; nach Wiederverbindung werden verpasste
  Ereignisse ab der letzten Nummer nachgeholt (das ist der Grund, warum HA Mehrfachdrücken verlor).
- Kennungen: `serial` (BasicInformation.SerialNumber, falls vorhanden), `matter` =
  `<VendorID>:<ProductID>:<UniqueID>`.
- Verfügbarkeit: Subscription-Abbruch/Timeout → `no_response`; Wiederverbindung automatisch.
- Seite **Matter**: Geräteliste (Sortierung nach Name), Kopplung, Übernahme-Assistent, Fabrics je Gerät.

## 9. Hue-Plugin (`plugins/hue`, Go, `cmd/plugin-hue`)

- Bridge-Suche per mDNS (`_hue._tcp`) und manuelle IP; **keine** Abfrage des Hersteller-Cloud-
  Suchdienstes. **[Vorschlag]**
- Kopplung per Aktion `pair`: „Link-Taste an der Bridge drücken" → Anwendungsschlüssel holen und im
  Plugin-Datenverzeichnis speichern (nur die Plugin-UID kann es lesen, wie die Matter-Fabric-Daten).
  **[Vorschlag]**
- HTTPS mit Zertifikats-Pinning auf die Bridge-ID (die Bridge nutzt ein selbstsigniertes Zertifikat).
- Live-Updates über den Event-Stream (`/eventstream/clip/v2`), Wiederverbindung mit Backoff.
- Fähigkeiten: Lampen (`light`), Steckdosen (`switch`), Bewegung, Temperatur, Helligkeit,
  Tasten (Hue Dimmer/Tap: `initial_press`, `short_release` → `press`, `long_press`, `repeat`,
  `long_release`) als Ereignis, Batterie, Verbindungsstatus; Szenen als `select` je Raum.
  Hue-Räume/Zonen werden als `suggested_area` genutzt.
- Kennungen: `ieee` aus `zigbee_connectivity.mac_address` (damit Hue-Lampen mit gleichen Geräten aus
  anderen Quellen zusammengeführt werden), `serial` der Bridge.

## 10. Installation und Image

- Laufzeit-Image: Node 22 (aus offiziellem, digest-gepinntem Image kopiert), Zigbee2MQTT in fester
  Version unter `/opt/zigbee2mqtt` (`npm ci --omit=dev` im Build), Matter-Plugin gebaut nach
  `plugins/matter/dist`. amd64 und arm64.
- `THIRD_PARTY.md` mit Lizenzen (Zigbee2MQTT GPL-3.0 inkl. Quellverweis, matter.js Apache-2.0).
- Installer: erkannte Sticks werden nicht mehr nur als Kommentar, sondern (nach Rückfrage im
  interaktiven Modus, sonst kommentiert) als `devices:`-Eintrag gesetzt. **[Vorschlag]**
- Dev-Modus auf macOS: Zigbee „mitgeliefert" braucht ein lokales Zigbee2MQTT (`SMARTHOME_Z2M_DIR`);
  ohne das zeigt das Plugin einen klaren Fehler. Matter läuft lokal (Node).

## 11. Testen

- **Zigbee:** Fake-Zigbee2MQTT (Go-Testhelfer) am eingebetteten Broker: spielt aufgezeichnete
  `bridge/devices`/`bridge/info`-Nachrichten echter Z2M-2.x-Instanzen ab und beantwortet
  `bridge/request/*` wie Z2M (inkl. Fehlern und Zeitüberschreitungen). Abbildungstests pro Fixture.
- **Matter:** Integrationstest mit virtuellen matter.js-Geräten (Lampe, Schloss, Taste mit
  Mehrfachdrücken, Sensor) im selben Netz: echte Kopplung per Code, Steuern, Ereignisse, Abbruch und
  Wiederverbindung mit nachgeholten Ereignissen. Läuft in Docker (`make test-matter`).
- **Hue:** Tests gegen einen Fake-Bridge-HTTP-Server mit aufgezeichneten CLIP-v2-Antworten und
  Event-Stream.
- **Broker:** Anmeldung, ACL, Retained über Neustart, LAN-Schalter.
- **Kern:** Ereignis-Typ end-to-end (Plugin → Bus → WebSocket mit Rechten), Grund der
  Nichtverfügbarkeit, Massenausfall.
- **E2E (Playwright):** Kopplungsassistent mit Fake-Zigbee2MQTT bis „Gerät im Raum"; Matter-Kopplung
  mit virtuellem Gerät; Hardware-Seite.

## 12. Abnahmekriterien

- Mit dem Fake-Zigbee2MQTT: Gerät koppeln über den Assistenten, Raum zuweisen, umbenennen,
  Einstellung ändern, Gerät entfernen, neu koppeln → Einstellung wird automatisch wiederhergestellt.
- Mehrfachdrücken einer Zigbee- und einer Matter-Taste kommt als `double_press`/`triple_press` an,
  auch wenn die Verbindung zwischendurch kurz abreißt (Matter).
- Firmware-Status zeigt für ein Gerät ohne OTA „nicht möglich" und für eine Zeitüberschreitung
  „fehlgeschlagen: antwortet nicht", dauerhaft.
- Netzwerkkarte zeigt Graph und mindestens den Hinweis „Wenige Router" für ein passendes Fixture.
- 10 von 12 Geräten fallen gleichzeitig aus → Massenausfall-Meldung in der Gesundheit.
- Ein Zigbee-Gerät, das zusätzlich über die HA-Brücke kommt, existiert nur einmal.
- Matter-Plugin öffnet außer den Matter-Ports keinen lauschenden Port (Test prüft offene Sockets).
- Hardware-Seite erkennt einen (simulierten) Sonoff-Stick und aktiviert Zigbee mit einem Klick.
- Kein Nicht-Admin erreicht eine Verwaltungsaktion oder -seite.
- Manuell (Collin, später): Zigbee-Plugin im Modus „vorhandenes nutzen" + Stufe `control` gegen
  Collins Zigbee2MQTT – alle 25 Geräte erscheinen, zusammengeführt mit den HA-Geräten; an HA ändert
  sich nichts außer dem eigenen MQTT-Benutzer.

## 13. Dem Bauenden überlassen

- Konkrete Bibliotheken für MQTT-Client (Go), mDNS (Go), Graph-Darstellung der Netzwerkkarte
  (bevorzugt ohne große Abhängigkeit; eine einfache Kräfte-Simulation selbst geschrieben ist ok).
- Genaue Zigbee2MQTT- und matter.js-Versionen (aktuelle stabile, mindestens zwei Wochen alt, gepinnt).
- Paketaufteilung innerhalb der Plugins, Dateiformat der Einstellungs-Sicherung.
- Übersetzungen de/en für alle neuen Texte (beide Pflicht).
