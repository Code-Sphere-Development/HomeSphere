# Teilprojekt 3: Oberfläche und Dashboards – Design

Stand: 2026-11-21. Gehört zur Gesamtspezifikation
`docs/superpowers/specs/2026-11-20-smart-home-plattform-design.md` (§6 Punkt 3, §7.13, §9 „Darstellung").
Markierung: **[Collin]** = von Collin entschieden, **[Vorschlag]** = meine Entscheidung. Collin hat am
2026-11-21 entschieden, dass ich ohne Rückfragen durchziehe und er am Ende korrigiert; das eigentlich
geplante Darstellungs-Brainstorming entfällt dadurch. Alle [Vorschlag]-Punkte sind seine Prüfliste.

## 1. Absicht

Collin ist mit der **Darstellung** von Home Assistant unzufrieden. **[Collin]** Seine Kriterien
(Journal, Spec §9): **kein Scrollen, kein Durchklicken, alles auf einen Blick, keine
Platzverschwendung; Zustände nicht nur über die Icon-Farbe unterscheidbar.** **[Collin]**
Dazu: Dashboards mit Layouts je Endgeräte-Typ (Handy/Tablet/Desktop) **[Collin]**, eigene Widgets auch
aus privaten Quellen **[Collin]**, Kamera-Livebilder (Spec §6).

Seine Bildschirme: iPhone, iPad, Browser und ein Wanddisplay (Raspi mit FullPageOS).

## 2. Ziele, Nicht-Ziele, Anti-Ziele

**Ziele**
- Eigenes, ruhiges Erscheinungsbild für die ganze Anwendung (Design-Tokens, Hell/Dunkel/Automatisch).
- Dashboards als dichtes Kachel-Raster mit Größen je Kachel; Bedienung direkt auf der Kachel,
  Details in einem Overlay statt auf einer neuen Seite.
- Dashboard-Editor direkt auf dem Dashboard (Ziehen, Größe ändern, Widget hinzufügen, konfigurieren)
  je Endgeräte-Typ, mit Vererbung.
- Widget-Schnittstelle: eingebaute und fremde Widgets folgen demselben Vertrag; Plugins und
  Admins können Widgets mitbringen bzw. hochladen.
- Standard-Dashboards mit sinnvollen Layouts je Endgeräte-Typ; „In eigenes Dashboard umwandeln".
- Kiosk-Modus für Wanddisplays.
- Kamera-Livebild.

**Nicht-Ziele**
- Dashboards von Benutzern selbst erstellen (Spec: später).
- Automationen, Benachrichtigungen (Teilprojekt 4); Energie/Kalender/Aufgaben-Widgets (Teilprojekt 7).
- Sandbox für fremde Widgets (vor dem Marktplatz, Teilprojekt 6). Bis dahin: nur Admins installieren
  Widgets, mit deutlichem Hinweis.

**Anti-Ziele**
- Kein Widget darf Rechte umgehen: ein Widget bekommt nur Zustände und Befehle, die der Betrachter
  sehen bzw. ausführen darf (dieselbe Prüfung wie heute).
- Keine Seite, auf der man scrollen muss, um eine häufige Aktion zu erreichen, wenn das Layout es
  anders zulässt (Editor warnt bei Überlänge im Kiosk-Modus).
- Zustände nie nur über Farbe (Text/Symbol/Füllung zusätzlich) – testbar.

## 3. Ansätze

**Raster-Modell** – gewählt: **festes Spaltenraster je Endgeräte-Typ mit Kachelgrößen (x, y, w, h)**
**[Vorschlag]**: Handy 4 Spalten, Tablet 8, Desktop 12; Zeilenhöhe fest. Präzise Kontrolle, dicht,
vorhersehbar, gut für „alles auf einen Blick".
- Verworfen: reine Reihenfolge mit automatischem Umbruch (heute) – verschenkt Platz, keine Kontrolle.
- Verworfen: frei positionierte Pixel-Leinwand – bricht auf anderen Bildschirmen.

**Widget-Vertrag** – gewählt: **ein TypeScript-Vertrag (Props + Host-API); eingebaute Widgets sind
Svelte-Komponenten, fremde Widgets Custom Elements, die über einen Adapter denselben Vertrag
bekommen** **[Vorschlag]**. Ein Test beweist, dass ein Custom-Element-Widget gleichwertig
funktioniert (Spec: „dieselbe Schnittstelle").
- Verworfen: alle eingebauten Widgets als Custom Elements – mehr Aufwand, schlechtere Tests, kein
  Gewinn für den Nutzer.

**Livebild** – gewählt: **go2rtc als vom Kern verwaltetes Hilfsprogramm** (MIT, reines Go, eine
Binary), nur auf 127.0.0.1, Kern prüft Rechte und reicht den Stream per WebSocket (MSE) durch;
Plugins liefern auf Anfrage eine kurzlebige Stream-Quelle. Ohne Quelle: Standbild alle 2 s.
**[Vorschlag]**
- Verworfen: Streams selbst in Go umsetzen (Aufwand), Browser direkt zur Kamera (Rechte, Netz).

## 4. Erscheinungsbild

- **Design-Tokens** in `web/src/lib/theme/tokens.css`: Farben (Fläche, Text, gedämpft, Akzent,
  Zustand an/aus/Warnung/Problem), Abstände (4-px-Raster), Radien, Schatten, Schriftgrößen
  (Systemschrift), Kachelmaße. Alle Komponenten nutzen nur Tokens. Plugin-Seiten (Shadow DOM) erben
  die CSS-Variablen; die Zigbee/Matter/Hue-Seiten werden auf die Tokens umgestellt. **[Vorschlag]**
- **Hell / Dunkel / Automatisch**, einstellbar pro Benutzer und pro Endgerät (gleiche Vererbung wie
  Navigation). Standard: Automatisch. **[Vorschlag]**
- **Kacheln**: Symbol, Name, Zustand als Text („An · 60 %", „Offen", „21,5 °C"), aktive Kacheln
  zusätzlich gefüllt/hervorgehoben (nicht nur Farbe). Tippen = Hauptaktion (Schalten), langes
  Drücken bzw. Klick auf „…" = Detail-Overlay mit allen Funktionen. Ausstehende Befehle sichtbar
  (Ladeanzeige), nicht erreichbar sichtbar (Symbol + Text + Grund).
- **Abschnitte** (z. B. je Raum) mit schmalen Überschriften, einklappbar; eingeklappter Zustand pro
  Endgerät gemerkt.
- **Shell**: Seitenleiste schmal (nur Symbole, aufklappbar) auf Tablet, voll auf Desktop, Leiste
  unten auf dem Handy (wie heute). **[Vorschlag]**
- Verwaltungsseiten übernehmen die Tokens (gleiche Optik), ohne Umbau ihrer Struktur.

## 5. Dashboard-Modell (Version 2)

- `layout_json` bekommt eine Versionsangabe; Version 1 (heute: Abschnitte mit Widget-Liste) wird beim
  Lesen automatisch nach Version 2 überführt (Kachel 2×1 in Reihenfolge), gespeichert wird nur noch
  Version 2.
- Version 2:
  ```json
  {"version":2,
   "fit":false,
   "sections":[{"id":"s1","title":"Wohnzimmer","area_id":"…","collapsible":true,
     "widgets":[{"id":"w1","type":"tile","x":0,"y":0,"w":2,"h":1,
                 "capability_id":"…","device_id":"…","area_id":null,"config":{}}]}]}
  ```
  Spaltenzahl ergibt sich aus dem Endgeräte-Typ (4/8/12). `x`/`y` optional (fehlt → automatisch
  einsortieren). `fit:true` = Dashboard wird auf die Bildschirmhöhe eingepasst (Wanddisplay).
- **Vererbung** bleibt (Handy → Tablet → Desktop); geerbtes Layout wird für schmalere Raster
  proportional umgebrochen (Breiten skaliert, Lücken geschlossen).
- **API (Admin):**
  - `PUT /api/v1/admin/dashboards/{id}/layouts/{form_factor}` – speichert; Prüfung: bekannte
    Widget-Typen, Größen im Raster, keine Überlappung (nach Auto-Einsortierung), Verweise existieren,
    höchstens 500 Widgets, höchstens 256 KB, Widget-Konfiguration gegen das Schema des Widgets.
  - `DELETE …/layouts/{form_factor}` – eigenes Layout entfernen (erbt wieder).
  - `POST /api/v1/admin/dashboards/{id}/convert` – Standard-Dashboard in eigenes umwandeln: erzeugte
    Layouts aller drei Typen werden gespeichert, die Vorlage wird wieder als Vorschlag angeboten.
  - Alles im Audit-Protokoll.
- Lesen bleibt `GET /api/v1/dashboards/{slug}?form_factor=…`; Rechte wie heute (`restrictToVisible`
  inklusive der offenen Punkte aus dem Fundament: Widgets nur mit `device_id` werden ebenfalls
  gefiltert; Fehler im Merge-Hook werden gemeldet statt verschluckt).
- Standard-Dashboards liefern je Typ eigene, sinnvolle Größen (z. B. Licht 2×1 auf Handy, Raumklima
  als Wert-Kacheln, Sicherheit mit Kamera 4×2).

## 6. Editor

- Nur Admins; Schalter „Bearbeiten" auf dem Dashboard selbst (kein separater Editor-Bildschirm).
- Oben eine Leiste: Endgeräte-Typ (Handy/Tablet/Desktop) mit Anzeige „eigenes Layout" / „erbt von
  Tablet", Aktionen „Eigenes Layout anlegen (aus geerbtem kopieren)", „Eigenes Layout entfernen",
  Rückgängig/Wiederholen, Verwerfen, Speichern. Die Vorschau zeigt das Raster des gewählten Typs in
  dessen Breite.
- Kacheln ziehen (Maus, Touch, **Tastatur**: Pfeiltasten verschieben, Umschalt+Pfeil ändert Größe),
  Größe über Griff ändern, Abschnitte anlegen/umbenennen/verschieben/löschen.
- „Widget hinzufügen": Suche über Geräte, Fähigkeiten, Gruppen, Räume und Widget-Typen; Vorschlag des
  passenden Widget-Typs je Darstellungsart.
- Widget-Einstellungen in einem Seitenpanel, Formular aus dem Konfigurationsschema des Widgets.
- Warnung, wenn im Kiosk-/Einpass-Modus Inhalte nicht auf den Bildschirm passen.
- Ungespeicherte Änderungen bleiben beim Wechsel des Endgeräte-Typs erhalten und werden beim
  Verlassen abgefragt.

## 7. Widgets

**Vertrag** (`web/src/lib/widgets/contract.ts`) **[Vorschlag]**
- Beschreibung je Widget-Typ: `type`, Titel (de/en), Symbol, erlaubte Größen (min/max/Standard je
  Endgeräte-Typ), Bindung (`capability` mit erlaubten Darstellungsarten | `device` | `group` | `area`
  | `none`), Konfigurationsschema (JSON Schema, Teilmenge wie bei Plugin-Konfiguration).
- Laufzeit-Eingaben: `config`, gebundene Fähigkeiten mit Zustand, Größe, Endgeräte-Typ, `readOnly`.
- Host-API (pro Widget-Instanz, nicht global): `state(capId)`, `subscribe(capIds, cb)`,
  `command(capId, name, args)` (geht durch Bestätigung/PIN wie heute), `history(capId, range)`,
  `snapshotUrl(capId)`, `stream(capId)`, `openDetails(capId)`, `t(key)`, `locale`. Nur gebundene
  Fähigkeiten sind erreichbar; alles andere liefert „nicht erlaubt".

**Eingebaute Widgets** **[Vorschlag]**
`tile` (jede Fähigkeit, Hauptaktion + Zustand), `light` (Helligkeit/Farbtemperatur direkt),
`climate` (Soll ±, Modus), `cover` (Position), `media` (Steuerung, Lautstärke), `lock` (mit
Bestätigung, nie nur Farbe), `camera` (Livebild/Standbild), `value` (großer Messwert),
`graph` (Verlauf aus der Historie, 1 h–7 d), `group`, `area` (Raumübersicht: Lichter an, Temperatur,
offene Fenster, mit Sprung ins Overlay des Raums), `health_summary`, `health_list`, `clock`
(Uhr/Datum), `text` (reiner Text, kein HTML), `spacer`.

**Fremde Widgets** **[Vorschlag]**
- Plugins: im Manifest `ui.widgets[{type, title, icon, element, script, sizes, binding,
  config_schema}]`; Skript aus den Plugin-Assets wie Plugin-Seiten.
- Private Quellen **[Collin]**: Admin lädt ein Widget-Paket hoch (`.zip` mit `widget.yaml` + ES-Modul
  + optional i18n, höchstens 2 MB), gespeichert unter `<data>/widgets/<id>/`; Liste, Aktualisieren,
  Entfernen in der Verwaltung; Typ-Namensraum `x-<id>`. Prüfung: Manifestschema, Dateiendungen, keine
  Pfade außerhalb, Größe.
- Fremde Widgets laufen bis Teilprojekt 6 im Ursprung des Kerns (wie Plugin-Seiten heute). Hinweis
  in der Verwaltung: „Fremde Widgets haben die Rechte des angemeldeten Benutzers – nur vertrauenswürdige
  installieren." Sie bekommen trotzdem nur die Host-API (kein globales Objekt außer dem bestehenden
  `window.smarthome`).

## 8. Kiosk-Modus

- Pro Endgerät einschaltbar (Benutzereinstellungen): blendet Navigation aus, zeigt das
  Start-Dashboard eingepasst (`fit`), kehrt nach einstellbarer Leerlaufzeit (Standard 5 min) zum
  Start-Dashboard zurück, hält den Bildschirm wach (Wake Lock, wo verfügbar), dunkelt nachts optional
  ab (Zeitfenster). Verlassen über langes Drücken in eine Ecke + Bestätigung. **[Vorschlag]**

## 9. Kamera-Livebild

- Plugin-Protokoll: neue Anfrage `StreamRequest{request_id, external_capability_id}` →
  `StreamResult{url, kind (rtsp|hls|mjpeg|webrtc-whep), expires_at, error_code}`. Go- und TS-SDK
  bekommen `Stream(...)` (optional; fehlt → kein Livebild).
- Kern startet **go2rtc** (feste Version, im Image; Konfiguration nur `127.0.0.1`, API ohne
  Außenzugang, zufälliger Port) bei Bedarf; pro Betrachter: Rechteprüfung (`sehen` auf die Kamera),
  Quelle vom Plugin holen, temporären Stream anlegen, `GET /api/v1/capabilities/{id}/stream` als
  WebSocket (MSE) durchreichen; Stream wird 30 s nach dem letzten Betrachter entfernt. Jeder Abruf im
  Audit-Protokoll (Kameras sind sicherheitsrelevant). **[Vorschlag]**
- HA-Brücke: liefert die Quelle über HAs Kamera-Stream-Schnittstelle (HLS-Adresse mit kurzlebigem
  Token). Simulator: liefert einen Test-MJPEG-Stream.
- Ohne Stream-Quelle oder ohne go2rtc: Standbild-Aktualisierung alle 2 s, solange sichtbar.

## 10. Rahmenbedingungen

- SvelteKit 2, reines CSS (keine UI-Bibliothek), Node 20 lokal. Neue Abhängigkeiten nur, wenn
  nötig und klein (z. B. für Ziehen keine Bibliothek – Pointer Events selbst).
- Barrierefreiheit: Tastaturbedienung im Editor, ARIA für Kacheln, Kontrast nach WCAG AA in beiden
  Themen (Test prüft Token-Kontraste).
- Leistung: Dashboard mit 150 Kacheln rendert und aktualisiert flüssig (Live-Updates ohne komplettes
  Neuzeichnen).
- Alle Texte de/en; Listen mit fester Sortierung.

## 11. Testen

- Vitest: Layout-Umbruch/Vererbung, Auto-Einsortierung, Überlappungsprüfung, Editor-Zustand
  (Rückgängig/Wiederholen), Widget-Vertrag (Custom-Element-Widget über Adapter), Kontraste der Tokens.
- Go: Layout-Validierung, v1→v2-Überführung, Convert, Rechte (Widget mit nicht sichtbarer Fähigkeit
  verschwindet), Widget-Paket-Upload (Pfad-Ausbruch, Größe), Stream-Rechte und Aufräumen (go2rtc als
  Test-Doppel).
- Playwright: Admin baut ein Dashboard (Kachel hinzufügen, verschieben, Größe, speichern), Handy-
  Layout erbt und wird überschrieben, Gast sieht nur Erlaubtes, Kiosk-Modus, Kamera zeigt Bild,
  Dunkelmodus.

## 12. Abnahmekriterien

- Standard-Dashboards zeigen auf Handy, Tablet und Desktop ohne Scrollen die typischen Inhalte einer
  Wohnung mit ~20 Geräten pro Dashboard (Testdaten Simulator).
- Ein Admin baut im Editor ein Dashboard auf dem Desktop, legt ein abweichendes Handy-Layout an;
  ein Tablet erbt vom Desktop.
- Ein Standard-Dashboard lässt sich umwandeln und danach frei bearbeiten; die Vorlage wird wieder
  angeboten.
- Ein Plugin-Widget und ein hochgeladenes Widget-Paket erscheinen in der Widget-Auswahl und
  funktionieren mit demselben Vertrag.
- Ein Gast sieht auf einem freigegebenen Dashboard nur Kacheln seiner Geräte; ein Widget kommt an
  fremde Fähigkeiten nicht heran.
- Kamera zeigt Livebild (Simulator) mit Rechteprüfung; ohne Recht kein Stream.
- Kiosk-Modus auf einem Endgerät: keine Navigation, Rückkehr nach Leerlauf.
- Hell/Dunkel umschaltbar; Zustände sind ohne Farbe unterscheidbar.

## 13. Dem Bauenden überlassen

- Genaue Token-Werte (Farben, Abstände) innerhalb der Kontrastvorgabe; Symbole aus `@mdi/js`.
- Zeilenhöhe des Rasters, Animationen (dezent, abschaltbar über `prefers-reduced-motion`).
- go2rtc-Version (aktuell stabil, ≥ 2 Wochen alt, gepinnt mit Prüfsumme).
