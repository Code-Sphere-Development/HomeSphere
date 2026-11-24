# Dashboard-Einstellungen – Entscheidungen und offene Punkte

Stand 2026-11-24, Branch `dashboard-einstellungen`.

## Ergebnis

- **Stift neben dem Titel:** Im Bearbeiten-Modus eines eigenen Dashboards öffnet er „Dashboard-Einstellungen“ mit Name, Symbol, Navigationssymbol und „In der Seitenleiste“.
- **Hintergrund:**
  - kein Hintergrund;
  - eine von 8 abgestimmten Farben bzw. Verläufen (Sand, Nebel, Salbei, Abend, Ozean, Glut, Wald, Nacht), hell und dunkel;
  - ein eigenes Bild (JPEG, PNG oder WebP, bis 5 MB) mit Abdunkelung 0–80 %.
- **Lesbarkeit:** Auf einem Bild werden Titel, Tabs und Abschnittsnamen weiß mit Schatten. Lädt das Bild nicht, fällt die Seite auf die normale Darstellung zurück.
- **Bilder:** Nur wer das Dashboard sehen darf, bekommt das Bild. Wird das Dashboard gelöscht, verschwindet das Bild mit.
- **Symbole:** „home“ wird zu „mdi:home“. Ein unbekannter Name zeigt im Fenster einen Fehler, statt ein „?“ zu speichern.

## Stand der Prüfung

- `go test -count=1 ./...` grün.
- Web: 758 Tests, `npm run check` ohne Fehler.
- Ende-zu-Ende: 46 von 46, darunter Titel, Preset „Ozean“ und Bild-Upload.
- Jede Aufgabe ist einzeln reviewt, danach gab es ein Abschluss-Review und eine Korrekturrunde.
- Der Fehler aus dem Abschluss-Review war: Fenster rutschten auf Dashboards mit Hintergrund unter die Leiste. Ich habe die Behebung per Screenshot in Handy- und Desktop-Breite geprüft.

## Rulings I made (mit Kosten, falls falsch)

1. **Adresse (Slug) und Zugriff bleiben in der Verwaltung:** Ein geänderter Slug bricht Links. Kosten: Für diese beiden Dinge muss man in die Verwaltung.
2. **Das Bild gehört nicht in die YAML-Sicherung:** Fehlt es nach einem Import, gilt „kein Hintergrund“. Kosten: Bilder brauchen eine eigene Dateisicherung.
3. **Bild → Farbe behält die Datei:** Man kann ohne erneutes Hochladen zurückwechseln. Kosten: Die Datei liegt, bis man sie entfernt.
4. **„Eigenes Dashboard“ heißt hier:** Admin und kein Standard-Dashboard. Einen Besitzer je Dashboard gibt es nicht.

## Offene Kleinigkeiten

- Eine verwaiste Bilddatei bleibt, wenn ein Dashboard genau während eines Uploads gelöscht wird, oder beim Übernehmen eines Standard-Dashboards aus einer Sicherung.
- Das Bild wird nicht mit fsync geschrieben. Nach einem Stromausfall kann es fehlen, beschädigt ist es aber nicht.
- Das Bild wird beim Ausliefern komplett gelesen statt gestreamt. Ein zusätzlicher CSP-Header wäre möglich.
- In Verwaltung › Dashboards sind Symbole noch Freitext. Die neue Prüfung ließe sich dort wiederverwenden.
- Bei 0 % Abdunkelung auf einem sehr hellen Foto ist der Titel schwer lesbar.
- Ein von Hand geschriebenes `kind: image` ohne `dim` im YAML wird mit 0 statt 40 eingelesen.
- Es gibt nur einen Test für PNG, keinen für JPEG und WebP.
- Es gibt keinen automatischen Test für die Fensterposition auf dem Handy.
