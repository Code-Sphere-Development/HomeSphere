# Teilprojekt 7b: Kalender – Design

Stand: 2026-11-24. Gehört zur Gesamtspezifikation
`docs/superpowers/specs/2026-11-20-smart-home-plattform-design.md`:
- §6 Punkt 7 „CalDAV-Anbindung (auch iCloud), Termine als Automations-Auslöser … jeweils mit
  Standard-Dashboard“
- §7 Standard-Dashboards: „Kalender … kommt mit Teilprojekt 7“

Teilprojekt 7 ist in drei Teile zerlegt: 7a Aufgaben (fertig), 7b Kalender, 7c Energie.

**[Collin]** = von Collin entschieden, **[Vorschlag]** = meine Entscheidung. Collin arbeitet ohne
Rückfragen und prüft am Ende („mache weiter mit dem Plan“).

## 1. Absicht

Der Haushalt sieht seine Termine in HomeSphere: Familienkalender aus iCloud, ein Nextcloud-Kalender,
Müllabfuhr und Feiertage als Abo. Termine steuern das Haus über Automationen („Urlaub läuft →
Heizung runter“, „30 Minuten vor ‚Restmüll‘ → Erinnerung“). Bedient wird auf dem Standard-Dashboard
„Kalender“ und in Widgets, verwaltet unter Verwaltung › Kalender.

HomeSphere ist dabei kein eigener Kalenderdienst. Die Termine gehören weiter dem Server (iCloud,
Nextcloud …), HomeSphere hält eine Kopie zum Anzeigen und Auslösen. **[Vorschlag]**

## 2. Ziele, Nicht-Ziele, Anti-Ziele

**Ziele:**
- **Quellen** (nur Admins, Verwaltung › Kalender):
  - **CalDAV-Konto:** Server-URL, Benutzername, Passwort. Vorbelegung „iCloud“
    (`https://caldav.icloud.com`, Hinweis auf das app-spezifische Passwort) und „Nextcloud/anderer
    CalDAV-Server“. Die Plattform sucht die Kalender des Kontos selbst (Discovery), der Admin wählt
    aus, welche übernommen werden.
  - **ICS-Abo:** eine URL (`https://`, `http://` oder `webcal://`), optional mit Benutzername und
    Passwort. Immer schreibgeschützt. Beispiele: Müllabfuhr, Feiertage, Schulferien.
- **Kalender:** Jeder übernommene Kalender hat Name und Farbe (vom Server vorgeschlagen, änderbar)
  und Rechte pro Benutzer oder Rolle.
- **Abgleich:** regelmäßig (Standard alle 15 Minuten, je Quelle einstellbar 5–1440 Minuten) und auf
  Knopfdruck „Jetzt abgleichen“. Fehler erscheinen in der Gesundheitsübersicht.
- **Termine anzeigen:** einmalige, ganztägige, mehrtägige und wiederkehrende Termine in der
  Zeitzone der Plattform.
- **Termine anlegen, ändern, löschen** in CalDAV-Kalendern, für die der Benutzer das Recht
  „Bearbeiten“ hat und die der Server beschreiben lässt. Das gilt für einmalige Termine; siehe §6.
- **Automationen:** Auslöser „Termin beginnt/endet“ (mit Vorlauf/Nachlauf) und Bedingung „Termin
  läuft gerade“.
- **Widgets:** „Termine“ (Agenda der nächsten Tage) und „Monat“ (Monatsraster), dazu der Info-Chip
  „Nächster Termin“ für die Infozeile.
- **Standard-Dashboard „Kalender“** (Vorlage `calendar`).

**Nicht-Ziele** (alle **[Vorschlag]**):
- Ein eigener Kalenderspeicher ohne Server („lokaler Kalender“).
- Wiederkehrende Termine in HomeSphere anlegen oder ändern; sie werden angezeigt und lösen aus.
- Einladungen, Teilnehmer, Zu-/Absagen, Erinnerungen (VALARM), Anhänge.
- Google-Kalender per OAuth. Google bietet eine ICS-Adresse an, die als Abo funktioniert.
- VTODO-Abgleich mit den Aufgaben aus 7a.
- Die Automations-Aktion „Termin anlegen“.

**Anti-Ziele:**
- Ein Termin aus einem Kalender, den jemand nicht sehen darf, taucht in keinem Widget, keinem Chip,
  keiner API-Antwort und keiner WebSocket-Meldung für ihn auf.
