# Teilprojekt 5 (Apps) – Entscheidungen und offene Punkte

Stand 2026-11-22, Branch `teilprojekt-5-apps`.

## Stand der Prüfung

- `go test ./...` grün; Race-Tests für `apps`, `api`, `supervisor` und `app` grün.
- Web: 429 Tests grün, `npm run check` ohne Fehler.
- `make e2e-ui`: 32 von 32 grün, davon 7 neue App-Fälle. Getestet gegen das frisch gebaute Image auf dem Endstand.
- Supervisor-Container mit den Compose-Optionen (`cap_drop ALL` + `CHOWN`, `read_only`, `no-new-privileges`) auf einem Linux-Volume gestartet: Er legt den Socket `root:10000 0660` in einem `0750`-Verzeichnis an. Ohne `docker.sock` getestet; die echte Docker-Anbindung prüfst du.

## Für Collin zu prüfen

1. **Uptime Kuma aus deinem LXC einbinden:**
   - Port-Modus, deiner Rolle freigeben, im Rahmen öffnen.
   - Prüfen, ob die WebSocket-Verbindung von Kuma steht (Live-Status).
   - Die Plattform schreibt die Origin-Kopfzeile auf die Upstream-Adresse um. Das sollte mit `UPTIME_KUMA_WS_ORIGIN_CHECK=cors-like` klappen.
2. **Hostname-Modus hinter Zoraxy:**
   - `apps.platform_url` setzen.
   - `trusted_proxies` muss den Proxy enthalten.
   - Prüfen, ob der Rahmen lädt und die Rückleitung zur Anmeldung stimmt.
3. **iPhone/Safari:** „In neuem Tab öffnen“ und Apps im Tab-Modus prüfen, auch als Homescreen-App. Zusätzlich die Rahmenhöhe auf dem Handy.
4. **Supervisor mit echtem Docker** (nicht am Mac, siehe unten):
   - Uptime Kuma und Node-RED installieren und starten.
   - Ein Update auslösen, eine App mit und ohne „Daten auch löschen“ entfernen.
   - Prüfen, dass andere Container unberührt bleiben.
   - Prüfen, dass der Uptime-Kuma-Ping-Monitor ohne `NET_RAW` funktioniert. Er braucht Dockers `ping_group_range`, Standard ab Docker 20.10.
5. **Direkt nach jeder Installation die eigene Anmeldung der App einrichten:**
   - Node-RED hat ab Werk keine Editor-Anmeldung.
   - Die Einrichtungsseite von Uptime Kuma gehört dem, der sie zuerst öffnet.
   - Lokale Prozesse und Container im Standard-Bridge-Netz erreichen die App auch ohne Plattform-Anmeldung (siehe Folgekandidaten).
6. **Bestehende Installation:** `install.sh` überschreibt eine vorhandene `compose.yaml` nicht. Den Dienst `supervisor` musst du von Hand übernehmen; die Anleitung steht in `docs/betrieb.md`.
7. **Gesundheit:** Nach dem Abschalten einer App erscheint nach etwa 3 Minuten `app_unreachable`.

## Entscheidungen, die ich getroffen habe (mit Kosten, falls falsch)

1. **Eigener Ursprung pro App statt Unterpfad** (Spec §3). Kosten: Jede App braucht einen eigenen Port oder Hostnamen. Dafür kann das JavaScript einer App nie mit deiner Sitzung die Plattform steuern.
2. **R1:** `Store.Delete` lehnt installierte Apps ab; nur `DeleteInstalled` (Abgleich/Entfernen) löscht sie. Kosten: Eine kleine API-Umbenennung, falls du es anders willst.
3. **R2:** Die Sitzungsprüfung für Apps nutzt dieselbe Logik wie die normale Anmeldung (in `internal/api`). Kosten: Der Adapter zieht um, falls er woanders hingehört.
4. **R3:** Der Supervisor-Container läuft mit `cap_drop ALL` + `CHOWN`; das ist auf Linux geprüft. Kosten: eine Zeile, falls dein Docker mehr braucht.
5. **R4:** Der Hostname-Modus setzt `apps.platform_url` voraus. Kosten: eine Einstellung mehr für Hostname-Apps.
6. **R5 (Sicherheitsprüfung):** Ein Ticket wird nur eingelöst, wenn der Browser keine oder die passende Plattform-Sitzung hat. Im Port-Modus ist eine Sitzung Pflicht.
   - Kosten: Im Hostname-Modus bleibt ein abgefangener Link 60 Sekunden einlösbar.
   - Folge: Wer dir einen fremden Link unterschiebt, lässt dich die App unter seiner Identität sehen. Zugriff auf deine Daten bekommt er nicht.
