# Teilprojekt 6 (Marktplatz) – Entscheidungen und offene Punkte

Stand 2026-11-23, Branch `teilprojekt-6-marktplatz`. Dieses Dokument umfasst auch die
Überarbeitung der Oberfläche, die während Teilprojekt 6 auf deine Wünsche hin dazukam.

## Stand der Prüfung

- `go test ./...` grün. Die Linux-Tests des Launchers laufen als root im Docker-Container und sind
  ebenfalls grün (`make test-linux`).
- Web: 581 Tests grün, `npm run check` ohne Fehler.
- Ende-zu-Ende im Docker-Container (`make docker && make e2e-ui`): 41 von 41 grün. Davon prüfen
  7 neue Fälle den Marktplatz:
  - signierte Testquelle;
  - Widget im Rahmen;
  - Plugin über den Launcher;
  - Update und Zurückdrehen;
  - Vorlage mit Platz-Zuordnung;
  - manipuliertes Verzeichnis wird abgelehnt.
- Jede der 14 Aufgaben wurde einzeln reviewt. Die Oberfläche wurde zusätzlich nach jedem Paket
  reviewt.
- Am Ende stand ein Review über den ganzen Branch in drei Bereichen, gefolgt von einer
  Korrekturrunde.

## Für Collin zu prüfen

1. **Oberfläche:** Auf der Demo unter http://127.0.0.1:8766 (example / passwort) durchklicken:
   - Seitenleiste;
   - Verwaltung mit Zurück-Knöpfen;
   - „Geräte & Dienste“ mit „Gerät hinzufügen“;
   - Räume mit Etagen;
   - Dashboard-Editor mit Abschnitten nebeneinander und dem Modal;
   - Einstellungen.
2. **Offizielle Quelle:** Es gibt noch keinen Schlüssel. So richtest du sie ein (Ablauf mit
   `op run` in `docs/betrieb.md`, Abschnitt „Marktplatz“):
   1. Schlüssel mit `smarthome market keygen` erzeugen und den geheimen Teil in 1Password ablegen.
   2. Öffentlichen Schlüssel und Adresse in `internal/marketindex` (`OfficialKey`) und
      `internal/market` (`OfficialURL`) eintragen.
3. **Eigene Quelle testen:** eine kleine eigene Quelle bauen (`smarthome market pack/index/sign`),
   in der Plattform hinzufügen und ein Widget installieren.
4. **Apps aus dem Marktplatz:** Brauchen den Schlüssel der Quelle in `SMARTHOME_SUPERVISOR_MARKET_KEYS`
   (`compose.yaml`) und echtes Docker.
5. **Plugins aus dem Marktplatz mit Node-Laufzeit (`runtime: node`):** Dieser Weg ist nicht
   Ende-zu-Ende getestet. Der Test nutzt ein Go-Plugin.
6. **Hinter einem Reverse Proxy (Zoraxy):** Der Proxy muss die Host-Kopfzeile unverändert lassen,
   sonst laufen abgeschottete Widgets nicht.

## Rulings I made (mit Kosten, falls falsch)

1. **R1:** Die Prüfung von Vorlagen ist auch im Werkzeug `smarthome market pack` eingebaut. Kosten:
   keine.
2. **R2:** Vor einer Plugin-Installation lädt ein Probelauf das Paket, prüft es und entpackt es. Die
   Bestätigung zeigt dann, was das Plugin mitbringt. Die echte Installation nutzt den Probelauf
   wieder. Kosten: Der Download geschieht während der Anfrage.
3. **R3:** Antworten der Plattform dürfen nicht mehr in fremden Rahmen angezeigt werden. Ausgenommen
   sind die durchgeleiteten Apps aus Teilprojekt 5. Kosten: keine bekannt.