- Ein Passwort verlässt die Plattform nie: keine API-Antwort, kein Log, kein YAML-Export, kein Audit.
- HomeSphere ändert nie unaufgefordert Termine auf dem Server. Geschrieben wird nur, wenn ein
  Benutzer einen Termin anlegt, ändert oder löscht.
- Eine Automation feuert für dasselbe Vorkommen nie zweimal, auch nicht nach einem Neustart oder
  Abgleich.

## 3. Ansätze

### Woher kommen die Termine beim Anzeigen?

1. **Kopie in SQLite, beim Abgleich in Vorkommen aufgelöst (gewählt).** Die Plattform speichert die
   Rohdaten jedes Termins und berechnet daraus die Vorkommen in einem Fenster (30 Tage zurück, 400
   Tage voraus). Widgets und Auslöser lesen nur die Vorkommen-Tabelle. Das ist schnell, funktioniert
   ohne Server-Verbindung und gibt den Auslösern einen festen Plan.
2. **Bei jeder Anzeige den Server fragen.** Das ist immer aktuell, aber langsam, hängt am Netz, und
   Auslöser bräuchten trotzdem einen eigenen Plan.
3. **Server-seitig auflösen lassen (CalDAV `expand`).** Das kann nicht jeder Server zuverlässig, und
   ICS-Abos können es gar nicht. Eine eigene Auflösung braucht es also ohnehin.

**[Vorschlag]** 1.

### Eigene Implementierung oder Bibliothek?

Für CalDAV (WebDAV mit XML), iCalendar (RFC 5545) und RRULE gibt es Go-Bibliotheken. 7a hatte
„keine neuen Abhängigkeiten“ als Rahmen. **[Vorschlag]** Das bleibt so: CalDAV braucht nur
`net/http` und `encoding/xml`, der iCalendar-Leser ist zeilenbasiert, und die RRULE-Auflösung ist ein
klar abgegrenzter Teil mit Tabellentests. Kosten, falls falsch: mehr eigener Code bei seltenen
RRULE-Formen. Gemildert dadurch, dass nicht unterstützte Formen sichtbar gemeldet werden (§5).

### Abgleich

1. **Änderungsmerkmal prüfen, bei Änderung das Fenster neu holen (gewählt).** Die Plattform fragt
   `getctag` bzw. `sync-token` des Kalenders ab. Hat er sich geändert, holt sie per
   `calendar-query` alle VEVENTs im Fenster und ersetzt ihre Kopie dieses Kalenders. Einfach und
   robust.
2. `sync-collection` mit Teil-Updates: weniger Daten, aber mehr Sonderfälle (abgelaufene Tokens,
   Server-Eigenheiten).

**[Vorschlag]** 1. Ein Haushaltskalender hat wenige hundert Termine; der volle Abruf alle 15 Minuten
nur bei Änderung ist günstig. ICS-Abos werden mit `ETag`/`Last-Modified` geholt und bei Änderung
komplett ersetzt.

## 4. Datenmodell (Migration 0040)

