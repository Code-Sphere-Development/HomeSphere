# Teilprojekt 7a: Aufgaben und Putzplan – Design

Stand: 2026-11-24. Gehört zur Gesamtspezifikation
`docs/superpowers/specs/2026-11-20-smart-home-plattform-design.md`:
- §2 „Kalender, Aufgaben“
- §6 Punkt 7 „Aufgabenlisten pro Raum/Person mit Rechten (erster Anwendungsfall: Putzplan) … mit
  Standard-Dashboard“
- Lehren aus HA, „Aufgaben (Teilprojekt 7)“: „Aufgabenlisten als echtes Datenmodell mit vollem
  Anlegen/Ändern/Löschen; wiederkehrende Aufgaben nativ (der Putzplan brauchte in HA Abhak-Tricks
  und gegenseitig abschaltende Automationen)“

Teilprojekt 7 ist in drei Teile zerlegt: 7a Aufgaben, 7b Kalender (CalDAV), 7c Energie. Sie hängen
kaum voneinander ab.

**[Collin]** = von Collin entschieden, **[Vorschlag]** = meine Entscheidung. Collin arbeitet ohne
Rückfragen und prüft am Ende.

## 1. Absicht

Der Haushalt soll seine Aufgaben in der Plattform führen: einmalige Aufgaben (z. B. „Batterie
Rauchmelder Flur tauschen“) und wiederkehrende Aufgaben wie den Putzplan („Bad putzen, jede Woche,
im Wechsel Anna/Ben“).

Wiederkehrende Aufgaben und der Wechsel zwischen Personen sind eingebaut. Dafür braucht es weder
Tricks noch Automationen. Wer eine Aufgabe sehen, abhaken oder bearbeiten darf, regeln Rechte pro
Liste. Bedient wird auf Dashboards, verwaltet unter Verwaltung › Aufgaben
**[Collin: Steuern nur auf Dashboards, Verwaltung zum Verwalten]**.

## 2. Ziele, Nicht-Ziele, Anti-Ziele

**Ziele:**
- **Aufgabenlisten** mit Name und Symbol. Optional gehört eine Liste zu einem Raum oder einer Person
  (Collin: „pro Raum/Person“).
- **Aufgaben** mit Titel, Notiz, Fälligkeit (Datum, optional Uhrzeit), zuständiger Person und
  Erledigt-Status.
- **Wiederkehrende Aufgaben:** täglich, wöchentlich an bestimmten Wochentagen, monatlich an einem
  Tag, jährlich, jeweils mit Abstand („alle 2 Wochen“). Dazu zwei Arten:
  - **Fester Plan:** Die nächste Fälligkeit richtet sich nach dem Plan, egal wann erledigt wurde.
  - **Ab Erledigung:** Die nächste Fälligkeit ist N Tage nach dem Erledigen.
- **Wechsel:** Eine wiederkehrende Aufgabe hat optional eine Reihenfolge von Personen. Nach jedem
  Erledigen ist die nächste dran.
- **Verlauf:** Jede Erledigung wird festgehalten: wer, wann, für welche Fälligkeit. Die Liste zeigt
  „zuletzt erledigt von … am …“.
- **Rechte pro Liste**, nach Benutzer oder Rolle, in drei Stufen:
  - Ansehen
  - Abhaken
  - Bearbeiten (Aufgaben anlegen, ändern, löschen)
  
  Admins dürfen immer alles. Ohne Eintrag gibt es keinen Zugriff.
- **Erinnerungen:** Bei Fälligkeit bekommt die zuständige Person eine Benachrichtigung über die
  vorhandenen Kanäle. Das geht nur, wenn ihr ein Benutzer zugeordnet ist und dieser die Liste sehen
  darf. Ohne Zuständige geht sie an alle mit dem Recht „Abhaken“. Überfällige Aufgaben werden einmal
  täglich zur eingestellten Uhrzeit erneut gemeldet.
- **Standard-Dashboard „Aufgaben“:** Die Vorlage „Todo“ wird verfügbar. Sie zeigt alle Listen, die
  der Betrachter sehen darf. Dazu gibt es eine Putzplan-Ansicht mit den wiederkehrenden Aufgaben der
  Woche und wer dran ist.
