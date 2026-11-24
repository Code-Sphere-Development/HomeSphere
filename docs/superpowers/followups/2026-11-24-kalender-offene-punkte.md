# Teilprojekt 7b Kalender – Entscheidungen und offene Punkte

Stand 2026-11-24, Branch `teilprojekt-7b-kalender`.

## Ergebnis

- **Quellen** (Verwaltung › Kalender):
  - CalDAV-Konten (iCloud-Vorbelegung, Nextcloud, andere) mit Verbindungsprüfung und Kalenderauswahl.
  - ICS-Abos, immer schreibgeschützt.
  - Abgleich alle 15 Minuten, einstellbar 5–1440 Minuten, zusätzlich auf Knopfdruck.
  - Neue Quellen werden sofort abgeglichen.
  - Fehler erscheinen als Text in der Verwaltung und als Problem in der Wartung.
- **Termine:**
  - einmalig, ganztägig, mehrtägig und wiederkehrend (eigene RRULE-Auflösung), in der Zeitzone der Plattform;
  - mit dem Recht „Bearbeiten“ lassen sich einmalige Termine anlegen, ändern und löschen;
  - Konflikte werden erkannt.
- **Rechte je Kalender:** „Ansehen“ oder „Bearbeiten“ für Benutzer oder Rolle, nach derselben Regel wie bei Aufgabenlisten (die Logik dafür ist jetzt gemeinsam). Private Termine sieht man mit „Ansehen“ nur als „Privater Termin“.
- **Automationen:**
  - Auslöser „Termin beginnt/endet“ mit Vor- oder Nachlauf, Kalender- und Titelfilter;
  - Bedingung „Termin läuft gerade“;
  - feuert genau einmal je geplantem Zeitpunkt, auch über Neustart und Abgleich hinweg.
- **Oberfläche:**
  - Widgets „Termine“ und „Monat“, Chip „Nächster Termin“, Termin-Dialog;
  - Standard-Dashboard „Kalender“, für neue Installationen automatisch, sonst als Vorlage in der Verwaltung.
- **Export:** `calendars.yaml` mit Quellen, Kalendern und Rechten, ohne Passwort. Nach einem Import muss man das Passwort neu eintragen.

## Stand der Prüfung

- `go test -count=1 ./...` grün, `-race` für `internal/calendar` grün.
- Web: 804 Tests grün, `npm run check` ohne Fehler.
- Ende-zu-Ende im Docker-Container: 50 von 50. Darunter sind vier neue Kalender-Fälle gegen einen Fake-CalDAV-Server:
  - Quelle anlegen und Rechte vergeben;
  - als Betrachter Termine sehen;
  - als Bearbeiter einen Termin anlegen, der auf dem Fake-Server ankommt;
  - ohne Recht nichts sehen.
- Jede der 10 Aufgaben ist einzeln reviewt und, wo nötig, korrigiert. Zusätzlich kamen sieben automatische Security-Reviews.
  - Diese Punkte sind alle behoben: Anmeldedaten an fremde Hosts über Weiterleitungen, eingeschleuste Kalender-Adressen (Import, Admin-API, ICS), Pfade außerhalb des Kalenders, Link-Local- und Metadaten-Adressen, Obergrenzen.
- Abschluss-Review in zwei Teilen (Backend, Oberfläche), danach eine Korrekturrunde mit Re-Review.

## Rulings I made (mit Kosten, falls falsch)

1. **Ereignis `calendars_changed`:** Es entsteht beim Abgleich, die API filtert es nur noch. Kosten: keine.
2. **Sichtprüfung der Widgets:** lief mit einem Wegwerf-Fake statt dem späteren e2e-Server. Kosten: doppelter Aufbau.
3. **CTag-Test:** gehört in den Abgleich, nicht in den Client. Kosten: keine.
4. **Rechte-Entscheidung:** Sie ist jetzt eine gemeinsame Funktion für Aufgaben und Kalender. Kosten: Das Aufgaben-Modul wurde mit angefasst, seine Tests sind grün.
5. **Kleinere Korrekturen vorgezogen,** auf denen der Abgleich aufbaut:
   - „Gekürzt“ erst ab mehr als 5000 Objekten;
   - Auflösung außerhalb der Schreibtransaktion;
   - Neu-Auflösung aller Kalender läuft bei Fehlern weiter;
   - ICS-Adresswechsel zieht den Kalender mit.

   Kosten: keine.
