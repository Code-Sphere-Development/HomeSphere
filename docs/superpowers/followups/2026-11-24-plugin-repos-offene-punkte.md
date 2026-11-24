# Teilprojekt „Plugin-Repos“ – Entscheidungen und offene Punkte

Stand 2026-11-24, Branch `plugin-repos`. Dieses Dokument umfasst auch zwei Zusatzwünsche aus derselben Zeit:

- das Branding „HomeSphere“;
- die Bearbeiten-Ansicht der Geräte-Detailseite.

## Ergebnis

- **Go-SDK:** Es liegt als eigenes Modul unter `sdk/go` (`github.com/Code-Sphere-Development/HomeSphere/sdk/go`). Enthalten sind:
  - `pluginsdk`
  - `pluginpb`
  - `pluginutil`
  - `fakecore`
  - `contract`: der Befehlskatalog des Kerns als JSON. Ein Golden-Test hält ihn aktuell.
- **Eigene Repos** (lokal neben dem Kern, privat auf GitHub):
  - `HSP-Philips-Hue`
  - `HSP-HA-Import` (Plugin „Home Assistant“)
  - `HSP-Simulator`

  Jedes hängt nur am SDK. `make package` baut Marktplatz-Pakete für amd64 und arm64.
- **Kern:** Eingebaut sind nur noch Zigbee und Matter. Die Ende-zu-Ende-Tests bauen den Simulator aus seinem Repo (`e2e/run.sh`, `SIMULATOR_SRC`/`SIMULATOR_REF`).
- **Branding:** Wo man heute „Smarthome“ sah, steht jetzt „HomeSphere“. Die Abkürzung „HSP“ dient als Präfix für die Repos.
- **Geräte-Detailseite:** Anzeigename, Raum und Kategorie werden nur angezeigt. „Bearbeiten“ öffnet einen Dialog.

## Stand der Prüfung

- `go test ./...` im Kern und im SDK ist grün. In jedem Plugin-Repo sind `go test`, `make check` und `make package` grün.
- Web: 657 Tests, `npm run check` ohne Fehler.
- Ende-zu-Ende im Docker-Container: 45 von 45, mit dem Simulator aus seinem Repo.
- Alle 8 Aufgaben sind einzeln reviewt. Dazu kamen ein Abschluss-Review, eine Korrekturrunde mit 12 Punkten und ein Review dieser Korrekturen.

## Für Collin zu prüfen

1. **Nach dem Update fehlen Hue und „Home Assistant“.** Ihre Daten bleiben erhalten. Wieder einbinden lassen sie sich über eine eigene Marktplatz-Quelle oder von Hand als weiteres `--plugin-dir`. Wie das geht, steht in `docs/betrieb.md`, Abschnitt „Plugins“.
2. **Systemd-Installationen:** Die alten Kopien von `simulator` und `hass` in `/opt/smarthome/plugins` musst du von Hand löschen. Die Daten unter `<data>/plugins/<id>` bleiben.
3. **Repos auf GitHub:** Sie sind privat. Plugin-Repos brauchen zum Bauen Lesezugriff auf `HomeSphere`:
   - `GOPRIVATE=github.com/Code-Sphere-Development`
   - Git über SSH (steht in den READMEs)

## Rulings I made (mit Kosten, falls falsch)

1. **Historie:** Übernommen wurde nur der Branch `plugin-repos` (mit `git filter-branch`, ohne `git filter-repo`). Kosten: keine.
2. **`builtin: true` entfällt** bei Simulator und Hue. Marktplatz-Pakete dürfen nicht „eingebaut“ sein. Kosten: Der Simulator startet nach einer frischen Installation ausgeschaltet. Die Ende-zu-Ende-Tests schalten ihn ein.
3. **Lokale Entwicklung:** Die `go.work` der Plugin-Repos braucht ein `replace` auf das lokale SDK. Das steht in den READMEs. Kosten: keine.
4. **Repo-Namen:** „HSP-PLUGIN-NAME“ habe ich als Präfix plus Pluginname gelesen, geschrieben wie die anderen Repos der Organisation. Hue heißt `HSP-Philips-Hue`, in der Schreibweise der Marke. Kosten: eine Umbenennung, falls du es anders willst.
5. **Branding nur dort, wo man es sieht:**
   - Unverändert bleiben: Programm `smarthome`, Umgebungsvariablen `SMARTHOME_*`, Go-Modul, Datenpfade, Docker-Image-Name und die Plugin-Schnittstelle `window.smarthome`.
   - Kosten: Intern heißt es weiter „smarthome“. Das solltest du vor der Veröffentlichung entscheiden.
6. **Kurzname der App:** Auf dem Homescreen steht „HomeSphere“, nicht „HSP“. Kosten: keine.
7. **Matter:** Der Herstellername „Smarthome“ bleibt. Er ist in anderen Apps sichtbar, und eine Änderung könnte gekoppelte Geräte betreffen. Kosten: Andere Apps zeigen weiter „Smarthome“.
8. **Doku-Fehler:** Einen Fehler in der Doku aus Aufgabe 8 habe ich in die Abschluss-Korrektur verschoben statt in eine eigene Runde. Kosten: keine.
9. **Simulator-Klon:** `e2e/run.sh` klont den Simulator ins Arbeitsverzeichnis, wie im Entwurf beschrieben. Kosten: Ohne Geschwister-Checkout wird jedes Mal neu geklont.
10. **Zwei kleine Restpunkte bleiben offen** (siehe unten). Kosten: eine kleine Testlücke.

## Offene Kleinigkeiten

- **Hue-Test:** Er prüft noch nicht die Seitentitel (de/en) und die Übersetzung der Schema-Feldtitel.
- **Makefile:** Ist die Version in `plugin.yaml` ungültig, scheitert auch `make clean`.
- **Testvorlage Hue:** `internal/api/testdata/hue/plugin.yaml` hat noch `builtin: true`, das Repo nicht mehr.
- **Dockerfile:** `e2e/Dockerfile.simulator` enthält ein überflüssiges zweites `USER root`.
- **Abhängigkeit:** `HSP-HA-Import` braucht `go.yaml.in/yaml/v3` nur für Tests.
- **Test-Robustheit in `HSP-HA-Import`:** Im `host_test` gibt es eine Reihenfolge-Annahme, eine Goroutine wird nicht beendet, und die Zeitgrenze ist zu großzügig.

## Größere Folgekandidaten

- **Geräte verschwundener Plugins:** Lädt ein Plugin nicht mehr, sollen seine Geräte beim Start als „nicht verfügbar“ markiert werden, mit einem Grund wie „Plugin fehlt“. Heute passiert das nur bei sauberem Herunterfahren.
- **Offizielle Quelle:** Die Laravel-App wird Homepage, Doku und offizieller Index. Die Pakete kommen aus GitHub-Releases. Das hängt daran, dass die Repos öffentlich werden.
- **CI auf GitHub:** Für die Plugin-Repos, dafür braucht es ein Token für das private SDK.
- **Geplante Integrationen:** siehe `docs/integrationen-roadmap.md`.