4. **Mindestversion auch für Apps:** Auch Apps beachten die Angabe `min_platform`. Kosten: keine.
5. **S1:** Eine öffentliche Quelle darf weder Bilder noch Pakete noch ihr eigenes Verzeichnis aus
   dem Heimnetz laden. Quellen im Heimnetz dürfen das. Kosten: Eine öffentliche Quelle kann keinen
   Spiegel im Heimnetz nutzen.
   - **Restrisiko:** Ein Herausgeber, der seinen eigenen DNS kontrolliert, kann die Einstufung als
     „lokal“ austricksen. Dann wären blinde Anfragen ins Heimnetz möglich, ohne dass Inhalte
     zurückfließen.
6. **S2:** Ein Verzeichnis darf höchstens 1000 Pakete enthalten. Bilder, die nicht mehr verwendet
   werden, werden gelöscht. Kosten: keine.
7. **S3:** Adressen mit Benutzer und Passwort werden abgelehnt. In Fehlern stehen sie gekürzt.
   Kosten: keine.
8. **Zugangsschlüssel kann aus dem Rahmen abfließen:** Ein Widget mit Kamera kann seinen
   Zugangsschlüssel nach außen geben. Dann sind die Schnappschüsse genau dieser Kameras bis zu
   12 Stunden ohne Anmeldung abrufbar. Ich nehme das hin, weil das Widget diese Bilder ohnehin
   selbst nach außen schicken kann.
9. **Einstellungen wie die Verwaltung aufgebaut:** Die Einstellungen sind wie die Verwaltung
   Seiten mit Zurück-Knopf. Kosten: keine.
10. **Widget-Auswahl im Editor:** Sie sortiert natürlich nach Namen, nicht nach Etage, weil sie eine
    einzige Liste ist. Kosten: keine.
11. **Ende-zu-Ende-Test mit Go-Plugin:** Der Test nutzt ein Go-Plugin statt eines Node-Plugins.
    Kosten: Der Weg `runtime: node` ist ungetestet (siehe oben).
12. **Plugin-Seiten für normale Benutzer:** Erlaubte Plugin-Seiten erscheinen für normale Benutzer
    unter Einstellungen › Integrationen, nicht in der Seitenleiste. Kosten: Wenn du sie lieber in
    der Seitenleiste willst, ist das eine kleine Änderung.
13. **Weitere Auslegungen bei der Oberfläche:**
    - Apps bleiben in der Seitenleiste.
    - „Hardware“ steht unter Netzwerk.
    - „Zusammenführen“ ist ein Knopf auf dem Geräte-Reiter.
    - Mitteilungen stehen in der Verwaltung zwischen Erweiterungen und Benutzer.
    - Die Steuer-Ansicht `/devices` hat keinen Navigationseintrag mehr.
14. **Gelöschte Etagen:** Ihre Namen merkt sich die Plattform (Migration 0035). Ein Vorschlag aus
    Home Assistant legt sie so nicht wieder an. Legst du sie selbst neu an, wird das Merkmal
    gelöscht.
15. **Zwei-Faktor-Pflicht für Admins standardmäßig aus:** Das war dein Wunsch. Nach einem Update ist
    sie damit auch bei bestehenden Installationen aus, ebenso für den ersten Admin.
    - Die Gesundheitsübersicht warnt weiterhin vor Admins ohne Zwei-Faktor-Anmeldung.
    - **Vor einer Veröffentlichung neu entscheiden.**

## Hinweise zum Update (stehen auch in `docs/betrieb.md`)

- **Zwei-Faktor-Pflicht:** Nach dem Update ist die Zwei-Faktor-Pflicht für Admins aus. Einschalten
  unter Verwaltung › System › Einstellungen.
- **Räume:** Es gibt keine manuelle Reihenfolge mehr. Räume sind nach Etage und Name sortiert.
- **Alte Sicherungen:** Eine `areas.yaml` aus der Zeit vor den Etagen löscht beim Import die
  Etagen-Zuordnung der Räume. Neue Sicherungen enthalten `floors.yaml`, `deleted_floors.yaml` und
  die Etagen-Entscheidung jedes Raums. Eine neue Sicherung lässt sich in einer älteren Version
  nicht einspielen.