- **Widgets:** „Aufgabenliste“ (eine Liste: offene Aufgaben, abhaken, neue anlegen mit Recht
  „Bearbeiten“) und „Putzplan“ (Wochenansicht über ausgewählte Listen).
- **Automationen:**
  - Auslöser „Aufgabe fällig“ und „Aufgabe erledigt“
  - Aktion „Aufgabe anlegen“ (z. B. „Waschmaschine fertig → Aufgabe Wäsche aufhängen“)
- **Export:** Listen, Aufgaben und Rechte sind im YAML-Export enthalten. Der Erledigungsverlauf
  steckt nur in der Datenbank-Sicherung.

**Nicht-Ziele:**
- Unteraufgaben, Anhänge, Kommentare, Abhängigkeiten zwischen Aufgaben.
- Abgleich mit externen Diensten (Todoist, Apple Erinnerungen). Ein CalDAV-VTODO-Abgleich könnte mit
  7b kommen.
- Punkte- oder Belohnungssysteme.

Alle Nicht-Ziele sind **[Vorschlag]**.

**Anti-Ziele:**
- Abhak-Tricks: Eine wiederkehrende Aufgabe darf nie als „erledigt“ hängen bleiben und dann von Hand
  oder per Automation zurückgesetzt werden müssen.
- Aufgaben einer Liste, die jemand nicht sehen darf, tauchen in keinem Widget, keiner Benachrichtigung
  und keiner Antwort für ihn auf.

## 3. Ansätze

### Wie wird eine wiederkehrende Aufgabe gespeichert?

1. **Eine Zeile pro Serie mit „nächster Fälligkeit“ (gewählt).** Beim Abhaken wird ein Eintrag in
   den Verlauf geschrieben. Danach rücken die Fälligkeit und, falls vorhanden, die zuständige Person
   weiter. Das ist einfach, es gibt nie mehrere offene Vorkommen derselben Aufgabe, und es passt zum
   Putzplan.
2. Vorkommen vorab erzeugen (z. B. 8 Wochen voraus). Das ist schwerer zu ändern, erzeugt Datenmüll,
   und verpasste Vorkommen häufen sich an.
3. Nur eine Regel speichern und Vorkommen beim Anzeigen berechnen. Dann fehlt ein Ort für „erledigt“
   pro Vorkommen.

**[Vorschlag]** 1. Ein verpasstes Vorkommen (zwei Wochen nicht geputzt) bleibt eine überfällige
Aufgabe und vervielfacht sich nicht. Beim Abhaken springt ein fester Plan auf die nächste Fälligkeit
nach heute. Die übersprungenen Termine stehen im Verlauf als „ausgelassen“.

### Rechte

Die Zugriffslisten der Dashboards kennen nur „darf öffnen ja/nein“. Aufgaben brauchen drei Stufen.
**[Vorschlag]** Deshalb gibt es eine eigene Tabelle `task_list_access` mit derselben Entscheidungsregel
wie bei Dashboards: Ein Benutzereintrag schlägt Rolleneinträge, von mehreren Rollen gilt die höchste
Stufe, ohne Eintrag gibt es nichts, Admins dürfen immer alles. Die Dashboard-Tabelle mit ihrer
CHECK-Einschränkung bleibt unberührt.

## 4. Datenmodell (Migration 0037)

