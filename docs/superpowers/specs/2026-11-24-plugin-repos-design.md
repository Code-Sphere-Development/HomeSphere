# Teilprojekt „Plugin-Repos“: Hue, HA-Import und Simulator in eigene Repos

Stand: 2026-11-24 · Entscheidungen von Collin am selben Tag

## Absicht

Was der Benutzer nachträglich installiert, gehört nicht in das Haupt-Repo. Hue, der HA-Import und der
Simulator werden eigene Repos in der GitHub-Organisation `Code-Sphere-Development`. Zigbee und Matter
bleiben als Funknetze fest im Kern.

Damit ein Plugin außerhalb des Kerns gebaut werden kann, braucht es eine öffentlich einbindbare
Schnittstelle zum Kern. Heute hängen alle Go-Plugins an Paketen unter `internal/`. Dieses Teilprojekt
schafft deshalb zuerst ein Go-SDK als eigenes Modul. Danach zieht es die drei Plugins um.

## Entscheidungen von Collin

- **Organisation:** `Code-Sphere-Development`. Alle Repos sind privat.
- **Name:** Das Haupt-Repo heißt `HomeSphere` und ist schon angelegt (Remote `origin`).
- **Eigenes Repo:** Philips Hue (`hue`), HA-Import (`hass`) und Simulator (`simulator`) bekommen ein
  eigenes Repo.
- **Im Kern bleiben:** Zigbee, Matter und alles andere.
- **Push:** Gepusht wird erst am Ende dieses Teilprojekts. Der Auftrag „Repos anlegen“ schließt das
  Pushen der neuen Repos und des Kerns ein.

## Ziele

1. **Go-SDK:** Ein Go-Modul `github.com/Code-Sphere-Development/HomeSphere/sdk/go` im Haupt-Repo unter
   `sdk/go`, neben dem bestehenden `sdk/typescript`. Es enthält:
   - `pluginsdk`: bisher `pkg/pluginsdk`.
   - `pluginpb`: der generierte gRPC-Code, bisher `internal/pluginpb`.
   - `pluginutil`: Farbumrechnung und Sequenzzähler, bisher `internal/pluginutil`.
   - `fakecore`: ein Kern-Ersatz für Plugin-Tests, bisher `internal/testkit/fakecore`.
   - `contract`: der Befehlskatalog des Kerns als eingebettetes JSON (siehe unten).

   Der Kern bindet das Modul über `replace => ./sdk/go` ein. Kern und SDK ändern sich also gemeinsam in
   einem Commit, und `proto/` bleibt die einzige Quelle des Protokolls.
2. **Drei Plugin-Repos:**
   - Lokal liegen sie als Geschwister-Verzeichnisse des Kerns: `../HomeSphere-Hue`, `../HomeSphere-HA-Import`
     und `../HomeSphere-Simulator`.
   - Jedes ist ein eigenes Go-Modul `github.com/Code-Sphere-Development/<Repo>`.
   - Jedes hängt nur am SDK-Modul und an Fremdbibliotheken.
   - Die Historie der jeweiligen Pfade wird übernommen.
3. **Kern ohne die drei Plugins:**
   - `go test ./...` im Kern braucht keines der Plugin-Repos.
   - Das Docker-Image enthält nur noch Zigbee und Matter als eingebaute Plugins.
4. **Ende-zu-Ende-Tests laufen weiter:**
   - Für die Ende-zu-Ende-Tests kommt der Simulator aus seinem Repo.
   - Er wird beim Testlauf gegen das SDK im Kern-Checkout gebaut. Eine Protokolländerung wird so sofort
     mitgetestet.
5. **Marktplatz-Pakete:** Jedes Plugin-Repo baut mit `make package` Marktplatz-Pakete für `linux/amd64`
   und `linux/arm64`. Dafür ruft es `smarthome market pack` des Kerns auf; der Pfad zum Programm steht in
   der Variable `SMARTHOME`.

## Nicht-Ziele

- **Kein Umbenennen des Kern-Moduls:** Es heißt weiter `smarthome`. Plugin-Repos brauchen nur das SDK.
- **Keine CI auf GitHub:** Private Abhängigkeiten in GitHub Actions bräuchten ein Token. Das ist ein
  Folgepunkt.