```sql
CREATE TABLE calendar_sources (
  id            TEXT PRIMARY KEY,            -- ULID
  kind          TEXT NOT NULL CHECK (kind IN ('caldav','ics')),
  name          TEXT NOT NULL,
  url           TEXT NOT NULL,
  username      TEXT NOT NULL DEFAULT '',
  secret        TEXT NOT NULL DEFAULT '',    -- secrets.Box.Seal(Passwort), leer = keins
  interval_min  INTEGER NOT NULL DEFAULT 15,
  last_sync_at  TEXT,
  last_error    TEXT NOT NULL DEFAULT '',    -- Fehlerklasse, siehe §7
  created_at    TEXT NOT NULL,
  updated_at    TEXT NOT NULL
);

CREATE TABLE calendars (
  id          TEXT PRIMARY KEY,              -- ULID
  source_id   TEXT NOT NULL REFERENCES calendar_sources(id) ON DELETE CASCADE,
  remote_url  TEXT NOT NULL,                 -- Kalender-URL auf dem Server (bei ICS = Quell-URL)
  name        TEXT NOT NULL,
  color       TEXT NOT NULL DEFAULT '',      -- #rrggbb oder leer = Farbe aus der Palette
  writable    INTEGER NOT NULL DEFAULT 0,    -- Server erlaubt Schreiben (nur CalDAV)
  ctag        TEXT NOT NULL DEFAULT '',
  created_at  TEXT NOT NULL,
  updated_at  TEXT NOT NULL,
  UNIQUE (source_id, remote_url)
);

CREATE TABLE calendar_access (
  calendar_id TEXT NOT NULL REFERENCES calendars(id) ON DELETE CASCADE,
  user_id     TEXT REFERENCES users(id) ON DELETE CASCADE,
  role_id     TEXT REFERENCES roles(id) ON DELETE CASCADE,
  level       TEXT NOT NULL CHECK (level IN ('view','edit')),
  CHECK ((user_id IS NULL) <> (role_id IS NULL)),
  UNIQUE (calendar_id, user_id, role_id)
);

CREATE TABLE calendar_objects (               -- ein Kalenderobjekt = eine .ics-Ressource
  calendar_id TEXT NOT NULL REFERENCES calendars(id) ON DELETE CASCADE,
  href        TEXT NOT NULL,                  -- Ressource auf dem Server (ICS: UID)
  uid         TEXT NOT NULL,
  etag        TEXT NOT NULL DEFAULT '',
  ics         TEXT NOT NULL,                  -- Rohdaten
  problem     TEXT NOT NULL DEFAULT '',       -- z. B. 'rrule_unsupported', 'tz_unknown'
  PRIMARY KEY (calendar_id, href)
);

CREATE TABLE calendar_occurrences (
  calendar_id TEXT NOT NULL REFERENCES calendars(id) ON DELETE CASCADE,
  href        TEXT NOT NULL,
  uid         TEXT NOT NULL,
  occ_key     TEXT NOT NULL,                  -- siehe unten
  start_utc   TEXT NOT NULL,                  -- RFC 3339
  end_utc     TEXT NOT NULL,
  all_day     INTEGER NOT NULL DEFAULT 0,     -- dann sind start/end lokale Mitternacht als UTC
  title       TEXT NOT NULL,
  location    TEXT NOT NULL DEFAULT '',
  description TEXT NOT NULL DEFAULT '',
  private     INTEGER NOT NULL DEFAULT 0,     -- CLASS:PRIVATE oder CONFIDENTIAL
  recurring   INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (calendar_id, occ_key)
);
CREATE INDEX calendar_occurrences_start ON calendar_occurrences(start_utc);
CREATE INDEX calendar_occurrences_end ON calendar_occurrences(end_utc);

CREATE TABLE calendar_trigger_log (           -- gegen Doppel-Auslösung
  automation_id TEXT NOT NULL,
  node_idx      INTEGER NOT NULL,
  occ_key       TEXT NOT NULL,
  edge          TEXT NOT NULL CHECK (edge IN ('start','end')),
  fire_at       TEXT NOT NULL,                -- geplanter Zeitpunkt (UTC, Versatz eingerechnet)
  fired_at      TEXT NOT NULL,
  PRIMARY KEY (automation_id, node_idx, occ_key, edge, fire_at)
);
```

- **`occ_key`** **[Vorschlag]**:
  - Einmaliger Termin: die `UID`. Wird er verschoben, bleibt der Schlüssel gleich.
  - Vorkommen eines wiederkehrenden Termins: `UID` + `/` + ursprünglicher Beginn dieses Vorkommens
    in UTC (`20261124T080000Z`, bei ganztägig `20261124`), also der Wert von `RECURRENCE-ID`. Ein
    verschobenes Einzelvorkommen (Override) behält so seinen Schlüssel.
- **Trigger-Log:** Der Schlüssel enthält den geplanten Zeitpunkt `fire_at`. Wird ein Termin
  verschoben oder der Versatz der Automation geändert, ist das ein neuer Zeitpunkt und feuert dort
  (der Termin beginnt ja wirklich dann); derselbe Zeitpunkt feuert nie zweimal, auch nicht nach
  Neustart oder Abgleich. Geschrieben wird der Eintrag erst, wenn der Auslöser tatsächlich feuert
  (nach der Rechteprüfung); scheitert die Prüfung, wird nichts vermerkt und nichts ausgeführt.

- Passwörter werden mit dem vorhandenen `secrets.Box` versiegelt, wie Telegram-Token und
  Plugin-Geheimnisse.
- Die Vorkommen-Tabelle wird je Kalender beim Abgleich neu berechnet und zusätzlich einmal täglich
  (03:30 Plattformzeit), damit das Fenster weiterwandert. Ein Termin ohne Änderung behält seinen
  `occ_key`.
- `calendar_trigger_log` wird täglich aufgeräumt (Einträge älter als 3 Tage).

## 5. iCalendar und Wiederholungen