```sql
CREATE TABLE task_lists (
  id         TEXT PRIMARY KEY,           -- ULID
  name       TEXT NOT NULL,
  icon       TEXT NOT NULL DEFAULT 'mdi:format-list-checks',
  area_id    TEXT REFERENCES areas(id) ON DELETE SET NULL,
  person_id  TEXT REFERENCES helper_persons(id) ON DELETE SET NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE task_list_access (
  list_id TEXT NOT NULL REFERENCES task_lists(id) ON DELETE CASCADE,
  user_id TEXT REFERENCES users(id) ON DELETE CASCADE,
  role_id TEXT REFERENCES roles(id) ON DELETE CASCADE,
  level   TEXT NOT NULL CHECK (level IN ('view','complete','edit')),
  CHECK ((user_id IS NULL) <> (role_id IS NULL)),
  UNIQUE (list_id, user_id, role_id)
);

CREATE TABLE tasks (
  id            TEXT PRIMARY KEY,
  list_id       TEXT NOT NULL REFERENCES task_lists(id) ON DELETE CASCADE,
  title         TEXT NOT NULL,
  notes         TEXT NOT NULL DEFAULT '',
  due_date      TEXT,                    -- YYYY-MM-DD (lokales Datum der Plattform-Zeitzone)
  due_time      TEXT,                    -- HH:MM, optional
  assignee_id   TEXT REFERENCES helper_persons(id) ON DELETE SET NULL,
  recurrence    TEXT NOT NULL DEFAULT '', -- JSON, siehe §5; leer = einmalig
  rotation      TEXT NOT NULL DEFAULT '', -- JSON-Array von person_ids; leer = kein Wechsel
  done_at       TEXT,                    -- nur einmalige Aufgaben
  done_by       TEXT,                    -- user_id
  created_by    TEXT,
  created_at    TEXT NOT NULL,
  updated_at    TEXT NOT NULL
);
CREATE INDEX tasks_list ON tasks(list_id);
CREATE INDEX tasks_due ON tasks(due_date);

CREATE TABLE task_completions (
  id         TEXT PRIMARY KEY,
  task_id    TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  due_date   TEXT,                       -- die erledigte Fälligkeit
  done_at    TEXT NOT NULL,
  done_by    TEXT,                       -- user_id (NULL = Automation)
  person_id  TEXT,                       -- wer laut Wechsel dran war
  skipped    INTEGER NOT NULL DEFAULT 0  -- 1 = beim Springen ausgelassen
);
CREATE INDEX task_completions_task ON task_completions(task_id, done_at);
```

- Personen sind Helfer-Personen aus Teilprojekt 4, optional mit Benutzer. Über den verknüpften
  Benutzer laufen Benachrichtigungen und die Anzeige „meine Aufgaben“.
- Den Verlauf hält die Plattform 365 Tage (Einstellung `tasks.history_days`) und räumt danach
  täglich auf.

## 5. Wiederholung

```json
{"freq":"weekly","interval":1,"weekdays":["mo","th"],"mode":"fixed"}
{"freq":"monthly","interval":1,"monthday":1,"mode":"fixed"}
{"freq":"daily","interval":3,"mode":"after_done"}
```

- `freq`: `daily`, `weekly`, `monthly`, `yearly`.
- `interval` liegt zwischen 1 und 365.
- `weekdays` gilt nur bei `weekly`, mindestens einer.
- `monthday` gilt bei `monthly` (1–31; gibt es den Tag im Monat nicht, gilt der Monatsletzte) und bei
  `yearly` zusammen mit `month`.
- `mode`: `fixed` oder `after_done`.
- Eine wiederkehrende Aufgabe braucht `due_date`, die erste Fälligkeit. **[Vorschlag]**

**Abhaken einer wiederkehrenden Aufgabe:**
1. Die Plattform schreibt einen Verlaufseintrag (`due_date` = bisherige Fälligkeit, `person_id` =
   bisher zuständig).
2. Die neue Fälligkeit berechnet sich je nach Art:
   - `fixed`: die erste Fälligkeit nach dem Plan, die nach **heute** liegt. Dazwischen liegende
     Termine werden als `skipped` vermerkt, höchstens 50.
   - `after_done`: heute plus `interval` Einheiten.
3. Bei einem Wechsel wird die nächste Person aus `rotation` zuständig (zyklisch, ab der bisherigen).
   Ist die bisherige nicht mehr in der Liste, ist die erste dran.
4. „Rückgängig“ (innerhalb von 10 Minuten, nur für dieselbe Person bzw. Bearbeiter) stellt Fälligkeit
   und Zuständigkeit wieder her und löscht den Verlaufseintrag.

**Einmalige Aufgaben:** Sie werden durch Abhaken erledigt (`done_at`) und bleiben 7 Tage als
„Erledigt“ sichtbar (Einstellung `tasks.done_visible_days`). Danach blendet die Plattform sie aus;
gelöscht werden sie nicht. Wieder öffnen ist möglich.

