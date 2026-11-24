# Teilprojekt „Dashboard-Zonen“: Header, Subheader, Inhalt – mit Tabs

Stand: 2026-11-24 · Entscheidungen von Collin am selben Tag

## Absicht

Jedes Dashboard hat denselben Aufbau. Man sieht sofort, wo man ist, kann zwischen Ansichten wechseln
und hat die wichtigsten Kennzahlen auf einen Blick, bevor das Raster mit den Widgets kommt.

## Entscheidungen von Collin

- **Drei Zonen, immer:**
  1. **Header:** Name, Tabs, Bearbeiten usw.
  2. **Subheader:** kleine Widgets mit kurzen Infos, z. B. Temperatur oder Anzahl.
  3. **Inhalt:** das Raster mit den Widgets.
- **Tabs:** mehrere Ansichten pro Dashboard, z. B. „Erdgeschoss | Obergeschoss“. Jeder Tab hat einen
  eigenen Subheader und ein eigenes Raster.
- **Standard-Dashboards füllen ihren Subheader automatisch:**
  - Raumklima: Durchschnittstemperatur, Luftfeuchte
  - Sicherheit: offene Fenster/Türen, Alarmstatus
  - Beleuchtung: eingeschaltete Lichter
  - Aufgaben: heute fällig, überfällig
  - Wartung: Anzahl Probleme

## Ziele

1. **Header** auf jeder Dashboard-Seite:
   - Titel des Dashboards.
   - Tab-Leiste: nur bei mehr als einem Tab.
   - Aktionen rechts, heute „Bearbeiten“.
   - Im Kiosk-Modus entfällt der Titel, die Tab-Leiste bleibt (ein Wandtablet muss Tabs wechseln können).
2. **Subheader:**
   - Eine Reihe kleiner Info-Widgets („Chips“), die auf schmalen Geräten umbrechen.
   - Ein leerer Subheader nimmt keinen Platz ein.
3. **Inhalt:** das bestehende Raster aus Abschnitten, unverändert im Verhalten, jetzt je Tab.
4. **Tabs:**
   - Gespeichert pro Dashboard: ID, Titel, optionales Icon, Reihenfolge.
   - Ein Dashboard ohne eigene Tabs hat genau einen unsichtbaren Tab `main`.
   - URL: `/d/<slug>` öffnet den ersten Tab, `/d/<slug>/<tab-id>` einen bestimmten.
5. **Info-Widgets** (nur im Subheader erlaubt, Rasterwidgets nur im Raster):

   | Typ | Inhalt | Bindung | Konfiguration |
   |---|---|---|---|
   | `info_value` | Wert einer Fähigkeit mit Namen (z. B. Außentemperatur, Alarmstatus) | `capability` | – |
   | `info_count` | Anzahl der sichtbaren Fähigkeiten einer Anzeigeart, die „aktiv“ sind | – | `display_type`, optional `area_id` |
   | `info_average` | Mittelwert einer messenden Anzeigeart | – | `display_type` (`temperature`, `humidity`, `air_quality`), optional `area_id` |
   | `info_tasks` | heute fällig / überfällig über die sichtbaren Listen | – | – |
   | `info_health` | Anzahl offener Probleme der Gesundheitsübersicht | – | – |

   - **Bedeutung von „aktiv“** (eine feste Tabelle im Code):
     - `light`, `switch`: an
     - `door`, `window`: offen
     - `motion`: erkannt
     - `water`: nass
     - `lock`: entriegelt
     - `media_player`: spielt
   - **Rechte:** Zählung und Mittelwert laufen im Browser über die Geräte, die der Betrachter sehen darf.
     Sie zeigen nie mehr, als er sehen darf.
   - **Keine Werte:** Ohne passende Geräte zeigt ein Chip „–“. Generierte Dashboards lassen solche Chips
     weg.
6. **Standard-Dashboards:**
   - Sie bleiben einseitig, haben also einen Tab.
   - Ihr Subheader wird wie oben generiert, mit den Chips, für die es sichtbare Geräte gibt.