- **Datenbank-Wiederherstellung:** Wird eine Datenbank-Sicherung von vor einer
  Marktplatz-Installation eingespielt, bleiben die Plugin-Dateien liegen. Das Plugin erscheint
  ausgeschaltet. Eine erneute Installation übernimmt es wieder.

## Verschobene Kleinigkeiten

**Marktplatz und Kern**
- Abschottung:
  - Im abgeschotteten Rahmen sind Übersetzungen der Plattform nicht verfügbar.
  - Marktplatz-Plugin-Seiten im Rahmen bekommen ihre eigenen Übersetzungen noch nicht. `t` liefert
    dort den Schlüssel.
  - Ein Widget mit einer unbehandelten Promise-Ablehnung zeigt die Fehlerkachel. Ist das so
    gewollt?
  - Fremde Kamera-Widgets bekommen im Rahmen kein Live-Bild, nur Schnappschüsse.
- Paketliste und Abruf:
  - Ist die neueste Version eines Pakets inkompatibel, gilt das ganze Paket als inkompatibel, auch
    wenn eine ältere passen würde.
  - Ein zweiter Bild-Abruf für dieselbe Quelle wird übersprungen, solange einer läuft.
  - Kein Proxy-Support (`HTTP(S)_PROXY`) für den Marktplatz.
- Werkzeug `smarthome market`: Es folgt bis zu 10 Weiterleitungen statt 5 und prüft die Bildtypen
  erst bei der Installation.
- Entpacken:
  - Leicht erhöhte CPU-Last beim Entpacken.
  - Archive, bei denen ein Verzeichnis nach seinen Dateien steht, werden abgelehnt.
- Launcher: Bricht er mitten in einer Operation ab, kann nach einem dritten Umbenennen eine
  `.swap` liegen bleiben.
- Supervisor:
  - Er bekommt ein abgelehntes Verzeichnis jede Minute erneut.
  - Bevor der Kern das Verzeichnis neu übermittelt hat, lassen sich Marktplatz-Apps nicht starten.
- `DETAIL_PAGES` (Detailseiten von Plugins ausblenden) ist im Kern fest eingetragen. Besser wäre
  ein Manifest-Feld `nav: false`.

- Lehnt der Supervisor eine Installation oder ein Update einer Marktplatz-App sofort ab (z. B. Namenskollision, Supervisor nicht erreichbar), steht in Auftrag und Liste nur „interner Fehler (Details im Protokoll)“ statt des Grundes.
- Nach dem Entfernen eines Marktplatz-Plugins mit „Daten auch löschen“ kann eine ältere Plattform-Version die Benutzer-Zuordnung der Plugins nicht mehr lesen (Rückkehr auf eine ältere Version wird nicht unterstützt).

**Oberfläche**
- `/devices` hat keine Etagen-Überschriften.
- Die Knöpfe ↑/↓ bei Abschnitten heißen „nach oben/unten“, auch wenn die Abschnitte nebeneinander
  stehen.
- Eine Vorlage, deren Widget breiter ist als sein Abschnitt, wird erst beim Anlegen des Dashboards
  abgelehnt, nicht schon beim Import.
- Vereinzelte Formatierungsunterschiede in Testdateien (Anführungszeichen).

## Größere Folgekandidaten

- **Grundriss-Editor:** Entwurf in `docs/superpowers/specs/2026-11-23-grundriss-editor-entwurf.md`,
  als eigenes Teilprojekt nach Teilprojekt 7.
- **Bewertungen aus der Plattform abgeben:** braucht Collins Dienst (Teilprojekt 8).
- **Automatische Updates:** erst mit der Sicherung vor Updates (Teilprojekt 8).
- **WLAN- und Bluetooth-Integration:** erscheinen dann automatisch unter Netzwerk.
- **Live-Kamerabild für abgeschottete Widgets:** über die Brücke.