**Zeit:** Alle Daten und Uhrzeiten beziehen sich auf die Zeitzone der Plattform (`SettingsGeo`). Die
Berechnung ist eine reine Funktion `Next(rule, from, today) (date, skipped []date)` mit Tests für
Monatsende, Schaltjahr und Sommerzeit.

## 6. Rechte

- `CanList(subject, listID) Level`: Admin bekommt `edit`. Sonst gilt der Benutzereintrag, falls
  vorhanden, sonst die höchste Stufe aus seinen Rollen, sonst `none`. Deaktivierte Benutzer bekommen
  `none`.
- Die Stufen sind aufsteigend: `view` < `complete` < `edit`.
- Listen anlegen, umbenennen, löschen und Rechte vergeben dürfen nur Admins. Das passiert unter
  Verwaltung › Aufgaben.
- Jede API-Antwort filtert nach dem Recht. Eine Liste ohne Recht ist für den Anfragenden nicht
  vorhanden (404).
- Benachrichtigungen gehen nur an Benutzer mit mindestens `view` auf die Liste. Die Plattform filtert
  die Empfänger vor dem Senden.

## 7. HTTP-API

Für angemeldete Benutzer, gefiltert nach Recht:
- `GET /api/v1/tasks/lists` liefert die sichtbaren Listen mit eigener Stufe und Anzahl offener und
  überfälliger Aufgaben. Sortierung nach Name.
- `GET /api/v1/tasks/lists/{id}` liefert die Liste mit Aufgaben, standardmäßig nur offene. Mit
  `?include=done` kommen die kürzlich erledigten dazu.
  - **Sortierung:** überfällig zuerst, dann nach Fälligkeit (Datum, Uhrzeit), Aufgaben ohne
    Fälligkeit zuletzt, bei Gleichstand nach Titel.
- Aufgaben anlegen und ändern (`edit`):
  - `POST /api/v1/tasks/lists/{id}/tasks`
  - `PATCH /api/v1/tasks/{taskId}`
  - `DELETE /api/v1/tasks/{taskId}`
- Erledigen (`complete`):
  - `POST /api/v1/tasks/{taskId}/complete`
  - `POST /api/v1/tasks/{taskId}/undo` (innerhalb von 10 Minuten)
  - `POST /api/v1/tasks/{taskId}/reopen` (einmalige Aufgaben)
- `GET /api/v1/tasks/{taskId}/history` (`view`) liefert den Erledigungsverlauf, neueste zuerst.
- `GET /api/v1/tasks/week?lists=a,b&start=YYYY-MM-DD` liefert die Putzplan-Ansicht für 7 Tage:
  - wiederkehrende Aufgaben der Listen;
  - Vorkommen in der Woche, berechnet;
  - wer laut Wechsel dran ist;
  - was erledigt wurde.

Admin unter `/api/v1/admin/tasks`:
- Listen: `GET`, `POST`, `PATCH /lists/{id}`, `DELETE /lists/{id}`
- Rechte: `GET` und `PUT /lists/{id}/access` (ersetzt die ganze Liste der Einträge)

**Audit:** `task_list.create|update|delete|access` und `task.create|update|delete|complete|undo`,
jeweils nur mit IDs.

**WebSocket:** Neue Meldung `tasks_changed` mit dem Feld `list_ids`, ohne weiteren Inhalt. Sie geht
nur an Sitzungen, die mindestens eine der Listen sehen dürfen. Die Clients laden dann mit ihren
eigenen Rechten nach.

## 8. Erinnerungen

- **Pro Liste einstellbar:** `notify_due` (an/aus, Standard an) und `notify_overdue_time` (Uhrzeit,
  Standard 18:00, leer = aus).
- **Bei Fälligkeit:**
  - Aufgaben mit Uhrzeit werden zur Uhrzeit gemeldet.
  - Aufgaben ohne Uhrzeit werden am Fälligkeitstag zur Uhrzeit `tasks.default_reminder_time`
    gemeldet (Standard 08:00).
- **Empfänger:** der verknüpfte Benutzer der zuständigen Person, sonst alle mit `complete` oder höher.
  In beiden Fällen nur mit mindestens `view` auf die Liste.
- **Benachrichtigung:** Stufe `info` mit dem Schlüssel `task:<id>:<due>`. Damit greift die
  vorhandene Entdoppelung. Text: „Fällig: <Titel> (<Liste>)“. Ein Klick öffnet das
  Aufgaben-Dashboard.
