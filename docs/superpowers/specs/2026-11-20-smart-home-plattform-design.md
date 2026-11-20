# Smart-Home-Plattform – Gesamtarchitektur und Fundament

Stand: 2026-11-20 · Arbeitstitel: offen (Name wird später festgelegt)

Dieses Dokument beschreibt die Gesamtarchitektur einer eigenen Smart-Home-Plattform als Alternative
zu Home Assistant und das erste Teilprojekt („Fundament") im Detail. Die übrigen Teilprojekte
bekommen jeweils ein eigenes Design-Dokument, wenn sie an der Reihe sind.

Markierung: **[Collin]** = ausdrücklich so entschieden · **[Vorschlag]** = Entscheidung des
Entwicklers (Claude), korrigierbar.

---

## 1. Absicht und Warum

Collin betreibt Home Assistant (VM 100 auf Proxmox, 219 Geräte, 1879 Entitäten) und schätzt, alle
Geräte in einer Anwendung zu haben. Unzufrieden ist er mit **Darstellung** und **Rechtesystem**.
Konkreter Auslöser: Freunde oder Bekannte sollen z. B. die Wohnungstür öffnen können, aber keine
Kameras sehen. Home Assistant kann das nicht sauber abbilden.

Ziel ist eine eigene Plattform, die

- alle Geräte an einem Ort bündelt,
- ein durchgängiges Rechtesystem hat, das **nicht umgangen werden kann** (auch nicht über API,
  Automationen oder Plugins),
- von Nutzern erweitert werden kann (eigene Plugins, eigene Dashboards und Widgets),
- später veröffentlicht wird – installierbar für Erfahrene **und** Unerfahrene mit einem Befehl,
  ähnlich wie Home Assistant. **[Collin]**

Die Entwicklung übernimmt Claude. Bei der Technikwahl zählen **Performance und Erweiterbarkeit**,
nicht Collins persönliche Sprachkenntnisse. **[Collin]**

## 2. Ziele, Nicht-Ziele, Anti-Ziele

### Ziele (Gesamtprojekt)

- Rollen, vom Admin angelegt und Benutzern zugewiesen. **[Collin]**
- Rechte **pro Gerät**; was jemand tun darf, hängt nie am Dashboard. **[Collin]**
- Bei Bedarf Rechte auch auf **einzelne Funktionen** eines Geräts (z. B. Auto: Klima ja,
  Standort nein). **[Collin]**
- **Zigbee und Matter sind fest eingebaut** und werden je nach vorhandener Hardware aktiviert oder
  deaktiviert (z. B. Raspberry Pi ohne Zigbee-Stick: nur Matter). **[Collin]**
- Zigbee2MQTT ist **nahtloser** integriert als in Home Assistant: Koppeln, Einstellungen,
  Firmware, Netzwerkkarte in der eigenen Oberfläche. **[Collin]**
- **Marktplatz** für Community-Projekte. **[Collin]**
- **Dashboards:** Standard-Dashboards, die gelöscht werden können; Admins legen eigene an.
  Ein Dashboard hat Rechte, Titel, Icon und eine Option „in der Seitenleiste anzeigen". **[Collin]**
- **Admins legen alles an.** Benutzer steuern in der Regel nur oder schauen Zustände an, jeweils im
  Rahmen ihrer Freigaben. **[Collin]**
- **Gesundheit (Health):** zeigt, welche Geräte nicht reagieren, und den Zustand von System und
  Smart Home insgesamt. **[Collin]**
- **Apps:** externe Anwendungen (z. B. Uptime Kuma) lassen sich einbinden und verwalten. **[Collin]**
- **Erreichbarkeit entscheidet der Benutzer:** nur intern, über eigenen Reverse Proxy oder später
  über einen Fernzugriffsdienst von Collin. **[Collin]**
- Dashboards zusätzlich pro Rolle/Benutzer sperrbar (reines Ja/Nein für den Zugang). **[Collin]**
- Alle Geräte anbindbar. **[Collin]**
- Automationen, Kalender, Aufgaben, Benachrichtigungen. **[Collin]**
- Läuft auf einem Heimserver (z. B. Proxmox VE). **[Collin]**
- Bedienung über iPhone, iPad und Browser. **[Collin]**
- Parallelbetrieb zu Home Assistant, ohne dort etwas entfernen zu müssen. **[Collin]**
- Installation mit einem Befehl. **[Collin]**

### Nicht-Ziele

- Die **Darstellung** (Dashboard-Gestaltung, Look & Feel) wird in diesem Dokument nicht entschieden.
  Sie bekommt ein eigenes Brainstorming vor Teilprojekt 3. **[Collin]**
- Keine native iOS-App in den ersten Teilprojekten; die Web-App (PWA) reicht. **[Vorschlag]**
- Kein Cloud-Dienst, kein Konto bei einem Hersteller der Plattform. Alles lokal. **[Vorschlag]**
- Keine Sprachsteuerung, bis die Anwendung funktioniert: erst Alexa-Anbindung (Teilprojekt 9),
  danach eigene Sprachsteuerung (Teilprojekt 10). **[Collin]**
- Benutzer (Nicht-Admins) legen im Fundament nichts an – keine Dashboards, Gruppen, Tokens.
  Dashboards für Benutzer aus ihren freigegebenen Geräten sind ein mögliches späteres Thema.
  **[Collin]**
- Home-Assistant-Integrationen (Python) werden **nicht** wiederverwendet; sie sind zu eng mit dem
  HA-Kern verzahnt. Der Weg zu HA-Geräten ist das Durchreichen über die HA-API. **[Vorschlag]**

### Anti-Ziele (wäre ein Fehlschlag, selbst wenn es technisch läuft)

- Ein Rechtesystem, das nur die Anzeige filtert, während API, Automation oder Plugin das Gerät
  trotzdem steuern können.
- Eine Installation, die Docker-Kenntnisse, eine separate Datenbank oder einen Message-Broker
  voraussetzt.
- Ein Plugin, das den Kern zum Absturz bringen oder an fremde Geräte kommen kann.
- Eingriffe in Collins laufendes Home Assistant während der Entwicklung.

## 3. Rahmenbedingungen

- **Collins Geräte heute** (aus `homelab/services/home-assistant.md` im Gehirn-Repo):
  Zigbee2MQTT mit Sonoff-Stick (25 Geräte, über Mosquitto), Hue Bridge (8), Matter/Thread/HomeKit
  über Aqara Hub M3 (14, u. a. Türschloss Aqara U200 Lite, Kamera E1), dazu WLAN-Integrationen
  (FRITZ!Box, Dreame, Philips TV, Hue Sync Box, Spotify, Tuya-Kamera, Cupra, Proxmox, Pi-hole,
  Paperless).
- Home Assistant bleibt während der gesamten Entwicklung unverändert. Einzige Änderung dort: ein
  eigener HA-Benutzer mit eigenem Long-Lived-Token für die Brücke, damit der Zugang getrennt
  widerrufbar ist. **[Vorschlag]**
- Zielplattformen: Linux amd64 und arm64 (Proxmox-LXC/VM, Raspberry Pi 4/5, NAS mit Docker).
- iOS-Web-Push funktioniert nur für eine auf dem Homescreen installierte PWA **über HTTPS**. Das
  betrifft die Benachrichtigungen und muss in der Installation mitgedacht werden.
- **Die Plattform muss ab dem Fundament internetfest sein.** Weil jeder Benutzer sie per Reverse
  Proxy nach außen stellen kann und sich darüber Türen öffnen lassen, gibt es keinen „nur intern"-
  Modus mit schwächerer Sicherheit (siehe 7.4).
- Zigbee braucht einen Koordinator (USB-Stick oder Netzwerk-Koordinator), Matter braucht
  IPv6/mDNS im lokalen Netz (Docker: Host-Netzwerk), Thread zusätzlich einen Border Router.

## 4. Ansätze (Technikwahl)

| Ansatz | Stärken | Schwächen |
|---|---|---|
| **Go-Kern + Plugins als Prozesse (gewählt)** | wenig RAM (~30–60 MB), echte Parallelität, eine statische Binary für amd64/arm64, schnelle Kompilierung, großer Kreis möglicher Mitwirkender | kein fertiges Matter-SDK in Go (gelöst durch Plugin in TS mit matter.js) |
| Node/TypeScript (NestJS) | eine Sprache für alles, matter.js direkt nutzbar, npm-Plugins | mehr RAM (~150–300 MB), Single-Thread-Eventloop, In-Process-Plugins nicht abschottbar |
| PHP/Symfony | Collins stärkstes Terrain | für Dauerverbindungen ungeeignet ohne Zusatzbausteine (Worker, Mercure, Daemons), schwere Ein-Befehl-Installation, kaum Protokoll-Bibliotheken |
| Rust | noch weniger RAM, Datenrennen zur Kompilierzeit ausgeschlossen | lange Kompilierzeiten, async + geteilter Zustand umständlich, kleiner Kreis von Mitwirkenden; Leistungsvorteil in einer I/O-lastigen Anwendung kaum spürbar |

**Entscheidung: Go.** Collin hat nach Abwägung von Go gegen Rust Go gewählt. **[Collin]**
Begründung: Eine Smart-Home-Zentrale wartet fast nur auf Netzwerk und Geräte; beide Sprachen sind um
Größenordnungen schneller als nötig. Go bietet die bessere Balance aus Effizienz, Entwicklungstempo
und Zugänglichkeit für spätere Mitwirkende.

## 5. Gesamtarchitektur

```
                ┌──────────────────────────── Kern (Go, ein Prozess) ───────────────────────────┐
 Browser/PWA ◄──┤ HTTP-API + WebSocket ─► Authentifizierung ─► Autorisierung (Policy-Engine)    │
 (Svelte)       │                                                   │                           │
                │   Geräteregister + Zustandsspeicher ◄── Event-Bus (in-process) ──► Historie   │
                │        ▲                                   │                                  │
                │        │                       Automationen · Benachrichtigungen · Kalender   │
                │   Plugin-Host     MQTT-Broker (eingebettet)  (spätere Teilprojekte)           │
                └────────┼───────────────────────────────────────────────────┬──────────────────┘
                         │ gRPC über Unix-Socket, ein Prozess pro Plugin     │ lokale API
          ┌──────────────┼──────────────┬────────────────┬────────────┐  ┌──┴──────────────────┐
      Simulator     HA-Brücke     Zigbee (Z2M)      Matter (matter.js)  Hue  │ Supervisor (Apps)   │
                                  ── fest eingebaut ──                     │ verwaltet Container │
                                                                           └─────────────────────┘
```

### Komponenten

- **Kern (Go):** eine Binary. Enthält HTTP-API, WebSocket-Server, Authentifizierung, Policy-Engine,
  Geräteregister, Event-Bus, Historie, Plugin-Host; später Automations-Engine, Benachrichtigungen,
  Kalender, Aufgaben. **[Vorschlag]**
- **Datenbank: SQLite** (WAL-Modus), eingebettet, Datei im Datenverzeichnis. Kein Extra-Container.
  **[Vorschlag]**
- **Event-Bus:** in-process (Go-Channels). Kein externer Broker. **[Vorschlag]**
- **MQTT-Broker:** im Kern eingebettet (für Zigbee2MQTT und MQTT-Geräte), abschaltbar; alternativ
  ein vorhandener externer Broker (Collins Fall: Mosquitto in HA). **[Vorschlag]**
- **Fest eingebaute Funkstandards:** Zigbee (Zigbee2MQTT, im Image mitgeliefert und vom Kern
  verwaltet) und Matter (Controller auf Basis von matter.js) sind mitgelieferte Plugins, die immer
  vorhanden sind. Der Kern erkennt passende Hardware (USB-Koordinatoren, Netzwerk-Koordinatoren,
  Thread-Funkmodule) und schlägt die Aktivierung vor; der Admin kann jederzeit aktivieren oder
  deaktivieren. Alternativ „vorhandenes Zigbee2MQTT nutzen" (Collins Fall, parallel zu HA).
  **[Vorschlag]**
- **Supervisor (Apps):** eigener, kleiner Prozess mit Zugriff auf Docker, der Apps als Container
  installiert, startet, stoppt und aktualisiert. Der Kern selbst hat keinen Docker-Zugriff und
  spricht nur über eine eng begrenzte lokale API mit dem Supervisor – so wird der Kern nicht zum
  Root-Zugang auf den Host. Ohne Docker auf dem Host gibt es nur eingebundene, keine installierten
  Apps. **[Vorschlag]**
- **Apps einbinden:** Apps (installiert oder vorhanden, z. B. Uptime Kuma in eigenem LXC)
  erscheinen in der Oberfläche; ihre Weboberfläche wird über den Kern durchgeleitet (wie „Ingress"
  bei HA), geschützt durch die Anmeldung der Plattform. Zugriff pro App über das Rechtesystem
  (Benutzer/Rolle → darf öffnen ja/nein). **[Vorschlag]**
- **Marktplatz:** Plugins, Widgets, Dashboard-Vorlagen und Apps; mit Versionen, Updates und
  signierten Paketen. **[Vorschlag]**
- **Fernzugriffsdienst (Collin, später):** ausgehender Tunnel von der Plattform zu Collins Dienst,
  damit keine Portfreigabe nötig ist; Ende-zu-Ende-verschlüsselt. Eigenes Teilprojekt. **[Vorschlag]**
- **Plugins:** eigenständige Prozesse, vom Kern gestartet und überwacht, Kommunikation per gRPC über
  Unix-Socket (Muster wie HashiCorp go-plugin / Terraform-Provider). Absturz eines Plugins →
  Neustart mit Backoff, der Kern läuft weiter. **[Vorschlag]**
- **Frontend: Svelte** (SvelteKit, statischer SPA-Build, vom Kern ausgeliefert), als PWA
  installierbar. **[Vorschlag]**
- **Eigene Widgets:** Web Components. Eingebaute und fremde Widgets nutzen dieselbe Schnittstelle;
  Plugins können Widgets mitbringen. Details in Teilprojekt 3. **[Vorschlag]**
- **Automations-Skripte für Fortgeschrittene:** eingebettete, abgeschottete JavaScript-Laufzeit im
  Kern; Skripte dürfen nur Geräte anfassen, auf die der Besitzer der Automation Rechte hat. Details
  in Teilprojekt 4. **[Vorschlag]**

### Grundregel: Jeder Zugriff läuft durch die Policy-Engine

Es gibt genau **einen** Weg, ein Gerät zu lesen oder zu steuern: über das Geräteregister, das vor
jeder Operation die Policy-Engine fragt. Das gilt für HTTP-API, WebSocket, API-Tokens, Automationen
(im Namen ihres Besitzers) und Skripte. Plugins sehen ausschließlich die Geräte, die sie selbst
registriert haben. Das WebSocket filtert Zustandsereignisse pro Verbindung nach den Rechten des
angemeldeten Benutzers – ein Gast erfährt nicht einmal, dass eine Kamera existiert.

## 6. Teilprojekte und Reihenfolge

1. **Fundament** (dieses Dokument, Abschnitt 7): Benutzer, Rollen, Rechte, Sicherheitspaket,
   Gerätemodell inkl. Zusammenführen, Plugin-System inkl. Oberflächen-Erweiterungen,
   Simulator-Plugin, HA-Brücke, Gesundheit, Dashboards mit Standard-Dashboards, minimale
  Verwaltungsoberfläche, Installation.
2. **Zigbee und Matter eingebaut:** Zigbee2MQTT-Plugin (mitgeliefert oder vorhandenes nutzen) mit
   Koppeln, Umbenennen, Einstellungen, Firmware-Updates und Netzwerkkarte in der eigenen
   Oberfläche; eingebetteter MQTT-Broker; Hardware-Erkennung; Matter-Plugin (matter.js) mit
   Kopplung neuer Geräte und Übernahme vorhandener per Multi-Admin (kein Neukoppeln, nichts wird
   aus HA entfernt); TypeScript-Plugin-SDK; Hue-Plugin.
3. **Oberfläche und Dashboards:** Dashboard-Editor, Widget-Schnittstelle (Web Components),
   Darstellung, Kamera-Livestreams. Vorher eigenes Brainstorming zur Darstellung.
4. **Automationen und Benachrichtigungen:** Auslöser/Bedingung/Aktion, visueller Editor, Skripte,
   Web Push, optional Telegram. Umzug von HA-Automationen einzeln: eine HA-Automation wird erst
   abgeschaltet, wenn ihr Gegenstück läuft.
5. **Apps:** vorhandene Anwendungen einbinden (durchgeleitete Weboberfläche, Rechte pro App),
   Supervisor zum Installieren und Verwalten von Apps als Container.
6. **Marktplatz:** Plugins, Widgets, Dashboard-Vorlagen, Apps; Signaturen, Updates, Bewertungen.
7. **Kalender, Aufgaben und Energie:** CalDAV-Anbindung (auch iCloud), Termine als
   Automations-Auslöser, Aufgabenlisten pro Raum/Person mit Rechten (erster Anwendungsfall:
   Putzplan), Energieauswertung (Verbrauch, Erzeugung, Kosten); jeweils mit Standard-Dashboard.
8. **Fernzugriffsdienst und Veröffentlichung:** Tunnel-Dienst, Proxmox-Hilfsskript (LXC),
   erweiterte Plugin-Sandbox, Dokumentation, Update-Mechanismus.

9. **Alexa-Anbindung** **[Collin]**: Geräte der Plattform per Alexa steuern, im Rahmen eines
   eingeschränkten Tokens (siehe Abschnitt 9).
10. **Eigene Sprachsteuerung** **[Collin]**: schnelle, lokale, deutsche Befehlserkennung als
    Alexa-Ersatz.

Teilprojekte 9 und 10 kommen erst, wenn die Anwendung funktioniert. **[Collin]**

**Umzugsassistent von Home Assistant** **[Collin]**: zieht sich durch mehrere Teilprojekte –
im Fundament Räume, Namen, Zuordnungen und Gruppen; in Teilprojekt 2 die Übernahme von Zigbee/Matter
direkt; in Teilprojekt 4 Automationen (mit Prüfung und manueller Nacharbeit, nicht blind).

Reihenfolge **[Vorschlag]**; Begründung: Alles hängt an der Rechteprüfung und am Gerätemodell.
Zigbee/Matter kommen direkt danach, weil sie Collin wichtig sind und die Plugin-Architektur an
echten Geräten erproben. Jedes Teilprojekt ab 2 bekommt ein eigenes Design-Dokument.

## 7. Teilprojekt 1: Fundament

### 7.1 Umfang

Nach Abschluss kann Collin:

- die Plattform per Docker-Einzeiler auf Proxmox starten,
- sich als Admin anmelden, Benutzer und Rollen anlegen, Rechte vergeben,
- alle Geräte aus Home Assistant (über die Brücke) und simulierte Geräte sehen,
- Geräte gemäß den Rechten steuern – über eine einfache Geräteliste (keine gestalteten Dashboards),
- einem Gast Zugang geben, mit dem er z. B. das Türschloss öffnen, die Kamera aber nicht sehen kann,
- im Protokoll sehen, wer wann was gesteuert hat.

Dashboards gibt es im Fundament mit allen Eigenschaften und den automatisch erzeugten
Standard-Dashboards (siehe 7.13); der Editor für eigene Inhalte kommt in Teilprojekt 3.

### 7.2 Gerätemodell

- **Raum (Area):** Name, Sortierung. Ein Gerät gehört zu höchstens einem Raum.
- **Gerät (Device):** eigene, von der Plattform vergebene ID, Name, Raum, Hersteller/Modell.
  Ein Gerät ist ein **Ding aus Sicht des Benutzers**, nicht aus Sicht eines Plugins: Seine
  Fähigkeiten können aus **mehreren Plugins** stammen. Die Herkunft steht pro Fähigkeit in einer
  Zuordnung (`plugin_id` + plugin-interne ID). Rechte, Protokoll, Historie und Dashboard-Verweise
  hängen an Plattform-IDs, nicht an der Herkunft. Rechte werden **pro Gerät** vergeben, Ausnahmen
  pro Fähigkeit.
- **Zusammenführen statt Doppelungen** **[Collin]**: Beispiel: Die FRITZ!Box liefert für die
  Hue Bridge den Schalter „Internetzugang". Dieser Schalter wird eine Fähigkeit des Geräts
  „Hue Bridge", statt als zweites Gerät aufzutauchen.
  - Plugins melden zu jedem Gerät **Kennungen** (MAC-Adresse, Zigbee-IEEE-Adresse, Seriennummer,
    Matter-ID u. Ä.). Die HA-Brücke reicht dafür die `connections`/`identifiers` aus der
    HA-Geräteregistry durch.
  - **Automatisch:** Stimmt eine starke Kennung (MAC, IEEE, Seriennummer) überein, führt der Kern
    die Fähigkeiten zu einem Gerät zusammen. **[Vorschlag]**
  - **Vorschlag zur Bestätigung:** Bei schwachen Hinweisen (ähnlicher Name, gleiche IP) zeigt die
    Oberfläche einen Zusammenführungsvorschlag, den der Admin annimmt oder ablehnt. **[Vorschlag]**
  - **Manuell:** Der Admin kann jede Fähigkeit einem anderen Gerät zuweisen, Geräte zusammenführen
    und wieder trennen. Manuelle Entscheidungen haben Vorrang und werden nie automatisch
    überschrieben (auch abgelehnte Vorschläge kommen nicht wieder). **[Vorschlag]**
  - Entfernt ein Plugin ein Gerät, verschwinden nur dessen Fähigkeiten; das Gerät bleibt, solange
    es noch Fähigkeiten aus anderen Quellen hat.
  - Derselbe Mechanismus erlaubt den späteren Umzug eines Geräts von der HA-Brücke auf ein direktes
    Plugin (Teilprojekt 2), ohne Rechte und Historie zu verlieren.
- **Fähigkeit (Capability):** typisierte Funktion eines Geräts mit Zustand und Befehlen. Ein Gerät
  hat eine oder mehrere. Ein Doppelschalter = ein Gerät mit zwei `switch`-Fähigkeiten.
- **Kern-Fähigkeitstypen im Fundament:** `switch`, `light` (an/aus, Helligkeit, Farbtemperatur,
  Farbe), `lock` (verriegeln/entriegeln, Zustand), `cover`, `climate`, `fan`, `vacuum`,
  `alarm` (scharf/unscharf, Modi), `sensor` (numerisch mit Einheit), `binary_sensor` (mit
  Geräteklasse, z. B. Tür, Bewegung, Wasser), `number`, `select`, `camera`, `media_player`,
  `button` (auch für HA-Szenen und -Skripte), `generic` (Fallback: beliebige Attribute, nur lesen).
  **[Vorschlag]** – deckt die Geräte ab, die Collin heute in HA steuert.
- **Kamera im Fundament:** nur Standbilder, über den Kern geholt und nie direkt an den Client
  verlinkt; Rechteprüfung pro Abruf. Live-Streams folgen in Teilprojekt 3. **[Vorschlag]**
- **Darstellen als (manuell überschreibbar)** **[Collin]**: Neben dem technischen Typ, den das
  Plugin meldet, hat jede Fähigkeit eine **Darstellungsart**, die der Admin überschreiben kann.
  Beispiel: Ein Zwischenstecker (`switch`), an dem eine Lampe hängt, wird als Licht dargestellt –
  mit Lampen-Icon und im Standard-Dashboard „Beleuchtung". Ebenso z. B. ein `binary_sensor` von
  „Tür" auf „Fenster". Ohne Überschreibung gilt der Vorschlag des Plugins. **[Vorschlag zur
  Umsetzung]:**
  - Die Befehle bleiben die des technischen Typs (der Stecker kann an/aus, nicht dimmen); die
    Überschreibung ändert Icon, Bezeichnung, Einordnung in Standard-Dashboards und Gruppierung.
  - Auch auf Geräteebene einstellbar (Gerätekategorie, z. B. „Lampe", „Steckdose", „Heizung"),
    dann gilt sie für alle passenden Fähigkeiten des Geräts; die Fähigkeitsebene hat Vorrang.
  - Überschreibungen bleiben bei erneutem Import, Plugin-Wechsel und Zusammenführen erhalten.
- **Zustand einer Fähigkeit** **[Vorschlag, Lehre aus HA – siehe Abschnitt 9]**:
  - Verfügbarkeit ist ein eigenes Feld (`verfügbar` / `nicht verfügbar` / `unbekannt`), nie ein
    Wert des Zustands. „Nicht verfügbar" ist also nie gleich „aus".
  - **Gewünscht vs. bestätigt:** Nach einem Befehl hält der Kern den gewünschten Zustand getrennt
    vom vom Gerät bestätigten. Die Oberfläche zeigt „wird geschaltet…", bis die Bestätigung kommt;
    kommt sie nicht, wird es ein Gesundheitsproblem (7.12). Geräte, die keine Rückmeldung liefern
    (z. B. Thermostat ohne Ventilstatus), sind als solche markiert.
- **Gruppen** **[Collin]**: Fähigkeiten lassen sich zu Gruppen zusammenfügen, um sie gemeinsam
  zu schalten (z. B. „Wohnzimmer Deckenlichter"). **[Vorschlag zur Umsetzung]:**
  - Eine Gruppe verhält sich wie ein Gerät mit einer Fähigkeit: eigener Name, Icon, Raum,
    Darstellungsart; erscheint in Dashboards und Standard-Dashboards wie ein Gerät.
  - Mitglieder können unterschiedliche technische Typen haben (Lampen und als Licht dargestellte
    Stecker). Angeboten werden die gemeinsamen Befehle (an/aus); Befehle, die nur ein Teil kann
    (Helligkeit), gehen an die Mitglieder, die sie unterstützen.
  - Zustand: „an", wenn mindestens ein Mitglied an ist; die Anzeige zeigt zusätzlich „3 von 5 an".
  - Gruppen dürfen Gruppen enthalten (ohne Zyklen).
  - **Rechte:** Eine Gruppe ist sichtbar, wenn man mindestens ein Mitglied sehen darf. Ein
    Gruppenbefehl wird pro Mitglied geprüft und nur an Mitglieder ausgeführt, die der Benutzer
    steuern darf; übersprungene Mitglieder werden gemeldet. Eine Gruppe ist also nie ein Weg an
    der Rechteprüfung vorbei.
  - Gruppen anlegen und ändern: nur Admins. **[Collin]**
  - Leuchtengruppen aus HA kommen über die Brücke zunächst als normales Gerät; sie lassen sich
    durch eine eigene Gruppe ersetzen.
- **Namen sind nur Anzeige.** Alle Verweise (Rechte, Dashboards, später Automationen, Sprachassistent)
  zeigen auf IDs. Umbenennen bricht nichts und erfordert keinen Neustart. **[Vorschlag]**
- Jede Fähigkeit ist mit **sicherheitsrelevant ja/nein** markiert (Standard: `lock`, `camera`,
  Alarmanlage = ja). Steuert das, ob Aktionen ins Protokoll müssen (siehe 7.5).
- **Ein Schloss ist ein Schloss** **[Collin]**: Bei `lock`, `alarm` und `camera` lässt sich
  nichts an der Sicherheitseinstufung ändern – weder durch ein Plugin noch durch einen Admin.
  „Sicherheitsrelevant" ist dort immer an, die Darstellungsart kann nicht auf etwas
  Nicht-Sicherheitsrelevantes umgestellt werden. Der technische Typ einer Fähigkeit ist
  unveränderlich: Meldet ein Plugin für dieselbe Fähigkeit plötzlich einen anderen Typ, wird die
  alte Fähigkeit entfernt und eine neue angelegt (ohne die Fähigkeitsfreigaben der alten).
- **Zusammenführen im Zweifel restriktiv** **[Vorschlag]**: Lässt sich beim Zusammenführen die
  bisherige Rechtelage nicht exakt nachbilden, bekommt niemand mehr Rechte als vorher; wer
  dadurch weniger darf, wird dem Admin angezeigt und protokolliert. Rollenrechte werden nie in
  persönliche Freigaben umgewandelt (sonst bliebe ein Recht nach Entzug der Rolle bestehen).

### 7.3 Rechtemodell

**Subjekte:** Benutzer und Rollen. Ein Benutzer kann mehrere Rollen haben. Rollen legt der Admin an
und weist sie zu. **[Collin]** Vordefinierte Rolle `Admin` (alles, inkl. Verwaltung); weitere
Rollen sind frei. **[Vorschlag]**

**Stufen pro Gerät:** `keine` < `sehen` < `steuern`. **[Vorschlag]** (Sehen und Steuern getrennt,
damit z. B. ein Gast den Türstatus sieht, ohne öffnen zu dürfen.)

**Ziele einer Freigabe:** `alle Geräte`, `Raum`, `Gerät`, `Fähigkeit`. Raumfreigaben sind eine
Abkürzung; Freigaben auf eine einzelne Fähigkeit sind Ausnahmen für Geräte mit gemischten
Funktionen (Auto: Klima ja, Standort nein). **[Collin]** Die Prüfung erfolgt immer pro Fähigkeit.

**Freigabe (Grant):** Subjekt × Ziel × Stufe, optional mit Gültigkeitszeitraum (`gültig_ab`,
`gültig_bis`) – z. B. „Blumengießen im Urlaub". **[Vorschlag]**

**Auflösung für Benutzer U und Fähigkeit F von Gerät G** (deterministisch, vollständig zu testen):

1. Nur Freigaben berücksichtigen, die jetzt gültig sind und U direkt oder einer Rolle von U gelten.
2. Spezifischstes Ziel gewinnt: `Fähigkeit F` vor `Gerät G` vor `Raum (von G)` vor `alle Geräte`.
3. Auf derselben Spezifität: direkte Benutzerfreigabe vor Rollenfreigabe.
4. Mehrere Rollenfreigaben auf derselben Spezifität: die höchste Stufe gewinnt.
5. Keine passende Freigabe → `keine` (alles ist verboten, was nicht erlaubt ist).

Damit funktioniert „Wohnzimmer: steuern, aber Wohnzimmer-Kamera: keine" über eine Gerätefreigabe
mit Stufe `keine`. Admins sind von der Auflösung ausgenommen und dürfen alles.

Ein Gerät gilt für einen Benutzer als sichtbar, wenn er mindestens eine Fähigkeit davon `sehen`
darf; er sieht dann nur diese Fähigkeiten.

**Apps:** eigene Zugriffsliste wie Dashboards (Benutzer/Rolle → darf öffnen ja/nein, Standard nein).
Ab Teilprojekt 5; das Datenmodell der Zugriffslisten wird im Fundament so allgemein gebaut, dass
Dashboards und Apps dieselbe Mechanik nutzen. **[Vorschlag]**

**Dashboards:** eigene Zugriffsliste (Benutzer/Rolle → darf öffnen ja/nein, Standard nein).
Darf ein Benutzer ein Dashboard öffnen, sieht er darauf nur Widgets zu Geräten, die er mindestens
`sehen` darf; bei `sehen` ist das Widget schreibgeschützt; bei `keine` wird es ausgeblendet.

**Verwaltungsrechte:** Admins legen alles an – Benutzer, Rollen, Freigaben, Räume, Gruppen,
Dashboards, Plugins, Tokens. **[Collin]** Benutzer steuern oder sehen Geräte im Rahmen ihrer
Freigaben; ändern können sie nur ihre persönlichen Einstellungen (Passwort, zweiter Faktor,
Sprache, Navigation und Start-Dashboard pro Endgerät). Feinere Verwaltungsrechte und von Benutzern
erstellte Dashboards sind ein späteres Thema. **[Collin]**

### 7.4 Authentifizierung

- Lokale Konten, Passwort-Hash mit Argon2id, Sitzung als HttpOnly-Cookie (SameSite=Lax).
  **[Vorschlag]**
- Login-Drosselung gegen Durchprobieren.
- **Einladungslinks:** Admin erzeugt einen Link mit vorab gewählten Rollen und Ablaufdatum; der Gast
  legt damit sein Konto an. Erleichtert das Freunde-Szenario. **[Vorschlag]**
- **API-Tokens** (für Skripte, Alexa, Prometheus, Agenten), vom Admin für einen Benutzer oder ein
  Dienstkonto angelegt, einzeln widerrufbar.
  Ein Token hat höchstens die Rechte seines Benutzers und kann weiter **eingeschränkt** werden:
  nur lesen, nur bestimmte Geräte/Fähigkeiten/Räume, Ablaufdatum. Lehre aus HA, wo jeder Token
  volle Admin-Rechte hat. **[Vorschlag]**
- Erster Start: Einrichtungsassistent legt den ersten Admin an.

**Sicherheitspaket (im Fundament, weil die Plattform internetfest sein muss):** **[Vorschlag]**
- Zwei-Faktor-Anmeldung per TOTP; für Admins Pflicht, für andere Rollen vom Admin erzwingbar.
- Kontosperre auf Zeit nach wiederholten Fehlversuchen, zusätzlich zur Drosselung pro IP.
- CSRF-Schutz und Origin-Prüfung für HTTP und WebSocket.
- Einstellung „vertrauenswürdige Reverse Proxys", damit Client-IPs hinter Zoraxy & Co. stimmen.
- Optionale **Bestätigung für sicherheitsrelevante Aktionen** pro Gerät (z. B. Aufschließen erst
  nach erneuter PIN-Eingabe).
- Sitzungen einsehbar und widerrufbar (eigene und, für Admins, alle).
- Passkeys: späteres Thema, Datenmodell soll es nicht verbauen.

### 7.5 Protokoll

- Jeder **Steuerbefehl** wird gespeichert: Zeit, Benutzer (oder Automation/Token), Gerät,
  Fähigkeit, Befehl, Ergebnis. **[Vorschlag]**
- Verwaltungsänderungen (Rechte, Rollen, Benutzer) ebenfalls.
- Einsehbar für Admins, filterbar nach Gerät/Benutzer, Standardsortierung: neueste zuerst.
- Aufbewahrung konfigurierbar, Standard 365 Tage für sicherheitsrelevante Fähigkeiten,
  90 Tage für den Rest. **[Vorschlag]**

### 7.6 Plugin-System

- **Form:** ein Plugin ist ein Verzeichnis mit `plugin.yaml` (ID, Name, Version, Autor, ausführbare
  Datei je Plattform, Konfigurationsschema als JSON Schema) und der ausführbaren Datei.
- **Lebenszyklus:** Kern startet das Plugin, übergibt die Konfiguration, Plugin meldet Bereitschaft.
  Health-Check über gRPC; Absturz → Neustart mit exponentiellem Backoff; Status in der Oberfläche
  sichtbar.
- **Schnittstelle (gRPC, protobuf):**
  - Plugin → Kern: Geräte registrieren/aktualisieren/entfernen, Zustandsänderungen melden,
    Log-Ausgaben.
  - Kern → Plugin: Befehl an eine Fähigkeit ausführen, Konfiguration ändern, beenden.
  - Ein Plugin kann **keine** Geräte anderer Plugins lesen oder steuern. (Eine spätere
    Automations-Schnittstelle für Plugins wäre eine bewusste Erweiterung mit eigenem Rechtekonzept.)
- **Abschottung (ab dem Fundament):** Plugins gelten als **nicht vertrauenswürdig**, weil später
  Community-Plugins dazukommen. Jedes Plugin läuft unter einem eigenen Systembenutzer mit eigenem
  Datenverzeichnis. Es kann weder die Datenbank, den Schlüssel für gespeicherte Geheimnisse noch die
  Konfiguration oder Daten anderer Plugins lesen; es bekommt beim Start nur seine eigene
  Konfiguration. Netzwerkzugriff bleibt erlaubt (Geräteprotokolle brauchen ihn). Weitergehende
  Sandbox (seccomp/landlock, Netzwerkregeln pro Plugin) folgt in Teilprojekt 8. **[Vorschlag]**
- **Konfiguration:** Die Oberfläche erzeugt das Formular aus dem JSON Schema; Felder mit
  `format: password` werden verschlüsselt gespeichert und nie wieder an den Browser geschickt.
- **Oberflächen-Erweiterungen:** Ein Plugin kann eigene Seiten (z. B. Zigbee-Netzwerkkarte,
  Kopplungsassistent) und Widgets mitbringen, als Web Components. Der Kern liefert diese Dateien
  aus und bindet sie in Navigation bzw. Geräteansicht ein. Eine Plugin-Seite spricht nicht direkt
  mit dem Plugin, sondern über eine Kern-API, die die Anfrage nach Rechteprüfung an das Plugin
  weiterreicht (Plugin-Aktionen sind im Manifest deklariert, mit nötiger Stufe, Standard: nur
  Admin). Im Fundament wird der Mechanismus gebaut und mit dem Simulator erprobt. **[Vorschlag]**
- **SDKs:** Go-SDK im Fundament (für Simulator und HA-Brücke). TypeScript-SDK mit dem
  Matter-Plugin (Teilprojekt 2). **[Vorschlag]**
- **Installation von Plugins:** Im Fundament nur mitgelieferte Plugins plus manuell ins
  Plugin-Verzeichnis gelegte. Online-Installation über den Marktplatz in Teilprojekt 6.

### 7.7 Mitgelieferte Plugins im Fundament

**Simulator**
- Stellt konfigurierbare Fake-Geräte bereit (mindestens: Lampe, Doppelschalter, Türschloss, Kamera
  mit Standbild, Temperatursensor, Türkontakt, Thermostat).
- Reagiert auf Befehle mit plausiblen Zustandsänderungen und kann Ereignisse zufällig oder per
  Befehl auslösen.
- Grundlage für automatische Tests und für Entwicklung ohne echte Hardware.

**Home-Assistant-Brücke**
- Verbindet sich per WebSocket-API mit HA (URL + Token aus der Plugin-Konfiguration).
- Liest Geräte-, Entitäts- und Area-Registry und abonniert Zustandsänderungen.
- **Abbildung:** HA-Gerät → Gerät; HA-Entitäten des Geräts → Fähigkeiten (Zuordnung über HA-Domain:
  `light`, `switch`, `lock`, `cover`, `climate`, `sensor`, `binary_sensor`, `camera`,
  `media_player`, `button`; alles andere → `generic`). Entitäten ohne Gerät → je ein eigenes Gerät.
  Deaktivierte HA-Entitäten werden nicht übernommen.
- **Räume:** HA-Areas werden beim ersten Import als Raumvorschlag übernommen; danach gehört die
  Raumzuordnung der Plattform und wird nicht mehr von HA überschrieben.
- **Modus „nur lesen"** (Standard beim ersten Einrichten): Befehle werden abgelehnt. Umschaltbar auf
  „steuern".
- Verbindungsabbruch → Geräte als „nicht verfügbar" markieren, automatisch neu verbinden.
- Muss mit Collins Größenordnung (≈220 Geräte, ≈1900 Entitäten) flüssig funktionieren.

### 7.8 Oberfläche im Fundament

Funktional, nicht gestaltet (Darstellung folgt in Teilprojekt 3):

- Anmeldung, Einrichtungsassistent, Einladung annehmen.
- Zusammenführung (nur Admin): offene Vorschläge annehmen/ablehnen, Fähigkeit einem anderen Gerät
  zuweisen, Geräte zusammenführen und trennen.
- Geräteliste, gruppiert nach Raum, mit Steuerelementen je Fähigkeit; Sortierung: Räume nach
  Raum-Sortierung, Geräte alphabetisch, Suche und Filter.
- Verwaltung (nur Admin): Benutzer, Rollen, Freigaben (inkl. „was darf Benutzer X?"-Ansicht, die die
  aufgelösten Rechte pro Gerät zeigt), Räume, Dashboards (Zugriff), Plugins (Status, Konfiguration),
  Einladungen, Protokoll.
- Alle Tabellen haben eine explizite Standardsortierung und, wo sinnvoll, sortierbare Spalten.
- Echtzeit-Aktualisierung über WebSocket.
- PWA-Manifest, damit die App auf iPhone/iPad auf den Homescreen kann.

### 7.9 Installation und Betrieb

- Ein Docker-Image (amd64 + arm64), Kern + Frontend + mitgelieferte Plugins, ein Volume `/data`
  (SQLite, Plugin-Daten, Konfiguration). Kern und jedes Plugin laufen unter eigenen
  Nicht-root-Benutzern; ein minimaler Start-Prozess richtet die Benutzer ein und gibt danach alle
  Rechte ab (Umsetzung dem Entwickler überlassen). Im Binary-Modus gilt dasselbe Prinzip.
- Einzeiler `curl -fsSL <url>/install.sh | sh`: prüft/installiert Docker, legt Compose-Datei und
  Datenverzeichnis an, startet, gibt die URL aus. Das Skript ist lesbar und auch manuell ausführbar.
- Zusätzlich: Binary ohne Docker lauffähig (für das spätere Proxmox-LXC-Skript).
- Erreichbarkeit wählt der Benutzer: nur intern, eigener Reverse Proxy (bei Collin: Zoraxy) oder
  später Collins Fernzugriffsdienst. **[Collin]** HTTPS im Fundament über den Reverse Proxy;
  eingebautes HTTPS (z. B. für iOS-Push ohne Proxy) folgt mit den Benachrichtigungen.
- Docker-Compose des Installers: Host-Netzwerk (für Matter/mDNS) und Durchreichen erkannter
  Zigbee-Sticks (`/dev/serial/by-id/…`) – vorbereitet im Fundament, genutzt ab Teilprojekt 2.
- Datensicherung: alles liegt in `/data`; konsistentes SQLite-Backup per eingebautem Befehl.

### 7.10 Testen

- Policy-Engine: tabellengetriebene Tests, die jede Regel aus 7.3 einzeln und in Kombination abdecken
  (inkl. Zeitfenster, mehrere Rollen, Gerät-vor-Raum, Benutzer-vor-Rolle).
- Integrationstests: Kern + Simulator-Plugin über die echte gRPC-Schnittstelle; Nachweis, dass ein
  Benutzer ohne Recht ein Gerät weder per HTTP noch per WebSocket noch per Token sieht oder steuert.
- HA-Brücke: Tests gegen aufgezeichnete HA-WebSocket-Nachrichten; ein manueller Test gegen Collins HA
  im Modus „nur lesen".
- Frontend: Komponententests; End-to-End-Tests für Anmeldung, Freigabe vergeben, Gast-Szenario.

### 7.11 Abnahmekriterien

- Gast-Szenario funktioniert: Rolle „Gast" mit `steuern` auf das Türschloss und ohne Recht auf
  Kameras; Gast kann aufschließen, sieht keine Kamera – weder in der Liste noch über API/WebSocket;
  die Aktion steht im Protokoll.
- Keine Doppelungen: Die FRITZ!-Internetzugang-Schalter aus HA landen automatisch (per MAC) als
  Fähigkeit beim jeweiligen echten Gerät; ein manuell umgehängter Schalter bleibt auch nach
  Neustart und erneutem Import dort.
- Gruppe funktioniert: Eine Lichtgruppe aus zwei Lampen und einem als Licht dargestellten Stecker
  schaltet gemeinsam; ein Benutzer, der nur zwei der drei steuern darf, schaltet nur diese zwei
  und bekommt einen Hinweis.
- Funktions-Ausnahme funktioniert: Benutzer darf ein Gerät steuern, eine einzelne Fähigkeit davon
  aber nicht sehen; sie fehlt in Liste, API und WebSocket.
- Admin-Anmeldung verlangt den zweiten Faktor; hinter Zoraxy werden echte Client-IPs protokolliert.
- Ein Plugin bringt eine eigene Seite mit, die in der Oberfläche erscheint und nur für berechtigte
  Benutzer erreichbar ist (erprobt mit dem Simulator).
- Alle HA-Geräte erscheinen über die Brücke, Zustände aktualisieren sich live, an Collins HA wurde
  nichts verändert (außer dem eigenen Benutzer/Token).
- Absturz eines Plugins beeinträchtigt den Kern nicht; Plugin startet neu.
- Frische Installation per Einzeiler auf einer leeren Debian-VM funktioniert.

### 7.12 Gesundheit (Health)

Eine Seite „Gesundheit" mit Gesamtzustand (gut / Warnungen / Probleme) und drei Bereichen.
Collin nutzt in HA heute einen selbstgebauten Zombie-Filter (HAGHS); das hier ersetzt ihn.

**Geräte** **[Vorschlag]**
- **Nicht verfügbar:** Plugin meldet das Gerät als nicht erreichbar.
- **Reagiert nicht:** Ein Befehl wurde gesendet, aber der neue Zustand kam nicht innerhalb einer
  Frist an. Zählt pro Gerät mit (Fehlerquote der letzten Tage).
- **Verstummt:** Ein Gerät, das sonst regelmäßig meldet (Sensoren), hat sich länger nicht gemeldet.
  Im Fundament mit festen Standardfristen je Fähigkeitstyp, pro Gerät einstellbar; aus dem
  Verlauf gelernte Fristen später.
- **Batterie schwach** und, wo das Plugin es liefert, **schwaches Funksignal**.
- **Erwartet offline:** Pro Gerät markierbar (z. B. Fernseher aus = nicht erreichbar ist normal);
  solche Geräte erzeugen keine Warnung. Alternativ Zeitfenster („nachts aus ist normal").
- Sortierung: schwerste Probleme zuerst, dann nach Dauer; filterbar nach Raum, Plugin, Art.

**Plattform** **[Vorschlag]**
- Status jedes Plugins (läuft, startet neu, abgestürzt, Neustarts in 24 h, letzte Fehlermeldung).
- Verbindungen: HA-Brücke, MQTT-Broker, später Zigbee-Koordinator und Matter.
- Ressourcen: CPU, RAM, freier Speicher im Datenverzeichnis, Datenbankgröße.
- Alter der letzten Datensicherung, verfügbare Updates (sobald es sie gibt).
- Sicherheits-Hinweise: Admin ohne zweiten Faktor, Zugriff von außen ohne HTTPS erkannt,
  viele fehlgeschlagene Anmeldungen.

**Smart Home gesamt** **[Vorschlag]**
- Kennzahlen: Anteil erreichbarer Geräte, Geräte mit Problemen je Raum und je Plugin,
  Verlauf über die letzten 30 Tage.

**Rechte:** Admins sehen alles. Andere Benutzer sehen nur den Zustand der Geräte, die sie sehen
dürfen, und keine Plattform- oder Sicherheitsinformationen. **[Vorschlag]**

**Schnittstellen:** Gesundheitsereignisse laufen über den Event-Bus, damit Automationen und
Benachrichtigungen (Teilprojekt 4) darauf reagieren können („Wassersensor seit 6 h verstummt" →
Nachricht). Zusätzlich ein Prometheus-Endpunkt `/metrics` (geschützt per Token) – Collin betreibt
bereits Prometheus und Grafana. **[Vorschlag]**

**Später:** gelernte Meldeintervalle, Zigbee-Netzanalyse (Teilprojekt 2, zusammen mit der
Netzwerkkarte), Gesundheits-Widget fürs Dashboard (Teilprojekt 3).

**Abnahme:** Ein simuliertes Gerät, das nicht mehr antwortet, erscheint innerhalb der Frist als
Problem; ein als „erwartet offline" markiertes nicht; ein abgestürztes Plugin erscheint mit
Fehlermeldung; ein Gast sieht keine Plattformdaten.

### 7.13 Dashboards

**Eigenschaften eines Dashboards** **[Collin]**
- Rechte (der Rahmen: wer darf es öffnen; siehe 7.3)
- Titel
- Icon
- „In der Seitenleiste anzeigen" (ja/nein)
- Icon für die Navigationsleiste – eigenes Icon, das in der Navigationsleiste angezeigt wird;
  ohne eigenes Icon gilt das allgemeine Icon. **[Collin]** Auf dem Handy ist die Navigationsleiste
  die Leiste am unteren Rand (Platz für ca. 5 Einträge), auf Tablet/Desktop die Seitenleiste.
  **[Vorschlag]**

Ergänzend **[Vorschlag]**: Pfad für die Adresse (`/d/wohnzimmer`, aus dem Titel vorgeschlagen,
eindeutig), Position in der Seitenleiste.

**Standard-Dashboards** **[Collin]**
- Die Standard-Dashboards sind: **Beleuchtung, Energie, Todo-Liste, Kalender, Medien, Sicherheit,
  Raumklima, Wartung/Health.** **[Collin]**
- Sie können gelöscht werden, werden aber beim Anlegen eines neuen Dashboards immer wieder als
  Vorlage vorgeschlagen. **[Collin]**
- Sie werden **automatisch aus den Geräten erzeugt** und passen sich an (neue Lampe → erscheint
  in „Beleuchtung"); jeder sieht darin nur, was er sehen darf. Zuordnung über die Fähigkeitstypen
  **[Vorschlag]**:
  - Die Zuordnung richtet sich nach der **Darstellungsart** (7.2), nicht nach dem technischen Typ –
    ein als Licht dargestellter Stecker erscheint also in „Beleuchtung".
  - Beleuchtung: `light` und alles, was als Licht dargestellt wird; gruppiert nach Raum
  - Medien: `media_player`
  - Sicherheit: `lock`, `alarm`, `camera`, Tür-/Fenster-/Bewegungs-/Wasser-`binary_sensor`
  - Raumklima: `climate`, `fan`, Temperatur-/Feuchte-/Luftqualitäts-`sensor`; nach Raum
  - Wartung/Health: die Gesundheitsseite aus 7.12
  - Energie, Todo-Liste, Kalender: brauchen die jeweiligen Funktionen und kommen mit ihnen
    (Teilprojekt 7); bis dahin werden sie nicht angelegt.
- Im Fundament angelegt: Beleuchtung, Medien, Sicherheit, Raumklima, Wartung/Health.
- Zusätzlich eine Geräteliste aller sichtbaren Geräte nach Raum (die Ansicht aus 7.8) als feste
  Seite, kein löschbares Dashboard – damit jedes Gerät auch ohne Dashboard erreichbar ist.
  **[Vorschlag]**
- Ab Teilprojekt 3: „In eigenes Dashboard umwandeln" – danach ist es frei bearbeitbar und wird
  nicht mehr automatisch erzeugt.

**Eigene Dashboards** **[Collin]**
- Admins legen eigene Dashboards an, ändern und löschen sie und vergeben den Zugriff an Benutzer
  oder Rollen. Benutzer sehen Dashboards, die ihnen freigegeben sind – darauf nur, was ihre
  Gerätefreigaben erlauben.
- Später möglich: Benutzer erstellen Dashboards aus ihren freigegebenen Geräten (eigenes Thema).

**Seitenleiste** **[Vorschlag]**
- Die Option „in der Seitenleiste anzeigen" ist die Vorgabe für alle. Jeder Benutzer kann für sich
  Dashboards ein- oder ausblenden und die Reihenfolge per Ziehen ändern.
- Standardreihenfolge: Standard-Dashboards in der Reihenfolge der Liste oben, danach eigene
  alphabetisch.
- Dashboards ohne Seitenleisten-Eintrag sind über eine Dashboard-Übersicht und ihren Pfad
  erreichbar – sofern die Rechte es erlauben.

**Begriff:** „Endgerät" = das Gerät, auf dem jemand die Plattform bedient (iPhone, iPad,
Browser). „Gerät" bleibt das Smart-Home-Gerät.

**Layouts pro Endgeräte-Typ** **[Collin]**
- Ein Dashboard kann je Endgeräte-Typ – **Handy, Tablet, Desktop** – ein eigenes Layout haben:
  andere Reihenfolge, andere Widgets, andere Inhalte. **[Collin]**
- Gibt es für einen Typ kein eigenes Layout, wird das nächstgrößere genutzt und automatisch
  umgebrochen (Handy → Tablet → Desktop). Man muss also nur anlegen, was wirklich abweichen soll.
  **[Vorschlag]**
- Der Typ wird automatisch an der Bildschirmbreite erkannt; pro Endgerät lässt er sich fest
  einstellen (z. B. ein Wand-iPad, das immer „Tablet" zeigt). **[Vorschlag]**
- Die Standard-Dashboards bringen sinnvolle Layouts für alle drei Typen mit. Bearbeiten der
  Layouts kommt mit dem Editor in Teilprojekt 3; das Datenmodell (Layouts je Typ) entsteht im
  Fundament. **[Vorschlag]**

**Einstellungen pro Endgerät** **[Collin: wenn möglich]**
- In den Benutzereinstellungen lassen sich **pro Endgerät** eine eigene Navigation (sichtbare
  Dashboards und Reihenfolge in der Seitenleiste) und ein eigenes **Start-Dashboard** festlegen.
  **[Collin]**
- Jedes Endgerät meldet sich beim ersten Anmelden mit einer zufälligen, gespeicherten Kennung an
  und erscheint in den Benutzereinstellungen unter einem Namen, den der Benutzer vergeben kann
  („Collins iPhone", „iPad Küche"). Auf iOS gilt die Homescreen-App als eigenes Endgerät, getrennt
  von Safari. **[Vorschlag]**
- Auflösung, von speziell zu allgemein: Einstellung des Endgeräts → Einstellung des Benutzers →
  Vorgabe des Dashboards. Nicht gesetzte Werte erben also. **[Vorschlag]**
- Einstellungen eines Endgeräts lassen sich auf ein anderes kopieren (neues iPhone). Wird die
  Kennung gelöscht (Browserdaten gelöscht), kann man das neue Endgerät einem bekannten zuordnen.
  **[Vorschlag]**
- Dieselbe Liste dient zur Sitzungsverwaltung aus 7.4: Endgerät abmelden oder sperren.
  **[Vorschlag]**

### 7.14 Betriebsgrundsätze (Lehren aus HA, gelten im Fundament)

**[Vorschlag]** – Herleitung in Abschnitt 9.

- **Eine Wahrheit, eine API:** Die Oberfläche nutzt ausschließlich die öffentliche API; alles, was
  die Oberfläche kann, kann auch die API. Keine Funktionen, die nur über Dateien, SSH oder einen
  zweiten Protokollweg erreichbar sind.
- **Export/Import:** Die gesamte Konfiguration (Räume, Geräte-Zuordnungen, Namen, Darstellungsarten,
  Rollen, Freigaben, Dashboards, Plugin-Konfiguration ohne Geheimnisse) lässt sich als lesbare
  Dateien exportieren und wieder einspielen – geeignet für Git. Geheimnisse liegen ausschließlich
  verschlüsselt an einer Stelle und werden nie exportiert.
- **Kein Neustart für Konfigurationsänderungen.** Jede Änderung wirkt sofort.
- **Schneller, unabhängiger Start:** Der Kern ist in Sekunden bedienbar; Plugins starten parallel,
  ihre Geräte stehen bis zur Bereitschaft auf „unbekannt". Ein langsames Plugin hält nichts auf.
- **Historie bremst nie das Schalten:** Schreiben asynchron und gebündelt; Aufbewahrung je
  Fähigkeitstyp einstellbar; reine Rauschwerte (z. B. Spannung, Funk-Rohdaten) standardmäßig nicht
  oder nur verdichtet gespeichert.
- **Echtzeit gezielt:** Clients abonnieren nur die Geräte, die sie gerade anzeigen, statt bei jeder
  Änderung den Gesamtzustand zu bekommen.
- **Sicher voreingestellt:** Steuerelemente sicherheitsrelevanter Fähigkeiten (Schloss, Alarm)
  lösen nie durch ein einzelnes Antippen aus, sondern verlangen eine Bestätigung (Wischen oder
  Bestätigungsdialog; PIN optional zusätzlich, siehe 7.4).
- **Nichts ohne Anmeldung:** Außer Anmeldeseite und PWA-Manifest wird nichts ohne Anmeldung
  ausgeliefert – auch keine statischen Dateien oder Plugin-Seiten.
- **Kleine Datensicherungen:** Geplante Sicherung von Datenbank und Konfiguration (Megabytes statt
  einer ganzen VM), mit Aufbewahrung und optionalem Ziel außerhalb des Servers; Wiederherstellung
  über die Oberfläche.
- **Mehrsprachig von Anfang an** **[Collin]**: Alle Texte über Übersetzungsschlüssel, zuerst
  Deutsch und Englisch; Plugins bringen eigene Übersetzungen mit; Datums-, Zahlen- und
  Einheitenformate nach Sprache des Benutzers. Englische Gerätenamen aus Plugins lassen sich
  umbenennen, ohne dass etwas bricht (in HA war dafür eine Übersetzungsliste nötig).
- **HA-Import mit Raumzuordnung:** Geräte ohne Raum werden nach dem Import gesammelt angezeigt,
  damit man sie zügig zuordnen kann.

## 8. Dem Entwickler überlassen

- Konkrete Go-Bibliotheken (HTTP-Router, SQLite-Treiber – bevorzugt reines Go für einfaches
  Cross-Compiling –, Migrationswerkzeug, gRPC-Tooling), Projektstruktur, Codestil.
- Exaktes protobuf-Schema der Plugin-Schnittstelle und Versionierung der Schnittstelle.
- Format der Historie und deren Aufbewahrung im Fundament (Rohdaten mit fester Aufbewahrung genügt;
  Verdichtung folgt später).
- Details des Einladungs- und Einrichtungsablaufs.
- Name des Projekts bleibt offen, bis Collin einen festlegt.

## 9. Lehren aus Collins Home Assistant (Anforderungen für spätere Teilprojekte)

Aus dem Gehirn-Repo (Journal 2026-09 bis 2026-11, insbesondere die Automationsprüfung vom
2026-10-19). Was das Fundament betrifft, steht in 7.2, 7.4 und 7.14. Der Rest ist hier
festgehalten, damit die späteren Design-Dokumente es aufgreifen.

**Automationen (Teilprojekt 4)**
- Eigene **Zustands-/Modusobjekte** (anwesend, Nacht, Kino), getrennt vom Ein/Aus einer Regel.
  In HA dienten an/aus geschaltete Automationen als Anwesenheitsspeicher – Automationen wurden
  „zufällig" deaktiviert.
- „Nicht verfügbar/unbekannt" explizit behandeln; Bedingungen, die daran scheitern, melden sich.
- Regeln sollen **zustandsbasiert** sein können („solange niemand im Raum ist, Licht aus"), nicht nur
  flankenbasiert; nach einem Neustart wird der Sollzustand abgeglichen, ohne Fehlauslösungen durch
  `unbekannt → an`.
- Ereignisse dürfen nicht verloren gehen (kein „blindes Fenster" während eines Wartens);
  verworfene Ereignisse werden gemeldet.
- **Manuell schlägt Automatik** bis zu einem definierten Zeitpunkt; Erkennung von Regeln, die sich
  gegenseitig hin- und herschalten.
- Verweise laufend prüfen: Regeln mit fehlenden Geräten erscheinen in der Gesundheit.
- Typisierter Editor mit Prüfung und Probelauf statt YAML/Jinja-Fallen.
- Anwesenheit: zu Hause/abwesend als Grundzustand, Zonen als Zusatzinfo, Entprellung eingebaut.

**Benachrichtigungen (Teilprojekt 4)**
- Entdoppelung, Entprellung (flatternde Sensoren), Stufen bis „kritisch" (Wasserleck, Alarm).

**Zigbee/Matter (Teilprojekt 2)**
- Geräteeinstellungen sichern und beim Neukoppeln automatisch wiederherstellen.
- Mesh-Zustand sichtbar machen (Router-Anzahl, Verbindungsqualität); bekannte Firmware-/OTA-Grenzen
  pro Gerät anzeigen.
- Der Matter-Controller öffnet keinen unauthentifizierten Port (in HA steuert Port 5580 ohne
  Anmeldung alle Matter-Geräte einschließlich Türschloss).

**Energie (Teilprojekt 7)**
- Hierarchische Zähler (Gerät „enthalten in" Gruppe), automatische Summen – kein dreifaches
  Nachpflegen pro neuem Gerät; Statistiken korrigierbar; Kosten auch rückwirkend.

**Aufgaben (Teilprojekt 7)**
- Aufgabenlisten als echtes Datenmodell mit vollem Anlegen/Ändern/Löschen; wiederkehrende Aufgaben
  nativ (der Putzplan brauchte in HA Abhak-Tricks und gegenseitig abschaltende Automationen).

**Darstellung (Teilprojekt 3)**
- Collins Kriterien aus dem Journal: kein Scrollen, kein Durchklicken, alles auf einen Blick, keine
  Platzverschwendung; Zustände nicht nur über die Icon-Farbe unterscheidbar.
- Eigene Widgets auch aus privaten Quellen installierbar.

**Marktplatz (Teilprojekt 6)**
- Voraussetzung, bevor Plugins aus dem Marktplatz installierbar werden: die UI-Seiten der Plugins
  laufen isoliert (iframe mit `sandbox` bzw. eigener Origin, Kommunikation mit dem Kern nur über
  eine `postMessage`-Brücke mit geprüften Nachrichten). Im Fundament laufen Plugin-Seiten als
  Custom Elements in der Origin des Kerns und haben damit die Rechte der angemeldeten Sitzung –
  vertretbar nur für mitgelieferte bzw. vom Admin selbst abgelegte Plugins.

**Updates und Veröffentlichung (Teilprojekt 8)**
- Vor jedem Update automatische Sicherung, Rückkehr zur Vorversion mit einem Klick.
- Versionierte Plugin-Schnittstelle mit Abkündigungswarnungen statt stiller Brüche.

**Alexa-Anbindung (Teilprojekt 9)**
- Bekannte Grenzen der HA-Lösung, die sich nicht wiederholen sollen: nur Temperatursensoren
  freigebbar, Duplikate nach Umbenennen, Neustart pro Filteränderung, Live-Status erst nach
  erneuter Kontoverknüpfung. Freigabe an Alexa läuft über einen eingeschränkten Token, Räume kommen
  aus der Plattform statt aus der Alexa-App.

**Eigene Sprachsteuerung (Teilprojekt 10)**
- Collin will Alexa ablösen; schnelle, lokale, deutsche Befehlserkennung ist wichtiger als
  „Intelligenz".
