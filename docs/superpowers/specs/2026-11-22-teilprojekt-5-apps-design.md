# Teilprojekt 5: Apps – Design

Stand: 2026-11-22. Gehört zur Gesamtspezifikation
`docs/superpowers/specs/2026-11-20-smart-home-plattform-design.md` (§3 „Apps", §5 „Supervisor (Apps)",
„Apps einbinden", §6 Punkt 5, §7.3 Zugriffslisten für Dashboards und Apps).
**[Collin]** = von Collin entschieden, **[Vorschlag]** = meine Entscheidung (Collin arbeitet ohne
Rückfragen und prüft am Ende).

## 1. Absicht

Fremde Anwendungen wie Uptime Kuma sollen in der Plattform erscheinen, als gehörten sie dazu.
Das Vorbild ist „Ingress" bei Home Assistant, aber mit Rechten pro App und ohne dass der Kern zum
Root-Zugang auf den Host wird. **[Collin, Spec §3/§5]**

Collins Fall: Uptime Kuma läuft schon in einem eigenen LXC. Die App wird also eingebunden, nicht
installiert. Wer Docker auf dem Host hat, soll Apps aus einem kleinen Katalog mit einem Klick
installieren, starten, stoppen, aktualisieren und entfernen können.

## 2. Ziele, Nicht-Ziele, Anti-Ziele

**Ziele:**
- **Apps einbinden:** Eine App ist ein Name, ein Symbol und eine Adresse im Netz. Ihre
  Weboberfläche wird über den Kern durchgeleitet und ist nur mit der Anmeldung der Plattform
  erreichbar.
- **Rechte pro App:** Zugriffsliste wie bei Dashboards, nach Benutzer oder Rolle, Standard „nein".
- **Darstellung:** Apps stehen in der Navigation, als Rahmen in der Plattform oder als neuer Tab.
- **Erreichbarkeit:** Jede App wird regelmäßig geprüft, Ausfälle landen in der Gesundheit.
- **Supervisor:** ein eigener, kleiner Prozess mit Docker-Zugriff, der Katalog-Apps als Container
  verwaltet.

**Nicht-Ziele:**
- Marktplatz, signierte Pakete und Bewertungen. Das ist Teilprojekt 6.
- Beliebige Images von Hand installieren. Das gehört zum Marktplatz mit Signaturen.
- Sicherung der App-Daten in der Plattform-Sicherung.
- Gemeinsame Anmeldung (SSO) in die Apps hinein. Apps behalten ihre eigene Anmeldung.
- Apps, die Host-Netz oder Geräte brauchen, zum Beispiel ESPHome.

Alle Nicht-Ziele sind **[Vorschlag]**.

**Anti-Ziele:**
- **Kein Zugriff auf Plattformdaten:** Eine App darf nie im Namen des Betrachters auf die
  Plattform zugreifen. Ihr JavaScript läuft nie auf dem Ursprung der Plattform.
- **Kein Host-Zugang über den Kern:** Der Kern kann über den Supervisor nichts tun, was einem
  Root-Zugang auf den Host gleichkommt. Es gibt keine privilegierten Container, kein Host-Netz,
  keine Geräte, keine Bind-Mounts von Host-Pfaden und kein `docker.sock` im Container.
- **Fremde Container bleiben unberührt:** Der Supervisor fasst nur Container an, die er selbst
  angelegt hat, erkennbar am Label.
- **Kein Zugang ohne Recht:** Ohne gültige Anmeldung und ohne Recht auf die App erreicht keine
  Anfrage die App.
- **Rechteentzug wirkt sofort:** Ein entzogenes Recht oder eine beendete Sitzung beendet den
  Zugang spätestens nach 10 Sekunden, bei offenen WebSockets nach 30 Sekunden.

## 3. Ansätze

### Durchleitung (wo läuft die App im Browser?)

| Ansatz | Bewertung |
|---|---|
| Unterpfad `/apps/<slug>/` auf dem Ursprung der Plattform | **verworfen**. Das JavaScript der App liefe auf demselben Ursprung und könnte mit der Sitzung des Betrachters die API aufrufen, bei einem Admin also alles. Viele Apps können außerdem nicht unter einem Unterpfad laufen. |
| Unterpfad mit `<iframe sandbox>` ohne `allow-same-origin` | **verworfen**. Ohne Cookies und localStorage funktionieren die meisten Apps nicht. |
| **Eigener Ursprung pro App** (gewählt) | Jede App bekommt einen eigenen Port auf dem Kern oder einen eigenen Hostnamen. Die Anmeldung wird per Einmal-Ticket übergeben. |

**Entscheidung [Vorschlag]:** eigener Ursprung pro App, mit zwei Zugangsarten:

1. **Port** (Standard, funktioniert im LAN ohne weitere Einrichtung). Der Kern lauscht für jede
   App auf einem eigenen Port aus einem Bereich, Standard `8100–8199`. Die App erscheint unter
   `http://<host>:<port>/`.
2. **Hostname** (für den Reverse Proxy). Der Admin trägt einen Hostnamen ein, zum Beispiel
   `kuma.example.org`. Anfragen mit diesem `Host` auf dem Hauptport gehen an die App. Der Reverse
   Proxy leitet den Namen auf den Kern weiter.

### Supervisor (wie kommt Docker ins Spiel?)

| Ansatz | Bewertung |
|---|---|
| Kern spricht direkt mit Docker | **verworfen**. Wer Zugriff auf `docker.sock` hat, ist Root auf dem Host. Spec §5 verbietet das ausdrücklich. |
| Docker-SDK als Abhängigkeit | **verworfen**. Die Abhängigkeit ist groß, wir brauchen nur etwa 10 Endpunkte. |
| **Eigener Prozess** im zweiten Container (gewählt) | Ein kleines Go-Binary `smarthome-supervisor` hat `docker.sock` und spricht die Docker-Engine-API direkt per HTTP über den Unix-Socket. Es bietet dem Kern eine enge API über einen Unix-Socket. Der Kern kann nur Einträge aus dem Katalog des Supervisors installieren, mit festen, geprüften Parametern. |

## 4. Datenmodell

Neue Tabelle `apps` **[Vorschlag]**:

| Spalte | Bedeutung |
|---|---|
| `id` | ID (ids.New) |
| `slug` | eindeutig, URL-tauglich, aus dem Namen |
| `name` | 1–64 Zeichen |
| `icon` | Symbolname wie bei Dashboards, Standard `app` |
| `kind` | `external` (eingebunden) oder `installed` (vom Supervisor) |
| `upstream_url` | `http(s)://host[:port][/pfad]`, ohne Zugangsdaten, Query und Fragment |
| `tls_skip_verify` | 0/1, für Apps mit selbst signiertem Zertifikat |
| `open_mode` | `frame` (Standard) oder `tab` |
| `port` | eindeutig, NULL wenn Zugangsart Hostname |
| `hostname` | eindeutig, kleingeschrieben, NULL wenn Zugangsart Port |
| `catalog_id` | nur bei `installed`, eindeutig |
| `position` | Reihenfolge in der Navigation |
| `created_at`, `updated_at` | Zeitstempel |

Regeln:
- Genau eines von `port` und `hostname` ist gesetzt.
- Ein neuer Eintrag bekommt im Port-Modus automatisch den kleinsten freien Port aus dem Bereich.
  Der Admin kann ihn ändern, solange er im Bereich liegt und frei ist.
- Ein `hostname` darf weder der Hostname der Plattform sein (`platform_url`) noch einer IP-Adresse
  entsprechen.

**Rechte:** Sie liegen in der bestehenden Tabelle `access_entries` mit
`resource_kind = 'app'`. `dashboards.Service.CanOpen/SetAccess` mit `KindApp` gibt es schon. Beim
Löschen einer App werden ihre Einträge mitgelöscht. Admins dürfen immer, deaktivierte Benutzer nie.

**Sortierung:**

| Liste | Standardreihenfolge |
|---|---|
| Apps in Navigation und Verwaltung | `position`, dann `name` (Groß-/Kleinschreibung egal), dann `id` |
| Katalog | `name` |
| Installierte Container | `name` |
| Protokollzeilen | in der Reihenfolge von Docker, neueste unten |

Neue Einstellung `apps.platform_url`: die öffentliche Adresse der Plattform, etwa
`https://home.example.org`. Sie ist nur für die Zugangsart Hostname nötig, dort aber Pflicht.
Ohne sie lehnt die API Hostnamen ab. Im Port-Modus wird die Adresse aus der Anfrage abgeleitet:
Schema und Hostname der Anfrage, dazu der Port der Plattform. **[Vorschlag]**

Der Portbereich wird über die Umgebungsvariable `SMARTHOME_APP_PORTS` eingestellt, Standard
`8100-8199`. Er ist keine Datenbank-Einstellung, weil er zur Container-Konfiguration gehört.
Der Kern lauscht auf derselben IP wie die Hauptadresse. **[Vorschlag]**

## 5. Durchleitung (Proxy)

### 5.1 Anmeldung per Einmal-Ticket

1. **Ticket holen:** Die Oberfläche ruft auf dem Plattform-Ursprung `POST /api/v1/apps/{id}/launch`
   auf. Der Kern prüft Sitzung und Recht und erzeugt ein Ticket mit diesen Eigenschaften:
   - 32 Byte Zufall, nur gehasht gespeichert;
   - im Speicher gehalten;
   - einmal nutzbar und 60 s gültig;
   - gebunden an App, Sitzung und Benutzer.

   Die Antwort ist `{url: "<app-ursprung>/__smarthome/enter?ticket=…&next=<pfad>"}`.
2. **Ticket einlösen:** Der App-Ursprung nimmt `/__smarthome/enter` entgegen und löst das Ticket
   ein. Dann setzt er das Cookie `sh_app_<appid>` und leitet auf `next` um. `next` muss ein lokaler
   Pfad sein, der mit `/` beginnt und weder mit `//` noch mit `/\` anfängt. Sonst gilt `/`. Das
   Cookie hat diese Eigenschaften:
   - HttpOnly, SameSite=Lax, Path=/;
   - Secure, wenn die Anfrage über HTTPS kam;
   - kein Ablauf, also nur für die Browsersitzung.

   Der Wert ist ein zufälliges App-Sitzungstoken. Es ist im Speicher auf die Plattform-Sitzung
   abgebildet und läuft nach 12 h Untätigkeit ab.
3. **Aufruf ohne gültiges Cookie:** Der App-Ursprung leitet auf
   `<plattform>/apps/<slug>?next=<pfad>` um. Ist der Benutzer dort angemeldet und berechtigt, holt
   die Seite ein neues Ticket und kehrt zurück. Dasselbe passiert nach einem Neustart des Kerns,
   weil die App-Sitzungen nur im Speicher liegen.
4. **Prüfung bei jeder Anfrage:** Der Kern prüft vor jeder durchgeleiteten Anfrage, ob die
   Plattform-Sitzung noch gültig ist und das Recht `CanOpen(app)` noch besteht. Das Ergebnis wird
   höchstens 10 s zwischengespeichert. Offene WebSockets werden alle 30 s neu geprüft und bei
   Entzug geschlossen. Nach einem Fehlschlag wird das App-Sitzungstoken gelöscht.

### 5.2 Was der Proxy umschreibt

**Anfrage an die App:**
- Alle Cookies mit Präfix `sh_` werden entfernt, also die Plattform-Sitzung und die App-Cookies
  der Plattform. Die App sieht sie nie.
- `X-Forwarded-For`, `X-Forwarded-Proto` und `X-Forwarded-Host` werden gesetzt.
- `Host` wird der Host der Upstream-Adresse.
- Ein Pfadpräfix aus `upstream_url` wird vorangestellt.
- WebSocket-Upgrades werden durchgereicht.

**Antwort der App:**
- `Set-Cookie` mit Namen `sh_…` wird verworfen.
- `X-Frame-Options` wird entfernt. Die `frame-ancestors`-Direktive einer vorhandenen CSP wird
  durch den Plattform-Ursprung ersetzt, ohne CSP wird nur `frame-ancestors` gesetzt.
- `Location`-Kopfzeilen, die auf den Upstream-Ursprung zeigen, werden auf den App-Ursprung
  umgeschrieben.

**Grenzen:**
- Die Anfragegröße ist unbegrenzt, Daten werden gestreamt.
- Verbindungsaufbau höchstens 10 s, Antwortkopf höchstens 60 s. Danach antwortet der Proxy mit
  502 und einer kleinen Fehlerseite („App nicht erreichbar").

**`/__smarthome/`:** Pfade unter diesem Präfix gehören dem Kern und werden nie durchgeleitet.
Neben `enter` gibt es dort `logout` (App-Cookie löschen).

### 5.3 Plattform-Seite

Der Inhalt von `frame-src` hängt von der Anfrage ab:
- Die Basis-CSP der Plattform bekommt `frame-src 'self' <app-ursprünge>`.
- Im Port-Modus sind die App-Ursprünge Schema und Hostname der Anfrage mit jedem vergebenen
  App-Port.
- Im Hostname-Modus sind es `https://<hostname>`, beziehungsweise `http` nach dem Schema von
  `platform_url`.
- `frame-ancestors 'none'` bleibt für die Plattform selbst bestehen.

### 5.4 Cookie-Tossing

Cookies sind nicht nach Port getrennt, und Subdomains können Cookies für die Elterndomain setzen.
Eine bösartige App könnte deshalb ein eigenes `sh_session`-Cookie setzen.

**Regel [Vorschlag]:** Kommen in einer Anfrage an die Plattform mehrere `sh_session`-Cookies an,
gilt die Anfrage als nicht angemeldet. Die Antwort löscht das Cookie, und ein Audit-Eintrag
`auth.cookie_conflict` entsteht. So kann eine App den Betrachter höchstens abmelden, aber nie in
ein fremdes Konto einschleusen.

Dieselbe Regel gilt für `sh_app_<id>` auf dem App-Ursprung.

## 6. Erreichbarkeit und Gesundheit

- **Prüfung:** Jede App wird alle 60 s geprüft, mit `GET` auf die Upstream-Adresse und 5 s Zeitlimit.
  Jede HTTP-Antwort gilt als erreichbar. Fehler bei Verbindung, TLS oder Zeitlimit gelten als
  nicht erreichbar.
- **Gesundheitsart `app_unreachable`:** Nach 3 Fehlschlägen in Folge entsteht ein Problem mit der
  Schwere „Problem" und den Details `app_id` und `name`. Es verschwindet nach der ersten
  erfolgreichen Prüfung.
- **Gesundheitsart `supervisor_unreachable`:** Sie entsteht, wenn installierte Apps existieren und
  der Supervisor-Socket 3 Prüfungen lang nicht antwortet.
- **Anzeige:** Liste und Navigation zeigen den Status (erreichbar, nicht erreichbar, unbekannt).

Die neuen Arten erscheinen in den Gesundheits-Texten auf Deutsch und Englisch.
Gesundheitsereignisse laufen über den Bus. Die Standardregeln aus Teilprojekt 4 bleiben
unverändert, Benachrichtigungen kommen über die allgemeine Gesundheitsregel, falls Collin sie
einschaltet.

## 7. Supervisor

### 7.1 Prozess und Bereitstellung

- **Binary:** Ein eigenes Binary `cmd/smarthome-supervisor` im selben Image, gestartet als zweiter
  Dienst `supervisor` in `deploy/compose.yaml`.
- **Mounts:** `/var/run/docker.sock` und `./data/supervisor:/run/smarthome-supervisor`.
- **Socket:** Der Supervisor legt `/run/smarthome-supervisor/supervisor.sock` an, mit Eigentümer
  `root:10000` (die GID des Kerns, überschreibbar mit `SMARTHOME_CORE_GID`) und Modus `0660`. Das
  Verzeichnis bekommt `0750` mit derselben Gruppe. Plugins laufen unter eigenen UIDs und GIDs und
  erreichen den Socket nicht. Die Dateirechte sind die Anmeldung, genau wie bei `docker.sock`
  selbst.
- **Sicht des Kerns:** Der Kern sieht den Socket unter `<data>/supervisor/supervisor.sock`. Fehlt
  er, gibt es nur eingebundene Apps. Die Oberfläche zeigt dann „Installieren nicht verfügbar" mit
  Hinweis auf die Dokumentation.
- **Härtung des Supervisor-Dienstes:** `cap_drop: ALL`, `no-new-privileges`, kein Host-Netz,
  `read_only: true`.
- **Ohne Docker:** `install.sh` fügt den Dienst nur hinzu, wenn Docker vorhanden ist. Ohne Docker
  bleibt es bei eingebundenen Apps.

### 7.2 API (HTTP/JSON über den Unix-Socket, Präfix `/v1`)

| Methode und Pfad | Wirkung |
|---|---|
| `GET /v1/status` | `{docker: true/false, docker_version}` |
| `GET /v1/catalog` | Katalogeinträge nach Name |
| `GET /v1/apps` | installierte Apps mit `catalog_id`, `state` (running/exited/…), `image`, `host_port`, `update_available` |
| `POST /v1/apps` `{catalog_id}` | Installation als Auftrag, Antwort `{job_id}` |
| `POST /v1/apps/{catalog_id}/start`, `/stop`, `/restart`, `/update` | Auftrag |
| `DELETE /v1/apps/{catalog_id}?delete_data=true` | Auftrag |
| `GET /v1/apps/{catalog_id}/logs?tail=N` | letzte N Zeilen, N ≤ 1000, Standard 200 |
| `GET /v1/jobs/{id}` | `{state: running/done/failed, step, error}` |

Grenzen und Regeln:
- Pro Katalogeintrag gibt es höchstens eine Instanz.
- Pro App läuft höchstens ein Auftrag. Ein zweiter bekommt 409.
- Aufträge bleiben 1 h im Speicher.
- Der Kern fragt den Status alle 1 s ab, solange ein Auftrag läuft.
- Unbekannte Felder werden abgelehnt, ebenso jeder Parameter außer `catalog_id`.

### 7.3 Katalog

Der Katalog ist eine eingebettete Datei (`catalog.json`) im Supervisor. Pro Eintrag gibt es:
- `id`, `name`, `description` (de/en), `icon`;
- `image` als `repo:version-tag`;
- `web_port` (Port im Container);
- `volumes` als Liste von `{name, path}`, nur benannte Docker-Volumes;
- `env` als feste Werte;
- `cap_add` aus einer Erlaubnisliste: `CHOWN`, `SETUID`, `SETGID`, `DAC_OVERRIDE`, `FOWNER`,
  `NET_BIND_SERVICE`;
- `memory_mb`.

Das Schema hat **keine** Felder für privilegiert, Netzwerkmodus, Geräte, Bind-Mounts oder
Sicherheitsoptionen. Was nicht ausdrückbar ist, kann der Kern auch nicht anfordern. Ein Test prüft
den eingebetteten Katalog gegen das Schema.

TP5-Katalog **[Vorschlag]**:

| Eintrag | Image | Port | Volume |
|---|---|---|---|
| Uptime Kuma | `louislam/uptime-kuma:1` | 3001 | `data:/app/data` |
| Node-RED | `nodered/node-red:4.0` | 1880 | `data:/data` |

Digest-Pinning und Signaturen kommen mit dem Marktplatz.

### 7.4 Container anlegen

**Name, Labels, Volumes:**
- Containername `smarthome-app-<catalog_id>`.
- Labels `smarthome.managed=true`, `smarthome.catalog_id=<id>` und `smarthome.image=<image>`.
- Volumes `smarthome-app-<catalog_id>-<name>`.

**HostConfig:**
- Port `web_port/tcp` wird an `127.0.0.1:<host_port>` veröffentlicht. `host_port` ist der kleinste
  freie Port aus `18100–18199`, gemessen an den verwalteten Containern.
- `RestartPolicy: unless-stopped`.
- `CapDrop: ALL`, dazu `CapAdd` aus dem Katalog.
- `SecurityOpt: no-new-privileges`.
- `Memory` aus `memory_mb`.
- Kein `Privileged`, kein `Devices`, keine `Binds`.
- Netzwerk ist die Standard-Bridge.

**Einschränkungen:**
- Die App ist nur auf dem Host unter `127.0.0.1` erreichbar. Von außen geht der Weg über den Proxy
  und damit über die Anmeldung.
- Der Kern läuft mit Host-Netz und erreicht sie dort.
- Im Entwicklungsmodus auf dem Mac gibt es nur eingebundene Apps.

**Abläufe:**
- **Installation:** Image ziehen (`/images/create`), Volumes anlegen, Container anlegen, starten.
  Schlägt ein Schritt fehl, werden die in diesem Auftrag angelegten Container entfernt. Die Volumes
  bleiben.
- **Update:**
  1. Image des Katalogs ziehen.
  2. Ist die Image-ID gleich, endet der Auftrag mit „aktuell".
  3. Sonst den alten Container stoppen und in `…-old` umbenennen.
  4. Den neuen Container mit denselben Volumes anlegen und starten.
  5. Gelingt das, den alten entfernen. Schlägt es fehl, den neuen entfernen, den alten
     zurückbenennen und starten.

  `update_available` heißt: Der Image-Tag im Katalog weicht vom Label ab, oder ein Pull hat bei
  der letzten Prüfung eine neue ID geliefert. Pulls passieren nur bei einem Update-Auftrag, nicht
  im Hintergrund.
- **Entfernen:** Container stoppen und entfernen. Volumes werden nur mit `delete_data=true`
  entfernt.

**Docker-Engine-API:**
- Minimalversion 1.41.
- Der Supervisor nutzt nur `/version`, `/images/create`, `/images/{name}/json`, `/volumes/create`,
  `DELETE /volumes/{name}`, `/containers/json` (Filter auf das Label),
  `/containers/create`, `/containers/{id}/start|stop|restart|rename|logs|json` und
  `DELETE /containers/{id}`.
- Jeder Aufruf, der eine Container-ID nimmt, prüft vorher das Label `smarthome.managed=true`.

### 7.5 Verbindung zum Kern

- **Abgleich:** Der Kern ruft den Supervisor über einen kleinen Client auf (`internal/apps/supervisor`).
  Nach einer erfolgreichen Installation legt der Kern automatisch eine App mit diesen Werten an:
  - `kind=installed`, `catalog_id` gesetzt;
  - `upstream_url=http://127.0.0.1:<host_port>`;
  - Name und Symbol aus dem Katalog;
  - Zugriffsliste leer, also nur Admins.

  Ändert sich `host_port` (Neuinstallation), passt der Kern die App beim nächsten Abgleich an. Der
  Abgleich läuft beim Start und nach jedem Auftrag.
- **Entfernen:** Nach erfolgreichem Entfernen löscht der Kern die App samt Zugriffsliste. Eine
  installierte App lässt sich nicht als eingebundene App löschen, solange ihr Container existiert.
  Die API antwortet dann mit 409 `app_installed`.
- **Audit:** `app.create`, `app.update`, `app.delete`, `app.access`, `app.install`, `app.start`,
  `app.stop`, `app.restart`, `app.update_image`, `app.remove`. Jeweils mit App-ID oder
  Katalog-ID, ohne Inhalte.

## 8. HTTP-API des Kerns

**Für alle angemeldeten Benutzer:**
- `GET /api/v1/apps`: die Apps, die der Benutzer öffnen darf, sortiert nach §4. Felder: `id`,
  `slug`, `name`, `icon`, `open_mode`, `status`.
- `POST /api/v1/apps/{id}/launch` mit Body `{next?}`: liefert `{url}`. Ohne Recht 404, damit nicht
  einmal die Existenz verraten wird.

**Nur für Admins:**
- `GET`, `POST /api/v1/admin/apps`; `GET`, `PATCH`, `DELETE /api/v1/admin/apps/{id}`.
- `GET`, `PUT /api/v1/admin/apps/{id}/access`: Einträge `{user_id|role_id, allowed}`.
- `PUT /api/v1/admin/apps/order`: `{ids: [...]}` setzt `position`.
- Supervisor:
  - `GET /api/v1/admin/supervisor`, mit Status und Katalog;
  - `GET /api/v1/admin/supervisor/apps`;
  - `POST /api/v1/admin/supervisor/apps` `{catalog_id}`;
  - `POST /api/v1/admin/supervisor/apps/{catalog_id}/{start|stop|restart|update}`;
  - `DELETE /api/v1/admin/supervisor/apps/{catalog_id}?delete_data=`;
  - `GET /api/v1/admin/supervisor/apps/{catalog_id}/logs`;
  - `GET /api/v1/admin/supervisor/jobs/{id}`.

  Fehlt der Socket, antworten diese Endpunkte mit 503 `supervisor_unavailable`.
- `GET`, `PATCH /api/v1/admin/settings` bekommt `apps.platform_url` (gültige http(s)-URL ohne Pfad
  oder leer).

**Prüfregeln, Fehlercode jeweils 400 `invalid`:**
- Name 1–64 Zeichen.
- `upstream_url` mit Schema http oder https, Host gesetzt, ohne Benutzerinfo.
- `port` im Bereich und frei.
- `hostname` als gültiger DNS-Name, keine IP und nicht der Host der Plattform.
- `open_mode` aus der Liste.

Ein belegter Port oder Hostname gibt 409 `conflict`.

**Neustart der Listener:** Eine Änderung von `port`, `hostname`, `upstream_url` oder
`tls_skip_verify` wirkt ohne Neustart. Der Kern öffnet und schließt die Listener dynamisch.
Belegt ein anderes Programm einen Port, gilt die App als „nicht erreichbar". Die Verwaltung zeigt
dann „Port belegt", und eine Warnung landet im Log.

## 9. Oberfläche

- **Navigation:** Ein Abschnitt „Apps" unter den Dashboards zeigt die Apps, die der Benutzer öffnen
  darf, mit Symbol und Status-Punkt. Ohne Apps erscheint der Abschnitt nicht.
- **Seite `/apps/[slug]`:** Bei `frame` holt sie ein Ticket und zeigt die App in einem randlosen
  Rahmen über die ganze Inhaltsfläche. Oben steht eine schmale Leiste mit Name, „In neuem Tab
  öffnen" und Neu laden. Bei `tab` öffnet die Seite die App in einem neuen Tab und zeigt einen
  Hinweis mit Knopf, falls der Browser das Popup blockiert. Verarbeitet auch `?next=` für die
  Rückkehr aus §5.1 Schritt 3. Ohne Recht erscheint „nicht gefunden".
- **Verwaltung `/admin/apps`:**
  - Liste mit Status, Art, Adresse (App-Ursprung) und Zugangsart. Sortierung nach §4, die
    Reihenfolge lässt sich mit Hoch- und Runterknöpfen ändern.
  - Formular „App einbinden": Name, Symbol, Upstream-Adresse, Zertifikat-Prüfung, Öffnen als,
    Zugangsart, Port oder Hostname.
  - Zugriffsliste mit demselben Bedienelement wie bei Dashboards.
  - Bereich „Installieren" (nur mit Supervisor): Katalogkarten mit Installieren. Installierte
    Einträge mit Zustand, Start, Stopp, Neustart, Update (hervorgehoben bei `update_available`),
    Entfernen (Dialog mit „Daten auch löschen", Standard aus) und Protokoll (letzte 200 Zeilen,
    Neu laden). Laufende Aufträge zeigen Schritt und Fortschritt.
- **Einstellungen:** Feld „Öffentliche Adresse der Plattform" (`apps.platform_url`) mit Hinweis,
  wofür es gebraucht wird.

Alle Texte gibt es auf Deutsch und Englisch.

## 10. Rahmenbedingungen

- **Sprache und Abhängigkeiten:** Go 1.27, `CGO_ENABLED=0`, keine neue Go-Abhängigkeit. Der Proxy
  nutzt `net/http/httputil.ReverseProxy`, die Docker-API läuft über `net/http` mit Unix-Dialer.
- **Datenbank:** Die Migration hat die nächste freie Nummer (`0032_apps.sql`).
- **Oberfläche:** Svelte 5 mit Runes, CSS-Tokens, i18n de/en wie bisher.
- **Einschränkungen aus dem Gesamtprojekt:** Collins HA wird nicht berührt. Es gibt keine echten
  Verbindungen zu Collins Systemen in Tests. Geheimnisse liegen nicht in Dateien.
- **Ohne Supervisor:** Der Kern startet normal, eingebundene Apps funktionieren vollständig.

## 11. Testen

- **Proxy:** Tests mit `httptest`-Upstream:
  - Cookie-Entfernung in Anfrage und Antwort;
  - Umschreiben von `Location` und `frame-ancestors`;
  - WebSocket;
  - 502 bei Ausfall;
  - `next`-Prüfung;
  - Ticket ist einmalig und läuft ab;
  - Rechteentzug wirkt nach höchstens 10 s, beim WebSocket nach 30 s, mit kurzen Intervallen im
    Test;
  - Cookie-Konflikt.
- **Supervisor:** Tests gegen eine Fake-Docker-Engine (`httptest` über einen Unix-Socket):
  - Installation, Update mit Rücksprung bei Fehler, Entfernen mit und ohne Daten;
  - Label-Prüfung: Ein fremder Container wird nie angefasst;
  - Port-Vergabe;
  - der Katalog besteht die Schemaprüfung.
- **API:** Tests für Rechte (Nicht-Admin 403, fremde App 404), Prüfregeln und Konflikte.
- **e2e mit Playwright:** Eine eingebundene App aus einem kleinen statischen Test-Upstream im
  e2e-Container wird angelegt, freigegeben, als Benutzer im Rahmen geöffnet und nach Entzug des
  Rechts gesperrt.
- **Echter Supervisor:** Den Test mit echtem Docker macht Collin manuell, siehe die offenen Punkte.

## 12. Abnahmekriterien

1. Collin bindet Uptime Kuma aus seinem LXC als App ein, gibt sie seiner Rolle frei und öffnet sie
   in der Plattform im Rahmen.
2. Ein Benutzer ohne Recht sieht die App nicht und erreicht den App-Port nur bis zur Weiterleitung
   zur Anmeldung.
3. Ein entzogenes Recht sperrt eine offene App nach höchstens 10 s.
4. Fällt die App aus, steht nach etwa 3 Minuten `app_unreachable` in der Gesundheit.
5. Mit Docker installiert, aktualisiert und entfernt der Admin Uptime Kuma aus dem Katalog. Andere
   Container auf dem Host bleiben unberührt.
6. Ohne Supervisor läuft alles außer dem Installieren, und die Oberfläche sagt das.

## 13. Dem Bauenden überlassen

- Paketaufteilung. Vorschlag: `internal/apps` für Speicher, Prüfung und Proxy,
  `internal/apps/supervisor` für den Client, `cmd/smarthome-supervisor` und
  `internal/supervisor` für die Serverseite.
- Die genaue Gestaltung der Fehlerseite.
- Das Symbol-Set der Katalogeinträge.
- Die Form der internen Zwischenspeicher.