- **Überfällig:** einmal täglich zur Listen-Uhrzeit eine Sammelmeldung je Empfänger: „3 Aufgaben
  überfällig“.
- **Planer:** Er nutzt die Uhr-Abstraktion der Automationen. Erinnerungen werden nach einem Neustart
  nicht doppelt geschickt: Die Plattform merkt sich das zuletzt gemeldete Vorkommen in der Tabelle
  `task_reminders(task_id, due_date, kind)`, die zu Migration 0037 gehört.

## 9. Automationen

- **Auslöser `task_due`:** feuert bei Fälligkeit, optional für eine Liste oder Aufgabe.
- **Auslöser `task_completed`:** feuert beim Abhaken, optional mit Filter auf Liste, Aufgabe oder
  Person.
- **Aktion `task_create`:** legt in einer Liste eine Aufgabe an: Titel, optional Notiz, Fälligkeit
  „heute“ oder „in N Tagen“, zuständige Person.
- **Rechte:** Die Automation läuft im Namen ihres Besitzers. Für die Aktion braucht er `edit`, für die
  Auslöser `view`. Die Prüfung läuft beim Speichern und erneut beim Ausführen.
- **Umsetzung:** über den vorhandenen, bisher unbenutzten Haken `TriggerSources`. Die Aktion kommt als
  neuer Typ in der geschlossenen Liste dazu, über eine Schnittstelle `TaskActions`, die das Paket
  `internal/tasks` erfüllt.
- **Editor:** Die Automations-Oberfläche bekommt die neuen Auslöser und die neue Aktion mit
  Auswahllisten (sortiert nach Name).

## 10. Oberfläche

**Verwaltung › Aufgaben** (neuer Hauptpunkt nach Automationen, Farbe Gelb, Drill-down-Stil):
- Tabelle der Listen mit Name, Raum oder Person, Anzahl Aufgaben und Rechte-Übersicht. Sortiert nach
  Name.
- Detailseite einer Liste mit Name, Symbol, Raum, Person und Erinnerungs-Einstellungen. Dazu die
  Rechte-Tabelle (Benutzer oder Rolle mit Stufe), über den vorhandenen Freigabe-Dialog-Stil.
- Aufgaben selbst werden im Widget bearbeitet. Die Verwaltung zeigt eine schreibgeschützte Übersicht
  mit Link zum Dashboard.

**Widget „Aufgabenliste“** (`task_list`, Bindung `none`, Einstellung `list_id`):
- Offene Aufgaben mit Fälligkeit als Text („heute“, „morgen“, „überfällig seit 3 Tagen“, nicht nur
  über Farbe), zuständiger Person und einem Symbol für wiederkehrend.
- Kreis zum Abhaken (ab `complete`). Danach gibt es 10 Sekunden lang „Rückgängig“ als
  Hinweis-Leiste.
- Mit `edit`: Feld „Neue Aufgabe“ und ein Klick auf eine Aufgabe öffnet ein Modal zum Bearbeiten.
  Das Modal enthält Titel, Notiz, Fälligkeit, zuständige Person, Wiederholung (Regel-Editor mit
  verständlicher Vorschau wie „Jede Woche Mo und Do“ samt der nächsten 3 Termine) und Wechsel
  (Personen in Reihenfolge, per Ziehen sortierbar).
- „Erledigte anzeigen“ blendet die erledigten Aufgaben der letzten 7 Tage ein.
- Ohne Recht auf die Liste zeigt das Widget nur „Keine Berechtigung“ und keinen Listennamen.

**Widget „Putzplan“** (`chore_week`, Bindung `none`, Einstellung `list_ids`):
- Raster mit Wochentagen als Spalten und Aufgaben als Zeilen. In den Zellen steht, wer dran ist (Name
  bzw. Kürzel) und ob schon erledigt (Haken und Text).
- Wochen lassen sich vor und zurück blättern. Abhaken geht direkt in der Zelle von heute.
- Auf dem Handy wird daraus eine Tagesliste.