7. **Editor:**
   - Tabs anlegen, umbenennen, umsortieren und löschen. Löschen nur mit Bestätigung, es entfernt den
     Inhalt des Tabs aus allen Layouts.
   - Je Tab Info-Widgets hinzufügen, umsortieren und entfernen. Die Einstellungen öffnen im bestehenden
     Modal.
   - Das Raster je Tab funktioniert wie bisher.

## Nicht-Ziele

- **Info-Widgets fremder Plugins oder Pakete:** gibt es vorerst nicht. Das Manifest-Feld `zone` kommt
  später.
- **Unterschiedliche Tabs je Gerätetyp:** gibt es nicht. Die Tabs sind für Telefon, Tablet und Desktop
  dieselben, nur der Inhalt je Tab darf sich pro Gerätetyp unterscheiden (wie heute das Layout).
- **Neue Kennzahl-Quellen im Kern:** Aggregation im Browser genügt.

## Anti-Ziele

- Ein Info-Chip darf nie verraten, dass es Geräte gibt, die der Betrachter nicht sehen darf. Auch eine
  Anzahl verrät das.
- Bestehende Layouts, Sicherungen und Marktplatz-Vorlagen müssen weiter funktionieren.

## Ansätze (betrachtet)

1. **Tabs als eigene Tabelle, Layout je Gerätetyp enthält den Inhalt je Tab (gewählt):**
   - Tab-Titel und Reihenfolge gibt es nur einmal. Sie können zwischen Telefon und Desktop nicht
     auseinanderlaufen.
   - Revision und Vererbung je Gerätetyp bleiben wie heute.
2. **Tabs nur im Layout-JSON je Gerätetyp:** Das braucht keine neue Tabelle. Dann kann aber das
   Telefon-Layout andere Tabs haben als das Desktop-Layout, und Speichern müsste alle Gerätetypen
   gleichzeitig ändern.
3. **Jeder Tab als eigenes Dashboard mit Gruppierung:** Rechte, Navigation und Vorlagen würden doppelt
   kompliziert.

## Gestaltung

### Datenmodell (Layout Version 3)

- **Form:**

  ```json
  { "version": 3, "fit": false,
    "tabs": [ { "id": "main",
                "subheader": [ { "id": "i1", "type": "info_average", "config": { "display_type": "temperature" } } ],
                "sections": [ … wie SectionV2 … ] } ] }
  ```

- **Subheader-Widget:** `{id, type, capability_id?, device_id?, area_id?, config?}`. Es hat keine
  Position und keine Größe; die Reihenfolge ist die Position. Höchstens 12 je Tab.
- **Lesen alter Layouts:** Version 0/1/2 werden beim Lesen zu Version 3 mit einem Tab `main` und leerem
  Subheader. Das betrifft Speicher, Sicherung und Marktplatz-Vorlagen. Geschrieben wird immer Version 3.
- **Tabelle `dashboard_tabs`:**
  - Spalten: `dashboard_id`, `id`, `title`, `icon`, `position`. Primärschlüssel
    (`dashboard_id`, `id`), Löschen kaskadiert mit dem Dashboard.
  - Keine Zeile bedeutet: ein Tab `main` ohne Titel.
- **Normalisierung beim Lesen:** Die Tabs eines Layouts werden auf die Tabs des Dashboards abgebildet.
  Ein fehlender Tab wird leer ergänzt, ein unbekannter Tab entfällt. Die Reihenfolge kommt aus der
  Tabelle.
- **Validierung:**
  - Info-Typen sind nur im Subheader erlaubt, Rastertypen nur in Abschnitten.
  - Die Bindung wird geprüft.
  - IDs sind über alle Tabs eindeutig.
  - Die bestehenden Grenzen (Anzahl, Bytes) gelten für das ganze Layout.

### Schnittstelle

- **`GET /dashboards/{slug}?form_factor=`:** liefert zusätzlich `tabs: [{id, title, icon}]`, das Layout
  in Version 3.
