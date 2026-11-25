# UI-Wünsche von Collin (2026-11-25)

Festgehalten, noch nicht umgesetzt.

1. **Dashboard-Übersicht (Verwaltung › Dashboards):**
   - Die Sortier-Pfeile stehen in einer eigenen Spalte direkt untereinander, nicht versetzt.
   - Den Hinweis „Nicht umwandelbar“ entfernen. Entweder gibt es den Knopf oder nicht.
2. **Automation anlegen (`/admin/automations/new?kind=event`):** Die Seite nutzt nur die halbe Breite. Entweder zentrieren oder die volle Breite nutzen.
3. **Widgets (`/admin/widgets`):**
   - Das Upload-Feld für Pakete sieht schlecht aus und braucht eine ordentliche Gestaltung.
   - Zusätzlich soll man GitHub-Repos bzw. deren URLs eintragen können. Das erleichtert den Download und künftige Updates.
4. **Plugins (`/admin/plugins`):**
   - Die Herkunft eines Plugins nur anzeigen, wenn es aus einer nicht unterstützten bzw. inoffiziellen Quelle stammt.
   - Prüfen, ob „Aktiv“ und „Status“ dasselbe aussagen. Wenn ja, eins davon entfernen.
5. **Hardware (`/admin/hardware`):** Die Anzeige „Zuletzt geprüft: 25.1…“ ist kaputt oder abgeschnitten, und der Knopf „Neu suchen“ ebenfalls. Beides reparieren.
6. **Pairing zentral unter Geräte und Dienste:**
   - Die eigene Seite `/p/zigbee/pair` entfällt.
   - **Zigbee2MQTT:** Pairing läuft in einem Modal. Ein 5-Minuten-Countdown zeigt, dass Zigbee jetzt 5 Minuten zum Koppeln offen ist. Danach listet das Modal die neu gefundenen Geräte.
   - **Matter:** gleiches Modal ohne Timer, mit Eingabe des Kopplungscodes, danach die neu gefundenen Geräte.
7. **Bearbeiten immer im Modal:**
   - Auf der Aufgaben-Detailseite (`/admin/tasks/<id>`) steht der Bearbeiten-Bereich inline. Er soll als Modal kommen.
   - Das gilt generell: Alles, was mit Bearbeiten zu tun hat, öffnet sich als Modal und steht nicht inline in einer Übersicht oder Detailseite.
