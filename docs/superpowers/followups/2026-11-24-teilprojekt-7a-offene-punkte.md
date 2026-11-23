# Teilprojekt 7a (Aufgaben und Putzplan) – Entscheidungen und offene Punkte

Stand 2026-11-24, Branch `teilprojekt-7a-aufgaben`.

## Stand der Prüfung

- `go test ./...` ist grün, ebenso die Race-Tests für tasks, api, automations, backup, dashboards
  und app.
- Web: 656 Tests grün, `npm run check` ohne Fehler.
- Ende-zu-Ende im Docker-Container (`make docker && make e2e-ui`): 45 von 45 grün, davon 4 neue
  Aufgaben-Fälle:
  - Liste anlegen und Recht für eine Rolle vergeben.
  - Wöchentliche Aufgabe mit Wechsel anlegen.
  - Als Rollen-Benutzer abhaken: Danach ist die nächste Person dran, die Fälligkeit springt um 7
    Tage, und „Rückgängig“ stellt beides wieder her.
  - Ein Benutzer ohne Recht sieht nichts und bekommt 404.
- Alle 9 Aufgaben sind einzeln reviewt. Danach folgten ein Abschluss-Review in zwei Bereichen
  und eine Korrekturrunde.

## Für Collin zu prüfen

1. **Putzplan anlegen:**
   - Lege unter Verwaltung › Aufgaben eine Liste „Putzplan“ an.
   - Vergib Rechte, z. B. für die Rolle der Familie „Abhaken“.
   - Lege auf dem Dashboard „Aufgaben“ wiederkehrende Aufgaben mit Wechsel an, z. B. „Bad putzen,
     jede Woche, Anna/Ben“.
2. **Dashboard „Aufgaben“ auf bestehenden Installationen:** Es wird nicht automatisch angelegt.
   Unter Verwaltung › Dashboards steht es als Vorlage bereit.
3. **Erinnerungen:**
   - Personen brauchen einen verknüpften Benutzer, sonst geht die Erinnerung an alle mit „Abhaken“.
   - Die tägliche Sammelmeldung schaltest du pro Liste mit „Tägliche Sammelmeldung“ ein oder aus.
4. **Wandtablet:** Lass das Aufgaben-Dashboard über Mitternacht offen. „Heute“ sollte am Morgen
   stimmen.
5. **Automationen:** Probiere „Aufgabe erledigt → Benachrichtigung“ und „Waschmaschine fertig →
   Aufgabe anlegen“.

## Rulings I made (mit Kosten, falls falsch)

1. **Eigenes Datum ohne neue Abhängigkeit:** Es gibt einen eigenen kleinen Datumstyp. Kosten:
   keine.
2. **Abhaken nur mit der erwarteten Fälligkeit:** Haken zwei Personen gleichzeitig ab, rückt die
   Aufgabe nur einmal weiter. Kosten: Clients müssen die Fälligkeit mitschicken; das Widget tut es.
3. **Termin am Abhak-Tag gilt als erledigt:** Wer verspätet an einem Plan-Termin abhakt, hat diesen
   Termin erledigt. Er steht im Verlauf nicht als „ausgelassen“. Kosten: keine.
4. **Schnittstelle nur mit Anmeldung:** Die Aufgaben-Schnittstelle gilt vorerst nur für angemeldete
   Sitzungen, nicht für API-Tokens. Kosten: Programme mit Token können noch keine Aufgaben lesen.
5. **„Überfällig“ nach Datum:** Eine Aufgabe mit Uhrzeit zeigt bis Mitternacht „heute“. Kosten:
   Wer Aufgaben auf die Stunde plant, sieht „überfällig“ erst am nächsten Tag.
6. **Zuständige Person ohne Leserecht:** Kann der Benutzer der zuständigen Person die Liste nicht
   sehen oder ist er gesperrt, geht die Erinnerung an alle mit „Abhaken“. Kosten: Die Zuständigkeit
   wird dann nicht streng eingehalten.