7. **Fehlende Origin-Kopfzeile** bei verändernden Anfragen an eine App wird durchgelassen. Browser senden sie bei solchen Anfragen von anderen Seiten immer mit. Zusätzlich prüft die Plattform jetzt `Sec-Fetch-Site`. Kosten: Ein Nicht-Browser-Client könnte die Prüfung umgehen; er hat aber kein Cookie von dir.
8. **Neuer Tab in Safari:**
   - Der Tab öffnet sich leer beim Antippen. Dann setzt die Plattform `opener = null` und erst danach die Adresse, statt `noopener` zu verwenden.
   - Kosten: Es gibt keine eigene Browser-Prozessgruppe für den Tab. Die Verbindung zur Plattform-Seite ist aber gekappt, und es wird kein Referrer gesendet.
9. **Hinweis bei fehlendem Supervisor:** Er nennt `docs/betrieb.md` als Text und verlinkt nicht, weil die Plattform keine Doku ausliefert.
10. **Update-Aufräumen:**
    - `-old` heißt: Update unvollständig. Die alte Version wird wiederhergestellt, außer der neue Container läuft.
    - `-retired` heißt: Update fertig. Der alte Container wird gelöscht.
    - Kosten: Fällt Docker dreimal hintereinander aus, kann ein fertiges Update zurückgedreht werden. Volumes werden nie angefasst.
11. **Port-Modus nutzt immer die Adresse aus der Anfrage**, auch wenn `apps.platform_url` gesetzt ist. Damit ist ein Fehler im Plan korrigiert, die Spec §4 verlangt es so. Kosten: keine bekannt.
12. **Neue WebSocket-Meldung `apps_changed`** ohne Inhalt. Jeder Client lädt danach mit seinen eigenen Rechten neu. Kosten: Ältere Clients ignorieren sie, bei ihnen aktualisiert sich die Navigation erst später.

## Verschobene Kleinigkeiten

**Supervisor**
- `Remove` kann „entfernt“ melden, obwohl ein `-old`/`-retired` übrig bleibt. Das passiert nur, wenn Docker dreimal hintereinander versagt.
- Ein abstürzender Container im Zustand „restarting“ zählt als laufend.
- Ein Update, dessen Image sofort abstürzt, gilt als Erfolg.
- Ein Port im Bereich 18100–18199, den ein Host-Prozess belegt, blockiert die Installation.
- Die Protokolle einer App, die aus dem Katalog verschwunden ist, sind nicht abrufbar.
- Ein außerhalb neu getaggtes Image wird nicht als Update erkannt.
- Der Zustand „vor dem Update gestoppt“ liegt nur im Speicher; nach einem Absturz startet die App.

**Kern**
- Konflikte mit dem App-Cookie auf dem App-Ursprung schreiben bei jedem Vorfall einen Audit-Eintrag, ohne Drosselung.
- Zwischen dem Ändern von `platform_url` und dem Anlegen einer App kann ein Wettlauf auftreten (nur Admin).
- Der Abgleich nach einem verlorenen Auftrag und eine gleichzeitige Neuinstallation können sich überschneiden. Das heilt sich beim nächsten Abgleich selbst.
- Der Aufräumlauf der Tickets ist ungedrosselt; es gibt kein Single-Flight beim Nachprüfen.
- Ein Logout auf dem App-Ursprung ist per CSRF auslösbar. Folge im schlimmsten Fall: abgemeldet von einer App.
- Der Referer an die App enthält kein Upstream-Pfadpräfix.
- WebSockets von Hostname-Apps werden beim Herunterfahren nicht aktiv geschlossen.
- Ein Datenbankfehler im Gesundheitsabgleich erzeugt ein falsches „behoben/neu“-Paar.
- Der Test `TestUnSafeNextFallsBackToRoot` wurde versehentlich umbenannt.

**Oberfläche**
- In der unteren Leiste auf dem Handy fehlt der Status-Punkt, wenn die Apps direkt in der Leiste stehen.
- Bei Aufträgen gibt es keinen Fortschrittswert, nur den Schritt.
- Der Adress-Link in der Verwaltung öffnet die App ohne Ticket, also über die Anmeldung.

**Entwicklung am Mac**
- Docker Desktop kann den Socket im Bind-Mount nicht chownen (EINVAL). Der Supervisor läuft am Mac deshalb nur mit einem benannten Volume.
- Laut Spec gibt es am Mac nur eingebundene Apps.

## Größere Folgekandidaten

- **Eigenes Docker-Netz für Apps** (`enable_icc=false`): Apps wären dann nicht mehr von anderen Containern im Standard-Bridge-Netz erreichbar. Optional kommt eine Anmeldung direkt am App-Port hinzu.
- **`__Host-`-Cookie-Präfix für die Plattform unter HTTPS:** Das härtet gegen Cookie-Tossing.
- **Hostname-Modus mit gebundenem Ticket:** zum Beispiel über eine Bestätigung durch die Plattform. Damit entfiele das 60-Sekunden-Restrisiko.
- **Sicherung der App-Daten** in der Plattform-Sicherung.
- **Digest-Pinning und Signaturen für den Katalog:** gehört zu Teilprojekt 6, Marktplatz.