- **Keine offizielle Marktplatz-Quelle:** Der Schlüssel fehlt weiterhin (siehe Teilprojekt 6).
- **Keine Änderung an Plugin-IDs, Manifest-Format oder Protokoll:** Daten bestehender Installationen
  (`<data>/plugins/hue` usw.) bleiben gültig.

## Anti-Ziele

- Ein Plugin-Repo darf nicht am Kern-Modul hängen. Täte es das, wäre die Trennung nur Kosmetik.
- Der Kern darf nicht stillschweigend auf ein fehlendes HA-Import-Plugin reagieren. Fehlt es, sagt die
  Seite „HA-Import“, dass das Plugin installiert werden muss.
- Tests dürfen nicht stillschweigend wegfallen. Jeder Test der drei Plugins wird entweder umgezogen,
  auf das SDK umgestellt oder mit Begründung im Ledger gestrichen.

## Ansätze (betrachtet)

1. **Go-SDK als eigenes Modul im Haupt-Repo (gewählt).** Protokoll, Kern und SDK bleiben in einem
   Commit konsistent. Plugin-Repos binden das SDK über einen Unterpfad des Haupt-Repos ein.
   - Kosten: Plugin-Repos brauchen Lesezugriff auf das private Haupt-Repo (`GOPRIVATE`, SSH).
2. **SDK als drittes, eigenes Repo.** Das ist sauberer getrennt. Jede Protokolländerung braucht dann
   aber zwei Repos und einen Versionssprung, bevor der Kern sie nutzen kann. Für ein Ein-Personen-Projekt
   bremst das nur.
3. **Kern-Modul umbenennen und Plugins importieren den Kern.** Das geht nicht: Plugins dürften
   trotzdem nicht in `internal/` greifen, und sie hingen am ganzen Kern.

## Gestaltung

### SDK-Modul `sdk/go`

- **Herkunft:** `go.mod` mit dem Modulpfad oben. Die Pakete werden verschoben, nicht kopiert. Der Kern
  importiert sie danach über den neuen Pfad.
- **Erzeugter Code:** `proto/plugin/v1/plugin.proto` bekommt
  `go_package = "github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb;pluginpb"`.
  `buf.gen.yaml` schreibt nach `sdk/go/pluginpb`. Der erzeugte Code bleibt bis auf Pfade gleich.
- **Befehlskatalog `contract`:** Die Tests von HA-Import und Simulator prüfen heute gegen
  `internal/devices`, dass jeder Befehl, den der Kern anbietet, im Plugin ankommt. Das läuft so:
  1. Der Kern schreibt seinen Katalog als `sdk/go/contract/commands.json`. Er enthält alle
     Fähigkeitstypen mit ihren Befehlen und Parametern sowie die Anzeigearten mit den Typen, zu denen
     sie passen.
  2. Ein Golden-Test im Kern schlägt fehl, wenn die Datei veraltet ist. Mit `-update` schreibt er sie
     neu.
  3. `contract` bettet die Datei ein und bietet die Abfragen an, die die Plugin-Tests brauchen.
- **Docker-Build:** Das `build`-Stadium kopiert `sdk/go/` vor `go mod download`. Der Grund ist das
  `replace` in `go.mod`.

### Plugin-Repos

- **Aufbau:** Das Go-Programm liegt im Wurzelverzeichnis (`package main`, bisher `cmd/plugin-<id>`). Die
  Dateien des Plugins liegen unter `plugin/` (bisher `plugins/<id>`): `plugin.yaml`, `schema.json`,
  `i18n/` und `ui/`.
- **`Makefile`:**
  - `build`: das Programm nach `plugin/plugin-<id>`.
  - `test`: `go test ./...`.
  - `check`: Manifest-Prüfung über `$(SMARTHOME) market pack` in ein temporäres Verzeichnis.
  - `package`: Pakete je Plattform nach `dist/`.
- **Entwicklung vor dem Push:** Eine gitignorierte `go.work` nutzt das lokale `sdk/go` des Kerns. Die
  README erklärt `GOPRIVATE=github.com/Code-Sphere-Development` und das Einbinden per SSH.
