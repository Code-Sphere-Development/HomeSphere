# Teilprojekt 6: Marktplatz – Design

Stand: 2026-11-23. Gehört zur Gesamtspezifikation
`docs/superpowers/specs/2026-11-20-smart-home-plattform-design.md` (§2 „Marktplatz", §5
„Marktplatz", §6 Punkt 6, §7.6 Plugin-System, Abschnitt „Marktplatz (Teilprojekt 6)" in den
Lehren aus HA). Baut auf Teilprojekt 3 (Widget-Schnittstelle, Widget-Pakete) und Teilprojekt 5
(Supervisor, App-Katalog) auf.
**[Collin]** = von Collin entschieden, **[Vorschlag]** = meine Entscheidung (Collin arbeitet ohne
Rückfragen und prüft am Ende).

## 1. Absicht

Community-Projekte sollen sich mit einem Klick installieren und aktualisieren lassen: Plugins,
Widgets, Dashboard-Vorlagen und Apps. **[Collin, Spec §2/§6]** Pakete sind signiert, haben
Versionen und Updates, und man sieht Bewertungen. **[Collin, Spec §6]**

Weil damit erstmals fremder Code ohne Prüfung durch den Admin auf die Plattform kommt, ist die
Abschottung der Oberflächen-Teile Pflicht, bevor irgendetwas installierbar wird
**[Collin, Spec „Marktplatz (Teilprojekt 6)"]**: Plugin-Seiten und fremde Widgets laufen in einem
abgeschotteten Rahmen und sprechen mit der Plattform nur über eine Brücke mit geprüften Nachrichten.

## 2. Ziele, Nicht-Ziele, Anti-Ziele

**Ziele:**
- **Quellen:** Ein Admin trägt Marktplatz-Quellen ein (Adresse + öffentlicher Schlüssel). Es gibt
  eine offizielle Quelle und beliebig viele weitere, auch private im eigenen Netz
  („Eigene Widgets auch aus privaten Quellen installierbar", Spec Lehren TP3).
- **Signaturen:** Jede Quelle liefert ein signiertes Verzeichnis (Index). Jedes Paket ist über
  seinen Hash im signierten Index abgesichert. Ohne gültige Signatur wird nichts angezeigt und
  nichts installiert.
- **Paketarten:** Plugins, Widgets, Dashboard-Vorlagen, Apps.
- **Versionen und Updates:** regelmäßige Prüfung, Hinweis auf Updates, Update mit einem Klick,
  Rückkehr zur Vorversion mit einem Klick.
- **Bewertungen anzeigen:** Durchschnitt, Anzahl und ein Link zum Bewerten (§9).
- **Abschottung:** Plugin-Seiten und Widgets aus dem Marktplatz sowie hochgeladene Widget-Pakete
  laufen in einem `sandbox`-Rahmen mit Nachrichten-Brücke.
- **Werkzeug für Herausgeber:** ein Befehl zum Erzeugen von Schlüsseln, Packen von Paketen,
  Bauen und Signieren des Index. Damit kann Collin die offizielle Quelle betreiben.

**Nicht-Ziele:**
- Bewertungen aus der Plattform heraus abgeben. Dafür braucht es einen zentralen Dienst mit
  Konten und Missbrauchsschutz; das gehört zu Collins Dienst (Teilprojekt 8).
- Automatische Updates ohne Klick. Ein Schalter dafür kommt erst mit der Sicherung vor Updates
  (Teilprojekt 8).
- Automatisches Auflösen von Abhängigkeiten. Fehlt eine Abhängigkeit, sagt die Plattform welche
  und bietet den Sprung dorthin an.
- Bezahlte Pakete, Herausgeber-Konten, Hochladen in den Marktplatz aus der Plattform.
- Weitergehende Sandbox der Plugin-Prozesse (seccomp/landlock, Netzwerkregeln). Das bleibt
  Teilprojekt 8 (Spec §7.6).
- Eine Webseite für den Marktplatz außerhalb der Plattform.

Alle Nicht-Ziele sind **[Vorschlag]**.

**Anti-Ziele:**
- Fremder Oberflächen-Code, der mit der Sitzung des Benutzers die API der Plattform aufrufen kann.
- Ein kompromittierter Kern, der den Supervisor dazu bringt, beliebige Images zu starten. Die
  Grenze aus Teilprojekt 5 bleibt: Der Supervisor startet nur, was er selbst als signiert prüft.
- Eine zweite Quelle, die ein Paket einer anderen Quelle per Update übernimmt.
- Ein Update, das die Daten eines Plugins oder einer App löscht.

## 3. Ansätze

### Wie kommt der Katalog zur Plattform?

1. **Statischer, signierter Index pro Quelle** (gewählt). Eine Quelle ist eine Adresse, unter der
   `index.json` und `index.json.sig` liegen, plus der öffentliche Schlüssel des Herausgebers.
   Pakete liegen als Dateien irgendwo (GitHub Releases, eigener Webserver, NAS). Kein Server-Code
   nötig, private Quellen sind ein Ordner auf einem Webserver.
2. Zentraler Marktplatz-Dienst mit API. Braucht Betrieb, Konten und Verfügbarkeit, und private
   Quellen wären ein Sonderfall. Erst sinnvoll mit Collins Dienst.
3. Git-Repository als Quelle (Plattform klont). Bringt eine Git-Abhängigkeit und keinen Vorteil
   gegenüber 1.

**[Vorschlag]** 1, weil er ohne eigenen Server funktioniert und private Quellen gleich mitbringt.

### Wie werden Plugin-Seiten und Widgets abgeschottet?

1. **`<iframe sandbox="allow-scripts">` ohne `allow-same-origin`** (gewählt). Der Rahmen bekommt
   einen undurchsichtigen Ursprung: kein Zugriff auf Cookies, Speicher oder DOM der Plattform, und
   Anfragen an die API gehen ohne Sitzung raus. Die Brücke ist ein `MessageChannel`. Kein eigener
   Port oder Hostname nötig.
2. Eigener Ursprung pro Plugin wie bei Apps (Port/Hostname). Stärker gegen Seitenkanäle, aber
   jeder Widget-Rahmen bräuchte einen eigenen Ursprung und der Hostname-Modus einen Proxy-Eintrag.
   Für Widgets auf einem Dashboard zu schwer.
3. Shadow DOM / Realm-Isolation im selben Ursprung. Keine echte Grenze.

**[Vorschlag]** 1. Kosten: ein Rahmen pro fremdem Widget auf dem Dashboard (Speicher, Startzeit).

### Wer schreibt Marktplatz-Plugins auf die Platte?

Der Launcher vertraut nur Plugin-Verzeichnissen, die root gehören und nur für root schreibbar
sind; der Kern läuft als Benutzer 10000. **[Vorschlag]** Der Kern lädt, prüft und entpackt in
einen eigenen Bereitstellungsordner; der Launcher (root) übernimmt das Ergebnis mit einer neuen
Operation in ein root-eigenes Verzeichnis und prüft dabei selbst Form und Inhalt (§6.2).
Die Alternative wäre ein vom Kern schreibbares Plugin-Verzeichnis. Dann müsste der Launcher für
dieses Verzeichnis seine Vertrauensprüfung abschalten, und ein Plugin-Programm wäre nicht mehr
durch root-Besitz gegen Austausch geschützt.

## 4. Quellen und Index

### 4.1 Schlüssel und Signatur

- Verfahren: **Ed25519** aus der Go-Standardbibliothek (`crypto/ed25519`). Keine neue
  Abhängigkeit. **[Vorschlag]**
- Öffentlicher Schlüssel als Text: `smarthome-market-v1:<base64 der 32 Byte>`. Die Schlüssel-ID
  sind die ersten 8 Byte von SHA-256 über die 32 Byte, hexadezimal (16 Zeichen); sie erscheint in
  der Oberfläche.
- `index.json.sig` enthält die 64 Byte Signatur über die **exakten Bytes** von `index.json`,
  base64-kodiert, eine Zeile. Geprüft wird vor dem Parsen.
- Der private Schlüssel verlässt nie den Rechner des Herausgebers und wird nie von der Plattform
  gespeichert. Das Werkzeug liest ihn aus einer Umgebungsvariable (§11), damit Collin ihn aus
  1Password übergeben kann (`op run`).

### 4.2 Format von `index.json` (Format 1)

```json
{
  "format": 1,
  "serial": 42,
  "generated": "2026-11-23T10:00:00Z",
  "name": "Smarthome Community",
  "packages": [
    {
      "type": "plugin",
      "id": "shelly",
      "name": {"de": "Shelly", "en": "Shelly"},
      "summary": {"de": "…", "en": "…"},
      "description": {"de": "… (Markdown)", "en": "…"},
      "author": "…",
      "license": "MIT",
      "homepage": "https://…",
      "icon": {"url": "https://…/icon.png", "sha256": "…", "size": 1234},
      "screenshots": [{"url": "…", "sha256": "…", "size": 0}],
      "rating": {"average": 4.6, "count": 31, "url": "https://…"},
      "requires": [{"type": "widget", "id": "shelly-card"}],
      "versions": [
        {
          "version": "1.2.0",
          "released": "2026-11-20",
          "min_platform": "0.6.0",
          "changelog": {"de": "…", "en": "…"},
          "artifacts": [
            {"platform": "linux/amd64", "url": "https://…", "sha256": "…", "size": 4123456},
            {"platform": "linux/arm64", "url": "https://…", "sha256": "…", "size": 3999999}
          ]
        }
      ]
    }
  ]
}
```

Regeln **[Vorschlag]**:
- `type`: `plugin`, `widget`, `template`, `app`. `id` wie die jeweilige Paket-ID (Plugin-Regex
  `^[a-z][a-z0-9_-]{1,31}$`, Widget-Regex aus Teilprojekt 3, Vorlagen und Apps
  `^[a-z][a-z0-9-]{1,31}$`). `type` + `id` ist innerhalb einer Quelle eindeutig.
- `versions` absteigend nach Version (SemVer `x.y.z[-pre]`); maximal 20 je Paket. Vorabversionen
  werden nur angezeigt, wenn der Admin „Vorabversionen zeigen" pro Quelle einschaltet.
- `artifacts[].platform`: `linux/amd64`, `linux/arm64` für Plugins mit eigenem Programm; `any`
  für alles andere (Node-Plugins, Widgets, Vorlagen). Apps haben keine Artefakte, sondern einen
  Katalog-Eintrag `app` an der Version (§8).
- `min_platform`: kleinste Plattform-Version. Neu: `internal/version` mit `Version` (per
  `-ldflags` gesetzt, Standard `0.6.0-dev`; `-dev` gilt beim Vergleich als `0.6.0`).
- Bilder: nur PNG, JPEG, WebP (kein SVG), je höchstens 1 MiB, höchstens 6 Screenshots. Sie werden
  vom Kern geladen, gegen den Hash geprüft, im Cache abgelegt und von der Plattform ausgeliefert
  (die CSP lässt keine fremden Bilder zu).
- Texte: `description` ist Markdown und wird in der Oberfläche **ohne HTML** dargestellt
  (vorhandener Renderer der Plattform, sonst reiner Text mit Absätzen und Links).
- Größen: `index.json` höchstens 8 MiB; Artefakte höchstens 100 MiB (Plugins), 2 MiB (Widgets,
  wie Teilprojekt 3), 1 MiB (Vorlagen).
- Unbekannte Felder werden ignoriert (Vorwärtskompatibilität), unbekannte `format`-Werte
  abgelehnt.

### 4.3 Abrufen und Prüfen

- Alle Quellen werden alle **6 Stunden** abgerufen, beim Start nach 1 Minute, und auf Knopfdruck.
  **[Vorschlag]**
- Ablauf: `index.json.sig` und `index.json` laden (Zeitlimit 30 s, höchstens 5 Weiterleitungen),
  Signatur gegen den Schlüssel der Quelle prüfen, dann parsen und validieren.
- **Kein Zurückdrehen:** `serial` muss ≥ dem zuletzt angenommenen Wert sein. Ein kleinerer Wert
  ist ein Fehler („Quelle liefert einen älteren Stand"), der alte Stand bleibt gültig. Gleicher
  `serial` mit anderen Bytes ist ebenfalls ein Fehler. **[Vorschlag]**
- Der letzte gültige Index samt Signatur wird in der Datenbank gespeichert; die Plattform zeigt
  ihn auch ohne Internet. Abruffehler stehen an der Quelle (Zeitpunkt + Grund), nicht in der
  Gesundheit.
- HTTP ist erlaubt (private Quellen im LAN); die Signatur sichert den Inhalt. Die Oberfläche
  zeigt bei HTTP einen Hinweis „unverschlüsselt – Inhalt ist durch die Signatur geschützt, wer
  mitliest, sieht was du installierst".

### 4.4 Offizielle Quelle

- Die Plattform bringt einen Eintrag „Offizielle Quelle" mit fester Adresse und festem Schlüssel
  mit (Konstanten in `internal/market`). **[Vorschlag]**
- Solange Collin noch keinen Schlüssel erzeugt hat, sind beide Konstanten leer und der Eintrag
  erscheint nicht. Collin erzeugt den Schlüssel mit dem Werkzeug (§11), legt den privaten Teil in
  1Password ab und trägt den öffentlichen Teil und die Adresse ein. Kosten: eine Code-Änderung,
  bevor die offizielle Quelle läuft.
- Die offizielle Quelle lässt sich deaktivieren, aber nicht löschen.

### 4.5 Ein Paket gehört seiner Quelle

- Ein installiertes Paket merkt sich seine Quelle. Updates kommen **nur** aus dieser Quelle.
- Bietet eine andere Quelle dasselbe `type` + `id` an, zeigt die Oberfläche beide; installiert
  werden kann nur eins. Wechseln heißt: entfernen und neu installieren.
- Paket-IDs, die mit mitgelieferten Plugins, eingebauten Widgets/Vorlagen oder Apps aus dem
  eingebetteten Katalog kollidieren, werden nicht installiert („ID ist von der Plattform belegt").
- Ein von Hand hochgeladenes Widget-Paket mit derselben ID blockiert die Installation aus dem
  Marktplatz, bis es entfernt ist (und umgekehrt).

## 5. Datenmodell

Neue Migration `0033_market.sql` **[Vorschlag]**:

```sql
CREATE TABLE market_sources (
  id            TEXT PRIMARY KEY,          -- ULID; "official" für die offizielle Quelle
  name          TEXT NOT NULL,             -- vom Admin, sonst name aus dem Index
  url           TEXT NOT NULL UNIQUE,      -- Basis-Adresse, index.json liegt darunter
  public_key    TEXT NOT NULL,             -- smarthome-market-v1:…
  enabled       INTEGER NOT NULL DEFAULT 1,
  prerelease    INTEGER NOT NULL DEFAULT 0,
  serial        INTEGER NOT NULL DEFAULT 0,
  index_json    BLOB,                      -- letzter gültiger Index (exakte Bytes)
  index_sig     TEXT,
  fetched_at    TEXT,                      -- letzter erfolgreicher Abruf
  checked_at    TEXT,                      -- letzter Versuch
  last_error    TEXT NOT NULL DEFAULT '',
  created_at    TEXT NOT NULL
);

CREATE TABLE market_installed (
  type              TEXT NOT NULL,         -- plugin | widget | template | app
  package_id        TEXT NOT NULL,
  source_id         TEXT NOT NULL REFERENCES market_sources(id),
  version           TEXT NOT NULL,
  previous_version  TEXT NOT NULL DEFAULT '',
  sha256            TEXT NOT NULL,         -- des installierten Artefakts
  state             TEXT NOT NULL,         -- installing | installed | failed | removing
  error             TEXT NOT NULL DEFAULT '',
  installed_at      TEXT NOT NULL,
  updated_at        TEXT NOT NULL,
  PRIMARY KEY (type, package_id)
);
```

- Eine Quelle mit installierten Paketen lässt sich nicht löschen, nur deaktivieren (dann gibt es
  keine Updates mehr).
- Vorlagen werden nach dem Anwenden nicht weiter verfolgt (das Dashboard gehört danach dem
  Admin). Eine installierte Vorlage ist nur ein Eintrag in der Liste „Vorlagen" beim Anlegen
  eines Dashboards (§7.3).

## 6. Plugins aus dem Marktplatz

### 6.1 Paketform

- Artefakt: `tar.gz` mit genau einem Plugin-Verzeichnis-Inhalt auf oberster Ebene
  (`plugin.yaml`, Programm bzw. Skript, `ui/`, Schema, Übersetzungen).
- Das Manifest muss `id` und `version` des Index-Eintrags tragen, `protocol: 1`. Verboten für
  Marktplatz-Plugins: `builtin: true` und damit `devices` (serielle Geräte bleiben mitgelieferten
  Plugins vorbehalten). `runtime: node` ist erlaubt (Node liegt im Image).
- Grenzen: höchstens 100 MiB gepackt, 300 MiB entpackt, 5000 Einträge; nur reguläre Dateien und
  Verzeichnisse; keine absoluten Pfade, kein `..`, keine Links, keine Gerätedateien; Dateinamen
  höchstens 255 Byte.

### 6.2 Installieren

1. Kern lädt das Artefakt für die eigene Plattform (`runtime.GOOS/GOARCH`; Node-Plugins `any`)
   in eine Datei, bricht beim Überschreiten der Größe ab, prüft SHA-256 gegen den Index.
2. Kern entpackt nach `<data>/core/market/staging/<id>/` (core-eigen, vorher geleert) und prüft
   Grenzen und Manifest (§6.1) mit dem vorhandenen Manifest-Parser.
3. **Launcher-Operation `install`** (`{"op":"install","plugin_id":"<id>"}`): Der Launcher liest
   ausschließlich `<data>/core/market/staging/<id>/`, prüft die Regeln aus §6.1 **selbst noch
   einmal** (er traut dem Kern nicht), kopiert nach
   `<data>/market/plugins/<id>.new/` mit Besitzer root, Verzeichnisse `0755`, Dateien `0644`, die
   im Manifest genannte ausführbare Datei `0755`, und tauscht dann atomar:
   `<id>` → `<id>.prev` (eine vorhandene alte `.prev` wird vorher gelöscht), `<id>.new` → `<id>`.
   Antwort: Ereignis `installed` oder `error` mit Grund.
4. Kern meldet dem Plugin-Host „neu einlesen" für diese ID (§6.4), startet das Plugin, wenn es
   aktiviert ist (bei der Erstinstallation: deaktiviert, bis der Admin es einschaltet und
   konfiguriert).
5. Bereitstellungsordner wird geleert.

Weitere Launcher-Operationen **[Vorschlag]**:
- `rollback`: tauscht `<id>` und `<id>.prev`; Fehler, wenn keine `.prev` existiert.
- `uninstall`: löscht `<id>`, `<id>.prev`, `<id>.new`. Das Datenverzeichnis
  `<data>/plugins/<id>` bleibt, außer der Admin wählt „Daten auch löschen", dann zusätzlich
  `purge` (löscht `<data>/plugins/<id>`, gibt die UID frei).
- Jede dieser Operationen verlangt, dass das Plugin gestoppt ist; der Launcher lehnt sonst ab.
- Das Verzeichnis `<data>/market/plugins` legt der Launcher beim Start an (root, `0755`) und
  nimmt es als zusätzliches vertrauenswürdiges Plugin-Verzeichnis auf. `MaxLine` und das
  Anfrageformat bleiben: Die Operation trägt nur die Plugin-ID.

Ohne Isolation (Entwicklung, macOS, `ExecLauncher`) macht der Kern dieselben Schritte selbst im
Verzeichnis `<data>/market/plugins`.

### 6.3 Update und Rückkehr

- Update = Installieren der neuen Version (Schritte oben), vorher Plugin stoppen, danach wieder
  starten, wenn es vorher lief. Konfiguration und Datenverzeichnis bleiben.
- Schlägt der Start der neuen Version 3-mal in Folge innerhalb von 2 Minuten fehl, meldet die
  Oberfläche das am Paket und bietet „Zurück zu <vorherige Version>" an. Automatisches
  Zurückdrehen gibt es nicht. **[Vorschlag]**
- Rückkehr: Launcher `rollback`, `version`/`previous_version` tauschen.

### 6.4 Plugin-Host

- Neu: `Host.Rescan(id)` liest ein einzelnes Plugin aus den Plugin-Verzeichnissen neu ein
  (hinzufügen, ersetzen, entfernen), ohne andere Plugins anzufassen. Reihenfolge der Verzeichnisse
  bleibt: mitgelieferte zuerst, `<data>/market/plugins` zuletzt; doppelte IDs gewinnt das
  mitgelieferte (und die Installation lehnt sie ohnehin ab, §4.5).
- Welche Verzeichnisse als „mitgeliefert" gelten, bestimmt der Start: das erste `--plugin-dir`
  (im Image `/opt/smarthome/plugins`) ist mitgeliefert, weitere sind „von Hand". **[Vorschlag]**
- Der Host kennt pro Plugin die Herkunft `bundled` | `manual` | `market` (aus dem Verzeichnis,
  nicht aus dem Manifest). Sie entscheidet über die Abschottung der Oberflächen-Teile (§10).
- Beim Entfernen werden Geräte des Plugins wie beim Deaktivieren als „nicht verfügbar" markiert
  und bleiben, bis der Admin sie löscht (vorhandenes Verhalten beim Deaktivieren).

## 7. Widgets und Vorlagen

### 7.1 Widgets

- Artefakt: das vorhandene Widget-Paket aus Teilprojekt 3 (zip mit `widget.yaml`). Nach der
  Hash-Prüfung geht es durch die vorhandene Installationsfunktion von `internal/widgets` (gleiche
  Grenzen und Prüfungen). `widget.yaml` muss `id` und `version` des Index tragen.
- Marktplatz-Widgets sind normale Widget-Pakete mit Eintrag in `market_installed`; die
  Widget-Verwaltung zeigt „aus Quelle X" und verweist für Updates auf den Marktplatz.
- Rückkehr zur Vorversion: Die Widget-Ablage behält das vorige Paket
  (`<data>/core/widgets/<id>.prev/`).

### 7.2 Vorlagen-Format

Neu, weil Vorlagen heute fest im Code stehen **[Vorschlag]**. Eine Vorlage ist eine JSON-Datei:

```json
{
  "format": 1,
  "id": "wohnzimmer-kompakt",
  "title": {"de": "Wohnzimmer kompakt", "en": "Living room compact"},
  "icon": "mdi:sofa",
  "slots": [
    {"id": "licht", "kind": "capability", "capability_type": "light",
     "label": {"de": "Deckenlicht", "en": "Ceiling light"}, "optional": false},
    {"id": "raum", "kind": "area", "label": {"de": "Raum", "en": "Room"}}
  ],
  "layout": { "version": 2, "fit": true, "sections": [ … ] }
}
```

- `layout` ist ein normales Layout (LayoutV2). Statt `capability_id`/`device_id`/`area_id` steht
  an Widgets und Abschnitten `"slot": "<slot-id>"`. Echte IDs sind in einer Vorlage verboten.
- `kind`: `capability` (mit `capability_type` aus den Fähigkeitstypen der Plattform), `device`,
  `area`. `optional: true` heißt: bleibt der Platz leer, fällt das Widget weg.
- Widget-Typen in der Vorlage müssen eingebaut oder als `requires` deklariert sein.

### 7.3 Vorlage anwenden und erstellen

- „Neues Dashboard" zeigt eingebaute und installierte Vorlagen. Wählt der Admin eine
  Marktplatz-Vorlage, kommt ein Zuordnungsschritt: pro Platz eine Auswahl, gefiltert nach Art und
  Typ, sortiert nach Raum, dann Name. Pflichtplätze müssen belegt sein.
- Das Ergebnis läuft durch die vorhandene Layout-Prüfung (`RefChecker`), dann entsteht ein
  normales Dashboard (Rechte wie beim Anlegen).
- Im Dashboard-Editor: „Als Vorlage exportieren" erzeugt eine Vorlagen-Datei: jede verwendete
  Fähigkeit, jedes Gerät und jeder Raum wird zu einem Platz (Bezeichnung = aktueller Name,
  änderbar vor dem Herunterladen). So entstehen Vorlagen für den Marktplatz.
- Installierte Vorlagen liegen in `<data>/core/market/templates/<id>.json`.

## 8. Apps aus dem Marktplatz

Die Grenze aus Teilprojekt 5 bleibt: Der Kern kann den Supervisor nur Apps starten lassen, deren
Beschreibung der **Supervisor selbst** als signiert prüft. **[Vorschlag]**

- Eine App-Version trägt statt Artefakten einen Katalog-Eintrag `app` im Format des eingebetteten
  Katalogs aus Teilprojekt 5 (gleiche Felder, gleiche Prüfung, gleiche Härtung). Zusätzlich
  Pflicht: Das Image ist per Digest festgelegt (`name@sha256:<64 hex>`, optional mit Tag davor).
- **Vertrauenswurzel des Supervisors:** der fest eingebaute Schlüssel der offiziellen Quelle plus
  Schlüssel aus der Umgebungsvariable `SMARTHOME_SUPERVISOR_MARKET_KEYS` (kommagetrennt, in
  `compose.yaml`). Der Supervisor nimmt keine Schlüssel über seinen Socket an. Wer Apps aus einer
  privaten Quelle will, trägt deren Schlüssel dort ein; die Oberfläche erklärt das.
- Neue Supervisor-Operation `PUT /v1/market/{keyid}` mit Index und Signatur: Der Supervisor prüft
  die Signatur mit dem Schlüssel `keyid` aus seiner Vertrauenswurzel und `serial` (kein
  Zurückdrehen), validiert die App-Einträge und speichert Index + Signatur in seinem
  Zustandsverzeichnis (`<socket-dir>/market/<keyid>.json` + `.sig`, root, `0640`). Beim Start
  lädt und prüft er sie erneut.
- Der Kern schickt nach jedem erfolgreichen Abruf einer Quelle deren Index an den Supervisor
  (nur wenn sie App-Pakete enthält und der Supervisor erreichbar ist) und nach jedem Neustart des
  Supervisors erneut.
- Installation: `POST /v1/apps` bekommt optional `source` (Schlüssel-ID) und `version`. Der
  Supervisor sucht den Eintrag in seinem geprüften Index. Marktplatz-App-IDs dürfen nicht mit dem
  eingebetteten Katalog kollidieren. Container bekommen zusätzlich die Labels
  `smarthome.market.source` und `smarthome.market.version`.
- Update: wie Teilprojekt 5 (inklusive Rückkehr bei Fehler), Ziel ist der Eintrag der gewählten
  Version.
- Die App erscheint danach wie jede installierte App aus Teilprojekt 5 (Abgleich, Rechte,
  Durchleitung). `market_installed` hält Quelle und Version.

## 9. Bewertungen

- Der Index trägt pro Paket optional `rating` mit `average` (0–5, eine Nachkommastelle), `count`
  und `url`. Die Plattform zeigt Sterne, Anzahl und den Knopf „Bewerten" (öffnet `url` in neuem
  Tab, `noopener`). **[Vorschlag]**
- Woher die Zahlen kommen, entscheidet der Herausgeber (z. B. Reaktionen in GitHub Discussions,
  die das Werkzeug beim Bauen des Index einsammelt; §11).
- Kosten, falls falsch: Bewertungen sind nur so ehrlich wie der Herausgeber der Quelle. Echtes
  Abgeben aus der Plattform kommt mit Collins Dienst; das Feld `rating` bleibt dann als Quelle der
  Anzeige.
- Die Oberfläche zeigt bei Bewertungen immer, aus welcher Quelle sie stammen.

## 10. Abschottung der Oberflächen-Teile

### 10.1 Was abgeschottet läuft

| Herkunft | Plugin-Seiten | Plugin-Widgets | Widget-Pakete |
|---|---|---|---|
| mitgeliefert (Image) | im Ursprung (wie heute) | im Ursprung | – |
| von Hand abgelegtes Plugin | im Ursprung | im Ursprung | – |
| Marktplatz | **Rahmen** | **Rahmen** | **Rahmen** |
| hochgeladenes Widget-Paket | – | – | **Rahmen** |

**[Vorschlag]** Mitgelieferte und von Hand abgelegte Plugins hat der Betreiber selbst auf die
Platte gebracht (Spec: „vertretbar nur für mitgelieferte bzw. vom Admin selbst abgelegte
Plugins"). Hochgeladene Widget-Pakete laufen ab jetzt ebenfalls im Rahmen, wie in Teilprojekt 3
für diesen Schritt versprochen.

### 10.2 Der Rahmen

- Element: `<iframe sandbox="allow-scripts" referrerpolicy="no-referrer">`, ohne
  `allow-same-origin`, `allow-popups`, `allow-forms`, `allow-top-navigation`, `allow-modals`.
- Inhalt: Dokument `GET /sandbox/<token>/frame.html` vom Kern, mit Kopfzeilen
  `Content-Security-Policy: sandbox allow-scripts; default-src 'none'; script-src <origin>/sandbox/<token>/;
  style-src <origin>/sandbox/<token>/ 'unsafe-inline'; img-src <origin>/sandbox/<token>/ data: blob:;
  font-src <origin>/sandbox/<token>/; connect-src 'none'; frame-ancestors 'self'`
  (`<origin>` ist der Plattform-Ursprung aus der Anfrage, ausgeschrieben), `X-Content-Type-Options:
  nosniff`, `Cache-Control: no-store`.
- Das Dokument lädt nur das Laufzeit-Skript der Plattform (`/sandbox/<token>/runtime.js`), das
  dann das Modul des Plugins bzw. Widgets lädt. Kein Inline-Skript.
- **Token:** Weil der Rahmen keinen Cookie mitschickt, laufen alle Dateien über einen
  Fähigkeits-Pfad. Der Token (32 Byte zufällig, im Speicher, als Hash) ist an die Sitzung, den
  Benutzer, die Art (`page` | `widget`), die Herkunft (Plugin- bzw. Paket-ID) und bei Widgets an
  die Menge der gebundenen Fähigkeiten gebunden. Er gilt, solange die Sitzung gilt, höchstens
  12 Stunden, und endet mit Abmelden, Sitzungsende oder Rechteentzug. Unter dem Token sind nur
  die Dateien dieser einen Herkunft und die Schnappschüsse der gebundenen Kameras erreichbar.
  Antworten tragen `Access-Control-Allow-Origin: null` (undurchsichtiger Ursprung).
- Neu: `POST /api/v1/sandbox/tokens` mit `{kind, origin, page?|widget_type?, capability_ids?}`;
  der Kern prüft dieselben Rechte wie heute beim Ausliefern der Dateien und bei den Fähigkeiten,
  dass der Benutzer sie sehen darf.
- Die CSP der Plattform-Seiten erlaubt den Rahmen (`frame-src 'self'` ist schon da).
- **Selbst-Navigation:** Ein Rahmen darf sich selbst auf eine andere Adresse leiten (das verhindert
  `sandbox` nicht). Lädt er dabei eine Adresse der Plattform, schickt der Browser das
  Sitzungs-Cookie mit, weil die Elternseite zur selben Site gehört. Deshalb tragen **alle**
  Antworten des Kerns außer denen unter `/sandbox/` `frame-ancestors 'none'` und
  `X-Frame-Options: DENY` (heute fehlt das z. B. unter `/api/v1/plugins/`). Skripte und Bilder
  sind davon nicht betroffen, weil `frame-ancestors` nur für Dokumente gilt. Fremde Seiten kann
  der Rahmen weiterhin in sich laden; sie bleiben in der Kachel und haben keine Sitzung.

### 10.3 Die Brücke

- Die Plattform erzeugt pro Rahmen einen `MessageChannel` und schickt nach `load` einen Port mit
  `postMessage({type:"smarthome:init", …}, "*", [port])` an genau dieses `contentWindow`. Alles
  Weitere läuft über den Port; Nachrichten am `window` werden ignoriert.
- Jede Nachricht ist `{id, op, args}`; Antwort `{id, ok, result|error}`. Die Plattform prüft
  `op` gegen eine feste Liste, die Argumente gegen ein Schema, die Größe (≤ 64 KiB) und die Rate
  (≤ 50 Nachrichten pro Sekunde, darüber wird verworfen und der Rahmen nach 5 s Überlast neu
  geladen). **[Vorschlag]**
- **Widgets** bekommen genau die `WidgetHost`-Schnittstelle aus Teilprojekt 3, nachgebaut im
  Laufzeit-Skript: `state`, `subscribe`, `command`, `history`, `snapshotUrl`, `openDetails`, `t`,
  `locale`. Die Plattform beantwortet sie mit dem echten Host der Widget-Instanz, der ohnehin nur
  gebundene Fähigkeiten zulässt. `snapshotUrl` liefert eine Adresse unter dem Token.
  `stream()` liefert im Rahmen `null` (das Widget fällt auf Schnappschüsse zurück).
  **[Vorschlag]** Kosten: fremde Kamera-Widgets ohne Live-Bild.
- `config`, `bound`, `size`, `formFactor`, `readOnly` kommen als Nachricht `props` bei Start und
  bei jeder Änderung; das Laufzeit-Skript setzt sie als Eigenschaften am Element wie heute der
  Adapter.
- **Plugin-Seiten** bekommen `pluginAction(action, payload)` (nur das eigene Plugin, die Plattform
  setzt die Plugin-ID) und `t(key)`; Ergebnis wie heute über die Kern-API mit Rechteprüfung.
  Navigation innerhalb der Seite ist erlaubt; `navigate(path)` als Bitte an die Plattform nur zu
  Pfaden unter `/p/<plugin>/`.
- **Darstellung:** Die Plattform schickt die Design-Variablen (CSS Custom Properties des
  aktuellen Themas) und die Sprache als `theme`-Nachricht; das Laufzeit-Skript setzt sie auf
  `:root`. Bei Themenwechsel neu.
- **Höhe:** Plugin-Seiten melden ihre Höhe (`resize`), die Plattform setzt die Rahmenhöhe
  (gedeckelt auf 20 000 px). Widgets füllen ihre Kachel, die Größe bestimmt das Raster.
- Fehler im Rahmen (Element nicht definiert nach 10 s, Absturz) zeigen die vorhandene
  Fehlerkachel bzw. Fehlerseite.

### 10.4 Was das Laufzeit-Skript ist

`web/src/lib/sandbox/runtime.ts`, gebaut als eigenes Bundle, ausgeliefert unter dem Token-Pfad.
Es enthält keine Plattform-Logik außer der Brücke. Bestehende Widgets und Plugin-Seiten
funktionieren im Rahmen ohne Änderung, solange sie nur die dokumentierte Schnittstelle benutzen;
Widgets, die direkt `fetch('/api/v1/…')` rufen, funktionieren im Rahmen nicht mehr — das ist der
Zweck.

## 11. Werkzeug für Herausgeber

Neuer Befehl `smarthome market` (im Haupt-Binary, keine eigene Datei) **[Vorschlag]**:

- `smarthome market keygen` – gibt einen neuen privaten Schlüssel (eine Zeile,
  `smarthome-market-secret-v1:<base64>`) auf stdout und den öffentlichen auf stderr aus. Schreibt
  keine Datei.
- `smarthome market pack <dir> --type plugin|widget|template --out <file>` – packt und prüft mit
  denselben Regeln wie die Installation, gibt SHA-256 und Größe aus.
- `smarthome market index <packages.yaml> --out <dir>` – baut `index.json` aus einer YAML-Datei
  des Herausgebers (Paketbeschreibungen, Versionen, Artefakt-Adressen), lädt jedes Artefakt und
  Bild, berechnet Hash und Größe, erhöht `serial` gegenüber dem vorhandenen `index.json` im
  Ausgabeordner.
- `smarthome market sign <dir>` – signiert `index.json` mit dem Schlüssel aus
  `SMARTHOME_MARKET_KEY` (z. B. `op run -- smarthome market sign out/`). Verweigert, wenn die
  Variable fehlt.
- `smarthome market verify <url|dir> --key <public>` – prüft eine Quelle wie die Plattform.

Bewertungen einsammeln ist **nicht** Teil des Werkzeugs; `rating` steht in `packages.yaml` und
wird übernommen.

## 12. HTTP-API des Kerns

Alle unter `/api/v1/admin/market` (nur Admin, Audit für jede Änderung) **[Vorschlag]**:

- `GET /sources`, `POST /sources` (`name`, `url`, `public_key`; prüft sofort durch Abruf und legt
  nur bei gültigem Index an), `PATCH /sources/{id}` (`name`, `enabled`, `prerelease`, `public_key`),
  `DELETE /sources/{id}`, `POST /sources/{id}/refresh`, `POST /refresh` (alle).
- `GET /packages?type=&q=&sort=` – Pakete aller aktiven Quellen, zusammengeführt mit dem
  Installationsstand. Standard-Sortierung: **Name A–Z** (nach der Sprache des Benutzers), weitere:
  `rating` (absteigend, bei Gleichstand Anzahl, dann Name), `updated` (neueste Version zuerst).
  Inkompatible Pakete (`min_platform`, fehlendes Artefakt für die Plattform) erscheinen mit Grund.
- `GET /packages/{source}/{type}/{id}` – Details mit allen Versionen.
- `GET /media/{source}/{sha256}` – Symbol/Screenshot aus dem Cache (nur Hashes aus einem gültigen
  Index der Quelle; `Content-Type` aus dem Dateikopf, nicht aus der Adresse).
- `POST /installed` (`source`, `type`, `id`, `version`) → Auftrag; `POST /installed/{type}/{id}/update`
  (`version`, Standard: neueste kompatible), `POST /installed/{type}/{id}/rollback`,
  `DELETE /installed/{type}/{id}?purge=true|false`.
- Bestätigung vor der Plugin-Installation: `POST /installed` mit `"dry_run": true` lädt, prüft und
  entpackt in die Bereitstellung und liefert die Zusammenfassung des Manifests (Seiten, Widgets,
  Aktionen mit Stufe, MQTT-Bereiche, Laufzeit), ohne zu aktivieren. Die echte Installation
  verwendet die bereitgestellten Dateien, wenn der Hash passt. **[Vorschlag]**
- `GET /installed` – installierte Pakete mit verfügbarer Version; Standard-Sortierung: zuerst
  „Update verfügbar", dann Name.
- `GET /jobs/{id}` – Fortschritt (`download`, `verify`, `extract`, `activate`, `done`, `failed`),
  wie die Supervisor-Aufträge aus Teilprojekt 5.
- Vorlagen: `GET /api/v1/dashboards/templates` liefert zusätzlich installierte Vorlagen mit ihren
  Plätzen; `POST /api/v1/dashboards` nimmt `template` + `slots` (Zuordnung). Export:
  `GET /api/v1/dashboards/{id}/template`.
- Sandbox: `POST /api/v1/sandbox/tokens` (jeder angemeldete Benutzer), `GET /sandbox/<token>/…`.

Nur ein Installationsauftrag gleichzeitig; weitere werden abgelehnt („Es läuft schon eine
Installation"). WebSocket-Meldung `market_changed` ohne Inhalt nach jeder Änderung.

## 13. Wiederherstellung

Die Sicherung enthält nur die Datenbank (Teilprojekt 1). **[Vorschlag]** Nach einer
Wiederherstellung (oder beim Start) gleicht die Plattform `market_installed` mit der Platte ab:
Fehlt ein Paket, wird es aus seiner Quelle in der gespeicherten Version neu installiert; gibt es
diese Version nicht mehr, bleibt es `failed` mit dem Hinweis „Version nicht mehr in der Quelle –
bitte aktualisieren". Plugin-Daten (`<data>/plugins/<id>`) und App-Daten sind davon nicht
abgedeckt (wie heute).

## 14. Oberfläche

- **Navigation:** Verwaltung → „Marktplatz" (neue Seite `admin/market`), mit Zähler für
  verfügbare Updates.
- **Durchsuchen:** Filter nach Art (Alle, Plugins, Widgets, Vorlagen, Apps), Suche über Name,
  Kurzbeschreibung und Autor, Sortierung (Name A–Z als Standard, Bewertung, Zuletzt aktualisiert).
  Karten mit Symbol, Name, Kurzbeschreibung, Sterne + Anzahl, Quelle, Status-Plakette
  („Installiert", „Update", „Nicht kompatibel"). Status nie nur über Farbe.
- **Detail:** Beschreibung, Screenshots, Versionen mit Änderungen, Autor, Lizenz, Homepage,
  Quelle mit Schlüssel-ID, Abhängigkeiten (fehlende mit Link), Knopf Installieren /
  Aktualisieren / Zurück / Entfernen. Vor der Installation eines Plugins eine Bestätigung, was es
  mitbringt: Seiten, Widgets, Aktionen mit ihrer Stufe, MQTT-Bereiche, Netzwerkzugriff
  („Plugins haben Netzwerkzugriff"), Herkunft.
- **Installiert:** Liste mit Updates oben, „Alle aktualisieren" bewusst nicht (ein Klick pro
  Paket, weil kein Zurück vor der Sicherung aus Teilprojekt 8).
- **Quellen:** Liste (Standard-Sortierung: offizielle zuerst, dann Name), Hinzufügen mit Adresse
  und Schlüssel, Status des letzten Abrufs, Schalter aktiv/Vorabversionen. Hinweis zu Apps aus
  privaten Quellen (Schlüssel in `compose.yaml`).
- Widget-Verwaltung und Plugin-Verwaltung zeigen die Herkunft „Marktplatz (Quelle)".

## 15. Rahmenbedingungen

- Keine neuen Go- oder npm-Abhängigkeiten. Go 1.27, `CGO_ENABLED=0`.
- Alle sichtbaren Texte deutsch (mit englischer Übersetzung wie bisher).
- Tabellen und Listen mit ausdrücklicher Standard-Sortierung.
- Nichts an Collins Home Assistant ändern; keine Geheimnisse in Dateien.
- Compose-Änderungen auch in `deploy/install.sh` und `e2e/run.sh`.

## 16. Testen

- Go: Signatur (gültig, falscher Schlüssel, verändertes Byte, abgeschnittene Signatur), `serial`
  rückwärts, Index-Validierung, Archiv-Grenzen (Traversal, Link, Größe, Einträge) für tar.gz und
  zip, Launcher-Operationen auf Linux (Besitzer, Modi, Tausch, Ablehnung bei laufendem Plugin,
  Ablehnung bösartiger Bereitstellung), `Host.Rescan`, Quelle gehört dem Paket, ID-Kollisionen,
  Supervisor-Prüfung (fremder Schlüssel abgelehnt, Digest-Pflicht), Token-Bindung (andere
  Sitzung, andere Herkunft, nicht gebundene Kamera), Vorlage mit echter ID abgelehnt.
- Web: Brücke (unbekannte Op, zu groß, Rate, fremder Port), Laufzeit-Skript setzt Props und
  Thema, Zuordnungsschritt, Sortierungen.
- e2e (Docker): eine Test-Quelle (im Test erzeugter Schlüssel, kleiner Dateiserver in
  `cmd/fake-market`): Quelle hinzufügen, Widget installieren und im Rahmen auf einem Dashboard
  sehen und schalten, Plugin installieren, aktivieren, Seite im Rahmen öffnen und Aktion
  ausführen, Update und Zurück, Vorlage anwenden, manipulierter Index wird abgelehnt. Prüfen,
  dass Code im Rahmen `document.cookie` leer sieht und `fetch('/api/v1/me')` ohne Sitzung
  scheitert.

## 17. Abnahmekriterien

1. Eine Quelle mit gültiger Signatur erscheint; ein veränderter Index oder ein älterer `serial`
   wird abgelehnt und der alte Stand bleibt.
2. Plugin, Widget, Vorlage und App lassen sich aus einer Quelle installieren, aktualisieren,
   zurückdrehen (außer Vorlage) und entfernen.
3. Marktplatz-Plugins liegen root-eigen in `<data>/market/plugins/<id>` und laufen unter eigener
   UID; ein bösartiges Archiv wird von Kern und Launcher abgelehnt.
4. Fremde Widgets und Marktplatz-Plugin-Seiten laufen im Rahmen; sie sehen keine Cookies, können
   die API nicht mit Sitzung aufrufen und erreichen nur gebundene Fähigkeiten bzw. das eigene
   Plugin.
5. Der Supervisor installiert nur Marktplatz-Apps aus Indizes mit einem Schlüssel seiner
   Vertrauenswurzel und nur mit Digest.
6. Ein Update kommt nur aus der Quelle, aus der das Paket stammt.
7. Nach Wiederherstellung auf leerer Platte werden Marktplatz-Pakete neu installiert.
8. Mitgelieferte Plugins (Zigbee, Matter, Hue, Simulator, HA) funktionieren unverändert.

## 18. Dem Bauenden überlassen

- Genaue Form von `packages.yaml` des Werkzeugs.
- Darstellung der Sterne und Screenshots (Galerie oder Reihe).
- Ob der Abruf-Takt eine Einstellung wird (Standard 6 h).
- Genaue Liste der Design-Variablen, die an den Rahmen gehen.
- Namen der Go-Pakete unterhalb von `internal/market`.