**Lesen:** VEVENT mit `UID`, `SUMMARY`, `DTSTART`, `DTEND` oder `DURATION`, `LOCATION`,
`DESCRIPTION`, `CLASS`, `STATUS`, `RRULE`, `RDATE`, `EXDATE`, `RECURRENCE-ID`. Zeilenfaltung,
Escapes (`\n`, `\,`, `\;`, `\\`) und Parameter (`TZID`, `VALUE=DATE`) werden beachtet.
`STATUS:CANCELLED` wird nicht angezeigt und löst nicht aus. Andere Komponenten (VTODO, VJOURNAL,
VALARM) werden ignoriert.

**Zeiten:**
- `DATE` → ganztägig; `DTEND` ist exklusiv (ein Tag = Ende am Folgetag). Fehlt `DTEND`, dauert ein
  ganztägiger Termin einen Tag, ein Termin mit Uhrzeit null Minuten.
- `DATE-TIME` mit `Z` → UTC; mit `TZID` → IANA-Zone per `time.LoadLocation`, bekannte
  Windows-Zonennamen (z. B. „W. Europe Standard Time“) über eine kleine Tabelle; ohne beides
  („floating“) → Zeitzone der Plattform.
- Unbekannte `TZID`: Zeitzone der Plattform, `problem = 'tz_unknown'`.
- Die Zonendaten werden mit `time/tzdata` in die Binary eingebettet, damit das Container-Image
  keine eigenen braucht. **[Vorschlag]**

**RRULE (unterstützt):** `FREQ` (DAILY, WEEKLY, MONTHLY, YEARLY), `INTERVAL`, `COUNT`, `UNTIL`,
`BYDAY` (auch mit Ordnungszahl wie `2MO`, `-1FR` bei MONTHLY/YEARLY), `BYMONTHDAY` (auch negativ),
`BYMONTH`, `BYSETPOS`, `WKST`. Dazu `RDATE`, `EXDATE` und abweichende Vorkommen (`RECURRENCE-ID`,
auch mit `RANGE=THISANDFUTURE` nur für dieses eine Vorkommen **[Vorschlag]**).
- Wiederholungen laufen in der Zone von `DTSTART`, damit „jeden Montag 9:00“ über die Sommerzeit
  9:00 bleibt.
- Nicht unterstützt (`FREQ=HOURLY|MINUTELY|SECONDLY`, `BYWEEKNO`, `BYYEARDAY`, `BYHOUR` …): Der
  Termin erscheint nur mit seinem ersten Vorkommen, `problem = 'rrule_unsupported'`. Die Verwaltung
  zeigt solche Termine je Kalender als Hinweis.
  Liegt dieses erste Vorkommen (`DTSTART`) außerhalb des Fensters, erscheint der Termin gar nicht;
  der Hinweis in der Verwaltung bleibt.
- Grenzen: höchstens 1000 Vorkommen je Termin im Fenster, höchstens 5000 Kalenderobjekte je
  Kalender; darüber hinaus wird abgeschnitten und als Problem vermerkt.

Die Auflösung ist eine reine Funktion `Expand(ev Event, from, to time.Time) ([]Occurrence, problem)`
mit Tabellentests (Monatsende, 29.2., letzter Freitag, Sommerzeit-Wechsel, EXDATE, Override,
COUNT/UNTIL, ganztägig über Monatsgrenze).

## 6. Termine schreiben

- Nur in Kalendern mit `writable = 1` (CalDAV meldet `write`-Recht bzw. keine `read-only`-Eigenschaft)
  und für Benutzer mit Recht `edit`.
- **Anlegen:** HomeSphere erzeugt ein VCALENDAR mit einem VEVENT (`UID` = neue ULID +
  `@homesphere`, `DTSTAMP`, `SUMMARY`, `DTSTART`/`DTEND` mit `TZID` der Plattform oder `VALUE=DATE`,
  optional `LOCATION`, `DESCRIPTION`) und schreibt es per `PUT` mit `If-None-Match: *`.
- **Ändern:** nur einmalige Termine. Die Plattform liest die gespeicherte Rohfassung, ändert genau
  die bearbeiteten Eigenschaften (alle anderen Zeilen bleiben erhalten), erhöht `SEQUENCE` und
  schreibt per `PUT` mit `If-Match: <etag>`.
