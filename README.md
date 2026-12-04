# HomeSphere

Eine selbst gehostete Smart-Home-Plattform als Alternative zu Home Assistant – mit feingranularen
Rechten (Rollen, Gast-Zugänge, Freigaben bis auf einzelne Fähigkeiten), Plugins in eigenen,
isolierten Prozessen und einer Web-App (PWA) für Telefon, Tablet und Desktop. Ein einzelnes
Go-Binary mit eingebetteter SQLite-Datenbank; kein externer Dienst nötig.

Dieses Repository enthält das **Fundament** (Teilprojekt 1): Kern, Rechte, Geräte und Gruppen,
Dashboards, Gesundheitsseite, Datensicherung, Plugin-Schnittstelle, Container und Installer. Simulator,
Philips Hue und die Home-Assistant-Brücke (standardmäßig „nur lesen“) liegen in eigenen Repositories
(`HSP-Simulator`, `HSP-Philips-Hue`, `HSP-HA-Import`) und werden über den Marktplatz installiert.

Dazu kommt Teilprojekt 2, die **Funkanbindung**:

- **Zigbee** über Zigbee2MQTT: mitgeliefert (Stick am Server, Koppeln in der Oberfläche) oder als Anbindung an ein
  vorhandenes Zigbee2MQTT (z. B. in Home Assistant), in den Stufen nur lesen, steuern, verwalten
- **Matter**: Geräte per Kopplungscode übernehmen, auch aus Home Assistant, Apple Home oder der Aqara-App („Gerät teilen“)
- **Philips Hue** direkt an der Bridge, ohne Cloud (Plugin im Repository `HSP-Philips-Hue`, Installation über den Marktplatz)
- Tasten als Ereignisse (Einfach-, Doppel-, Dreifach-, Langdruck), Grund der Nichtverfügbarkeit, Meldung bei Massenausfall
- eingebauter MQTT-Broker (immer mit Anmeldung, optional im Heimnetz)
- Seite **Hardware**: erkennt Zigbee-Sticks und prüft die Matter-Voraussetzungen; der Installer reicht Sticks auf Wunsch durch