**Standard-Dashboard „Aufgaben“** (Vorlage `todo`, ab jetzt verfügbar):
- Ein Abschnitt pro sichtbarer Liste mit dem Widget „Aufgabenliste“, oben das Widget „Putzplan“ über
  alle Listen mit wiederkehrenden Aufgaben.
- Die Erzeugung ist ein Sonderfall in `Generate`, wie bei Gesundheit.
- **Bestehende Installationen:** Dort legt die Plattform das Dashboard nicht automatisch an, weil
  `flagDefaultsRun` schon gesetzt ist. Unter Verwaltung › Dashboards steht es als Vorlage zur Auswahl
  und kann dort angelegt werden.
- **Rechte:** Das Dashboard ist für alle sichtbar, die mindestens eine Liste sehen. Die Widgets
  filtern selbst nach Recht.

**Datenquelle im Browser:** ein Store nach dem Muster der Gesundheits-Widgets. Er lädt neu bei
`tasks_changed`, Wiederverbindung und Rechteänderung.

## 11. Export und Sicherung

- YAML-Export: neue Dateien `task_lists.yaml` (mit Rechten) und `tasks.yaml` (offene und
  wiederkehrende Aufgaben samt Regel und Wechsel), sortiert nach ID. Der Import ist ein Upsert nach
  ID. Personen werden über ihre ID referenziert; fehlt eine Person, bleibt die Referenz leer.
- Die Datenbank-Sicherung enthält alles, auch den Verlauf.

## 12. Rahmenbedingungen

- Go 1.27, keine neuen Abhängigkeiten (weder Go noch npm). Alle Texte auf Deutsch und Englisch.
- Jede Liste und Tabelle hat eine ausdrückliche Standard-Sortierung. Zustände sind nie nur über Farbe
  erkennbar.
- Navigation nach Collins Regeln:
  - Bedienung auf Dashboards.
  - Verwaltung als Drill-down ohne Steuerung.
  - Keine neuen Einträge in der Seitenleiste.
- Testkonto für Demo-Instanzen: example / passwort.

## 13. Testen

- **Go:**
  - `Next` mit Tabellentests: Monatsende, 29.2., `interval`, Wochentage, `after_done`, Springen mit
    `skipped`.
  - Wechsel einschließlich entfernter Person.
  - Rechte-Entscheidung: Benutzer vor Rolle, höchste Rolle, Admin, deaktiviert.
  - API filtert (keine fremden Listen, 404).
  - Abhaken und Rückgängig.
  - Erinnerungen ohne Doppelung nach Neustart (Fake-Uhr).
  - Automations-Auslöser und -Aktion mit Rechteprüfung.
  - Export und Import im Rundlauf.
- **Web:**
  - Regel-Editor mit Vorschau.
  - Widget: abhaken, Rückgängig, ohne Recht.
  - Putzplan-Raster.
  - Sortierungen.
- **e2e (Docker):**
  - Liste anlegen, Recht für Rolle vergeben.
  - Als Benutzer auf dem Aufgaben-Dashboard eine wiederkehrende Aufgabe mit Wechsel abhaken.
  - Prüfen, dass die nächste Person dran ist und die Fälligkeit springt.
  - Ein Benutzer ohne Recht sieht die Liste nicht.

## 14. Abnahmekriterien

1. Wiederkehrende Aufgaben rücken beim Abhaken selbst weiter. Es gibt nie zwei offene Vorkommen und
   nie ein Zurücksetzen von Hand.
2. Der Wechsel zwischen Personen funktioniert und ist im Putzplan sichtbar.
3. Die Rechte (Ansehen, Abhaken, Bearbeiten) greifen in API, Widgets, Benachrichtigungen und
   WebSocket.
4. Erinnerungen kommen einmal pro Fälligkeit, auch über einen Neustart hinweg.
5. Das Standard-Dashboard „Aufgaben“ ist verfügbar und zeigt nur Erlaubtes.
6. Automationen können auf fällige und erledigte Aufgaben reagieren und Aufgaben anlegen.

## 15. Dem Bauenden überlassen

- Genaue Gestaltung von Widget und Putzplan-Raster im bestehenden Design.
- Die Kürzel der Personen im Raster (Initialen oder kurze Namen).
- Ob „meine Aufgaben“ als Filter im Widget kommt (nice to have).