7. **Wann „Aufgabe fällig“ nicht auslöst:** Der Auslöser löst nicht aus, wenn die Aufgabe erst nach
   ihrer Fälligkeit angelegt, geändert oder verspätet erledigt wurde. Das verhindert, dass eine
   Automation sich selbst immer wieder auslöst. Kosten: Erinnerungen kommen in diesen Fällen
   trotzdem, der Automations-Auslöser nicht.
8. **Import älterer Sicherungen:** Wie bei allen anderen Daten gilt der Stand der Datei. Einmalige
   Aufgaben, die seitdem erledigt wurden, sind danach wieder offen. Das steht in der Doku.
9. **Aufgaben-Dashboard nicht umwandelbar:** Es passt sich den Rechten jedes Betrachters an.
   Deshalb lässt es sich nicht umwandeln und nicht als Vorlage exportieren. Die Abschnitte haben
   keine Listennamen als Überschrift.
10. **Wer das Aufgaben-Dashboard sieht:** alle, die die Zugriffsliste erlaubt, und alle, die
    mindestens eine Liste sehen. Eine ausdrückliche Sperre eines Benutzers geht vor. API-Tokens
    kommen so nicht hinein.
11. **Personennamen:** Die Liste aller Personen bekommt nur, wer Aufgaben bearbeiten darf. Alle
    anderen sehen nur die Namen in ihren eigenen Aufgaben.
12. **Bearbeiten mit Versionsprüfung:** Der Dialog speichert nur geänderte Felder und prüft, ob sich
    die Aufgabe inzwischen geändert hat. Wurde sie zwischendurch abgehakt, lädt er neu und bittet
    um erneutes Speichern.

## Produktentscheidung zum Prüfen

- **Admins und Erinnerungen:** Admins gelten bei den Rechten als „Bearbeiten“. Ohne zuständige
  Person mit Benutzer bekommen sie deshalb alle Erinnerungen und Sammelmeldungen aller Listen. Das
  steht so im Entwurf, könnte aber lästig sein. Sollen Admins nur Erinnerungen der Listen bekommen,
  in denen sie ausdrücklich eingetragen sind?

## Verschobene Kleinigkeiten

**Aufgaben (Kern)**
- Eine einzelne kaputte Wiederholungsregel in der Datenbank lässt die ganze Liste scheitern. Solche
  Regeln entstehen aber nur über geprüfte Wege.
- Ändern zwei Admins gleichzeitig die Rechte einer Liste, gewinnt die letzte Änderung.
- Wiederöffnen einer einmaligen Aufgabe wird nicht protokolliert (steht nicht in der Liste des
  Entwurfs).
- Schlägt das Senden einer Erinnerung dauerhaft fehl, versucht die Plattform es bis Mitternacht
  jede Minute erneut. Das ist begrenzt.
- Sammelmeldung und Sprachgruppen werden höchstens einmal zugestellt.

**Oberfläche**
- Ein Abhaken auf dem Aufgaben-Dashboard löst bei allen Betrachtern mehrere Neulade-Anfragen aus.
  Das ist begrenzt; zusammenfassen ließe sich das später.
- Die Detailseite einer Liste in der Verwaltung hat keinen Schutz gegen veraltete Antworten bei
  schnellem Wechsel.
- Schlägt ein Neuladen fehl, das nicht der Tageswechsel ausgelöst hat, kann der Tageswechsel im Widget bis zum nächsten erfolgreichen Laden verschoben werden (kein Dauerneuladen).
- Nach Ablauf der „Rückgängig“-Leiste springt der Tastaturfokus an den Seitenanfang.
- Testlücken: Rechte entfernen und ändern, Sammelmeldung „an“ mit Uhrzeit, Abhaken im Putzplan
  per Ende-zu-Ende-Test.

## Größere Folgekandidaten

- **Aufgaben aus Kalender-Terminen** und VTODO-Abgleich mit CalDAV, mit Teil 7b.
- **„Meine Aufgaben“** als Filter im Widget.
- **Aufgaben-Schnittstelle für API-Tokens:** z. B. für eigene Anzeigen oder Sprachassistenten.