- **Löschen:** nur einmalige Termine, `DELETE` mit `If-Match`.
- **Adressierung:** Die API spricht einen Termin über seine `UID` an. Ein einmaliger Termin ist genau
  ein Kalenderobjekt mit genau einem VEVENT ohne `RRULE`/`RDATE`/`RECURRENCE-ID`; nur solche sind
  änderbar. Finden sich mehrere Objekte mit derselben `UID`, antwortet die Plattform
  `409 calendar_ambiguous`.
- **Kalender wechseln:** gibt es nicht. Der Kalender wird beim Anlegen gewählt; im Dialog eines
  vorhandenen Termins ist er nur Anzeige. **[Vorschlag]**
- **Konflikt** (`412`): Antwort `409 calendar_conflict`, die Plattform gleicht den Kalender sofort ab;
  die Oberfläche meldet „Der Termin wurde inzwischen geändert“ und lädt neu.
- Nach jedem erfolgreichen Schreiben wird der Kalender sofort abgeglichen.
- Wiederkehrende Termine und Termine aus ICS-Abos zeigen im Dialog nur „In der Kalender-App
  bearbeiten“.

## 7. Abgleich und Verbindung

- **Discovery (CalDAV):** `/.well-known/caldav` → `current-user-principal` →
  `calendar-home-set` → `PROPFIND Depth 1` auf das Home. Übernommen werden Sammlungen mit
  `resourcetype calendar`, die VEVENT unterstützen. Gibt der Benutzer direkt eine Kalender-URL an,
  funktioniert das ebenfalls.
- **Abruf:** `PROPFIND` auf `getctag`/`sync-token`, bei Änderung `REPORT calendar-query` mit
  `time-range` über das Fenster (30 Tage zurück, 400 Tage voraus; wiederkehrende Termine mit Beginn
  vor dem Fenster liefert der Server dank `time-range` mit).
- **HTTP-Regeln:**
  - Zeitlimit 30 s je Anfrage, Antwort höchstens 10 MiB.
  - Basic-Auth nur über HTTPS – außer bei Adressen im lokalen Netz (private IP-Bereiche,
    `.local`, `localhost`), wo ein Nextcloud oft ohne TLS läuft. **[Vorschlag]**
  - Weiterleitungen höchstens 5; nie von HTTPS auf HTTP. Die Anmeldedaten gehen nur an den
    eingetragenen Host und an Hosts, die der Server selbst in der Discovery nennt (bei iCloud z. B.
    `pXX-caldav.icloud.com`).
  - Private IP-Bereiche sind erlaubt: Die URL trägt ein Admin ein, und ein Nextcloud im Heimnetz
    ist der Normalfall.
  - User-Agent `HomeSphere/<version>`.
- **Fehlerklassen** (`last_error`, ohne Server-Text, damit nichts Vertrauliches durchsickert):
  `auth` (401/403), `not_found` (404/410), `unreachable` (Netz, DNS, TLS), `timeout`, `too_large`,
  `bad_response` (kein gültiges XML/ICS), `secret_missing` (z. B. nach YAML-Import). Die Verwaltung
  zeigt sie als verständlichen Text.
- **Gesundheit:** Ein Problem `calendar_sync_failed` je Quelle, wenn der letzte Abgleich fehlschlug
  und der letzte Erfolg länger als 3 Intervalle zurückliegt. Admins sehen es in der Wartung.
- **Verhalten bei Fehler:** Die bisherige Kopie bleibt bestehen; Widgets zeigen sie weiter, mit
  „Stand: <Uhrzeit>“ in der Verwaltung.
- Ein Abgleich je Quelle zur Zeit; höchstens 3 Quellen gleichzeitig.
- Grenzen: höchstens 20 Quellen und 50 Kalender insgesamt.

## 8. Rechte

- `LevelFor(subject, calendarID) Level` mit derselben Regel wie bei Aufgabenlisten: Admin → `edit`;
  sonst Benutzereintrag, sonst höchste Rollenstufe, sonst `none`; deaktivierte Benutzer → `none`.
  Stufen: `view` < `edit`.
- Quellen anlegen, ändern, löschen, Kalender übernehmen und Rechte vergeben: nur Admins.
- Ein Kalender ohne Recht ist für den Anfragenden nicht vorhanden (404).
- **Private Termine** (`CLASS:PRIVATE`/`CONFIDENTIAL`): Wer nur `view` hat, sieht Zeit und „Privater
  Termin“, aber keinen Titel, Ort oder Text. **[Vorschlag]**