Einrichtung: [docs/betrieb.md](docs/betrieb.md#zigbee-matter-hue). Lizenzen mitgelieferter Programme: [THIRD_PARTY.md](THIRD_PARTY.md).

Teilprojekt 3, die **Oberfläche**:

- eigenes Erscheinungsbild mit Hell, Dunkel und Automatisch; Zustände nie nur über die Farbe
- **Dashboards** als dichtes Kachelraster mit eigenem Layout je Endgeräte-Typ (Handy, Tablet, Desktop, mit Vererbung) und
  **Editor** direkt auf dem Dashboard (Ziehen, Größe ändern, Widget hinzufügen, auch per Tastatur); Standard-Dashboards
  lassen sich in eigene umwandeln
- **Widgets** mit einheitlichem Vertrag: eingebaute, von Plugins mitgebrachte und als ZIP hochgeladene Pakete
- **Kiosk-Modus** für Wanddisplays (keine Navigation, Rückkehr zum Start-Dashboard, Bildschirm bleibt an, Nachtabdunklung)
- **Kamera-Livebild** über go2rtc, mit Standbild als Rückfall

Details: [Dashboards und Editor](docs/betrieb.md#dashboards-und-editor), [Widgets](docs/betrieb.md#widgets-und-widget-pakete),
[Kiosk-Modus](docs/betrieb.md#kiosk-modus), [Kamera-Livebild](docs/betrieb.md#kamera-livebild-go2rtc).

Teilprojekt 4, **Automationen und Benachrichtigungen**:

- **Automationen**: Ereignisregeln und Zustandsregeln mit Editor, Probelauf und Ablaufprotokoll; sie laufen mit den Rechten
  ihres Besitzers, ein Handbefehl schlägt die Automatik, sicherheitsrelevante und PIN-geschützte Geräte sind besonders geschützt
- **Modi** als Helfer und **Anwesenheit pro Benutzer** (Geräte je Benutzer, Handys automatisch), mitgelieferte **Standard-Regeln** (ausgeschaltet) und ein **Umzugsassistent** für
  Home-Assistant-Automationen (nur lesend, lockert nie, Ergebnisse immer ausgeschaltet)
- **Benachrichtigungen** mit Mitteilungszentrale, Web Push und Telegram; kritische Meldungen bleiben bis zur Bestätigung offen,
  und wer ein Gerät nicht sehen darf, erfährt auch nichts darüber

Teilprojekt 5, **Apps**:

- **Apps** neben den Dashboards: bestehende Web-Anwendungen (z. B. Uptime Kuma) über den Kern durchgeleitet einbinden, mit
  Rechten je App, Erreichbarkeitsprüfung und Anmeldung per Einmal-Ticket; Katalog-Apps installiert ein getrennter
  Supervisor-Dienst (Docker), Details: [Apps](docs/betrieb.md#apps)

Details: [Automationen](docs/betrieb.md#automationen), [Modi und Anwesenheit](docs/betrieb.md#modi-und-anwesenheit),
[Benachrichtigungen](docs/betrieb.md#benachrichtigungen), [Umzug aus Home Assistant](docs/betrieb.md#umzug-aus-home-assistant).

- Betrieb (Installation, Update, Reverse Proxy, Parallelbetrieb zu HA, Fehlersuche): [docs/betrieb.md](docs/betrieb.md)
- Datensicherung und Wiederherstellung: [docs/betrieb/datensicherung.md](docs/betrieb/datensicherung.md)

## Schnellstart

Auf einem Linux-Rechner (Debian, Ubuntu, Raspberry Pi OS; amd64 oder arm64):

```sh
curl -fsSL <url>/install.sh | sudo sh     # URL folgt mit der ersten Veröffentlichung
```

Das Skript ([deploy/install.sh](deploy/install.sh)) ist lesbar und auch manuell ausführbar. Es installiert Docker nur nach
Rückfrage, legt `/opt/smarthome/compose.yaml` und `/opt/smarthome/data` an, startet den Container und gibt die
Adresse aus. Danach im Browser `http://<IP-Adresse>:8080` öffnen und das erste Administratorkonto anlegen
(Zwei-Faktor-Anmeldung ist für Admins Pflicht). Die Einrichtung geht nur über die IP-Adresse, `localhost` oder einen
`.local`-Namen.

> Die Images baut GitHub Actions und veröffentlicht sie in der GitHub Container Registry
> (`ghcr.io/code-sphere-development/homesphere:<x.y.z>` je Release, `:main` und `:sha-<Commit>` für beta). Dem Installer das Image
> mitgeben: `sudo SMARTHOME_IMAGE=ghcr.io/code-sphere-development/homesphere:<x.y.z> sh deploy/install.sh` (Version unter GitHub
> Releases; ohne `SMARTHOME_IMAGE` bricht er ab). Selbst bauen geht auch: `make docker` und `SMARTHOME_IMAGE=smarthome:dev`.
> Das Paket muss öffentlich sein, damit der Server ohne Anmeldung ziehen kann (siehe [Betrieb](docs/betrieb.md#paket-öffentlich-machen)).

Updates: `sudo homesphere update` lädt das Image des neuesten Releases (oder von `main` im beta-Kanal) von `ghcr.io`, prüft es
und schaltet per Digest um; gebaut wird auf dem Server nichts. Zurück: `sudo homesphere rollback`. Notfalls ohne Registry:
`homesphere update --build-local`. Details: [docs/betrieb.md](docs/betrieb.md#update-mit-homesphere-update-image-aus-der-github-container-registry).

Ohne Installer: [deploy/compose.yaml](deploy/compose.yaml) nach `/opt/smarthome/` kopieren und dort
`SMARTHOME_IMAGE=smarthome:dev docker compose up -d` ausführen (oder das Image in der Datei eintragen). Betrieb ohne Docker (systemd): siehe [docs/betrieb.md](docs/betrieb.md#ohne-docker-systemd).

## Entwicklung

Voraussetzungen: Go 1.27, Node 20 (das `package-lock.json` der Web-App ist damit erzeugt), Docker für die
Linux-, Container- und Abnahmetests.

```sh
make web                 # Web-App bauen und für das Binary bereitstellen (internal/web/dist/app)
make build               # bin/smarthome, die Plugin-Binaries (plugins/*/plugin-*) und bin/fake-z2m
make matter              # Matter-Plugin (TypeScript) nach plugins/matter/dist/main.js bündeln
make build-all           # beides: make build und make matter (braucht Node.js)
bin/smarthome serve --dev --data-dir /tmp/sh --plugin-dir plugins
```

`--dev` schaltet die Plugin-Isolation ab (Plugins laufen als Kindprozesse des eigenen Benutzers); die
Gesundheitsseite meldet das als `plugin_isolation_disabled`. Unter macOS das Datenverzeichnis kurz halten
(Socket-Pfade sind auf 103 Byte begrenzt, siehe [Fehlersuche](docs/betrieb.md#fehlersuche)).

Für die Arbeit an der Oberfläche: Kern wie oben starten, dann `cd web && npm run dev` – Vite leitet `/api`
(auch den WebSocket) an `localhost:8080` weiter.

### Make-Ziele

| Ziel | Zweck |
|---|---|
| `make test` | Go-Tests (macOS und Linux, ohne root) |
| `make test-all` | alles ohne Docker: Go, Web-App, TypeScript-SDK und Matter-Plugin |
| `make test-linux` | alle Go-Tests mit Race-Detector als root im Container `golang:1.27-bookworm` (zusätzlich Plugin-Isolation, Launcher, Rechte im Datenverzeichnis) |
| `make build` | Binary, Plugin-Binaries (Zigbee, …) und `fake-z2m` (`CGO_ENABLED=0`) |
| `make web` | Web-App bauen (`npm ci`, `vite build`) und einbetten |
| `make web-test` | Komponententests (Vitest) und `svelte-check` |
| `make matter` | Matter-Plugin (`plugins-src/matter`, matter.js) bauen: ein Bündel `plugins/matter/dist/main.js` |
| `make build-all` | `make build` und `make matter` (das Matter-Plugin baut `make build` nicht mit, es braucht Node.js) |
| `make sdk-ts` / `make sdk-ts-test` | TypeScript-SDK für Plugins bauen bzw. testen |
| `make matter-test` | Komponententests des Matter-Plugins (Vitest) |
| `make test-matter` | Integrationstest Matter in Docker: echtes Plugin unter einem Go-Testkern koppelt virtuelle matter.js-Geräte per Code, steuert sie, prüft Tastenereignisse (auch über einen Neustart) und offene Sockets |
| `make proto` | gRPC-Code aus `proto/` erzeugen (buf) |
| `make lint` | `go vet` und shellcheck für die Shell-Skripte |
| `make docker` | Container-Image für die eigene Architektur bauen und als `smarthome:dev` laden |
| `make docker-multiarch` | Image für `linux/amd64` und `linux/arm64` bauen (Build-Cache; die veröffentlichten Images baut GitHub Actions, `.github/workflows/image.yml`) |
| `make e2e` | Abnahmetests: Image bauen, Playwright gegen den Container (`e2e-ui`), frische Installation mit `install.sh` (`e2e-install`) |

## Stand und Grenzen

Das Fundament ist umgesetzt; die Abnahmekriterien aus Spezifikation 7.11/7.12 sind automatisiert geprüft
(`make e2e`, Details in [e2e/acceptance.spec.ts](e2e/acceptance.spec.ts) und [e2e/install-test.sh](e2e/install-test.sh)), bis auf
die Fälle, die Collins Home Assistant brauchen (alle HA-Geräte über die Brücke, Live-Zustände, FRITZ!-Schalter per MAC
beim echten Gerät): Sie sind ein manueller Test gegen HA im Modus „nur lesen“.

Bekannte Grenzen:

- Keine Installer-URL (das Image kommt aus `ghcr.io`, siehe oben).
- HTTPS nur über einen Reverse Proxy (Web Push braucht ihn).
- Plugin-Seiten laufen im Origin des Kerns. Für die eingebauten Plugins ist das in Ordnung; bevor fremde Plugins
  (Marktplatz) möglich werden, müssen sie in eine Sandbox (eigener Origin bzw. `iframe sandbox`).
- Die Web-App baut mit Node 20 und SvelteKit 2; das Update auf Node 22 / SvelteKit 3 steht aus.
