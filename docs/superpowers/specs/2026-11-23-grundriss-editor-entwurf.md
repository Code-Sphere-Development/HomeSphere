# Grundriss-Editor – Planungsentwurf

Stand: 2026-11-23. Wunsch von Collin: „Für die Zukunft plane mal einen Grundriss-Editor einzubauen.“
Das ist ein Entwurf zur Einordnung, noch kein umsetzbares Design. **[Vorschlag]** überall, wo nicht
anders markiert. Er setzt die Etagen voraus (Wunsch von Collin, wird in Teilprojekt 6 nachgezogen).

## 1. Absicht

Man soll das Zuhause als Grundriss sehen und bedienen können. Pro Etage gibt es einen Plan mit
Räumen, auf dem Geräte an ihrer echten Position liegen. Lampen leuchten im Plan, wenn sie an sind,
offene Fenster und Türen fallen auf, Temperaturen stehen im Raum. Ein Tipp auf ein Gerät schaltet
es oder öffnet die Details.

Das zahlt auf Collins Kriterien ein: alles auf einen Blick, kein Durchklicken.

## 2. Ziele

- **Editor für Admins:**
  - Räume pro Etage als Polygone zeichnen, mit Raster- und Kantenfang.
  - Wände, Türen und Fenster als Linien bzw. Öffnungen einzeichnen.
  - Alternativ ein Bild als Hintergrund hochladen (Foto, Skizze, Plan vom Architekten) und Räume
    darüber nachzeichnen.
- **Räume verknüpfen:** Jedes Polygon gehört zu einem Raum der Plattform. Die Zuordnung Gerät → Raum
  bleibt die führende Wahrheit.
- **Geräte platzieren:** Geräte bzw. Fähigkeiten werden per Ziehen auf den Plan gesetzt. Ein Gerät
  ohne Position wird im Raum automatisch angeordnet, wenn es dem Raum zugeordnet ist.
- **Plan aus Bild importieren [Collin: „eher zeichnen, aber vielleicht kann man bestehende importieren, sodass aus einem Bild schon ein grober Plan entsteht“]:** Ein hochgeladenes Planbild (PNG/JPEG/PDF-Seite) wird im Browser analysiert (Kanten-/Linienerkennung, z. B. Hough-Transformation auf einem Graustufen-Bild, ohne externe Dienste). Daraus entsteht ein Vorschlag mit Wänden und Raumflächen, den der Admin im Editor korrigiert. Der Vorschlag ist nur ein Startpunkt; Maßstab setzt der Admin über eine bekannte Strecke.
- **Live-Ansicht unter Räume [Collin]:** Der Plan wird vorerst nur unter Räume dargestellt (Verwaltung › Räume bzw. eine Raum-Ansicht), nicht als Startansicht des Wandtablets. Ein Dashboard-Widget ist eine spätere Option: Der Grundriss ist ein Widget („Grundriss“), damit er auf jedem
  Dashboard erscheinen kann, auch im Kiosk-Modus. Dazu kommt optional ein Standard-Dashboard
  „Zuhause“. Der Zustand ist nie nur über Farbe erkennbar: Symbole wechseln mit, Werte stehen als
  Text daneben.
- **Rechte:**
  - Wer ein Gerät nicht sehen darf, sieht es auch im Plan nicht (Policy-Engine wie überall).
  - Räume sind immer sichtbar, solange das Dashboard sichtbar ist. Gerätenamen erscheinen nur,
    wenn das Gerät sichtbar ist.
- **Etagen:** Ein Plan pro Etage. Im Widget wechselt man die Etage mit Knöpfen.

## 3. Nicht-Ziele

- Keine 3D-Ansicht und kein CAD mit Maßketten. 2D reicht.
- Keine Ortung von Personen im Plan. Das wäre ein eigenes Thema wegen Datenschutz.

## 4. Ansätze

1. **Eigenes SVG-Modell (empfohlen).** Der Plan ist JSON: Polygone, Linien, Öffnungen und
   Gerätepositionen in Plan-Koordinaten. Gerendert wird er als SVG in Svelte. Das skaliert
   verlustfrei, braucht keine Abhängigkeit, lässt sich gut testen und funktioniert offline.
2. **Nur Bild plus Hotspots.** Das ist schnell gebaut, aber Räume leuchten nicht flächig, und die
   Darstellung auf schmalen Geräten ist schlecht.
3. **Fremde Canvas- oder Grafikbibliothek.** Sie bringt eine neue Abhängigkeit für wenig Gewinn.

Empfehlung: Ansatz 1. Das Bild aus Ansatz 2 bleibt als optionaler Hintergrund-Layer erhalten.

## 5. Datenmodell (Skizze)

- `floor_plans` mit den Spalten:
  - `floor_id` (Primärschlüssel, Verweis auf `floors`)
  - `width`, `height` in Plan-Einheiten (cm)
  - `background_asset` (optional)
  - `plan_json` mit Wänden, Öffnungen und Raum-Polygonen samt `area_id`
  - `revision` (optimistische Sperre wie bei Dashboard-Layouts)
  - `updated_at`
- `device_positions` mit den Spalten `capability_id` oder `device_id`, `floor_id`, `x`, `y`,
  `rotation`.
- Prüfung im Server:
  - Polygone sind einfache, sich nicht selbst schneidende Linienzüge mit höchstens 200 Punkten.
  - Die Größe ist begrenzt.
  - `area_id` existiert.
  - Positionen liegen innerhalb des Plans.

## 6. Oberfläche (Skizze)

- **Ort des Editors:** Verwaltung › Räume › Grundriss, ein Plan pro Etage, im Drill-down-Stil.
- **Werkzeuge:**
  - Auswählen
  - Raum zeichnen (Klick für Klick, Doppelklick schließt)
  - Wand
  - Tür/Fenster
  - Gerät platzieren, mit einer Liste der Geräte des gewählten Raums, sortiert nach Name
- **Bearbeitung:**
  - Raster ein/aus.
  - Rückgängig und Wiederholen.
  - Speichern mit Revisionsprüfung.
  - Bei Konflikt der Hinweis „Plan wurde inzwischen geändert“.
- **Widget:**
  - Füllt seine Kachel und skaliert mit.
  - Ein Tipp auf ein Gerät löst die Standardaktion aus. Dabei gelten die normalen Regeln für
    Bestätigung und PIN.
  - Ein langer Druck öffnet die Details.
  - Ein Raum-Tipp zeigt optional die Raumdetails.
- **Handy:** Die Ansicht ist zoom- und schwenkbar, der Editor ist für Desktop und Tablet gedacht.

## 7. Einordnung in die Teilprojekte

- **Voraussetzung:** Etagen. Sie werden in Teilprojekt 6 nachgezogen.
- **Vorschlag:** ein eigenes Teilprojekt „Grundriss“ nach Teilprojekt 7 (Kalender, Aufgaben,
  Energie). Energie- und Klimawerte lassen sich dann gleich im Plan zeigen.
- **Marktplatz:** Grundriss-Vorlagen (leere Musterpläne) wären später ein weiterer Pakettyp.

## 8. Antworten von Collin (2026-11-23)

1. Eher selbst zeichnen; ein Import, der aus einem Bild einen groben Plan macht, wäre gut (siehe §2).
2. Nein, keine Startansicht. Vorerst nur unter Räume darstellen.
3. Welche Geräte im Plan wichtig sind: Thema für später.