- Automationen laufen im Namen ihres Besitzers; Auslöser und Bedingung brauchen `view` auf die
  gewählten Kalender (Prüfung beim Speichern und beim Ausführen). Ohne Kalenderfilter zählen die
  Kalender, die der Besitzer sehen darf.

## 9. HTTP-API

Für angemeldete Benutzer, gefiltert nach Recht:
- `GET /api/v1/calendars` – sichtbare Kalender mit Name, Farbe, eigener Stufe, `writable`. Sortiert
  nach Name.
- `GET /api/v1/calendars/events?from=YYYY-MM-DD&to=YYYY-MM-DD&calendars=a,b` – Vorkommen im Bereich
  (höchstens 92 Tage, `to` exklusiv). Sortierung: Beginn, ganztägige zuerst am selben Tag, dann
  Titel, dann Kalendername. Jedes Vorkommen trägt `calendar_id`, `uid`, `occ_key`, `start`, `end`,
  `all_day`, `title`, `location`, `description`, `recurring`, `editable`.
- `POST /api/v1/calendars/{id}/events` (`edit`), `PATCH` und `DELETE
  /api/v1/calendars/{id}/events/{uid}` (`edit`, nur einmalige Termine).

Admin unter `/api/v1/admin/calendars`:
- Quellen: `GET /sources`, `POST /sources`, `PATCH /sources/{id}`, `DELETE /sources/{id}`,
  `POST /sources/{id}/sync`.
- `POST /sources/discover` – prüft Anmeldedaten und liefert die gefundenen Kalender (Name, Farbe,
  URL, schreibbar), ohne etwas zu speichern. Beim Anlegen gibt der Admin die gewählten Kalender-URLs
  mit.
- `PATCH /sources/{id}/calendars` – Kalender hinzunehmen oder entfernen (nach erneuter Discovery).
- Kalender: `PATCH /{id}` (Name, Farbe), `GET` und `PUT /{id}/access`.
- Das Passwort ist nur schreibbar. Antworten enthalten `has_secret: true|false`, nie den Wert.

**Audit:** `calendar_source.create|update|delete|sync`, `calendar.update|access`,
`calendar_event.create|update|delete`, jeweils nur mit IDs.

**WebSocket:** `calendars_changed` mit `calendar_ids`, nur an Sitzungen, die mindestens einen davon
sehen dürfen (derselbe Filter-Mechanismus wie bei `tasks_changed`). Clients laden mit eigenen
Rechten nach.

**Zeitzone:** eine je Installation, aus den Ortseinstellungen (`automations.SettingsGeo`), wie bei
den Aufgaben. Es gibt keine Zeitzone pro Benutzer.

## 10. Automationen

- **Auslöser `calendar_event`:**
  - `edge`: `start` oder `end`.
  - `offset_min`: −1440 … +1440 (negativ = vorher).
  - optional `calendar_ids` (leer = alle sichtbaren des Besitzers) und `match` (Teiltext im Titel,
    ohne Groß-/Kleinschreibung).
  - Ganztägige Termine beginnen um 00:00 und enden um 24:00 Plattformzeit des jeweiligen Tages.
  - Variablen für Aktionen: `event.title`, `event.calendar`, `event.start`, `event.end`,
    `event.location`, `event.all_day`.
  - Umsetzung als `TriggerSource` im neuen Paket `internal/calendar`, nach dem Muster von
    `internal/tasks/automation.go`. Die Planung folgt der Vorkommen-Tabelle und wird nach jedem
    Abgleich neu berechnet.
  - **Kein Nachholen:** Nach einem Neustart feuern Zeitpunkte, die höchstens 5 Minuten zurückliegen;
    ältere entfallen. `calendar_trigger_log` verhindert Doppel-Auslösung.
  - Private Termine lösen aus; in den Variablen steht der Titel nur, wenn der Besitzer `edit` auf
    den Kalender hat. Ohne `edit` passt ein privater Termin nur auf Auslöser ohne `match` (sonst
    verriete das Verhalten der Automation den Titel). Dasselbe gilt für `calendar_active`.
- **Bedingung `calendar_active`:** wahr, wenn jetzt ein passendes Vorkommen läuft (gleiche Filter
  `calendar_ids` und `match`). Sie kommt über eine Schnittstelle `CalendarConditions` in die
  Engine, analog zu `TaskActions`.
- **Editor:** Auslöser und Bedingung mit Auswahllisten (Kalender nach Name sortiert) und Vorschau
  „Beginn von Terminen mit ‚Urlaub‘ in Familie, 30 Minuten vorher“.

