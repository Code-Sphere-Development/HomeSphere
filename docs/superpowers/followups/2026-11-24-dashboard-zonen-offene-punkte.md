# Teilprojekt „Dashboard-Zonen“ – Entscheidungen und offene Punkte

Stand 2026-11-24, Branch `dashboard-zonen`. Zwei Zusatzwünsche kamen während des Teilprojekts dazu und
gehören mit in dieses Dokument:

- Aufgabe 8: keine Dashboard-Vorlagen von außen, Reihenfolge der Dashboards per Pfeil-Knöpfen.
- Aufgabe 9: eine neue Geräte-Detailseite.

## Ergebnis

- **Aufbau jedes Dashboards:**
  - Kopf mit Titel, Tabs und „Bearbeiten“.
  - Infozeile mit kleinen Kennzahlen.
  - Raster des gewählten Tabs.
  - Adresse: `/d/<dashboard>/<tab>`. Im Kiosk-Modus bleibt die Tab-Leiste, und das Raster passt auf
    den Bildschirm.
- **Info-Chips:**
  - Wert einer Fähigkeit, Anzahl aktiver Geräte, Durchschnitt, Aufgaben (heute/überfällig), Probleme.
  - Sie zählen nur Geräte, die der Betrachter sehen darf. Gruppen zählen nicht doppelt.
- **Standard-Dashboards:** Sie füllen ihre Infozeile selbst. Raumklima zeigt z. B. Ø Temperatur und
  Ø Luftfeuchte, Beleuchtung die eingeschalteten Lichter.
- **Editor:** Tabs anlegen, umbenennen, verschieben und löschen. Info-Chips hinzufügen, umsortieren und
  einstellen.
- **Vorlagen:** Es gibt nur die eingebauten Standard-Dashboards. Den Export als Vorlage gibt es nicht
  mehr, ebenso keine Dashboard-Vorlagen aus dem Marktplatz.
- **Dashboard-Liste in der Verwaltung:** Reihenfolge per ↑/↓, keine Spalte und kein Feld „Position“ mehr.
- **Geräte-Detailseite:**
  - Volle Breite, aktuelle Werte live.
  - Was das Gerät selbst anbietet, lässt sich direkt bedienen: Schalter, Auswahl, Zahlenwert, Taster.
    Dabei gelten Bestätigung und PIN wie auf dem Dashboard.
  - Unsere Einstellungen stehen im Fenster „Einstellungen“ je Fähigkeit: Anzeigename, Darstellen als,
    Sicherheitsrelevant, PIN nötig, Erwartet offline, Zeitfenster, Verstummt nach, Verschieben.
- **Nebenbei behoben:** Das Uhr-Widget zeigte nur eine Fehlerkachel. Der Simulator meldet jetzt
  „HomeSphere“ als Hersteller (Repo `HSP-Simulator`, noch nicht gepusht).

## Stand der Prüfung

- `go test -count=1 ./...` grün.
- Web: 719 Tests, `npm run check` ohne Fehler.
- Ende-zu-Ende im Docker-Container: 45 von 45. Darunter ist ein neuer Fall: Ein Admin legt den Tab
  „Obergeschoss“ mit einem Chip an, ein Benutzer sieht ihn.
- Alle 9 Aufgaben sind einzeln reviewt. Danach kamen zwei Abschluss-Reviews (Kern und Oberfläche), eine
  Korrekturrunde und ein Review dieser Korrekturen.

## Rulings I made (mit Kosten, falls falsch)

1. **Go-Typname:** Der Typ heißt weiter `LayoutV2`, obwohl das Layout jetzt Version 3 hat. Das hält den
   Umbau klein. Kosten: ein irreführender Name im Code.
2. **Chip mit unsichtbarem Raum:** Der Chip entfällt, statt ohne Raum weiterzuzählen. Sonst würde er
   plötzlich alles zählen. Kosten: keine.
3. **Inhalt für gelöschte Tabs:** Er wird beim Speichern verworfen, statt das Speichern abzulehnen.
   Kosten: Ein veralteter Editor verliert still den Inhalt eines inzwischen gelöschten Tabs.
4. **Gruppen beim Zählen:** Sie zählen nicht mit, weil eine Lichtgruppe samt ihren Lampen sonst doppelt
   erschiene. Kosten: Eine Gruppe ohne sichtbare Mitglieder wird nicht gezählt.
5. **Aufräumen alter Marktplatz-Vorlagen entfällt,** weil HomeSphere noch nirgends installiert ist.
   Kosten: keine.
6. **Namen in der Oberfläche:** Der Subheader heißt „Infozeile“, die Tab-Leiste für Screenreader „Tabs“.
   Kosten: Umbenennen, falls du andere Begriffe willst.
7. **Update-Hinweis zu Layout-Version 3:** Er ist aus `docs/betrieb.md` entfernt, weil es noch keine
   Installation gibt. Kosten: keine.
8. **Matter-Herstellername:** Er bleibt „Smarthome“, weil er in anderen Apps sichtbar ist und gekoppelte
   Geräte betrifft. Kosten: Apple Home & Co. zeigen weiter „Smarthome“.

## Offene Punkte und Folgekandidaten

- **Tabs ohne Revision:**
  - Speichern zwei Admins gleichzeitig Tabs, gewinnt der letzte.
  - Ein veralteter Editor kann einen gerade gelöschten Tab leer zurückbringen oder einen neuen löschen.
  - Für einen Haushalt ist das vorerst in Ordnung.
- **Ein altes Layout (Version 2) über die Schnittstelle:** Auf einem Dashboard mit mehreren Tabs leert
  es die anderen Tabs für diesen Gerätetyp. Die eigene Oberfläche schickt immer Version 3.
- **Ruhender Vorlagen-Code:** Der Code zum Lesen und Anwenden von Vorlagen liegt still im Kern, falls
  der Export zurückkommt. Er gehört entfernt oder wieder eingeschaltet, sobald das entschieden ist.
- **Gruppen im Chip „Wert einer Fähigkeit“:** Ob man dort auch eine Gruppen-Fähigkeit wählen kann, ist
  noch offen. Das braucht eine Produktentscheidung.
- **Zahl im Aufgaben-Chip:** Sie braucht eine Anfrage je Liste, weil es keinen Zähl-Endpunkt gibt.
- **Undo im Editor:** Es umfasst keine Tab-Änderungen (anlegen, umbenennen, löschen).
- **Chips im Editor:** Sie erscheinen als Textbeschriftung, nicht als Live-Vorschau.
- **Geräte-Detailseite:** Nach einem Verbindungsabbruch werden nur die Live-Werte neu geladen, nicht die
  Verwaltungsdaten.
- **Hue-Bridge:** In ihrer App-Liste steht noch `smarthome#plugin`.
- **Ende-zu-Ende-Lücken:** Pfeil-Sortierung der Dashboards und die neue Geräte-Detailseite sind nur mit
  Unit-Tests abgedeckt.