6. **Private Adressen im LAN bleiben erlaubt** (Nextcloud im Heimnetz). Die URL trägt ein Admin ein. Link-Local- und Metadaten-Adressen (169.254.x.x, fe80::), 0.0.0.0 und Multicast sind dagegen gesperrt. Kosten: Ein CalDAV-Server auf einer Link-Local-Adresse funktioniert nicht.
7. **Der CalDAV-Client vertraut nur ausdrücklich freigegebenen Hosts:**
   - Weiterleitungen auf fremde Hosts bekommen keine Anmeldedaten.
   - PUT/DELETE nur innerhalb des Kalenders.
   - Basic-Auth über HTTP nur an lokale Adressen, geprüft an der tatsächlich verbundenen IP.

   Kosten: Leitet der eingetragene Server bei der Discovery auf einen anderen Host um, muss man den Ziel-Host direkt eintragen.
8. **Täglich um 03:30 wird jeder CalDAV-Kalender einmal komplett geholt,** damit neu ins 400-Tage-Fenster rückende Termine erscheinen. Kosten: eine Anfrage mehr pro Kalender und Tag.
9. **Ändern sich Adresse, Benutzername oder Art einer Quelle ohne neues Passwort, wird das gespeicherte Passwort verworfen.** Das gilt für die API und für den Import. Kosten: Man muss das Passwort neu eingeben, die Oberfläche fordert dazu auf.
10. **Gespeicherte Kalender-Adressen bekommen Anmeldedaten nur unter einer Bedingung:** Sie liegen auf dem Host der Quelle oder wurden von einer Kalendersuche mit den gespeicherten Zugangsdaten geliefert. Bei iCloud läuft dafür eine zusätzliche Discovery je Abgleich. Ein ICS-Kalender muss die Adresse der Quelle haben. Kosten: eine zusätzliche Discovery je Abgleich bei iCloud-artigen Quellen.
11. **Monatsraster:** Ein Klick auf einen Nachbarmonatstag wählt diesen Tag. Beim Ändern eines Termins gehen nur die geänderten Felder raus. Kosten: keine.
12. **Hinweise je Kalender** („Wiederholung nicht unterstützt“ usw.) kamen als kleines Backend-Feld mit Aufgabe 9 dazu. Kosten: keine.
13. **Der e2e-Fake liegt unter `cmd/fake-caldav`,** wie die anderen Fakes. Kosten: keine.
14. **Abschluss-Review: Diese Punkte sind bewusst zurückgestellt** (siehe unten).

## Offene Punkte und Folgekandidaten

- **„Heute“ in den Widgets:** Es richtet sich nach der Browserzeit, weil die Kalender-API kein Plattformdatum liefert. Ein `today`/`next_day_at` wie bei den Aufgaben würde das beheben.
- **Farbwahl eines Kalenders:** Es gibt „Automatisch“ und einen freien Farbwähler. Einzelne Palettenfarben lassen sich nicht wählen. Die Spec nennt „Palette + eigene“, Collin sollte das entscheiden.
- **Konflikt im Termin-Dialog:** Der Dialog meldet ihn und bittet, neu zu öffnen. Er lädt nicht selbst neu, verloren geht aber nichts.
- **Fokus:** Schließt man einen Termin, der aus der Tagesliste im Monat geöffnet wurde, landet der Fokus nicht wieder auf dem Tag.
- **Lücken im e2e:**
  - Ändern und Löschen über den Dialog;
  - private Termine;
  - ICS-Abo;
  - Live-Update per WebSocket.

  Go- und Vitest-Tests decken diese Punkte ab.
- **RRULE-Aufwand:** Feindliche Feeds mit `COUNT` und uraltem Beginn kosten viel CPU. Eine Obergrenze je Kalender fehlt noch.
- **Doppelte UID:** Derselbe Termin (gleiche UID) in zwei Kalendern feuert eine Automation ohne Kalenderfilter nur einmal. Welcher Kalender in den Variablen steht, ist dann zufällig.
- **Nachholen beim Speichern:** Der 5-Minuten-Nachholzeitraum gilt auch beim Speichern einer Regel, nicht nur nach einem Neustart.
- **Fehlendes Recht:** Der Auslöser überspringt dann nur den betroffenen Kalender, die Bedingung wird dagegen „unbestimmt“.
- **Import:**
  - Gelöschte Kalender lösen kein `calendars_changed` aus.
  - Der Rechte-Stand „vorher“ wird vor der Import-Transaktion aufgenommen.
- **Proxy:** Kalender-Anfragen nutzen keinen `HTTP_PROXY`. CGNAT- und Tailscale-Adressen (100.64/10) gelten nicht als lokal, dort braucht man HTTPS. Beides steht in `docs/betrieb.md`.
- **Bekannte, unabhängige Flakes im Gesamtlauf:** `TestTelegramLinkByCode`, `TestManualOverrideLocksUntil`, Timeout in `cmd/plugin-zigbee`.