## 11. Oberfläche

**Verwaltung › Kalender** (neuer Punkt nach Aufgaben, Drill-down-Stil, keine Steuerung):
- Tabelle der Quellen: Name, Art (iCloud/CalDAV/ICS-Abo), Anzahl Kalender, letzter Abgleich, Status
  als Text. Sortiert nach Name.
- „Quelle hinzufügen“: Art wählen → Adresse und Anmeldedaten → „Verbindung prüfen“ zeigt die
  gefundenen Kalender mit Häkchen → Speichern. Bei ICS: Adresse, optional Anmeldedaten, Vorschau mit
  Anzahl Termine.
- Detailseite einer Quelle: Name, Adresse, Benutzername, Passwort („gesetzt“ / neu eingeben),
  Intervall, „Jetzt abgleichen“, Fehlertext, Kalenderliste mit Hinweisen (`rrule_unsupported` …).
- Detailseite eines Kalenders: Name, Farbe (Palette + eigene), Rechte-Tabelle im vorhandenen
  Freigabe-Stil.

**Widget „Termine“** (`calendar_agenda`, Bindung `none`):
- Einstellungen: `calendar_ids` (leer = alle sichtbaren), `days` (1–30, Standard 7), `max_items`
  (Standard 20).
- Nach Tagen gruppiert („Heute“, „Morgen“, „Mi, 26. Nov.“), je Termin Uhrzeit oder „Ganztägig“,
  Titel, Ort, Farbpunkt plus Kalendername (nicht nur Farbe). Laufende Termine sind als „jetzt“
  gekennzeichnet.
- Klick öffnet den Termin-Dialog (Details; mit Recht: Bearbeiten, Löschen). Knopf „Termin anlegen“,
  wenn der Betrachter in mindestens einem Kalender schreiben darf.

**Widget „Monat“** (`calendar_month`, Bindung `none`):
- Monatsraster Mo–So, je Tag bis zu 3 Termine als Zeile, sonst „+2 weitere“. Blättern vor/zurück,
  „Heute“. Klick auf einen Tag zeigt dessen Termine als Liste.
- Auf schmalen Bildschirmen: Raster mit Punkten, darunter die Liste des gewählten Tags.

**Info-Chip „Nächster Termin“** (`info_calendar`, Zone `subheader`, Einstellung `calendar_ids`):
zeigt den nächsten heute noch kommenden oder laufenden Termin („14:00 Zahnarzt“), sonst „Heute
frei“. Private Termine erscheinen dort als „Privater Termin“; den Titel sieht nur, wer `edit` auf
genau diesen Kalender hat. Die Maskierung macht der Server je Betrachter und Kalender, nie der
Browser.

**Termin-Dialog** (bestehende `Dialog`-Komponente): Titel, ganztägig ja/nein, Beginn, Ende, Ort,
Notiz, Kalender (nur schreibbare). Ende muss nach Beginn liegen. Beschreibungen werden als Text
angezeigt, nie als HTML.

**Standard-Dashboard „Kalender“** (Vorlage `calendar`):
- Infozeile: `info_calendar`.
- Inhalt: „Termine“ (14 Tage) und „Monat“, über alle sichtbaren Kalender.
- Sichtbar für alle, die mindestens einen Kalender sehen. Erzeugung als Sonderfall in `Generate`
  wie bei `todo`. In vorhandenen Datenbanken steht es unter Verwaltung › Dashboards als Vorlage
  bereit (wie `todo`).

**Datenquelle im Browser:** ein Store nach dem Muster des Aufgaben-Stores; lädt bei
`calendars_changed`, Wiederverbindung, Rechteänderung und um Mitternacht neu.

## 12. Export und Sicherung

- YAML-Export `calendars.yaml`: Quellen (ohne Passwort), Kalender und Rechte, sortiert nach ID.
  Import als Upsert nach ID; eine importierte Quelle ohne Passwort bekommt `secret_missing`, bis der
  Admin es neu einträgt. Ändert ein Import Adresse oder Benutzername einer vorhandenen Quelle, wird
  das gespeicherte Passwort verworfen (`secret_missing`) und die Änderungsmerkmale (`ctag`)
  zurückgesetzt, damit der nächste Abgleich alles neu holt. Kalenderobjekte und Vorkommen werden nicht exportiert, sie kommen mit dem
  nächsten Abgleich.
- Die Datenbank-Sicherung enthält alles; das versiegelte Passwort ist nur mit der Schlüsseldatei
  lesbar (wie bisher).