- **Tests, die heute `internal/` nutzen:**
  - **Manifest-Tests** (`plugins.LoadManifest`) entfallen in Go. `make check` übernimmt sie.
  - **Befehls-Tests** nutzen `contract`.
  - **Test mit eingebettetem Kern** (`host_test.go` in `hass`) wird auf `fakecore` umgestellt, wo er
    das Protokoll prüft. Teile, die den echten Kern brauchen, entfallen mit Ledger-Eintrag.
- **Historie:** In einem temporären Klon behält `git filter-branch` nur die Pfade des Plugins. Danach
  verschiebt ein Commit sie in den neuen Aufbau. `git filter-repo` ist nicht installiert, und ich
  installiere kein neues Werkzeug.

### Kern

- **Was entfernt wird:** `cmd/plugin-{hue,hass,simulator}` und `plugins/{hue,hass,simulator}`. Dazu deren
  Einträge in `Makefile`, `.gitignore`, `.dockerignore` und im `deploy/Dockerfile` samt Kopfkommentar.
- **Kern-Tests, die heute Plugin-Dateien lesen:**
  - `internal/app/app_test.go` und `guest_test.go` nutzen statt des Simulators ein Test-Plugin des
    Kerns. Gemeint ist das bestehende `internal/plugins/testdata/fakeplugin`, erweitert um die Geräte,
    die die Tests brauchen.
  - `internal/api/plugins_hue_test.go` nutzt eine eingefrorene Kopie des Hue-Manifests unter
    `internal/api/testdata/`.
  - Die HA-Fixtures (`cmd/plugin-hass/testdata`) gehören dem Übersetzer im Kern. Sie ziehen nach
    `internal/automations/haimport/testdata/`. Das Plugin-Repo behält die Kopie, die seine eigenen
    Tests brauchen.
- **Ende-zu-Ende (`e2e/run.sh`):**
  1. Den Simulator aus `SIMULATOR_SRC` holen. Standard ist `$REPO_DIR/../HomeSphere-Simulator`. Fehlt
     es, wird `git@github.com:Code-Sphere-Development/HomeSphere-Simulator.git` mit `SIMULATOR_REF`
     (Standard `main`) in das Arbeitsverzeichnis geklont.
  2. Ihn mit einer temporären `go.work` (Simulator + `sdk/go` des Kerns) für Linux bauen.
  3. Ein abgeleitetes Image `FROM $IMAGE` bauen, das ihn root-eigen nach
     `/opt/smarthome/plugins/simulator` legt (`e2e/Dockerfile.simulator`).
  4. Die Tests gegen dieses Image laufen lassen.
- **HA-Import ohne Plugin:** Die Seite zeigt bei `no_plugin` einen Hinweis: Das Plugin „HA-Import“ ist
  nicht installiert, es kommt aus dem Marktplatz oder wird von Hand in ein Plugin-Verzeichnis gelegt.
  Deutsch und Englisch.
- **Doku `docs/betrieb.md`:**
  - Die Plugins sind nicht mehr eingebaut.
  - So installierst du ein Paket aus einem Plugin-Repo: über eine eigene Marktplatz-Quelle oder von
    Hand als weiteres `--plugin-dir`.
  - Update-Hinweis: Nach dem Update fehlen Hue, HA-Import und Simulator, bis sie installiert sind. Ihre
    Daten bleiben erhalten.

### Abschluss (nach dem Abschluss-Review, vor dem Merge-Bericht)

1. Den Kern auf `main` mergen und nach `origin` pushen.
2. In jedem Plugin-Repo das SDK auf die Pseudo-Version dieses Commits setzen (`go get …/sdk/go@<commit>`)
   und ohne `go.work` testen.
3. Die drei privaten Repos anlegen und pushen.

## Was dem Bauenden überlassen bleibt

- Die genaue Form des JSON in `contract` und die Namen der Abfragefunktionen. Sie richten sich nach dem,
  was die bisherigen Tests prüfen.
- Wie `fakeplugin` die Geräte bekommt, die `internal/app` braucht.
- Die README-Texte der Plugin-Repos (Deutsch, Fachbegriffe englisch).
