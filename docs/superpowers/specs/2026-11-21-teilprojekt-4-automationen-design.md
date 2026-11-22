# Teilprojekt 4: Automationen und Benachrichtigungen – Design

Stand: 2026-11-21. Gehört zur Gesamtspezifikation
`docs/superpowers/specs/2026-11-20-smart-home-plattform-design.md` (§6 Punkt 4, §9 „Automationen",
„Benachrichtigungen", Grundregel Policy-Engine, §7.5 Protokoll, §7.12 Schnittstellen der Gesundheit).
**[Collin]** = von Collin entschieden, **[Vorschlag]** = meine Entscheidung (Collin arbeitet ohne
Rückfragen und prüft am Ende).

## 1. Absicht

Automationen, die verlässlicher sind als in Home Assistant, und Benachrichtigungen, die nicht nerven.
Collins Befund vom 2026-10-19 (38 HA-Automationen geprüft): Anwesenheit lag in an/aus geschalteten
Automationen, Regeln waren in zwei von drei Räumen wirkungslos, Ereignisse gingen während `delay`
verloren, ein Neustart erzeugte Fehlauslösungen, eine offene Balkontür meldete niemand. Die
Anforderungen aus Spec §9 sind verbindlich:
- eigene Zustands-/Modusobjekte, getrennt vom Ein/Aus einer Regel;
- „nicht verfügbar/unbekannt" explizit behandeln; Bedingungen, die daran scheitern, melden sich;
- zustandsbasierte Regeln; nach Neustart Abgleich ohne Fehlauslösung durch `unbekannt → an`;
- keine verlorenen Ereignisse, verworfene werden gemeldet;
- manuell schlägt Automatik bis zu einem definierten Zeitpunkt; Hin-und-her-Erkennung;
- Verweise laufend prüfen (fehlende Geräte → Gesundheit);
- typisierter Editor mit Prüfung und Probelauf;
- Anwesenheit mit Entprellung;
- Benachrichtigungen: Entdoppelung, Entprellung, Stufen bis „kritisch".
Dazu **[Collin, Spec §6]**: Auslöser/Bedingung/Aktion, visueller Editor, Skripte, Web Push,
optional Telegram, Umzug von HA-Automationen einzeln mit Prüfung.

## 2. Ziele, Nicht-Ziele, Anti-Ziele

**Ziele:** Automations-Engine im Kern; Modi und Anwesenheit; visueller Editor mit Probelauf und
Ablaufprotokoll; Skripte (abgeschottetes JavaScript); Benachrichtigungen (Mitteilungszentrale in der
App, Web Push, Telegram); Standard-Regeln für Gesundheitsereignisse; HA-Umzugsassistent.

**Nicht-Ziele:** Szenen als eigenes Objekt (später); Kalender-Auslöser (Teilprojekt 7); eingebautes
HTTPS/ACME (Web Push braucht HTTPS über den Reverse Proxy; eingebautes HTTPS mit dem Fernzugriff in
Teilprojekt 8) **[Vorschlag]**; Sprachsteuerung.

**Anti-Ziele:**
- Eine Automation kann nie mehr als ihr Besitzer (Policy-Prüfung bei jeder Aktion).
- Eine Benachrichtigung über ein Gerät erreicht nur Empfänger, die das Gerät sehen dürfen.
- Collins HA wird nicht verändert; der Umzugsassistent liest nur.
- Keine stillen Fehler: was nicht ausgeführt werden konnte, steht im Ablaufprotokoll und – wenn es
  wiederholt passiert – in der Gesundheit.

## 3. Ansätze

**Regelmodell** – gewählt: **zwei Regelarten** **[Vorschlag]**:
1. *Ereignisregel* (Auslöser → Bedingungen → Aktionen) für Abläufe.
2. *Zustandsregel* („solange Bedingung gilt, soll Fähigkeit X im Zustand Y sein", optional mit
   „sonst Z") – die Engine gleicht laufend und nach jedem Neustart ab.
- Verworfen: nur flankenbasierte Regeln wie HA (genau die Fehlerquelle aus Collins Befund).

**Modi/Anwesenheit** – gewählt: **als virtuelle Geräte einer kerninternen Quelle „Helfer"**
**[Vorschlag]**: Modi (Schalter oder Auswahl) und Anwesenheit (pro Person + „Wohnung") erscheinen als
Geräte mit Fähigkeiten. Dadurch funktionieren Rechte, Dashboards, Verlauf, WebSocket und Automationen
ohne Sonderwege.
- Verworfen: eigenes Variablen-System neben den Geräten (doppelte Rechte-/Anzeigelogik).

**Skripte** – gewählt: **goja** (JavaScript in reinem Go, CGO-frei) mit Zeit- und Speichergrenzen,
ohne Dateisystem/Netz **[Vorschlag]**.
- Verworfen: Lua (fremder für Nutzer), WASM (Aufwand), externe Node-Prozesse (Abschottung, Latenz).

## 4. Helfer: Modi und Anwesenheit

- Kerninterne Quelle `helpers` (wie ein Plugin, aber im Kern; Plugin-ID `helpers` reserviert).
- **Modus**: Name, Art `switch` (an/aus) oder `select` (Optionen), Anfangswert; als Gerät „Modus:
  Nacht" mit einer Fähigkeit. Admins legen an/ändern/löschen. Wer den Modus schalten darf, regeln die
  normalen Rechte (z. B. Rolle „Bewohner" `steuern` auf „Modus: Kino").
- **Anwesenheit**: Personen (Name, optional verknüpfter Benutzer) mit Quellen = Präsenz-Fähigkeiten
  anderer Geräte (z. B. `binary_sensor` „iPhone zu Hause" aus der HA-Brücke, `presence` aus Zigbee).
  Person anwesend, sobald eine Quelle `on`; abwesend erst, wenn alle Quellen seit der Entprellzeit
  (Standard 3 min, einstellbar) `off`. Quellen „nicht verfügbar" zählen nicht als abwesend – Person
  bleibt beim letzten Stand, Zustand „unsicher" sichtbar. Gerät „Anwesenheit" mit Fähigkeit pro
  Person und „Jemand zu Hause".
- Werte überleben Neustarts (gespeichert), Änderungen stehen im Verlauf.

## 5. Automations-Engine

**Datenmodell** (`automations`): ID, Name, Beschreibung, Art (`event` | `state`), aktiv, Besitzer
(Benutzer-ID, Standard: anlegender Admin), Ablauf-Modus (`single` | `restart` | `queued` |
`parallel`, Standard `queued` mit Grenze 10), Definition (JSON, Version 1), Erstellt/Geändert, Herkunft
(`manual` | `ha_import` mit HA-ID).

**Auslöser (Ereignisregel):**
- `state`: Fähigkeit, optional `from`/`to` (Werte oder Vergleich auf einem Schlüssel, z. B.
  `brightness > 50`), optional `for` (Dauer, die der neue Zustand anhalten muss).
- `event`: Ereignis-Fähigkeit (Tasten), Ereignisname(n).
- `time`: Uhrzeit, Wochentage; `sun`: Sonnenauf-/-untergang ± Versatz (Standort in den
  Einstellungen, Berechnung lokal).
- `interval`: alle N Minuten.
- `mode`: Modus wechselt (auf Wert).
- `presence`: Person/Jemand kommt/geht.
- `health`: Gesundheitsereignis (Art, optional Gerät/Plugin).
- `availability`: Fähigkeit wird nicht verfügbar / wieder verfügbar (explizit, weil Spec es fordert).
- Übergänge **von** `unknown`/`unavailable` lösen `state`-Auslöser nie aus (Neustart-Schutz);
  dafür gibt es `availability`.

**Bedingungen:** `state` (wie Auslöser, ohne `for` oder mit „seit mindestens"), `mode`, `presence`,
`time_window` (von–bis, über Mitternacht), `weekday`, `sun` (vor/nach), `and`/`or`/`not`, `script`.
Bedingung auf einer nicht verfügbaren Fähigkeit ergibt **„unbestimmt"** – die Regel läuft nicht, der
Lauf wird als „Bedingung unbestimmt: Gerät X nicht verfügbar" protokolliert; Option je Bedingung
„bei unbestimmt als erfüllt/nicht erfüllt werten" für bewusste Ausnahmen.

**Aktionen:** `command` (Fähigkeit oder Gruppe + Befehl + Parameter), `set_mode`, `notify`,
`delay`, `wait` (auf Zustand/Ereignis mit Zeitlimit – Ereignisse während des Wartens werden gepuffert,
nicht verloren), `if`/`else`, `choose`, `script`, `stop`. Jede `command`-Aktion läuft über die
Registry mit dem **Besitzer als Akteur** (Policy, Bestätigung bei sicherheitsrelevanten Fähigkeiten:
Automationen dürfen sicherheitsrelevante Fähigkeiten nur steuern, wenn die Regel dafür ausdrücklich
freigegeben ist – Schalter „darf sicherheitsrelevante Geräte steuern" pro Regel, nur Admins; PIN-
geschützte Fähigkeiten nie **[Vorschlag]**). Protokoll: Akteur „Automation <Name> (für <Besitzer>)".

**Zustandsregel:** Bedingung (wie oben) + Ziel (Fähigkeit/Gruppe, Befehl) + optional Sonst-Ziel +
Verzögerung „erst nach N Minuten" (Entprellung). Die Engine wertet bei jeder relevanten Änderung neu
aus und **beim Start**, sobald alle beteiligten Plugins bereit und ihre Zustände gemeldet sind
(höchstens 2 min warten, danach mit „unbestimmt"-Regeln überspringen und protokollieren). Ist der
Ist-Zustand schon richtig, wird nichts gesendet.

**Manuell schlägt Automatik:** Wird eine Fähigkeit von einem Menschen (Oberfläche/API mit
Benutzer-Akteur) gesteuert, sperrt das Automationen für diese Fähigkeit bis zu einem Zeitpunkt; pro
Regel wählbar: „für N Minuten" (Standard 60), „bis HH:MM", „bis Moduswechsel X", „nie sperren".
Gesperrte Aktionen werden protokolliert („übersprungen: manuell übersteuert bis 22:00").

**Hin-und-her-Erkennung:** steuern zwei oder mehr Regeln dieselbe Fähigkeit in entgegengesetzte
Richtungen mehr als 6-mal in 10 Minuten, werden die beteiligten Regeln pausiert (bis ein Admin sie
fortsetzt) und ein Gesundheitsproblem `automation_flapping` entsteht.

**Ereignisse nicht verlieren:** jede Regel hat eine Warteschlange; Modus `single` verwirft neue
Auslösungen während eines Laufs **sichtbar** (Zähler + Protokoll), `queued` puffert bis zur Grenze,
darüber verworfen + gemeldet. Engine-intern abonniert sie den Event-Bus mit eigenem Puffer; verworfene
Bus-Ereignisse (Bus-Statistik) werden als Gesundheitsproblem gemeldet.

**Verweise prüfen:** beim Speichern und bei jeder Geräteänderung; Regeln mit fehlenden/zusammen-
geführten Verweisen → Gesundheitsproblem `automation_broken_reference` (Zusammenführung schreibt
Verweise um wie bei Dashboards).

**Ablaufprotokoll (Trace):** pro Lauf: Auslöser, ausgewertete Bedingungen mit Werten, Aktionen mit
Ergebnis, Dauer, Fehler. Aufbewahrung 30 Tage bzw. die letzten 200 Läufe je Regel.

**Probelauf:** wertet eine Regel gegen die aktuellen Zustände aus (mit wählbarem simuliertem
Auslöser), zeigt welche Aktionen ausgeführt **würden**, sendet nichts.

## 6. Skripte

- goja, pro Lauf eine frische Laufzeit; Grenzen: 2 s CPU-Zeit (Interrupt), 32 MB grob über
  Objektzähler/Kontrolle der Aufrufe, keine `require`, kein Netz, kein Dateisystem, kein
  `setTimeout` über das Lauf-Ende hinaus.
- API (`ctx`): `state(capId)`, `command(capId, name, args)` (über Registry als Besitzer),
  `mode(name)`, `setMode(name, value)`, `present(person?)`, `notify({…})`, `log(text)`, `now()`,
  `trigger` (Auslöser-Daten). Rückgabewert einer Skript-Bedingung: boolean.
- Fehler und Zeitüberschreitung → Lauf fehlgeschlagen, Protokoll mit Zeile.

## 7. Benachrichtigungen

- **Mitteilungszentrale** in der App (immer): Liste je Benutzer, ungelesen/gelesen, live per
  WebSocket, Standardsortierung neueste zuerst.
- **Web Push** (VAPID-Schlüssel beim ersten Start erzeugt, privat verschlüsselt gespeichert;
  Abonnement pro Endgerät in den Einstellungen; Service Worker in der PWA). Hinweis: braucht HTTPS
  (Reverse Proxy) und auf iOS die Homescreen-App.
- **Telegram** (optional): Bot-Token (verschlüsselt) in den Einstellungen; Benutzer verknüpft seinen
  Chat per Code-Nachricht an den Bot.
- **Stufen:** `info`, `warning`, `critical`. Kritisch: ignoriert Ruhezeiten, Push mit hoher
  Dringlichkeit, Wiederholung alle 5 min (höchstens 6-mal) bis bestätigt.
- **Ruhezeiten** pro Benutzer (von–bis): `info`/`warning` nur in die Mitteilungszentrale.
- **Entdoppelung:** gleicher Schlüssel (Regel + Gerät, oder frei wählbar) innerhalb 10 min →
  zusammengefasst („3×"). **Flatterschutz:** wechselt derselbe Schlüssel mehr als 4-mal in 15 min,
  eine Sammelmeldung „flattert" und Pause für 30 min.
- **Empfänger:** Benutzer und/oder Rollen. Bezieht sich die Meldung auf Geräte, wird sie nur an
  Empfänger zugestellt, die diese Geräte mindestens sehen dürfen (sonst still weggelassen, im
  Protokoll vermerkt).
- **Standard-Regeln** (deaktiviert angelegt, ein Klick zum Einschalten): Wasserleck → kritisch,
  Gerät verstummt, Batterie schwach, Massenausfall, Tür/Fenster offen bei „niemand zu Hause".

## 8. HA-Umzugsassistent

- Liest über die HA-Brücke (Aktion `list_automations`, nur Admin, nur lesend) die HA-Automationen
  (`config/automation/config/<id>`) und zeigt sie einzeln.
- Übersetzung soweit möglich: Entitäten → zusammengeführte Fähigkeiten (über die bestehenden
  Kennungen), Auslöser/Bedingungen/Aktionen der gängigen Arten (state, numeric_state, time, sun,
  device/button-Ereignisse, service-Aufrufe `light.turn_on` …, `delay`, `wait_for_trigger`,
  `choose`); Unbekanntes wird markiert („von Hand nacharbeiten"), nie geraten.
- Übernommene Regel wird **deaktiviert** angelegt mit Herkunft `ha_import`; nach Prüfung aktivieren.
  Der Assistent zeigt je Regel: „HA-Automation noch aktiv – in HA deaktivieren, sobald diese Regel
  läuft" (Status über die Brücke gelesen). Die Plattform schaltet in HA nichts ab.
- HA-Automationen, die als Anwesenheitsspeicher dienten (an/aus-Schalter ohne Aktionen), werden
  erkannt und als Modus vorgeschlagen.

## 9. Oberfläche

- Verwaltung „Automationen": Liste (Sortierung nach Name; Filter aktiv/Art/Probleme), Status je Regel
  (zuletzt gelaufen, letztes Ergebnis, pausiert, gesperrt).
- Editor: Blöcke Auslöser / Bedingungen / Aktionen bzw. Bedingung / Ziel; jedes Feld typisiert
  (Fähigkeiten-Auswahl mit Suche, Werte passend zum Fähigkeitstyp, Dauer-Eingaben); sofortige Prüfung;
  Probelauf; Ablaufprotokoll mit Aufklappen je Schritt; Skript-Editor (Textfeld mit Zeilennummern,
  Prüfung auf Syntaxfehler beim Speichern).
- Verwaltung „Modi & Anwesenheit", „Benachrichtigungen" (Kanäle, Standard-Regeln), „HA-Umzug".
- Mitteilungszentrale (Glocke in der Shell), Einstellungen: Push pro Endgerät, Telegram verknüpfen,
  Ruhezeiten.
- Alles de/en, Tabellen sortiert.

## 10. Rahmenbedingungen

- Go-Kern CGO-frei; goja und eine reine-Go-Web-Push-Bibliothek (oder eigene VAPID/ECDH-Umsetzung
  nach RFC 8291) **[Vorschlag]**; keine weitere Laufzeit.
- Engine-Leistung: 500 Regeln, 50 Zustandsänderungen/s ohne Rückstau.
- Alle Geheimnisse (VAPID privat, Telegram-Token) über den vorhandenen Secret-Speicher.
- Zeitzone aus den Einstellungen; Sommerzeitwechsel in `time`-Auslösern korrekt (Test).

## 11. Testen

Tabellengetriebene Engine-Tests mit simulierter Uhr und Simulator-Plugin: jede §9-Anforderung als
Test (Neustart ohne Fehlauslösung, Ereignis während `wait` nicht verloren, manuell sperrt bis X,
Hin-und-her pausiert, unbestimmte Bedingung protokolliert, Besitzer ohne Recht → Aktion verweigert,
Benachrichtigung nicht an Empfänger ohne Sichtrecht), Skript-Grenzen, Web-Push-Verschlüsselung gegen
RFC-8291-Testvektoren, Telegram gegen Fake-Server, Umzugsassistent gegen aufgezeichnete HA-Configs,
E2E: Regel im Editor anlegen, Probelauf, auslösen, Mitteilung erscheint.

## 12. Abnahmekriterien

- Eine Zustandsregel „solange niemand im Wohnzimmer seit 10 min, Licht aus" hält das Licht aus,
  übersteht einen Neustart ohne Schalt-Flackern und respektiert manuelles Einschalten für 60 min.
- Ein Tastendruck während einer laufenden Regel (Modus `queued`) wird nach ihr ausgeführt; bei
  `single` erscheint „verworfen" im Protokoll.
- Anwesenheit: Handy verlässt WLAN kurz (< 3 min) → Person bleibt anwesend.
- Wasserleck-Sensor nass → kritische Push-Mitteilung, Wiederholung bis Bestätigung.
- Eine importierte HA-Automation (aufgezeichnet) wird übersetzt, unbekannte Teile markiert,
  deaktiviert angelegt.
- Gast ohne Kamerarecht erhält keine Meldung „Bewegung an Kamera Flur".

## 13. Dem Bauenden überlassen

- Konkrete Bibliotheken (Web Push, Sonnenstand), Feldformate der Definition (JSON-Schema im Code),
  Editor-Detailgestaltung im Rahmen der Tokens aus Teilprojekt 3.