## 13. Rahmenbedingungen

- Go 1.27, keine neuen Abhängigkeiten (weder Go noch npm). Texte auf Deutsch und Englisch.
- Jede Liste und Tabelle hat eine ausdrückliche Standard-Sortierung. Zustände nie nur über Farbe.
- Navigation nach Collins Regeln: Bedienung auf Dashboards, Verwaltung als Drill-down ohne Steuerung,
  keine neuen Einträge in der Seitenleiste (außer dem erzeugten Dashboard).
- Tests und Entwicklung verbinden sich nie mit echten Kalendern (kein iCloud, kein echter Server),
  sondern mit einem Fake-Server.
- Die Anwendung ist noch nirgends ausgerollt: keine Upgrade-Hinweise nötig.

## 14. Testen

- **Go:**
  - iCalendar-Leser: Faltung, Escapes, Parameter, `DATE`/`DATE-TIME`/`Z`/`TZID`/floating,
    Windows-Zonen, kaputte Eingaben (kein Absturz, Problemvermerk).
  - `Expand` mit Tabellentests (§5).
  - CalDAV-Client gegen einen Fake-Server (`httptest`): Discovery (inkl. Weiterleitung auf anderen
    Host wie bei iCloud), ctag unverändert → kein Abruf, Abruf, 401 → `auth`, zu große Antwort,
    HTTPS→HTTP-Weiterleitung abgelehnt, Basic-Auth über HTTP an öffentliche Adresse abgelehnt.
  - Schreiben: Anlegen mit `If-None-Match`, Ändern erhält fremde Zeilen und erhöht `SEQUENCE`,
    412 → Konflikt, wiederkehrender Termin → abgelehnt.
  - Rechte: Benutzer vor Rolle, Admin, deaktiviert, private Termine, 404 für fremde Kalender.
  - Auslöser mit Fake-Uhr: Vorlauf, Ende, ganztägig, kein Doppelfeuern nach Neustart und nach
    Abgleich, kein Nachholen nach 5 Minuten, Termin verschoben → feuert zur neuen Zeit (einmal),
    abgesagt → entfällt, privater Termin mit `match` ohne `edit` → feuert nicht.
  - Bedingung `calendar_active`.
  - Passwort taucht in keiner API-Antwort, keinem Audit und keinem Export auf.
  - Export/Import im Rundlauf mit `secret_missing`.
- **Web:** Agenda-Gruppierung und Sortierung, Monatsraster (Monatsgrenzen, mehrtägige Termine,
  „+N weitere“), Termin-Dialog (Validierung, nur schreibbare Kalender, wiederkehrend schreibgeschützt),
  Chip, Verwaltungsseiten.
- **e2e (Docker):** ein kleiner Fake-CalDAV/ICS-Server (eigenes Go-Programm unter `e2e/`, im
  e2e-Lauf gestartet):
  - Admin legt eine CalDAV-Quelle an, übernimmt einen Kalender, vergibt `view` an eine Rolle.
  - Ein Benutzer sieht auf dem Kalender-Dashboard die Termine des Fake-Servers.
  - Ein Benutzer mit `edit` legt einen Termin an; er erscheint nach dem Abgleich (und liegt auf dem
    Fake-Server).
  - Ein Benutzer ohne Recht sieht den Kalender nicht.

## 15. Abnahmekriterien

1. iCloud- (über den Fake nachgestellt), Nextcloud-artige CalDAV-Quellen und ICS-Abos lassen sich
   anlegen; Termine erscheinen richtig in der Plattformzeit, einschließlich wiederkehrender und
   ganztägiger.
2. Einmalige Termine lassen sich mit Recht anlegen, ändern und löschen; Konflikte gehen nicht
   verloren.
3. Rechte greifen in API, Widgets, Chip, WebSocket und Automationen; private Termine bleiben privat.
4. Automationen feuern zu Beginn/Ende mit Versatz genau einmal pro Vorkommen.
5. Das Standard-Dashboard „Kalender“ ist verfügbar und zeigt nur Erlaubtes.
6. Passwörter verlassen die Plattform nie.

## 16. Dem Bauenden überlassen

- Genaue Gestaltung von Agenda, Monatsraster und Dialog im bestehenden Stil.
- Die Farbpalette für Kalender ohne Farbe.
- Ob das Monatsraster mehrtägige Termine als durchgehenden Balken oder je Tag zeigt.
- Die Aufteilung von `internal/calendar` in Dateien.
