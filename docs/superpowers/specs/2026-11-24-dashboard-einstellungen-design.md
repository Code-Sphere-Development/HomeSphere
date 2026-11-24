# Dashboard-Einstellungen im Editor (Titel, Icon, Hintergrund)

Stand: 2026-11-24 · Wunsch von Collin am selben Tag

## Absicht

Wer ein eigenes Dashboard über das Dashboard selbst bearbeitet (nicht über die Verwaltung), soll dort
auch dessen Eigenschaften ändern können: Titel, Icon und Hintergrund. Als Hintergrund gibt es
abgestimmte Farben und Verläufe oder ein eigenes Bild, z. B. ein Foto vom Haus.

## Entscheidungen

- **Collins Entscheidungen:**
  - Im Bearbeiten-Modus eines eigenen Dashboards steht neben dem Namen ein zweites Bearbeiten-Symbol
    (Stift).
  - Es öffnet ein Fenster mit den Eigenschaften des Dashboards.
  - Als Hintergrund gibt es Farbe oder Verlauf, zusätzlich ein eigenes Bild.
- **Meine Entscheidungen:**
  - **Felder im Fenster:** Titel, Icon (Dashboard), Icon in der Seitenleiste, „In der Seitenleiste
    zeigen“ und Hintergrund.
  - **Adresse (Slug) und Zugriff:** Beides bleibt in der Verwaltung. Ein geänderter Slug bricht Links,
    Zugriffe gehören in die Rechteverwaltung.
  - **Hintergrund-Arten:** `none` (Standard), `preset` (eine von 8 festen IDs, hell und dunkel
    abgestimmt), `image` (eigenes Bild) mit Abdunkelung 0–80 % in 10er-Schritten, Standard 40 %.
  - **Bilder:**
    - Formate JPEG, PNG oder WebP, höchstens 5 MB.
    - Geprüft wird der Dateiinhalt (Magic Bytes), nicht die Endung.
    - Ein Bild je Dashboard, abgelegt unter `<data>/core/dashboards/backgrounds/<dashboard-id>`.
    - Ausgeliefert nur an Betrachter, die das Dashboard sehen dürfen, mit `Cache-Control: private`.
  - **Standard-Dashboards (Vorlagen):** Sie bekommen kein Einstellungs-Fenster im Dashboard. Sie sind
    dort ohnehin nicht bearbeitbar.
  - **Kiosk:** zeigt den Hintergrund ebenfalls.
  - **Sicherung:** Die Hintergrund-Einstellung steht in `dashboards.yaml`. Das Bild gehört nicht in die
    YAML-Sicherung. Fehlt es nach einem Import, fällt der Hintergrund auf `none` zurück.
  - **Löschen:** Wird das Dashboard gelöscht, verschwindet auch sein Bild.

## Gestaltung

- **Speicher:**
  - Migration `0039_dashboard_background.sql`: Spalte `dashboards.background TEXT NOT NULL DEFAULT
    '{}'`. Der Inhalt ist JSON: `{"kind":"none"}`, `{"kind":"preset","preset":"<id>"}` oder
    `{"kind":"image","dim":40}`.
  - Preset-IDs: `sand`, `mist`, `sage`, `dusk`, `ocean`, `ember`, `forest`, `night`.
- **API:**
  - `PATCH /admin/dashboards/{id}` nimmt `background` an.
    - `kind=image` ist nur erlaubt, wenn ein Bild vorhanden ist.
    - `kind=preset` braucht eine bekannte ID.
  - `PUT /admin/dashboards/{id}/background-image` (Admin):
    - Rohdaten des Bildes als Body, Typ per Inhalt geprüft.
    - Setzt `kind=image` und `dim=40`, falls vorher kein Bild gesetzt war.
    - Audit `dashboard.background.put`.
  - `DELETE /admin/dashboards/{id}/background-image`: löscht das Bild und setzt `kind=none`.
  - `GET /dashboards/{id}/background-image`:
    - Rechte wie das Dashboard selbst, sonst 404.
    - Antwortet mit `Content-Type` passend zum gespeicherten Typ, `X-Content-Type-Options: nosniff`,
      `Cache-Control: private, max-age=300`.
    - Als `ETag` dient ein Hash des Bildes.
  - `GET /dashboards/{slug}` liefert in `dashboard.background` das JSON. Bei `image` kommt eine `url`
    mit `?v=<hash>` dazu.
- **Oberfläche:**
  - Auf der Dashboard-Seite sitzt der Hintergrund hinter dem ganzen Inhaltsbereich (Kopf, Infozeile,
    Raster).
    - Presets sind CSS-Verläufe aus Theme-Tokens: neue Tokens `--dash-bg-<id>` in hell und dunkel.
    - Ein Bild erscheint mit `object-fit: cover` und einer Abdunkelungs-Ebene.
    - Kacheln und Chips behalten ihre eigene Fläche, damit Text lesbar bleibt.
  - Im Editor sitzt neben dem Titel ein Stift-Knopf mit `aria-label` „Dashboard-Einstellungen“ /
    „Dashboard settings“. Er öffnet das Fenster (bestehende `Dialog`-Komponente).
    - Felder wie oben.
    - Die Hintergrund-Wahl ist ein Raster aus Vorschau-Kacheln: „Kein“, 8 Presets, „Eigenes Bild“
      mit Hochladen, Ersetzen und Entfernen.
    - Dazu ein Regler für die Abdunkelung.
    - Speichern ist ein PATCH. Danach lädt die Seite neu und die Seitenleiste aktualisiert sich
      (`reloadNavigation`).
  - Texte auf Deutsch und Englisch.

## Nicht-Ziele

- Kein Bildzuschnitt im Browser.
- Keine Hintergründe je Tab.
- Keine Bilder aus dem Internet per URL, nur Hochladen.