- **`PUT /admin/dashboards/{id}/tabs`:**
  - Body: `{tabs: [{id, title, icon}]}`. Die Reihenfolge ist die Position.
  - Ein entfernter Tab löscht seinen Inhalt aus allen gespeicherten Layouts und erhöht deren Revision,
    alles in einer Transaktion.
  - Fehlt `main` und es bleibt mindestens ein Tab, ist das erlaubt. Eine leere Liste bedeutet: ein
    einzelner Tab `main` ohne Titel.
  - Tab-IDs: `[a-z0-9-]{1,32}`, eindeutig. Titel: 1–40 Zeichen. Höchstens 12 Tabs.
  - Audit `dashboard.tabs.put`.
- **`PUT …/layouts/{ff}`:** nimmt Version 3 an. Version 2 wird angenommen und umgewandelt, damit alte
  Clients nicht brechen.

### Standard-Dashboards (`Generate`)

Je Vorlage entsteht ein Tab `main`. Sein Subheader wird so gefüllt, jeweils nur mit Chips, für die der
Betrachter passende sichtbare Fähigkeiten hat:

| Vorlage | Subheader |
|---|---|
| climate | `info_average` temperature, `info_average` humidity |
| security | `info_count` window, `info_count` door, `info_value` der ersten Alarm-Fähigkeit (nach Gerätename) |
| lighting | `info_count` light |
| todo | `info_tasks`, wenn der Betrachter mindestens eine Liste sieht |
| health | `info_health` |
| media | `info_count` media_player |

`health_summary` bleibt im Raster des Wartungs-Dashboards. Es zeigt mehr als nur die Anzahl.

### Marktplatz-Vorlagen und Sicherung

- **Marktplatz-Vorlagen:**
  - Format 1 (Layout Version 2) bleibt lesbar und wird zu einem Tab.
  - Neue Exporte schreiben Layout Version 3 samt Tabs (`tabs: [{id, title{de,en}}]` in der Vorlage).
  - Slots sind auch im Subheader erlaubt.
- **Sicherung:**
  - `dashboards.yaml` bekommt die Tabs je Dashboard.
  - Layouts werden wie bisher roh übernommen. Beim Lesen werden sie umgewandelt.
  - Eine neue Sicherung lässt sich in einer älteren Version nicht einspielen. Das steht im Update-Hinweis.

### Oberfläche

- **Route:** `web/src/routes/d/[slug]/[[tab]]/+page.svelte` (die bisherige Seite zieht dorthin um).
  - Header-Komponente mit Titel, Tab-Leiste (Links, `aria-current`) und Aktionen.
  - Subheader-Komponente mit Chips.
  - Danach das Raster des aktiven Tabs.
- **Chips:**
  - Kompakt: Icon, Wert groß, Beschriftung klein.
  - Ein Klick auf `info_value` öffnet die Details der Fähigkeit wie bei Kacheln. Andere Chips sind nicht
    klickbar.
- **Aggregation:** ein kleines Modul `web/src/lib/widgets/aggregate.ts`:
  - `isActive(displayType, state)` und `average(states)` als reine Funktionen mit Tests.
  - Die Chips abonnieren genau die Fähigkeiten, die sie zählen.
- **Editor:**
  - Tab-Leiste mit „Tab hinzufügen“ und einem Menü je Tab (umbenennen, nach links/rechts, löschen).
  - Im Bearbeiten-Modus zeigt der Subheader „Info hinzufügen“. Chips lassen sich ziehen (oder mit
    Pfeilen umsortieren) und öffnen ihre Einstellungen im Modal.
  - Tab-Änderungen speichern über den Tabs-Endpunkt, sobald man „Speichern“ drückt. Der Endpunkt wird
    vor den Layouts gespeichert.

## Was dem Bauenden überlassen bleibt

- Die genaue Optik der Chips und der Tab-Leiste, passend zum bestehenden Stil.
- Die Namen interner Funktionen.
- Wie der Editor das Umsortieren der Chips per Tastatur anbietet.
