# Betrieb

Installation, Update, Reverse Proxy, Parallelbetrieb zu Home Assistant, Datensicherung, Wege aus einer Sperre und
Fehlersuche. Datensicherung im Detail: [betrieb/datensicherung.md](betrieb/datensicherung.md).

## Installation mit Docker

```sh
curl -fsSL <url>/install.sh | sudo sh            # URL folgt mit der ersten Veröffentlichung
curl -fsSL <url>/install.sh | sudo sh -s -- --yes  # ohne Rückfrage
```

[`deploy/install.sh`](../deploy/install.sh) (POSIX-sh, lesbar, auch manuell ausführbar):

1. prüft Linux, root und dass ein Image angegeben ist (`SMARTHOME_IMAGE`, siehe unten) – sonst bricht es ab, bevor es
   etwas schreibt;
2. nutzt ein vorhandenes Docker mit Compose-Plugin; fehlt Docker, bietet es die Installation über das offizielle Skript
   `https://get.docker.com` an – nur nach Rückfrage (`--yes` beantwortet sie; ohne Terminal und ohne `--yes` bricht es ab).
   Das Skript wird nur über HTTPS (TLS ≥ 1.2) geladen, in eine Datei geschrieben und dann ausgeführt. Wer das nicht möchte:
   Docker vorher selbst aus dem signierten apt-Repository von Docker installieren
   (<https://docs.docker.com/engine/install/debian/>, Paket `docker-ce` und `docker-compose-plugin`) – dann überspringt
   der Installer diesen Schritt;
3. legt `/opt/smarthome/compose.yaml` und `/opt/smarthome/data` an. Eine vorhandene `compose.yaml` bleibt unverändert;
   nennt sie ein anderes Image als `SMARTHOME_IMAGE`, weist der Installer ausdrücklich darauf hin (Image dann in der Datei
   ändern);
4. trägt gefundene Funk-Sticks unter `/dev/serial/by-id/` auskommentiert in eine neu geschriebene Compose-Datei ein (bei
   einer vorhandenen nennt er sie nur);
5. startet mit `docker compose up -d`, wartet auf `/api/v1/ping` (Health-Check des Images) und gibt
   `http://<IP-Adresse>:8080` aus.

Umgebungsvariablen: `SMARTHOME_IMAGE` (Image; Pflicht, es gibt kein `latest` – ein veröffentlichtes Release, z. B.
`sudo SMARTHOME_IMAGE=ghcr.io/code-sphere-development/homesphere:0.7.0 sh install.sh`, oder das mit `make docker` gebaute
`smarthome:dev`), `SMARTHOME_DIR` (Standard `/opt/smarthome`). Danach übernimmt
[`homesphere update`](#update-mit-homesphere-update-image-aus-der-github-container-registry) und legt das Image per Digest fest.

Der Container ([`deploy/compose.yaml`](../deploy/compose.yaml)):

- `network_mode: host` – Matter und mDNS (ab Teilprojekt 2) brauchen Multicast im LAN; die Oberfläche hört auf Port 8080.
- `restart: unless-stopped` – nötig für die Wiederherstellung (der Kern endet mit Exit-Code 75 und wird neu gestartet).
- `./data:/data` – alles Veränderliche liegt dort (Datenbank, Schlüssel, Sicherungen, Plugin-Daten).
- `devices:` (auskommentiert) – Funk-Sticks per stabilem Pfad `/dev/serial/by-id/…` durchreichen. Nie `privileged: true`.
- `security_opt: [no-new-privileges:true]`, `cap_drop: [ALL]` und nur die nötigen Capabilities: `CHOWN`, `FOWNER`,
  `DAC_READ_SEARCH` (Datenverzeichnis anlegen und prüfen), `SETUID`, `SETGID` (Kern und Plugins wechseln auf eigene
  Benutzer), `KILL` (Plugins unter fremden UIDs beenden). Ermittelt durch Start mit `cap_drop: ALL` und schrittweises
  Hinzufügen; `no-new-privileges` stört den Benutzerwechsel nicht (er läuft über `setuid()`, nicht über setuid-Programme).

Das Image enthält den Kern, die Web-App und die eingebauten Plugins (Zigbee, Matter) unter
`/opt/smarthome/plugins/<id>/`; alle anderen kommen über den Marktplatz (siehe [Plugins](#plugins)). Der Einstiegspunkt ([`deploy/entrypoint.sh`](../deploy/entrypoint.sh)) legt den
Benutzer `smarthome` (UID/GID 10000) an und startet `smarthome serve --data-dir /data --plugin-dir /opt/smarthome/plugins`
als root unter `tini`; der Kern senkt danach selbst die Rechte (siehe [Plugin-Isolation](#plugin-isolation)).
Weitere Argumente hinter dem Image-Namen gehen an `smarthome serve` (z. B. `--listen :8081`).

**Erste Einrichtung:** `http://<IP-Adresse>:8080` öffnen, erstes Administratorkonto anlegen, Zwei-Faktor-Anmeldung
einrichten (empfohlen; Einstellungen → Sicherheit) und die Wiederherstellungscodes sichern. Die Einrichtung geht nur über die IP-Adresse,
`localhost` oder einen `.local`-Namen (oder einen in `allowed_origins` eingetragenen Origin) – so kann eine fremde Webseite
per DNS-Rebinding das Admin-Konto nicht vorher anlegen.

**Zwei-Faktor-Pflicht für Admins:** Die Einstellung `security.require_admin_2fa` (Verwaltung → System → Systemeinstellungen,
Gruppe „Sicherheit und Fristen“: „Zwei-Faktor-Anmeldung für Admins erzwingen“) ist **standardmäßig aus**. Eingeschaltet muss jeder Admin
die Zwei-Faktor-Anmeldung einrichten, bevor er weiterarbeiten kann, und meldet sich danach mit Passwort und Code an. Für
eine Installation, die über einen Reverse Proxy von außen erreichbar ist, einschalten.

**Demo-Instanz:** Eine Instanz zum Vorführen oder Ausprobieren (Demo-Konto mit bekanntem Passwort, Zwei-Faktor-Pflicht
aus) nur im LAN bzw. auf `127.0.0.1` betreiben, nie über den Proxy veröffentlichen, und ohne echte Geräte, Plugin-Zugangsdaten
oder Home-Assistant-Token. Sie bekommt ein eigenes Datenverzeichnis und einen eigenen Port; Sicherungen einer Demo-Instanz
nicht in die echte Installation zurückspielen.

## Update

```sh
cd /opt/smarthome
docker compose pull
docker compose up -d
```

Vorher eine Sicherung anlegen (Verwaltung → Datensicherung oder `POST /api/v1/admin/backups`). Migrationen laufen beim
Start automatisch. Ein selbst gebautes Image: `make docker` und dann `docker compose up -d` (der Tag in `compose.yaml`
muss passen). Mit dem Update-Befehl `homesphere` (nächster Abschnitt) ist das nicht nötig.

### Update mit `homesphere update`: Image aus der GitHub Container Registry

Der Server baut HomeSphere nicht selbst. GitHub Actions baut das Image aus [`deploy/Dockerfile`](../deploy/Dockerfile)
für `linux/amd64` und `linux/arm64` und veröffentlicht es als `ghcr.io/code-sphere-development/homesphere`;
[`deploy/homesphere`](../deploy/homesphere) lädt es, prüft es und schaltet mit einem Befehl um. Der Server braucht weder
Go noch Node, und der Plattenbedarf ist klein: ein Image je behaltenem Snapshot (je ein Download, kein Build-Cache, keine
Zwischenstände). Voraussetzung: ein git-Checkout `HomeSphere/` unter `/opt/src` (Compose-Vorlage, dieses Skript, die Tags
und Commits, denen die Kanäle folgen; bei Plugins, die noch auf dem Server gebaut werden, außerdem `HSP-<Name>/` mit
`plugin/plugin.yaml`), Installation mit `install.sh` unter `/opt/smarthome`. Einmalig installieren:
`install -m 0755 /opt/src/HomeSphere/deploy/homesphere /usr/local/bin/homesphere`.

**Images und Tags:** Ein Release-Tag `vX.Y.Z` erzeugt die Images `…/homesphere:X.Y.Z` und `…:vX.Y.Z`, ein Push auf `main`
`…:main` und `…:sha-<Commit>` (siehe [Release veröffentlichen](#release-veröffentlichen)). Jedes Image trägt die Labels
`org.opencontainers.image.revision` (der Commit), `.version` und `.source`; die Herkunft ist per
`actions/attest-build-provenance` bescheinigt (`gh attestation verify oci://ghcr.io/code-sphere-development/homesphere@sha256:… --repo Code-Sphere-Development/HomeSphere`).
Das Paket muss öffentlich sein, damit der Server **ohne GitHub-Anmeldung** ziehen kann (einmalig nach dem ersten Push,
siehe [Paket öffentlich machen](#paket-öffentlich-machen)).

Das Repository ist öffentlich: Der Kern lässt sich anonym über HTTPS klonen, ohne Anmeldung und ohne `gh auth`:

```sh
git clone https://github.com/Code-Sphere-Development/HomeSphere.git /opt/src/HomeSphere
```

Plugin-Repositories sind einzeln öffentlich oder privat. Ein privates (derzeit `HSP-Petlibro`) braucht eine Anmeldung
des Benutzers, der den Checkout anlegt und aktualisiert (bei `sudo homesphere update` also root): `gh auth login` und
`gh repo clone Code-Sphere-Development/HSP-Petlibro /opt/src/HSP-Petlibro`.

```sh
sudo homesphere update      # holt den Kern nach Kanal (s. u.), lädt das Image, fragt vor dem Umschalten nach (--yes: ohne Rückfrage)
sudo homesphere rollback    # zurück zum Stand vor dem letzten Update
homesphere status           # laufendes Image (Digest), Version, Kanal, Commits, Snapshots
```

#### Update-Kanäle: stable und beta

Für den Kern gibt es zwei Kanäle. Die Plugin-Checkouts `/opt/src/HSP-*` folgen unabhängig davon immer ihrem `main`.

| Kanal | Folgt | Image | Version des Images |
| --- | --- | --- | --- |
| `stable` (Standard) | GitHub-Releases, also den git-Tags `vMAJOR.MINOR.PATCH` ohne Vorabsuffix | `homesphere:<Tag ohne v>` | `<Tag ohne v>`, z. B. `0.7.0` |
| `beta` | den neuesten Commits auf `main` (`git pull --ff-only`) | `homesphere:sha-<Commit von origin/main>` | `<nächster Patch nach dem letzten Tag>-beta+<Commit>` (nach `v0.7.0`: `0.7.1-beta+abc`, sortiert also hinter dem Release), ohne Tag `0.6.0-beta+<Commit>` (Regel: [`deploy/image-version.sh`](../deploy/image-version.sh)) |

Die Version eines beta-Images legt der Workflow beim Bauen fest und schreibt sie in das Label `org.opencontainers.image.version`;
der Server übernimmt sie von dort. Kommt später ein Tag auf denselben Commit, ändert das das schon gebaute beta-Image nicht:
beta vergleicht daher nur Commits (stable vergleicht auch die Version).

- **stable:** `homesphere check` holt mit `git fetch --tags`, nimmt den höchsten SemVer-Tag (Tags wie `v1.0.0-rc.1` zählen
  nicht) und meldet ihn als verfügbar, wenn er neuer ist als die laufende Version. `homesphere update` checkt genau diesen
  Tag aus (detached, der Checkout muss sauber sein) und lädt das Image `…:<Tag ohne v>`.
- **Nie ein Downgrade:** Ein Release-Tag wird nur genommen, wenn er (1) neuer ist als die laufende Version
  (`MAJOR.MINOR.PATCH`; bei gleicher Nummer nur, wenn die laufende ein Vorabstand wie `-beta+abc` ist) **und** (2) der
  laufende Kern-Commit (`installed-commits`, bei einer frischen Installation ohne diese Datei der HEAD des Checkouts) ein
  Vorfahre des Tag-Commits ist (`git merge-base --is-ancestor`). Ein Tag auf einem älteren oder fremden Commit, etwa bei einer
  frischen Installation von `main` mit einem älteren Tag, nach einem Ausflug auf beta oder ein spät gesetzter Tag mit höherer Nummer,
  wird nie ausgecheckt: `update` meldet „Kein neueres Release“ und lässt den Kern (und das Host-Skript) wie er ist; `check` zeigt
  dann kein Ziel. Plugins werden trotzdem von `main` nachgezogen. `check` vergleicht Commits und (auf stable) die Version, genau wie `update`.
- **Mehrere Releases:** Geprüft wird in absteigender Versionsreihenfolge; angeboten wird das höchste Release, das beide Bedingungen
  erfüllt. Enthält der laufende Commit den Tag-Commit schon (frische Installation von `main`, beta liegt vor dem Release), gilt
  das als „nichts neuer“: kein Hinweis. Nur wenn ein höheres Release und der laufende Commit auseinandergelaufen sind (keiner enthält
  den anderen), ist es „blockiert“: `status.json` nennt es in `blocked_release` und `needs_attention` („Release vX.Y.Z liegt nicht
  auf dem laufenden Stand (anderer Zweig) – nicht installiert“), die Seite zeigt es an, und ein niedrigeres Release, das ein Nachfolger
  des laufenden Commits ist, wird trotzdem angeboten.
- **Version ohne `installed-version`:** Fehlt die Datei (frische Installation, noch nie von `homesphere` gebaut), leitet `homesphere` sie
  aus dem Checkout ab: das höchste enthaltene Release (genau darauf: `X.Y.Z`, sonst `X.Y.(Z+1)-beta+<Commit>`), ohne Release keine
  Angabe. So steht die Version nicht dauerhaft auf `0.0.0`; nach dem ersten Update steht sie in der Datei. Für einen Stand
  ohne Release-Version (`0.6.0-dev+…`) gibt es kein Image: `update` bricht ab und nennt `--build-local`.
- **Zurück auf beta:** Das lokale `main` muss ein Vorfahre von `origin/main` sein. Ist es abgewichen (lokale Commits oder
  umgeschriebene Historie), bricht `update` mit einer klaren Meldung ab. Es setzt bewusst nichts zurück (sicherer als ein
  automatisches `reset --hard`, das lokale Arbeit vernichten könnte); der Betreiber entscheidet, z. B. mit `reset --hard origin/main` im Kern-Checkout.
- **Verschobener Release-Tag:** Tags werden bewusst ohne `--force` geholt. Zeigt ein bereits bekannter Tag auf GitHub plötzlich
  auf einen anderen Commit, lehnt git ihn ab; `homesphere` übernimmt ihn nicht stillschweigend, sondern bricht ab (geschlossen
  statt vertrauensvoll): `update` endet mit Zustand „fehlgeschlagen“ und der Meldung „Release-Tag vX.Y.Z wurde auf GitHub
  verschoben – Update gestoppt, bitte prüfen“, `check` meldet „nichts verfügbar“, und `status.json` trägt den Text in
  `needs_attention`, den die Seite hervorgehoben zeigt. Das gilt auf beiden Kanälen. Auflösen von Hand: prüfen, ob der neue
  Zeiger rechtmäßig ist (GitHub-Release, Verlauf des Tags), dann im Kern-Checkout `git fetch --tags --force`; danach läuft
  das nächste `check` wieder normal. Signierte Tags (Signaturprüfung vor dem Auschecken) sind noch offen und kommen mit TP8.
- **Kanal wählen:** In der Oberfläche unter Verwaltung → System → Aktualisierung → „Kanal ändern“ (nur Admins; Audit
  `system.update_channel`). Dort stehen auch laufende Version und das neueste Release mit Link auf die Release-Hinweise. Die
  Oberfläche schreibt oder entfernt dazu die leere Marke `/opt/smarthome/data/core/update/channel-beta`; es gibt sie genau
  bei beta. Root prüft sie nur mit `find -P … -type f` (folgt keinem Link, liest sie nie).
- **Kanal auf dem Host festlegen:** `HOMESPHERE_CHANNEL=stable|beta` in der Umgebung oder in der root-eigenen Datei
  `/opt/smarthome/update.conf` (eine Zeile `HOMESPHERE_CHANNEL=beta`, `#`-Kommentare erlaubt). Die Datei wird nur gelesen,
  nie ausgeführt; sie muss eine reguläre Datei sein, root gehören und darf nicht für Gruppe oder andere beschreibbar sein,
  sonst bricht `homesphere` ab. Vorrang: Umgebung, dann `update.conf`, dann die Marke. Ist der Kanal so festgelegt, zeigt die
  Oberfläche einen Hinweis (`channel_pinned` in `status.json`) und „Kanal ändern“ ist gesperrt. Die systemd-Units setzen
  nur `SMARTHOME_DIR` und `HOMESPHERE_SRC`; ein dauerhaftes Festlegen gehört daher in `update.conf`.
- Die laufende Version steht in `/opt/smarthome/installed-version` (root, auch in jedem Snapshot, ein Rollback stellt sie mit zurück).
- **Rollback und Kanal:** Die Marke `channel-beta` liegt unter `data/` und ist damit Teil des Snapshots. Ein Rollback stellt also auch die damals gewählte Kanal-Einstellung wieder her (eine mit `update.conf` oder `HOMESPHERE_CHANNEL` festgelegte Wahl bleibt davon unberührt).

#### Release veröffentlichen

Es muss nichts hochgezählt werden; die Version kommt aus dem Tag. Auf dem getesteten Stand von `main`:

```sh
git tag v0.7.0
git push origin v0.7.0
```

[`.github/workflows/release.yml`](../.github/workflows/release.yml) läuft beim Tag `v*`: `go vet` und `go test` mit
`CGO_ENABLED=0`, die Web-Tests mit Node 22, dann baut und veröffentlicht [`image.yml`](../.github/workflows/image.yml) das
Image (`linux/amd64` und `linux/arm64`, Tags `X.Y.Z` und `vX.Y.Z`, `--build-arg VERSION=X.Y.Z`, OCI-Labels, Herkunftsbescheinigung),
und erst danach legt es das GitHub-Release mit generierten Notizen an: Ein veröffentlichtes Release hat also immer sein Image.
Ein Tag mit Suffix (`v0.7.0-rc.1`) wird ein Vorabrelease (mit Image) und vom stable-Kanal ignoriert. Danach sehen Server auf
stable das Release beim nächsten `check` (spätestens nach 6 Stunden, oder über „Jetzt prüfen“); `update` wartet, falls das Image
noch nicht fertig ist (siehe unten). [`images.yml`](../.github/workflows/images.yml) baut bei jedem Push auf `main` das beta-Image
(`:main`, `:sha-<Commit>`). Die Workflows brauchen keine eigenen Secrets (nur das `GITHUB_TOKEN` mit `packages: write`; `id-token`
und `attestations` nur im Job der Bescheinigung); die Aktionen sind per Commit-SHA gepinnt. Der erste ARM-Build läuft unter QEMU
(Zigbee2MQTT und die Laufzeitstufe werden in der Zielarchitektur gebaut) und dauert länger; der Build-Cache (`type=gha`) beschleunigt
die folgenden.

**Tag-Schutz empfohlen:** Server auf stable laden das Image zu allem, was als `v*` auf GitHub steht (der Server prüft zwar
das Revisions-Label gegen den Commit des Tags, aber ein verschobener oder untergeschobener Tag wäre trotzdem ein Release). Deshalb in den
Repository-Einstellungen unter Rules → Rulesets ein Tag-Ruleset für `v*` anlegen, das Löschen und Verschieben (Update) verbietet und das Anlegen auf Admins beschränkt.

#### Paket öffentlich machen

Pakete einer Organisation sind bei GitHub zunächst privat. Nach dem ersten Push (erster Lauf von `images.yml` oder `release.yml`)
einmalig: GitHub → Organisation Code-Sphere-Development → Packages → `homesphere` → Package settings → Change visibility →
Public. Außerdem unter „Connect repository“ das Repository HomeSphere verknüpfen (dann erscheint das Paket dort und erbt die
Berechtigungen). Ohne öffentliches Paket scheitert das Laden ohne Anmeldung mit `denied` oder `unauthorized`; `update` meldet das
nach der Wartezeit als „nicht verfügbar“.

Ablauf von `update`:

1. Kern nach Kanal (siehe unten: stable checkt das neueste Release aus, beta macht `git pull --ff-only` auf `main`), in
   jedem Plugin-Checkout `git pull --ff-only`. Bei lokalen Änderungen oder abgewichenem Branch bricht es ab, bevor etwas
   geändert ist. Läuft schon der gewünschte Stand, ist es fertig (`--force` lädt trotzdem erneut). Hat sich das Skript selbst
   geändert, installiert es die neue Fassung und macht mit ihr weiter. Alle Prüfungen (Vorfahre, kein Downgrade, verschobene
   Tags, blockierte Releases) laufen wie bisher vor dem Laden.
2. **Image laden** (Schritt `build` in `status.json`): `docker pull ghcr.io/code-sphere-development/homesphere:<X.Y.Z>`
   (stable) beziehungsweise `…:sha-<Commit von origin/main>` (beta), anonym. Dann prüft es die Labels: `…image.revision` muss der
   ausgecheckte Commit sein (bei stable der Commit des Tags) und `…image.version` die Release-Version (beta: `X.Y.Z-beta+<Commit>`).
   Stimmt etwas nicht, bricht es ab, ohne etwas zu ändern. Das Image läuft danach **per Digest festgelegt**
   (`…@sha256:…`; in `compose.yaml`, nicht über den beweglichen Tag). Ist das Image noch nicht da (der Workflow läuft noch),
   zeigt Schritt `wait` („Warte auf Image aus GitHub“) und `homesphere` versucht es alle 30 Sekunden bis zu 20 Minuten lang
   (`HOMESPHERE_IMAGE_POLL`, `HOMESPHERE_IMAGE_WAIT`); danach endet das Update mit der Meldung, dass das Image nicht verfügbar ist
   (Workflow noch nicht fertig oder fehlgeschlagen, Paket nicht öffentlich). Es baut **nie** automatisch auf dem Server.
   Plugin-Checkouts, die noch auf dem Server gebaut werden (Schritt `plugins`, siehe unten), baut es dabei in einem Go-Container, während
   die alte Version weiterläuft.
3. Stoppt den Kern und legt unter `/opt/smarthome/snapshots/<Zeitstempel>/` einen Snapshot an: `data/` (ohne die
   Sicherungen unter `data/core/backups`), `compose.yaml` (mit dem bisherigen Digest), `plugins-extra/`.
4. Stellt `compose.yaml` auf den neuen Digest um, setzt die neuen Plugins ein und startet.
5. Wartet, bis der Container `healthy` ist (`HOMESPHERE_HEALTH_TIMEOUT`, Standard 300 s). `unhealthy` oder ein Neustart durch Docker
   (`restart: unless-stopped`) beendet das Warten nicht vorzeitig; nur das Zeitlimit (oder ein toter Container) tut es. Wird er nicht gesund, spielt es
   den Snapshot zurück, startet den alten Stand und endet mit Exit-Code 1. Das fehlgeschlagene Image wird entfernt (nie das laufende oder eines, das ein behaltener Snapshot braucht).

Behalten werden die letzten drei Snapshots samt ihren Images (`HOMESPHERE_KEEP`; ältere Images werden samt Tag entfernt).
Jedes Update räumt zuerst halbfertige `snapshots/*.tmp` abgebrochener Läufe weg (unter dem Update-Lock). `homesphere` ruft nie
`docker builder prune` oder `docker system prune` auf: Docker-Daten außerhalb von HomeSphere bleiben unberührt.

**Rollback:** `rollback` spielt den neuesten Snapshot zurück (und entfernt danach das Image des zurückgerollten Updates, sofern es
weder läuft noch zu einem behaltenen Snapshot gehört), also genau den vorherigen Digest: Was seit diesem Update geändert
wurde (Geräte, Verlauf, Einstellungen), geht verloren; die Sicherungen bleiben. Fehlt das Image des Digests lokal, lädt Docker
es (anonym) aus der Registry nach. Pfade: `HOMESPHERE_SRC` (Standard `/opt/src`), `SMARTHOME_DIR` (Standard `/opt/smarthome`).
Test: `e2e/update-test.sh` (Debian-Container; Docker und die Registry sind nachgebaut, `ghcr.io` wird nie angesprochen).

**Notfallweg `--build-local`:** `sudo homesphere update --build-local` baut das Image wie früher auf dem Server aus dem
Checkout (`docker buildx build`, Tag `smarthome:<Commit>`, mit der Version, die der Kanal ergibt) und braucht dafür Docker
mit buildx und Internet (Basis-Images, Pakete). Nur für den Fall, dass GitHub oder `ghcr.io` nicht erreichbar sind oder ein Image fehlt;
er steht bewusst nicht im Hilfetext. Das so gebaute Image läuft unter dem lokalen Tag, nicht per Digest; das nächste normale
Update stellt wieder auf ein Registry-Image um.

**Plugin-Checkouts (veraltet):** Die eingebauten Plugins (Zigbee, Matter) sind Teil des Images. Plugin-Repositories als
Checkout unter `/opt/src/HSP-*` baut `homesphere update` weiterhin auf dem Server (in einem Go-Container, Image `golang:…`
von Docker Hub), solange es sie gibt, und gibt dabei einen Hinweis aus: besser das Plugin unter Verwaltung → Erweiterungen →
Plugins mit „Von GitHub installieren“ installieren und den Checkout entfernen (siehe
[Übergang eines von Hand eingebundenen Plugins](#übergang-eines-von-hand-eingebundenen-plugins-auf-github-z-b-tuya)).
Ohne solche Checkouts braucht der Server keinen Go-Container mehr. Daten werden dabei nie angefasst.

#### Aus der Oberfläche aktualisieren: `homesphere install-agent`

Verwaltung → System → Aktualisierung zeigt die laufende Version, den Update-Kanal, das neueste Release (mit Link auf die
Release-Hinweise), die letzte Prüfung, das Ergebnis des letzten Updates und die neuen Commits (neueste zuerst; auf stable bis
zum neuesten Release, auf beta bis `main`, höchstens 30). „Jetzt prüfen“ und „Jetzt aktualisieren“ (mit Bestätigung) stoßen die Arbeit auf dem
Host an; der Kern selbst hat keinen Zugriff auf den Host. Einmalig auf dem Server (als root):

1. In `/opt/smarthome/compose.yaml` beim Dienst `smarthome` unter `volumes:` ergänzen (neue Installationen haben die Zeile
   schon) und neu starten (`docker compose up -d`):

   ```yaml
         - ./update-status:/run/homesphere-update:ro
   ```

2. ```sh
   sudo homesphere install-agent     # systemd-Units installieren und aktivieren (prüft die Zeile aus Schritt 1)
   sudo homesphere uninstall-agent   # wieder entfernen
   ```

`install-agent` legt Units an: `homesphere-update.path` und `homesphere-check.path` (beobachten
`/opt/smarthome/data/core/update/` mit `PathChanged=`), `homesphere-update.service` (`update --yes --from-request`),
`homesphere-check.service` (`check --from-request`) und `homesphere-check.timer` mit `homesphere-check-timer.service`
(`check`: Prüfung 5 Minuten nach dem Start und alle 6 Stunden). Jede Unit setzt außerdem `HOME` (das Heimatverzeichnis von root, meist `/root`) und `PATH`
(`/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin`): git findet sonst `~/.gitconfig` nicht, und ohne den
Credential-Helper (`gh auth setup-git`, als root eingerichtet) scheitert der Zugriff auf private Plugin-Repositories wie
`HSP-Petlibro` mit `could not read Username for 'https://github.com'`; `gh` muss im `PATH` liegen. Jeder Dienst bearbeitet nur eine neue Datei `request`
beziehungsweise `check-request` (je eine eigene Marke); eine Datei mit einem Datum mehr als eine Minute in der Zukunft wird
ignoriert. Die Dienste und Pfad-Units haben bewusst kein Start- und Trigger-Limit: Ein erreichtes Limit würde die Pfad-Unit dauerhaft in `failed` setzen, und ein Lauf ohne neue Anforderung kostet nur ein `find`. Die Pfade stammen aus `SMARTHOME_DIR` und
`HOMESPHERE_SRC` zum Zeitpunkt der Installation (nur `A-Z a-z 0-9 . _ / -`). Ohne Agent bleiben die Knöpfe gesperrt und die
Seite verweist hierher. `uninstall-agent` stoppt die laufenden Dienste, entfernt die Units sowie `update-status/status.json` und `update-state/`; die
Oberfläche hält den Agenten spätestens 13 Stunden nach der letzten Prüfung für fehlend. Wird eine Anforderung innerhalb von
5 Minuten nicht abgeholt, meldet die Seite das (der Dienst kann bis dahin auf eine laufende Prüfung warten).

Sicherheit: Root schreibt, löscht und ändert nichts im Baum des Kerns (`data/core/…`), denn der Kern könnte jeden Pfad dort
durch einen Link ersetzen.

- **Status:** `homesphere` schreibt `status.json` nur nach `/opt/smarthome/update-status/` (root, 0755, atomar per
  Umbenennen). Der Container sieht das Verzeichnis nur lesend unter `/run/homesphere-update` (Umgebungsvariable
  `SMARTHOME_UPDATE_STATUS_DIR` ändert den Pfad). Der Kern liest die Datei begrenzt (64 KiB) und feldweise geprüft; fehlt sie,
  gibt es keinen Agenten.
- **Kanal:** Die Marke `data/core/update/channel-beta` ist eine Einstellung, keine Anforderung; der Kern räumt sie nicht auf.
  Der Kern folgt dort keinem Link (er ersetzt einen Link durch die Datei, ein Link zählt nicht als beta). Welcher Kanal
  gilt, entscheidet allein root (Umgebung, `update.conf`, Marke); `status.json` meldet ihn mit `channel`, `channel_pinned`,
  `current_version`, `target`, `latest_release` und `release_url`, vom Kern feldweise geprüft (die Release-URL nur, wenn sie
  zum Tag passt).
- **Anforderungen:** Der Kern schreibt `data/core/update/request` mit jeweils neuem Inhalt und räumt sie selbst auf (sobald
  das Update läuft, nach 25 Minuten spätestens, das ist länger als die Wartezeit des Dienstes auf die Sperre). Root betrachtet nur die Metadaten: „neu“ heißt eine reguläre Datei (`find -P`,
  folgt nie einem Link, auch nicht dem Verzeichnis), die jünger ist als die Marke `/opt/smarthome/update-state/last-request`
  (root). Den Inhalt liest er nie, es sind keine Befehle oder Parameter darin.
- Beim Start der neuen Version ist HomeSphere einige Minuten nicht erreichbar; die Seite lädt dann selbst neu. Startet sie
  nicht, rollt das Update automatisch zurück. `homesphere check` ändert die Checkouts nicht und vergleicht mit dem, was läuft (`installed-commits`, wie `update`), nicht mit dem
Checkout: Auch nach einem Force-Push oder einem fehlgeschlagenen Update, bei dem der Checkout schon vorn liegt, meldet es
„verfügbar“, solange der laufende Stand noch ein anderer ist (auf beiden Kanälen); bei „Update verfügbar“ zeigt die
  Systemgesundheit einen Hinweis.

Das Update lädt veröffentlichte Images (siehe oben). Die Schritte in `status.json` heißen `pull` (Änderungen holen),
`build` (Image laden), `wait` (Warte auf Image aus GitHub), `plugins`, `snapshot`, `switch` und `health`; die Seite zeigt sie auf Deutsch.

### Hinweise zum Update auf die Version ohne Hue, HA-Import und Simulator im Image

- **Hue, HA-Import (Home-Assistant-Brücke) und Simulator fehlen nach dem Update**, bis sie installiert sind: Sie sind
  nicht mehr im Image, sondern eigene Pakete (siehe [Plugins](#plugins)). Ihre Daten unter `<Datenverzeichnis>/plugins/<id>` (`hue`, `hass`, `simulator`) und ihre Konfiguration
  bleiben erhalten; nach der Installation (gleiche Plugin-ID) übernimmt das Plugin sie wieder.
- **Neu installiert startet ein Plugin nicht immer sofort:** Kommt es über den Marktplatz zurück, ist es zunächst
  **deaktiviert**; unter Verwaltung → Erweiterungen → Plugins aktivieren. Dann gilt wieder die alte Konfiguration. Wird
  es von Hand (`--plugin-dir`) wieder eingebunden, übernimmt es Aktivierungszustand und Konfiguration, wie sie
  gespeichert waren; war es aktiv, läuft es sofort wieder.
- **Geräte ohne Plugin bleiben als nicht erreichbare Geräte stehen**, auch auf Dashboards. Wer ein Plugin nicht wieder
  installiert, löscht dessen Geräte unter Verwaltung → Geräte.
- **Ohne Docker (systemd):** die alten Verzeichnisse `/opt/smarthome/plugins/simulator` und
  `/opt/smarthome/plugins/hass` (ggf. `hue`) löschen (nicht `<Datenverzeichnis>/plugins/<id>`), sonst laufen die alten
  Fassungen als eingebaute Plugins weiter und der Marktplatz lehnt die Installation ab.

### Übergang eines von Hand eingebundenen Plugins auf GitHub (z. B. Tuya)

Ein Plugin, das bisher über `plugins-extra` eingebunden war (auf dem Proxmox z. B. `HSP-Tuya`), wechselt so:
`HSP-Tuya` aus `/opt/src` entfernen, `homesphere update --force` (lädt das Image erneut und baut `plugins-extra` ohne Tuya neu), dann unter
Verwaltung → Erweiterungen → Plugins von GitHub installieren und aktivieren. Die Konfiguration bleibt erhalten (gleiche
Plugin-ID), das Plugin startet nach der Installation aber deaktiviert. Solange die alte Kopie in `plugins-extra` liegt,
lehnt die Installation die ID ab (siehe [Plugins](#plugins)).

### Hinweise zum Update auf die Version mit Marktplatz

- **Zwei-Faktor-Pflicht für Admins ist nach dem Update aus.** Bisher galt sie immer; jetzt ist sie die Einstellung
  `security.require_admin_2fa` (standardmäßig aus, siehe oben). Wer sie behalten will, schaltet sie unter Verwaltung →
  System → Systemeinstellungen wieder ein; eingerichtete zweite Faktoren bleiben und werden bei der Anmeldung weiter
  abgefragt.
- **Die Reihenfolge der Räume von Hand gibt es nicht mehr.** Räume stehen nach Etage (Ebene, dann Name) und darin nach
  Name (siehe [Räume und Etagen](#räume-und-etagen)); eine vorher gezogene Reihenfolge geht verloren.
- **Import eines alten YAML-Exports nimmt Räumen die Etage.** Ein `areas.yaml` aus der Zeit vor den Etagen hat kein
  `floor_id`; nach seinem Import stehen die darin genannten Räume unter „Ohne Etage“ (Details unter
  [Räume und Etagen](#räume-und-etagen)).
- **Datenbank-Wiederherstellung auf einen Stand vor einer Marktplatz-Installation** lässt die Dateien des danach
  installierten Plugins liegen (`<Datenverzeichnis>/market/plugins/<id>`, ggf. Daten unter `plugins/<id>`): Die
  zurückgespielte Liste kennt das Paket nicht, der Marktplatz bietet es daher nicht zum Entfernen an, das Plugin erscheint
  aber weiter unter Verwaltung → Erweiterungen → Plugins (deaktiviert, seine Konfiguration ist mit zurückgespielt). Entweder über den
  Marktplatz erneut installieren und dann entfernen, oder die Verzeichnisse bei gestopptem Dienst von Hand löschen.

## Ohne Docker (systemd)

Für das spätere Proxmox-LXC-Skript und Installationen ohne Docker. Bauen: `make web build-all` (Kern und Matter-Plugin; oder die Binaries aus einem
Image kopieren). Der Kern startet als **root**, damit er den Launcher für die Plugin-Isolation abspalten kann; er selbst
wechselt danach auf UID/GID 10000.

```sh
groupadd --gid 10000 smarthome
useradd --uid 10000 --gid 10000 --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin smarthome
install -o root -g root -m 0755 bin/smarthome /usr/local/bin/smarthome
for id in zigbee sun matter; do
  install -d -o root -g root -m 0755 /opt/smarthome/plugins/$id
  cp -R plugins/$id/. /opt/smarthome/plugins/$id/
done
chown -R root:root /opt/smarthome/plugins
chmod -R go-w /opt/smarthome/plugins          # die Plugin-Binaries behalten 0755
mkdir -p /var/lib/smarthome
```

`/etc/systemd/system/smarthome.service`:

```ini
[Unit]
Description=HomeSphere
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=/usr/local/bin/smarthome serve --data-dir /var/lib/smarthome --plugin-dir /opt/smarthome/plugins
# Exit-Code 75 nach einer bereitgelegten Wiederherstellung: neu starten.
Restart=on-failure
RestartSec=2

[Install]
WantedBy=multi-user.target
```

```sh
systemctl daemon-reload && systemctl enable --now smarthome
```

## Parallelbetrieb zu Home Assistant

Die Brücke (Plugin `hass`) liest Geräte und Zustände aus Home Assistant und startet im Modus **„nur lesen“**: Befehle
gehen dann nicht an HA. An HA wird nichts verändert außer dem eigenen Benutzer und dessen Token.

1. In HA einen eigenen Benutzer anlegen (z. B. `smarthome`). Er muss **Administrator** sein: die Registry-Schnittstellen
   (Geräte, Entitäten, Bereiche), die die Brücke liest, sind in HA nur für Admins freigegeben. Ohne Admin-Recht meldet die
   Brücke „HA-Benutzer braucht Admin-Rechte“ und versucht es mit Backoff erneut.
2. Mit diesem Benutzer in HA anmelden → Profil → Sicherheit → „Langlebiges Zugriffstoken“ erstellen.
3. In HomeSphere das Plugin `hass` (HA-Import) installieren (siehe [Plugins](#plugins)), dann Verwaltung → Erweiterungen →
   Plugins → Home Assistant: URL (z. B. `http://192.168.178.44:8123`) und Token eintragen,
   Modus „nur lesen“ lassen, Plugin aktivieren. Das Token wird verschlüsselt gespeichert und nie wieder angezeigt.
4. Erst wenn alles passt, kann der Modus auf „steuern“ gestellt werden.

**Achtung:** Das Token gehört einem HA-Administrator und erlaubt damit **volle Kontrolle über Home Assistant** – der
Modus „nur lesen“ ist eine Einstellung von HomeSphere, keine Einschränkung des Tokens. Wird die Brücke nicht mehr gebraucht
oder besteht der Verdacht, dass Server, Sicherung oder Wiederherstellungsschlüssel in fremde Hände gelangt sind: das
Token in HA widerrufen (Profil → Sicherheit → Langlebige Zugriffstoken → löschen) bzw. den HA-Benutzer deaktivieren.

Ist HA nicht erreichbar, startet der Kern trotzdem; HA-Geräte stehen auf „unbekannt“ bzw. „nicht erreichbar“, die Brücke
verbindet sich mit Backoff neu (Gesundheit: `bridge_disconnected`).

## Reverse Proxy (Zoraxy)

HTTPS kommt im Fundament über einen Reverse Proxy (bei Collin Zoraxy):

1. In Zoraxy einen Proxy-Host anlegen, Ziel `http://<IP des HomeSphere-Servers>:8080`; WebSockets müssen durchgereicht werden
   (Zoraxy macht das von sich aus). Den `Host`-Header unverändert lassen.
2. In HomeSphere unter Verwaltung → Einstellungen → „Vertrauenswürdige Proxys“ (`trusted_proxies`) die Adresse von Zoraxy
   eintragen (Adresse oder CIDR, z. B. `192.168.178.10`).

Warum Schritt 2 nötig ist: Nur von eingetragenen Proxys glaubt der Kern `X-Forwarded-For` und `X-Forwarded-Proto`.
Ohne Eintrag

- stehen im Protokoll die Adresse des Proxys statt der echten Client-IPs, und die Anmelde-Drosselung trifft alle zugleich;
- hält der Kern die Verbindung für `http`, während der Browser `https://…` als Origin sendet – **ändernde Anfragen aus dem
  Browser (Anmelden, Schalten, Speichern) werden dann mit 403 abgelehnt**; Cookies bekommen kein `Secure`.

**Abgeschottete Rahmen (Marktplatz-Plugins, Widget-Pakete)** brauchen beides ebenfalls: Ihre Sicherheitsrichtlinie (CSP)
nennt die Adresse, unter der der Browser die Plattform aufruft, gebildet aus dem `Host`-Header und – nur von eingetragenen
Proxys – `X-Forwarded-Proto`. Schreibt der Proxy den `Host` um (z. B. auf die interne IP) oder fehlt `trusted_proxies`,
lädt der Rahmen seine Skripte nicht (Plugin-Seite bzw. Widget bleibt mit Fehler leer).

Weitere Origins (z. B. ein zweiter Name) erlaubt `allowed_origins`. Die Ersteinrichtung geht nicht über den Proxy-Namen,
sondern nur über IP-Adresse, `localhost` oder `.local` (siehe oben). Ein Zugriff von außen über `http` (ohne TLS) erscheint
in der Gesundheit als `insecure_external_access`.

## Datensicherung und Wiederherstellungsschlüssel

Alles liegt in `/opt/smarthome/data` (Container: `/data`). Tägliche Sicherung um 03:30 (einstellbar), 7 Sicherungen
bleiben erhalten, optional zusätzlich auf ein eingehängtes NAS-Ziel. Wichtig: `secret.key` wird **nicht** mitgesichert –
den **Wiederherstellungsschlüssel** einmal abrufen (Verwaltung → Datensicherung bzw. `POST /api/v1/admin/recovery-key`) und
getrennt von den Sicherungen aufbewahren. Ohne ihn sind Plugin-Passwörter und 2FA-Geheimnisse einer Sicherung auf einer
anderen Installation nicht lesbar.

Details zu Zeitplan, Wiederherstellen (Exit-Code 75 + Restart-Policy), Umzug auf eine andere Installation und
Export/Import als YAML: [betrieb/datensicherung.md](betrieb/datensicherung.md).

Nicht in der Datenbanksicherung (und nicht im YAML-Export) sind die **Widget-Pakete**: Sie liegen als Dateien unter
`<Datenverzeichnis>/core/widgets/`. Die Layouts, die sie verwenden, sind gesichert. Für eine vollständige Sicherung das
ganze Datenverzeichnis mitsichern (z. B. `/opt/smarthome/data` auf das NAS) oder die Pakete nach einer Wiederherstellung
bzw. einem Umzug erneut hochladen; bis dahin zeigen ihre Kacheln einen Fehlerhinweis, bleiben im Layout und stören das
Speichern nicht, solange sie unverändert bleiben. Ebenso nur als Dateien liegen die **Hintergrundbilder** der Dashboards
unter `<Datenverzeichnis>/core/dashboards/backgrounds/`; ohne sie zeigt ein Dashboard keinen Hintergrund.

Der **Kiosk-Modus** ist eine Einstellung des Endgeräts und steckt in der Datenbanksicherung. Achtung beim Übernehmen
von Einstellungen (Einstellungen → Meine Endgeräte → „Einstellungen kopieren nach“): Kiosk-Modus, Leerlaufzeit und
Abdunkel-Zeitfenster werden mit den übrigen Endgerät-Einstellungen kopiert – wer die Einstellungen eines Wanddisplays
auf das Handy kopiert, schaltet dort den Kiosk-Modus ein.

## Ausgesperrt? Wege aus einer Sperre

Nach 5 Fehlversuchen (Passwort, 2FA-Code, PIN) in 15 Minuten ist ein Konto 15 Minuten gesperrt (einstellbar:
`lockout_threshold`, `lockout_window`, `lockout_duration`).

1. **Warten**, bis die Sperre abläuft.
2. **Vertrautes Gerät:** Ein Browser, auf dem sich der Benutzer schon vollständig angemeldet hat, wird von der Sperre nicht
   blockiert – eine Sperre durch Fremde sperrt den Besitzer also nicht von seinen eigenen Geräten aus.
3. **Ein anderer Admin** entsperrt in der Verwaltung (Benutzer → Entsperren, `POST /api/v1/admin/users/{id}/unlock`).
   Verlorene 2FA: Admin setzt sie zurück (`POST /api/v1/admin/users/{id}/totp/reset`), oder der Benutzer meldet sich mit
   einem Wiederherstellungscode an.
4. **Mit Zugriff auf den Server** (auch für den letzten Admin):

   ```sh
   docker exec -u 10000 smarthome smarthome unlock <benutzername> --data-dir /data
   ```

   Ohne Docker: `sudo -u smarthome smarthome unlock <benutzername> --data-dir /var/lib/smarthome`. Der Befehl muss als
   Besitzer der Datenbank (UID 10000) laufen – als root würde er Dateien anlegen, die der Kern nicht mehr öffnen kann; er
   lehnt das deshalb ab. Er funktioniert auch bei laufendem Server und wird protokolliert.

## Plugins

Eingebaut (im Image und mit `make build-all` unter `plugins/`) sind **Zigbee**, **Matter** und **Sonne**. **Hue**, **HA-Import**
(Plugin `hass`, die Home-Assistant-Brücke) und der **Simulator** liegen in eigenen Repositories (`HSP-Philips-Hue`,
`HSP-HA-Import`, `HSP-Simulator`). Dort baut `make package` die Pakete je Plattform
(`dist/<id>-<version>-<os>-<arch>.tar.gz`); auf drei Wegen kommen sie in eine Installation:

- **Von GitHub:** Verwaltung → Erweiterungen → Plugins → „Von GitHub installieren“, Adresse des (öffentlichen)
  Repositories eintragen (`https://github.com/owner/repo` oder `owner/repo`) und das Vertrauen ausdrücklich bestätigen.
  Installiert wird das Paket des neuesten Releases (kein Pre-Release): das einzige Asset, dessen Name auf
  `-<os>-<arch>.tar.gz` der eigenen Plattform endet (z. B. `…-linux-amd64.tar.gz`), sonst das einzige auf `-any.tar.gz`.
  Das Plugin startet **deaktiviert**; Aktivierung und Konfiguration wie bei jedem anderen. Alle 6 Stunden sucht HomeSphere
  nach neuen Releases; aktualisiert wird nur auf Klick („Aktualisieren auf …“), Aktivierung und Konfiguration bleiben.
  „Entfernen“ lässt Konfiguration und Daten stehen. GitHub-Releases sind **nicht signiert**: das Paket läuft als
  Programm auf dem Server, daher nur Repositories, denen du vertraust (nur Admins; keine privaten Repositories, kein
  Token). Eine Plugin-ID gehört entweder dem Marktplatz oder GitHub; eingebaute und per `--plugin-dir` eingebundene
  Plugins haben Vorrang (erst aus dem Verzeichnis nehmen). Nach einer Datenbank-Wiederherstellung fehlen die Dateien:
  der Eintrag erscheint mit „Dateien fehlen“, „Aktualisieren auf …“ holt sie neu, das Plugin kommt aber, wie bei der
  Marktplatz-Wiederherstellung, **deaktiviert** zurück (seine gespeicherte Konfiguration bleibt); danach wieder aktivieren.
  Ein Update bei vorhandenen Dateien behält dagegen den Aktivierungszustand.
- **Eigene Marktplatz-Quelle:** die Pakete in einer eigenen Quelle veröffentlichen (siehe [Private Quellen](#private-quellen))
  und unter Verwaltung → Erweiterungen → Marktplatz installieren.
- **Von Hand:** Das Plugin muss für Linux gebaut sein; `make package` im Plugin-Repository liefert dafür Archive für
  `linux/amd64` und `linux/arm64` (`dist/<id>-<version>-linux-<arch>.tar.gz`). Das Archiv wird in ein eigenes Verzeichnis
  entpackt, je Plugin ein Unterverzeichnis `<id>/` mit `plugin.yaml` und dem Programm, und dem Kern mit einem weiteren
  `--plugin-dir` gegeben (die Option darf mehrfach stehen). Das Verzeichnis muss wie die eingebauten root gehören und für
  niemanden sonst beschreibbar sein (siehe [Plugin-Isolation](#plugin-isolation)).
  - **Docker:** Das Verzeichnis als zusätzliches Volume einbinden und den Pfad hinter dem Image-Namen angeben (der
    Einstiegspunkt reicht weitere Argumente an `smarthome serve` durch). In `compose.yaml` beim Dienst `smarthome`:

    ```yaml
    volumes:
      - ./data:/data
      - ./plugins-extra:/opt/smarthome/plugins-extra:ro   # <id>/plugin.yaml, root-eigen, nicht für andere beschreibbar
    command: ["--plugin-dir", "/opt/smarthome/plugins-extra"]
    ```

    Vorher auf dem Host `sudo chown -R root:root plugins-extra && sudo chmod -R go-w plugins-extra`.
  - **systemd:** `--plugin-dir /pfad/zum/verzeichnis` zusätzlich in `ExecStart` eintragen.

Ob ein neues Plugin sofort läuft, hängt vom Weg ab: eingebaute Plugins (Zigbee, Matter, Sonne) starten bei der ersten Installation aktiviert, alle
anderen sind zunächst deaktiviert: unter Verwaltung → Erweiterungen → Plugins konfigurieren und aktivieren.

### Sonne

Das eingebaute Plugin `sun` legt das Gerät **Sonne** an: Sonne über dem Horizont (an, solange die Elevation über −0,833°
liegt), Elevation und Azimut (jede Minute), Phase (Nacht, astronomische, nautische, bürgerliche Dämmerung, Tag), die
Zeiten des Tages (Morgendämmerung astronomisch/nautisch/bürgerlich, Sonnenaufgang, Sonnenmittag, Sonnenuntergang,
Abenddämmerung bürgerlich/nautisch/astronomisch), nächster Sonnenaufgang und -untergang sowie die Tageslänge in Minuten.
Dazu kommt das Ereignis **Sonnenereignis**; es feuert zum Zeitpunkt jeder dieser Zeiten (`astronomical_dawn`,
`nautical_dawn`, `civil_dawn`, `sunrise`, `solar_noon`, `sunset`, `civil_dusk`, `nautical_dusk`, `astronomical_dusk`) und
lässt sich in Automationen als Ereignisauslöser des Geräts verwenden (der Auslöser „Sonnenstand“ der Automationen bleibt
daneben bestehen; beide nutzen dieselbe Berechnung, `internal/solar`).

Das Plugin braucht den **Standort des Zuhauses** (Verwaltung → Einstellungen → Standort und Zeit) und rechnet alles lokal
nach dem NOAA-Verfahren (auf etwa eine Minute genau außerhalb der Polarkreise), ohne Netzwerkzugriff und ohne eigene
Konfiguration. Ohne Standort ist das Gerät „nicht erreichbar“ mit dem Hinweis „Standort fehlt“; ein geänderter Standort
gilt sofort. Ereignisse, die in der Zeit ohne Standort, vor dem Start oder bei einem Sprung der Uhr von mehr als 15
Minuten (Standby des Rechners) liegen, werden nicht nachgeholt. Zeiten, die es an einem Tag nicht gibt (Polartag und
Polarnacht, Dämmerungen im Hochsommer), sind „nicht erreichbar“ mit dem Grund.

Der Standort geht nur an Plugins, die im Manifest `needs: [location]` angeben (Breite, Länge und Zeitzone im Welcome und
als `LocationChanged` bei Änderungen); alle anderen Plugins sehen ihn nie. Siehe `Client.Location` im Go-SDK.

## Plugin-Isolation

Jedes Plugin läuft als eigener Prozess unter eigener UID (ab 20000), ohne Zugriff auf Datenbank, Schlüssel oder die Daten
anderer Plugins. Voraussetzungen:

- **Start als root unter Linux** ohne `--dev`. Der Kern spaltet dann den Launcher ab (bleibt root, startet nur Plugins) und
  wechselt selbst auf UID/GID 10000. Im Container ist das der Normalfall.
- **Plugin-Verzeichnisse gehören root** und sind für niemanden sonst beschreibbar – das Verzeichnis, `plugin.yaml` und das
  Programm (im Image: Verzeichnisse 0755, Dateien 0644, Programme 0755). Der Launcher startet nur, was root allein
  kontrolliert; ein Verzeichnis, das diese Bedingung verletzt, wird abgelehnt.
- **`CGO_ENABLED=0`** beim Bauen: Nur so kann der Launcher `no_new_privs` für alle Threads setzen (vererbt an jedes
  Plugin). Die Release-Builds (`make build`, Image) bauen so.

Fehlt eine Voraussetzung (z. B. Start als normaler Benutzer oder `--dev`), laufen die Plugins als Kindprozesse mit den
Rechten des Kerns; die Gesundheit meldet `plugin_isolation_disabled`.

Datenverzeichnis mit Isolation: `<data>` root 0711, `core/` (Datenbank, Schlüssel, Sicherungen) UID 10000 0700,
`run/`, `launcher/`, `plugins/` root; die Plugins haben je ein eigenes Verzeichnis unter `plugins/<id>/`. Der Kern legt
und prüft das selbst an – das Datenverzeichnis nie rekursiv `chown`en.

## Zigbee, Matter, Hue

Drei Plugins binden Funk- und Herstellersysteme an: **Zigbee** (über Zigbee2MQTT), **Matter** und **Philips Hue**
(direkt an der Bridge). Zigbee und Matter sind im Image enthalten, Hue wird erst installiert (siehe [Plugins](#plugins)).
Die eingebauten Plugins Zigbee und Matter starten beim ersten Start bereits aktiviert; Hue wird nach der ersten Installation zunächst deaktiviert angelegt: Verwaltung → Erweiterungen → Plugins → Plugin wählen, konfigurieren, aktivieren. Alle Verwaltungsseiten brauchen die Rolle Administrator.

Die Einrichtungsschritte in diesem Abschnitt gelten für die Web-Oberfläche; die Seite **Verwaltung → Hardware** zeigt
vorab, was der Rechner bietet (siehe [Hardware-Seite](#hardware-seite)).

**Gerät hinzufügen:** Zentraler Einstieg ist der Knopf „Gerät hinzufügen“ unter Verwaltung → Geräte & Dienste →
Integrationen. Der Dialog listet jede Integration, die Geräte hinzufügen kann (Funk & Netzwerk zuerst), mit ihrem Zustand
und führt auf deren Kopplungsseite; nicht aktive Integrationen führen zur Plugin-Liste. Ein Plugin meldet sich dafür im
Manifest mit `ui.add_device` an (`page` – eine seiner Seiten –, `title` und `description` auf Deutsch und Englisch,
`icon`, optional `only_enabled: true`, um den Eintrag bei deaktiviertem Plugin auszublenden).

**Plugin-Logo:** Ein Plugin kann mit dem optionalen Manifest-Feld `logo: ui/logo.svg` sein Markenlogo mitbringen (Pfad
relativ zum Plugin-Paket, ohne `..`, Datei vorhanden, Endung `.svg`, `.png` oder `.webp`, höchstens 256 KiB). Ein
ungültiges Logo wird mit einer Warnung im Log ignoriert, das Plugin lädt trotzdem. Der Kern liefert es unter
`GET /api/v1/plugins/<id>/logo` an Administratoren und an Nutzer, denen das Plugin etwas anbietet (mit
`Content-Security-Policy: default-src 'none'; style-src 'unsafe-inline'; sandbox`, `nosniff` und ETag); die Oberfläche
zeigt es nur als `<img>` und fällt ohne Logo (oder bei Ladefehler) auf das farbige Symbol zurück. Die Listen
(`GET /plugins`, `GET /admin/plugins`, Hinzufügen-Dialog) tragen die Adresse als `logo_url`. Nur Logos verwenden, die man
nutzen darf (z. B. Simple Icons, CC0); die Marken gehören ihren Inhabern.


### MQTT-Broker

Der eingebaute MQTT-Broker hört auf `127.0.0.1:1883` (optional auch im Heimnetz, Verwaltung unter Administration → MQTT-Broker). Externe Konten werden nach 10 falschen Passwörtern pro Minute von derselben Adresse bzw. 20 pro Minute für denselben Benutzernamen vorübergehend gesperrt; die Zugänge der Plugins sind davon nicht betroffen.

- **Anmeldung ist immer nötig.** Plugins (Zigbee im Modus `builtin`) bekommen bei jedem Start eigene, kurzlebige
  Zugangsdaten und dürfen nur unter ihrem `base_topic` schreiben und lesen. Dafür ist nichts einzurichten.
- **Externe Konten** (Verwaltung → MQTT-Broker → Konto anlegen) brauchen nur Programme außerhalb der Plattform: Name,
  Passwort (mindestens 12 Zeichen, wird nur als Hash gespeichert) und Zugriffsregeln als Topic-Muster mit Lesen/Schreiben.
  Ohne Regel hat ein Konto keinen Zugriff. Anlegen, Ändern und Löschen stehen im Audit-Protokoll.
- **Listener im Heimnetz (optional):** Standardmäßig ist der Broker nur lokal erreichbar. Der Schalter „Im Heimnetz
  erreichbar“ (Port wählbar, Standard 1883) öffnet ihn zusätzlich im LAN; die Änderung gilt nach einem Neustart. Er wird
  für **Variante B** gebraucht: Home Assistant (und dessen Zigbee2MQTT) nutzt dann den Broker dieser Plattform. Dafür ein
  externes Konto für HA anlegen (Regel `zigbee2mqtt/#` lesen und schreiben, plus ggf. `homeassistant/#`), in HA als
  MQTT-Server eintragen und lange Passwörter wählen, denn im Heimnetz schützt den Broker nur die Anmeldung. Wer den Broker
  nicht braucht, lässt den Schalter aus.
- Retained-Nachrichten (z. B. Zigbee2MQTT-Zustände) bleiben über einen Neustart erhalten.
- **Topic-Trennung der Plugins:** Jedes Plugin darf nur die Topic-Präfixe aus seinem Manifest (`mqtt_topics`, das erste
  ersetzt durch `base_topic`). Überschneiden sich die Präfixe zweier Plugins (gleich oder eines liegt unter dem anderen),
  startet keines von beiden (Status „fehlgeschlagen“ mit Grund); ein `base_topic`, das in die Präfixe eines anderen
  Plugins fällt, wird ignoriert (Warnung im Plugin-Log, Standard-Topic gilt). Die Sitzungszugänge der Plugins sehen keine
  `$SYS`-Topics des Brokers.
- **Grenzen gegen Missbrauch:** Ein MQTT-Paket darf höchstens 4 MiB groß sein (genug für `bridge/devices` von weit über
  100 Zigbee-Geräten); eine neue Verbindung muss sich innerhalb von 10 Sekunden anmelden, sonst wird sie getrennt.
  Getrennte persistente Sitzungen werden höchstens einen Tag aufbewahrt.

### Zigbee: Betriebsarten und Stufen

Das Zigbee-Plugin hat zwei **Betriebsarten** (Einstellung `mode`):

- **`builtin` (mitgeliefert):** Das Plugin startet Zigbee2MQTT selbst und verwaltet es. Dafür braucht der Container den USB-Stick (siehe unten). Das ist der Weg für ein neues Zigbee-Netz.
- **`external` (vorhandenes Zigbee2MQTT):** Zigbee2MQTT läuft schon anderswo (z. B. als Home-Assistant-Add-on oder auf einem anderen Rechner) und bleibt dort der Besitzer des Sticks und des Netzes. Das Plugin verbindet sich nur mit dem MQTT-Broker, an dem Zigbee2MQTT hängt (`mqtt_url`, `mqtt_username`, `mqtt_password`, `base_topic`) und liest Geräte und Zustände von dort.

Die **Stufe** (`level`) legt fest, was die Plattform tun darf:

| Stufe | Bedeutung | Standard für |
|---|---|---|
| `read_only` | nur lesen: Geräte und Zustände anzeigen, nichts senden | |
| `control` | zusätzlich steuern (Lampen schalten, Werte setzen) | `external` |
| `manage` | zusätzlich koppeln, umbenennen, entfernen, Einstellungen und Firmware verwalten | `builtin` |

Die Einstellung `restore_settings` (`auto`, `ask`, `off`; Standard `auto`) bestimmt, ob die Einstellungen eines Geräts (z. B. Helligkeit beim Einschalten) nach dem erneuten Koppeln automatisch wiederhergestellt werden, erst nachgefragt wird oder gar nicht.

#### Fall: Home Assistant mit Zigbee2MQTT bleibt, HomeSphere liest und steuert mit

Wer Zigbee2MQTT in Home Assistant betreibt (Mosquitto-Add-on im selben HA), ändert dort fast nichts. Der Stick bleibt in HA, HA und Zigbee2MQTT laufen weiter wie bisher. Schritte:

1. In HA: Einstellungen → Personen → Benutzer einen **eigenen Benutzer für die Plattform** anlegen (z. B. `smarthome`, nur für Mosquitto; kein Administrator nötig). Das Mosquitto-Add-on nutzt die HA-Benutzer für die Anmeldung. Das ist die einzige Änderung in HA.
2. In HomeSphere: Plugins → Zigbee: Betriebsart **`external`**, `mqtt_url` = `mqtt://<IP von HA>:1883`, Benutzer und Passwort aus Schritt 1, `base_topic` wie in Zigbee2MQTT (Standard `zigbee2mqtt`).
3. Stufe **`control`** (so voreingestellt): HomeSphere sieht alle Geräte und kann sie steuern, aber nichts koppeln oder entfernen; das bleibt in Zigbee2MQTT bzw. HA. Wer erst nur zuschauen will: `read_only`.
4. Plugin aktivieren. Fehlt das Zigbee-Netz, prüfen, ob Zigbee2MQTT läuft (die Geräte stehen sonst auf „nicht erreichbar“ mit dem Grund `bridge_offline`).

Ein späterer Umzug des Sticks aus der HA-VM in diesen Rechner („Variante B“, HA nutzt dann den Broker von HomeSphere) ist ein eigener, begleiteter Schritt; siehe [MQTT-Broker](#mqtt-broker).

### Zigbee: eingebauter Modus

Im Modus `builtin` startet das Zigbee-Plugin Zigbee2MQTT (im Image unter `/opt/zigbee2mqtt`, mit eigenem Node.js) als
Kindprozess und verbindet es mit dem eingebauten MQTT-Broker; die Zugangsdaten gelten pro Plugin-Sitzung und werden bei
jedem Start neu in die Konfiguration geschrieben. Ein Neustart des Plugins startet auch Zigbee2MQTT neu; stürzt es ab,
startet das Plugin es mit wachsender Wartezeit (1 s bis 5 min) neu.

- **USB-Stick durchreichen:** Der Container braucht das Gerät, z. B. in `compose.yaml`
  `devices: ["/dev/serial/by-id/usb-…:/dev/serial/by-id/usb-…"]`, und in der Plugin-Konfiguration den Eintrag
  `serial_port` mit genau diesem Pfad (stabile `by-id`-Pfade statt `/dev/ttyUSB0`). Die automatische Erkennung braucht
  `udevadm`, das im Image fehlt; `serial_port` deshalb immer setzen. Das Plugin-Programm läuft unter eigener UID; der
  Launcher gibt ihm die Gruppen der Geräte unter `/dev/serial/by-id/` (und `dialout`), nie die Gruppe von root. Das Gerät
  deshalb unter `/dev/serial/by-id/` einhängen und nicht root-only lassen.
- **Daten:** `<data>/plugins/zigbee/z2m/` (`configuration.yaml`, `secret.yaml`, `database.db`, Zustandsdateien).
  Die Konfigurationsdatei wird bei jedem Start im Kern (Zugang, Port, Basis-Topic) überschrieben, alles, was
  Zigbee2MQTT selbst darin ablegt (Gerätenamen, PAN-ID), bleibt erhalten. Den **Kanal** (`channel`) schreibt das Plugin
  nur in eine neue Konfiguration: ein bestehendes Netz (auch ein umgezogener Stick) behält seinen Kanal, eine abweichende
  Einstellung meldet das Plugin-Log als Warnung. Ein Kanalwechsel nimmt alle Geräte vom Netz; wer ihn wirklich will,
  ändert `advanced.channel` in `configuration.yaml` selbst und koppelt die Geräte neu.
- **Netzwerkschlüssel sichern:** `secret.yaml` enthält den Schlüssel des Zigbee-Netzes. Er wird einmal erzeugt und nie
  geändert; wer ihn (und `database.db`) verliert, muss alle Geräte neu anlernen. Die Datensicherung des Kerns sichert die
  Plugin-Verzeichnisse nicht: `<data>/plugins/zigbee/z2m/` selbst sichern (z. B. bei gestopptem Container kopieren) und wie
  ein Geheimnis behandeln; die Berechtigungen (0600) nicht lockern.
- **Zigbee2MQTT fehlt** (z. B. beim Start ohne Image, `SMARTHOME_Z2M_DIR` zeigt ins Leere): Das Plugin meldet einen Fehler
  im Log und alle Geräte als nicht verfügbar (`coordinator_offline`). Node.js wird über `SMARTHOME_NODE`, den `PATH` oder
  `/usr/local/bin/node` gefunden.
- Lizenzen der mitgelieferten Programme: `THIRD_PARTY.md` (Zigbee2MQTT steht unter GPL-3.0 und läuft als eigenes Programm).

### Matter

Das Matter-Plugin ist ein eigener Matter-Controller (matter.js). Es öffnet nur die Sockets, die Matter selbst braucht
(UDP-Port für den Betrieb, mDNS), keinen Web-Server.

- **Host-Netzwerk ist Pflicht** (`network_mode: host`, im Installer und in `compose.yaml` schon so): Matter braucht IPv6
  und Multicast/mDNS im Heimnetz. Im Bridge-Netzwerk von Docker werden Geräte nicht gefunden.
- **Gerät aus einer anderen Plattform übernehmen (teilen):** Das Gerät bleibt in Home Assistant, Apple Home oder der
  Aqara-App gekoppelt (Matter erlaubt mehrere Verwaltungen). Dort „Gerät teilen“ / „Kopplungsmodus aktivieren“ wählen; die
  App zeigt einen Kopplungscode (Zahlencode oder QR). In HomeSphere: Plugins → Matter → Gerät hinzufügen und den Code
  eingeben. Der Code gilt nur kurze Zeit.
- **Umgekehrt** („Teilen“-Schaltfläche am Gerät in HomeSphere) erzeugt einen Code für eine andere App; das Gerät bleibt
  in HomeSphere gekoppelt.
- **Thread-Geräte** brauchen einen **Thread-Border-Router** im Heimnetz (z. B. Aqara M3, HomePod, Apple TV, Nest Hub). Ohne
  ihn funktionieren nur WLAN- und Ethernet-Geräte. Die [Hardware-Seite](#hardware-seite) zeigt, ob einer gefunden wurde.
- Tasten kommen als Ereignisse (`press`, `double_press`, `triple_press`, `long_press`, `long_release`); Matter-Ereignisse
  gehen auch bei kurzem Verbindungsabriss nicht verloren.
- Die Matter-Zugangsdaten (Fabric) liegen im Datenverzeichnis des Plugins unter `<data>/plugins/matter/`. Sie gehören nicht zur Datensicherung des Kerns:
  das Verzeichnis selbst sichern und wie ein Geheimnis behandeln; ohne sie müssen alle Geräte neu gekoppelt werden.

### Hue

Das Hue-Plugin (eigenes Paket, siehe [Plugins](#plugins)) spricht direkt mit der Hue-Bridge (CLIP v2), ohne Cloud.

1. Plugins → Hue: Adresse der Bridge eingeben (oder suchen lassen) und **Koppeln** wählen.
2. Innerhalb von 30 Sekunden die **runde Link-Taste** oben auf der Bridge drücken. Das Plugin erhält einen Schlüssel und
   speichert ihn **unverschlüsselt** in seinem Datenverzeichnis (`<data>/plugins/hue/hue.json`, nur für das Plugin
   lesbar, 0600); Geräte erscheinen danach von selbst. Wer den Schlüssel hat, steuert die Bridge im Heimnetz: die Datei
   wie ein Geheimnis behandeln. Sie gehört nicht zur Datensicherung des Kerns (nach Verlust einfach neu koppeln).
3. **Die Bridge wird beim ersten Koppeln an ihren Schlüssel gebunden (Pinning).** Die Bridge hat ein eigenes Zertifikat; das
   Plugin merkt es sich und vertraut später nur diesem. Wird die Bridge zurückgesetzt oder ersetzt (neues Zertifikat),
   verweigert das Plugin die Verbindung. Dann die Bridge im Plugin entfernen und **neu koppeln**.

### Hardware-Seite

Verwaltung → **Hardware** (nur Administratoren) zeigt, was der Rechner bietet, und prüft sich beim Start und alle 60
Sekunden neu („Neu suchen“ erzwingt es):

- **Zigbee:** gefundene Sticks (USB unter `/dev/serial/by-id/`) und Netzwerk-Koordinatoren mit erkanntem Typ. „Zigbee
  aktivieren“ stellt das Plugin mit genau diesem Anschluss auf `builtin` und schaltet es ein; automatisch passiert nie
  etwas. Ohne Stick steht dort, wie er in den Container kommt, oder dass ein vorhandenes Zigbee2MQTT genutzt werden kann.
- **Matter:** je Voraussetzung eine Ampel (IPv6, Multicast, Thread-Border-Router) mit Klartext.

Sticks reicht der Installer durch: im Terminal fragt er für jeden gefundenen Stick „Zigbee-Stick … durchreichen? [J/n]“
und trägt ihn bei „Ja“ als aktiven `devices:`-Eintrag in `compose.yaml` ein; ohne Terminal oder mit `--yes` bleibt er
auskommentiert. Eine vorhandene `compose.yaml` ändert der Installer nie; dann den Eintrag selbst ergänzen und
`docker compose up -d` ausführen.

## Apps

Apps sind Web-Anwendungen neben den Dashboards (z. B. Uptime Kuma, Grafana, ein NAS-Dashboard). Der Kern leitet sie durch,
prüft bei jeder Anfrage Sitzung und Recht und meldet den Benutzer per Einmal-Ticket an der App an; die App sieht die
Plattform-Cookies (`sh_…`) nie. Zwei Arten: **eingebunden** (die App läuft anderswo, nur die Adresse wird eingetragen) und
**installiert** (aus dem Katalog, vom Supervisor als Docker-Container gestartet).

### Einbinden: Port oder Hostname

Verwaltung → Apps → „Hinzufügen“, dort die „Upstream-Adresse“ der App (`http(s)://host[:port][/pfad]`, ohne Zugangsdaten)
und die „Zugangsart“ („Port“ oder „Hostname“):

- **Port** (einfach): Die App erscheint unter dem Namen der Plattform auf einem eigenen Port aus dem Bereich
  `SMARTHOME_APP_PORTS` (Standard `8100-8199`, Umgebungsvariable des Kerns, siehe `compose.yaml`). Der Kern nutzt das
  Host-Netzwerk, die Ports liegen also direkt am Host: in der Firewall nur fürs Heimnetz öffnen und beim Reverse Proxy
  durchreichen, falls die Plattform über HTTPS erreichbar sein soll. Der Port wird automatisch vergeben und kann
  innerhalb des Bereichs geändert werden. Dafür ist keine Einstellung nötig. Der Bereich darf den Port der Plattform
  nicht enthalten (sonst startet der Kern nicht). Ist ein Port beim Start belegt, gilt die App als „down“; der Kern
  versucht ihn jede Minute erneut. Apps auf demselben Host teilen sich ihre eigenen Cookies (nicht die der Plattform)
  über alle Ports hinweg; wer das nicht will, nimmt den Hostname-Modus.
- **Hostname**: Die App bekommt einen eigenen Namen (z. B. `kuma.home.example.org`), den ein Reverse Proxy auf den Kern
  leitet. Das ist sauberer (kein zusätzlicher Port, die Cookies jeder App getrennt), verlangt aber `apps.platform_url`
  (siehe unten) und einen DNS-Eintrag je App.

Beispiel Reverse Proxy für den Hostname-Modus (nginx; Caddy: `reverse_proxy <kern>:8080` genügt, es reicht Host,
`X-Forwarded-Proto` und WebSockets von sich aus durch):

```nginx
server {
    listen 443 ssl;
    server_name kuma.home.example.org;      # je App ein Name (oder ein Platzhalter-Zertifikat)
    # ssl_certificate / ssl_certificate_key …

    location / {
        proxy_pass http://<IP des HomeSphere-Servers>:8080;
        proxy_set_header Host $host;                       # unverändert: der Kern wählt die App nach dem Host
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_http_version 1.1;                            # WebSocket-Upgrades
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;   # map $http_upgrade $connection_upgrade { default upgrade; '' close; }
        proxy_read_timeout 1h;
    }
}
```

Die Adresse des Proxys muss unter `trusted_proxies` stehen (siehe [Reverse Proxy](#reverse-proxy-zoraxy)); sonst glaubt der
Kern `X-Forwarded-Proto` nicht und die Cookies der App bekommen kein `Secure`.

### `apps.platform_url`

Die öffentliche Adresse der Plattform (z. B. `https://home.example.org`), Verwaltung → Einstellungen → Gruppe „Apps“, Feld
„Öffentliche Adresse der Plattform“. **Nur für den
Hostname-Modus nötig, dort aber Pflicht**: Ohne sie lehnt die API Hostnamen ab. Hostname-Apps leiten Benutzer ohne gültige
App-Sitzung dorthin zurück. Der Hostname einer App darf nicht der der Plattform sein, und umgekehrt lässt sich die Adresse
nicht auf den Hostnamen einer vorhandenen App setzen. Ein abschließender `/` ist erlaubt und wird ignoriert. Im Port-Modus
gilt die Einstellung nicht: Dort wird die Adresse immer aus der Anfrage abgeleitet (Schema und Hostname der Anfrage, dazu
der Port der Plattform).

### Rechte, Erreichbarkeit, Gesundheit

- **Rechte je App**: Wie bei Dashboards darf eine App, wer in der Verwaltung freigegeben ist (Rolle oder Benutzer);
  Administratoren dürfen immer, deaktivierte Benutzer nie. Der Entzug wirkt binnen Sekunden, auch bei offenen WebSockets.
- **Erreichbarkeitsprüfung**: Der Kern prüft regelmäßig, ob die Upstream-Adresse antwortet. Die Gesundheit zeigt
  `app_unreachable` (eine App antwortet nicht) und `supervisor_unreachable` (der Supervisor-Socket fehlt oder antwortet
  nicht, obwohl installierte Apps vorhanden sind). Beim Aufruf einer nicht erreichbaren App zeigt der Kern eine Fehlerseite
  („App nicht erreichbar“, 502).

### Der Supervisor

Der Supervisor (`smarthome-supervisor`, zweiter Compose-Dienst `supervisor`, gleiches Image) ist der **einzige** Prozess mit
Zugriff auf `docker.sock`; der Kern selbst hat ihn nicht. Er bietet dem Kern nur eine kleine API über einen Unix-Socket
(`data/supervisor/supervisor.sock`, `root:10000`, Modus `0660`); Plugins laufen unter anderen Benutzern und erreichen ihn nicht.

Die Sicherheitsgrenze:

- **Nur Katalog**: Er startet ausschließlich Einträge des eingebauten Katalogs (Image, Ports, Volumes sind dort festgelegt),
  nie beliebige Images oder Parameter des Aufrufers.
- **Keine privilegierten Container**, **kein Host-Netzwerk**, **keine Binds** (nur benannte Volumes `smarthome-app-…`).
- **Nur eigene Container**: Er verwaltet nur Container, die er selbst mit seinen Labels angelegt hat, und fasst nichts anderes
  an.

Wer den Supervisor-Dienst kontrolliert, kontrolliert Docker (wie bei jedem Zugriff auf `docker.sock`): Der Dienst läuft
deshalb als root, aber mit `cap_drop: ALL` (nur `CHOWN`), `read_only`, `no-new-privileges` und `network_mode: none`. Er
braucht kein Netzwerk: Er spricht nur über Unix-Sockets, die Images lädt der Docker-Dienst selbst. Der Health-Check des
Images (er prüft den Kern auf Port 8080) ist für ihn abgeschaltet (`healthcheck: disable: true`). Mit
`stop_grace_period: 3m` bekommen laufende Aufträge beim Beenden bis zu 2 Minuten, um fertig zu werden; ein Update wird so
nicht mitten im Austausch der Container abgebrochen.

**Ohne Docker** (Betrieb per systemd, oder den Dienst `supervisor` aus der `compose.yaml` entfernt) funktionieren nur
eingebundene Apps. Die Oberfläche zeigt dann im Abschnitt „Installieren“ (Verwaltung → Apps) den Hinweis „Installieren ist
nicht verfügbar: Es läuft kein Supervisor (Docker).“. Der Installer schreibt den Dienst immer mit, weil er Docker
voraussetzt. **Bestehende Installationen** bekommen ihn nicht von selbst: Den Dienst `supervisor` von Hand aus
`deploy/compose.yaml` in die vorhandene `compose.yaml` übernehmen (der Installer ändert eine vorhandene Datei nie).

### Updates

Ein Update einer installierten App legt den neuen Container neben dem alten an: Der alte wird in `…-old` umbenannt, der neue
gestartet und geprüft. Schlägt das fehl, wird zurückgerollt (der alte Container läuft wieder, Daten bleiben unberührt). Reste
(`-old`, `-retired`) nach einem Abbruch (etwa ein Neustart mitten im Update) räumt der Supervisor beim nächsten Start
automatisch auf.

### Datensicherung der Apps

Die Daten installierter Apps liegen in Docker-Volumes `smarthome-app-<id>-*` und sind **nicht** Teil der
Plattform-Datensicherung (auch nicht im YAML-Export). Von Hand sichern, z. B. für Uptime Kuma:

```sh
docker run --rm -v smarthome-app-uptime-kuma-data:/v -v "$PWD":/b busybox tar czf /b/kuma.tgz -C /v .
# Zurückspielen (App vorher stoppen):
docker run --rm -v smarthome-app-uptime-kuma-data:/v -v "$PWD":/b busybox tar xzf /b/kuma.tgz -C /v
```

Die Volumes einer App zeigt `docker volume ls --filter name=smarthome-app-`. Beim Entfernen einer installierten App (Verwaltung → Apps → „Installieren“ →
„Entfernen“) fragt die Oberfläche „Die App … entfernen?“ mit dem Häkchen „Daten auch löschen“ (Standard: aus; dann bleiben die
Daten in den Volumes). Eine installierte App lässt sich in der Tabelle nicht löschen („über Supervisor entfernen“).

### Restrisiken

- **Cookie-Tossing**: Cookies sind nicht nach Port getrennt, und Subdomains können Cookies für die Elterndomain setzen. Eine
  bösartige App kann ein eigenes `sh_session`-Cookie setzen. Kommen mehrere solche Cookies an, gilt die Anfrage als nicht
  angemeldet (Audit-Eintrag `auth.cookie_conflict`, auf der Plattform höchstens einmal pro Minute und Client, auf dem App-Ursprung bei jedem Vorfall). Die App kann einen Benutzer
  damit abmelden. Solange er abgemeldet ist, könnte sie ihm außerdem eine Sitzung des Angreifers unterschieben: Der Benutzer
  handelt dann unbemerkt als der Angreifer, Zugriff auf seine eigenen Daten bekommt der Angreifer dadurch nicht. Ein
  `__Host-`-Cookie würde das verhindern und ist als spätere Härtung vorgesehen.
- **Installierte Apps am Host**: Der Supervisor bindet installierte Apps an `127.0.0.1` des Hosts. Dort erreichen sie
  lokale Prozesse und Container im Standard-Bridge-Netz auch **ohne** Anmeldung an der Plattform. Node-RED hat ab Werk
  keine Anmeldung für den Editor, und die Einrichtungsseite von Uptime Kuma gehört dem, der sie zuerst öffnet: Die eigene
  Anmeldung der App direkt nach der Installation einrichten.
- **Tickets im Hostname-Modus**: Ein Startlink (Einmal-Ticket) ist 60 s gültig und einmal einlösbar. Gelangt er in fremde
  Hände, kann ihn in dieser Zeit ein Browser **ohne** Plattform-Sitzung einlösen. Wem ein untergeschobener Link angeboten
  wird, sieht die App dann unter der Identität des Angreifers; Zugriff auf Daten des Opfers entsteht dadurch nicht. Startlinks
  nicht weitergeben und nicht in Protokollen ablegen (Reverse-Proxy-Zugriffsprotokolle enthalten die URL).

## Räume und Etagen

Räume lassen sich Etagen zuordnen (Verwaltung → Räume → Reiter „Etagen“; eine Etage hat Name, Ebene und Symbol). Die
Raumliste ist nach Etagen gruppiert (Ebene, dann Name) und darin nach Name sortiert; eine Reihenfolge von Hand gibt es
nicht. Die Etage eines Raums wird im Dialog „Raum bearbeiten“ bzw. beim Anlegen gewählt. Kommt sie als Vorschlag aus Home
Assistant, gilt der Vorschlag nur, solange niemand die Etage des Raums selbst gesetzt hat.

Etagen stehen im YAML-Export in `floors.yaml`, die Zuordnung in `areas.yaml` (`floor_id`, dazu `floor_manual`: die Etage
– oder keine – hat ein Administrator festgelegt, Vorschläge ändern sie nicht mehr); die Namen gelöschter Etagen, die ein
Vorschlag nicht wieder anlegt, in `deleted_floors.yaml`. Ein Export ohne `floor_manual` (ältere Version) zählt eine
eingetragene Etage als festgelegt. **Achtung:** Ein `areas.yaml`
aus der Zeit vor den Etagen hat kein `floor_id`; sein Import nimmt allen darin genannten Räumen die Etage (sie stehen danach
unter „Ohne Etage“). Nach so einem Import die Etagen neu zuordnen oder vorher den Export der aktuellen Version nehmen.

### Bereiche

Ein Bereich ist ein Ort wie die Wohnung, ein Parkplatz oder die Arbeit (Verwaltung → Räume → Reiter „Bereiche“). Geräte
gehören weiter zu Räumen; ein Raum kann zusätzlich einem Bereich zugeordnet werden (Auswahl „Bereich“ im Dialog „Raum
bearbeiten“, unabhängig von der Etage). Ein Bereich hat Name, Symbol und optional einen Ort: Die Adresse wird wie beim
Standort der Plattform über OpenStreetMap (Nominatim) gesucht, daraus entstehen Breite und Länge; dazu kommt ein Radius in
Metern (10 bis 50000, Vorgabe 100). Die Bereichsliste zeigt die Zahl der Räume und der Geräte in diesen Räumen. Wird ein
Bereich gelöscht, bleiben Räume und Geräte erhalten; die Räume sind dann keinem Bereich zugeordnet.

**Primärer Bereich:** Höchstens ein Bereich ist „Primär“ (Schalter im Bearbeiten-Dialog, setzt einen Ort voraus). Er ist
das Zuhause der Plattform für die HomeSphere-App und die Karte, zählt immer als Zuhause und steht in der Liste zuerst. Er
lässt sich nicht löschen und sein Ort nicht entfernen, solange er primär ist; wer einen anderen primär setzt, nimmt dem
bisherigen die Markierung (er zählt weiter als Zuhause, falls das gesetzt war). Der Standort in den Einstellungen
(`location.latitude`/`longitude`) bleibt für Sonnenstand, Wetter und Zeitzone; ein Radius dort gilt nicht mehr
(`location.radius_m` ist nur noch ein Rest der Umstellung).

**Umstellung beim Update:** Früher war das Zuhause ein eigener Kreis aus den Standort-Einstellungen. Beim ersten Start
nach dem Update (einmalig, Marker `mobile.home_migrated`) macht der Kern daraus einen Bereich: Gibt es schon einen
primären, bleibt alles; sonst wird der Bereich primär (und „zählt als Zuhause“), dessen Kreis den Standort der
Einstellungen enthält (mehrere: Zuhause-Bereiche zuerst, dann der nächste Mittelpunkt); sein Radius wächst bei Bedarf so,
dass er den alten Zuhause-Kreis ganz umfasst (Abstand der Mittelpunkte plus `location.radius_m`), damit niemand, der bisher
zu Hause war, nach dem Update draußen steht; gibt es keinen, entsteht der
Bereich „Zuhause“ mit Adresse und Radius aus den Einstellungen. Gespeicherte Zonen „home“ der Handys zeigen danach auf
diesen Bereich; Anwesenheit und der gemeldete Zonenwert `home` ändern sich dabei nicht, es entsteht kein Ereignis.

Bereiche stehen im YAML-Export in `zones.yaml`, die Zuordnung eines Raums als `zone_id` in `areas.yaml`. Ein Export ohne
beides (ältere Version) importiert Räume ohne Bereich.

## Dashboards und Editor

Beim ersten Start legt der Kern neun Standard-Dashboards an (Beleuchtung, Energie, Aufgaben, Kalender, Medien,
Sicherheit, Raumklima, Rollläden, Wartung/Health). Sie werden aus den Geräten erzeugt, die der jeweilige Betrachter sehen darf, und sind zunächst nur für
Admins offen; wer sie noch sehen darf, legt die Verwaltung fest (Rollen und Freigaben). Dazu kommen eigene Dashboards.
Das Dashboard „Aufgaben“ entsteht aus den Aufgabenlisten des Betrachters und ist für alle offen, die mindestens eine
Liste sehen (eine ausdrückliche Sperre für den Benutzer gilt trotzdem; API-Tokens nur über die Freigabe). Es lässt sich
nicht in ein eigenes Dashboard umwandeln. Installationen, die vor den Aufgaben eingerichtet wurden, legen es unter
Verwaltung › Dashboards aus der Vorlage an. Energie und Rollläden (Rollläden, Jalousien, Vorhänge, Markisen,
motorisierte Fenster) kamen später dazu: Bestandsinstallationen bekommen sie beim nächsten Start einmal angelegt
(sichtbar in der Seitenleiste, in der Reihenfolge hinten angefügt); ein gelöschtes kommt nicht wieder.

Das Dashboard „Energie“ (Vorlage `energy`) zeigt, was der Betrachter an Strom sehen darf: den Verbrauch je Stunde, Tag
oder Monat, den Verbrauch je Gerät (die acht größten, der Rest als „Sonstige“) und die aktuelle Leistung je Gerät, dazu
die Chips „Leistung“ und „Verbrauch heute“. Es gibt keinen eigenen Fähigkeitstyp dafür: Ein Sensor gilt an seiner Einheit
als Leistung (W, kW) oder als Energiezähler (Wh, kWh, MWh), egal von welcher Integration er stammt (Steckdosen mit
Strommessung, Stromzähler). Den Verbrauch liefert `GET /api/v1/energy/consumption?range=day|week|month|year` aus den
Langzeit-Statistiken (Zählerzuwachs je Zeitraum, Tage und Monate in der Zeitzone der Plattform; „week“ sind die letzten
7, „month“ die letzten 30 Tage, „year“ die letzten 12 Monate). Die laufende Stunde ist noch nicht verdichtet, „heute“
hinkt daher bis zu einer Stunde hinterher. Ein Gesamtzähler neben Unterzählern lässt sich nicht erkennen: alle Zähler
werden summiert, die Widgets weisen darauf hin. Ohne Leistungs- oder Energiesensoren bleibt das Dashboard leer und
erklärt, welche Geräte Energiedaten liefern. Bestehende Installationen legen es unter Verwaltung › Dashboards aus der
Vorlage an.

- **Bearbeiten:** Admins sehen auf jedem Dashboard die Schaltfläche „Bearbeiten“. Der Editor arbeitet direkt auf dem
  Dashboard: Kacheln ziehen und am Griff unten rechts vergrößern, „Widget hinzufügen“ (Suche über Geräte, Fähigkeiten,
  Gruppen, Räume und Widget-Typen), Einstellungen je Kachel, Abschnitte, Rückgängig/Wiederholen. Ohne Maus: Kachel
  fokussieren, Pfeiltasten verschieben, Umschalt+Pfeiltasten ändern die Größe, Entf entfernt, die Eingabetaste öffnet
  die Einstellungen. „Speichern“ legt alles auf einmal ab; wer mit ungespeicherten Änderungen geht, wird gefragt.
- **Kopf, Tabs und Infozeile:** Oben steht der Titel des Dashboards, darunter bei mehr als einem Tab die Tab-Leiste.
  `/d/<slug>` öffnet den ersten Tab, `/d/<slug>/<tab-id>` einen bestimmten (eine unbekannte ID zeigt den ersten). Im
  Editor: „Tab hinzufügen“, umbenennen, verschieben und löschen (höchstens 12 Tabs, Titel 1–40 Zeichen; der Inhalt eines
  gelöschten Tabs verschwindet aus allen Layouts). Tabs gelten für alle Endgeräte-Typen. Jeder Tab hat eine Infozeile
  mit bis zu 12 Info-Chips („Info hinzufügen“): Wert einer Fähigkeit, Anzahl aktiver Geräte einer Art (etwa „Lichter
  an“, optional nur in einem Raum), Mittelwert (Temperatur, Luftfeuchte, Luftqualität), fällige Aufgaben und Probleme
  (Health). Chips zählen nur, was der Betrachter sehen darf, und ohne Gruppen. Standard-Dashboards bekommen passende
  Chips von selbst. Im Kiosk-Modus fehlt der Titel, die Tab-Leiste bleibt.
- **Layouts je Endgeräte-Typ:** Handy (4 Spalten), Tablet (8) und Desktop (12) haben je ein eigenes Layout. Wo noch
  keins angelegt ist, erbt das Handy vom Tablet und das Tablet vom Desktop; die geerbte Anordnung wird auf die schmalere
  Spaltenzahl umgerechnet. Die Umschaltung steht in der Leiste des Editors, „Eigenes Layout anlegen“ löst einen Typ von
  der Vererbung, „Eigenes Layout entfernen“ stellt sie wieder her. Welcher Typ gilt, richtet sich nach der Bildschirmbreite
  (unter 600 px Handy, unter 1024 px Tablet) oder nach dem festen Typ unter Einstellungen → Meine Endgeräte.
- **Dashboard-Einstellungen:** Im Editor eines eigenen Dashboards öffnet der Stift neben dem Titel Name, Symbol,
  Navigationssymbol, „In der Seitenleiste“ und den Hintergrund: kein Hintergrund, eine von acht abgestimmten Farben und
  Verläufen oder ein eigenes Bild (JPEG, PNG oder WebP, höchstens 5 MB, Abdunkelung 0–80 %). Symbole sind Namen wie
  `home` oder `sofa` (gespeichert als `mdi:home`). Die Bilder liegen unter `<data>/core/dashboards/backgrounds` (eine
  Datei je Dashboard, Name ist die Dashboard-ID) und gehören **nicht** zur YAML-Sicherung: `dashboards.yaml` enthält nur
  die Einstellung (auch die Datenbanksicherung enthält die Bilder nicht). Wer die Bilder behalten will, sichert das
  Verzeichnis mit; fehlt ein Bild nach einem Import, zeigt das Dashboard keinen Hintergrund.
- **Platz auffüllen:** Der Schalter in den Dashboard-Einstellungen (und im Bearbeiten-Dialog unter Verwaltung →
  Dashboards, auch für Standard-Dashboards) steuert, ob die Anzeige Widgets nach oben schiebt, wenn darüber Platz frei ist,
  z. B. weil jemand ein Widget nicht sehen darf. Standard ist **an** (bisheriges Verhalten). Aus: Jedes Widget steht genau
  an seiner gespeicherten Stelle, freie Zeilen und Spalten bleiben frei, auch Lücken durch nicht sichtbare Widgets. Der
  Editor ist davon unberührt. Das gilt für Gerätetypen mit eigenem Layout; erbt ein Typ (z. B. ein Tablet das Desktop-Layout), ordnet die Anzeige es für dessen Spaltenzahl neu an, die Positionen sind dort also nicht 1:1. Die Einstellung steht als `fill_gaps` in `dashboards.yaml` (fehlt sie, gilt „an“).
- **Standard-Dashboards umwandeln:** Ein Standard-Dashboard lässt sich erst bearbeiten, nachdem es mit „Umwandeln“ in ein
  eigenes Dashboard überführt wurde (die erzeugten Layouts werden übernommen). Die Vorlage wird danach wieder angeboten.
- **Gleichzeitiges Bearbeiten:** Speichert jemand anderes zwischendurch, meldet der Editor einen Konflikt, statt dessen
  Stand still zu überschreiben; „Neu laden“ holt ihn. Kacheln, die auf gelöschte oder zusammengeführte Geräte zeigen,
  markiert der Editor; gespeichert wird erst ohne sie.
- **Reihenfolge:** Verwaltung › Dashboards listet die Dashboards in der Reihenfolge der Seitenleiste; die Pfeile ↑/↓
  je Zeile verschieben ein Dashboard um eine Stelle.
- **Grenzen:** höchstens 500 Widgets und 256 KB je Layout. Gäste und andere Betrachter sehen nur Kacheln zu Geräten,
  die sie sehen dürfen; der Rest fehlt einfach.
- **Farbschema:** Hell, Dunkel oder Automatisch (wie das System), je Benutzer und je Endgerät einstellbar (Einstellungen →
  Meine Endgeräte, Vorgabe: wie für alle eigenen Endgeräte). Zustände erkennt man nie nur an der Farbe.

## Widgets und Widget-Pakete

Eingebaute Widgets (Kachel, Licht, Klima, Rollladen, Medien, Schloss, Kamera, Messwert, Verlauf, Gruppe, Raum, Gesundheit,
Uhr, Text, Platzhalter) und fremde Widgets folgen demselben Vertrag: ein Widget bekommt nur die Zustände und Befehle der
Fähigkeiten, an die es gebunden ist und die der Betrachter sehen bzw. ausführen darf; Befehle laufen wie überall durch
Bestätigung und PIN. Ändern sich die gebundenen Fähigkeiten oder die Rechte daran, bekommt ein Widget eine neue
`host`-Schnittstelle; Abos und Streams der alten enden dann, das Widget muss sie mit der neuen erneut anlegen.

- **Plugin-Widgets** bringt ein Plugin im Manifest mit (`ui.widgets`); sie heißen `p-<plugin>-<typ>`.
- **Widget-Pakete** laden Admins unter Verwaltung → Widget-Pakete hoch: eine ZIP-Datei (höchstens 2 MB) mit `widget.yaml`
  im Hauptverzeichnis, ES-Modulen (`*.js`) und optional `i18n/de.json` und `i18n/en.json`. Das Paket erscheint als Typ
  `x-<id>` in der Widget-Auswahl des Editors. Ein Paket mit der ID eines installierten ersetzt dieses; Entfernen steht in
  derselben Liste. Geänderte Widgets erscheinen nach dem Neuladen der Seite. Der Kern prüft jedes Paket vor dem
  Speichern (nur erlaubte Dateien, keine absoluten oder `..`-Pfade, keine Verknüpfungen, Größenlimits) und legt es
  unter `<Datenverzeichnis>/core/widgets/<id>/` ab. Installieren, Aktualisieren und Entfernen stehen im Audit-Protokoll.
  Ein Beispiel für `widget.yaml`:

  ```yaml
  id: wetter
  version: 1.0.0
  title: {de: Wetter, en: Weather}
  icon: "mdi:weather-cloudy"
  element: x-wetter-karte      # Name des Custom Elements, das widget.js definiert
  module: widget.js
  sizes: {min: {w: 2, h: 1}, max: {w: 6, h: 3}, default: {desktop: {w: 4, h: 2}}}
  binding: capability          # capability | device | group | area | none
  display_types: [temperature]
  ```

- **Abschottung:** Widget-Pakete (hochgeladen oder aus dem Marktplatz) laufen in einem abgeschotteten Rahmen, siehe
  [Marktplatz › Abschottung](#abschottung-fremder-widgets-und-plugin-seiten). Sie erreichen nur über die ihnen übergebene
  Schnittstelle die gebundenen Fähigkeiten, sehen keine Cookies und können die API nicht mit der Sitzung aufrufen.

## Marktplatz

Verwaltung → Erweiterungen → Marktplatz: Plugins, Widgets und Apps aus **Quellen** suchen,
installieren, aktualisieren, zurückdrehen und entfernen. Dashboards kommen nie aus dem Marktplatz: Pakete vom Typ
`template` bietet die Plattform nicht an und installiert sie nicht. Eine Quelle ist ein Verzeichnis im Web (oder im
LAN) mit `index.json` und `index.json.sig`; der Index ist mit einem Ed25519-Schlüssel signiert, die Plattform kennt nur den
öffentlichen Teil.

### Quellen und Schlüssel

- **Hinzufügen:** Marktplatz → Quellen → „Quelle hinzufügen“ mit Name, Adresse (das Verzeichnis, z. B.
  `https://markt.example.org/`) und öffentlichem Schlüssel (`smarthome-market-v1:<base64>`). Die Quelle wird sofort
  abgerufen und nur mit gültiger Signatur angelegt. Die Liste zeigt Schlüssel-ID, Stand (`serial`) und den letzten Abruf.
- **Abruf:** alle 6 Stunden (der erste 1 Minute nach dem Start) und auf Knopfdruck („Jetzt abrufen“, „Alle abrufen“).
  Zeitlimit 30 s, höchstens 5 Weiterleitungen. Die Signatur wird vor dem Parsen geprüft. Ein Index mit falscher Signatur,
  kleinerem `serial` oder gleichem `serial` mit anderem Inhalt wird abgelehnt: Die Quelle zeigt „Fehler“ mit Grund, der
  zuletzt gültige Stand bleibt (auch ohne Internet) sichtbar und installierbar.
- **HTTP** ist erlaubt (private Quellen im LAN). Der Inhalt ist durch die Signatur geschützt, aber wer mitliest, sieht, was
  installiert wird. Bilder und Pakete einer Quelle im Internet dürfen nicht auf Adressen im LAN zeigen; nur eine Quelle,
  deren eigene Adresse im LAN liegt, darf auf das LAN verweisen.
- **Ein Paket gehört seiner Quelle:** Updates kommen nur aus der Quelle, aus der es installiert wurde. Bieten zwei Quellen
  dieselbe ID an, ist nur eine installierbar; wechseln heißt entfernen und neu installieren. IDs der mitgelieferten
  Plugins, eingebauten Widgets, eingebetteter Apps und von Hand hochgeladener Widget-Pakete sind belegt.
- Eine Quelle lässt sich deaktivieren (ihre Pakete bleiben installiert, bekommen aber keine Updates) und entfernen, wenn
  nichts mehr aus ihr installiert ist. „Vorabversionen“ zeigt je Quelle auch Versionen wie `1.2.0-rc.1`.

### Offizielle Quelle einrichten

Die Plattform bringt die offizielle Quelle als festen Eintrag mit, sobald Adresse und Schlüssel im Code stehen
(`internal/market.OfficialURL`, `internal/marketindex.OfficialKey`; der Supervisor vertraut demselben Schlüssel). Solange
beide leer sind, erscheint sie nicht. Einmalig:

1. Schlüsselpaar erzeugen und den privaten Teil direkt in 1Password ablegen (er wird nie in eine Datei geschrieben):
   `smarthome market keygen` gibt den privaten Schlüssel (`smarthome-market-secret-v1:…`) auf stdout und den öffentlichen
   samt Schlüssel-ID auf stderr aus. Die stdout-Zeile als Feld eines 1Password-Eintrags speichern (z. B. Eintrag
   „HomeSphere Marktplatz“, Feld `credential`), nicht in eine Datei umleiten.
2. Öffentlichen Schlüssel und Adresse in die beiden Konstanten eintragen und eine neue Version bauen.
3. Veröffentlichen:

   ```sh
   smarthome market pack ./mein-plugin --type plugin --out out/mein-plugin-1.0.0.tar.gz   # gibt SHA-256 und Größe aus
   smarthome market index packages.yaml --out out/          # baut index.json, serial + 1
   op run --env-file market.env -- smarthome market sign out/ # SMARTHOME_MARKET_KEY aus 1Password
   smarthome market verify out/ --key "smarthome-market-v1:…" # prüft wie die Plattform
   ```

   `market.env` enthält nur den Verweis, kein Geheimnis: `SMARTHOME_MARKET_KEY=op://<Tresor>/HomeSphere Marktplatz/credential`.
   `sign` verweigert die Arbeit ohne die Variable. Danach `out/` auf den Webserver kopieren (Artefakte und Bilder unter den
   Adressen aus `packages.yaml`).

`packages.yaml` hat die Form des Index: `name`, `packages` mit `type` (`plugin|widget|app`), `id`, `name`,
`summary`, `description` (je `de`/`en`), `author`, `license`, `homepage`, `icon`/`screenshots` (`url`, optional `file`),
`rating`, `requires` und `versions` (`version`, `released`, `min_platform`, `changelog`, `artifacts` mit `platform`
`linux/amd64|linux/arm64|any`, `url` und optional `file`: eine lokale Datei wird statt eines Downloads gehasht). Apps
tragen statt Artefakten einen Katalog-Eintrag `app` mit Image samt Digest (`…@sha256:…`).

### Private Quellen

Eine eigene Quelle braucht ein eigenes Schlüsselpaar (`smarthome market keygen`), einen Webserver (im LAN genügt HTTP)
und dieselben Schritte wie oben; in der Plattform wird sie mit ihrem öffentlichen Schlüssel unter Quellen hinzugefügt.
Den Schlüssel einer Quelle ändern: „Schlüssel ändern“; der Index muss ab dem nächsten Abruf mit dem neuen signiert sein.

**Apps aus privaten Quellen** installiert der Supervisor nur, wenn er dem Schlüssel selbst vertraut – er nimmt nie
Schlüssel vom Kern an. Die öffentlichen Schlüssel kommagetrennt in `compose.yaml` beim Dienst `supervisor` eintragen und
neu starten:

```yaml
    environment:
      SMARTHOME_SUPERVISOR_MARKET_KEYS: "smarthome-market-v1:<base64>,smarthome-market-v1:<base64>"
```

Ohne Eintrag meldet die Installation „der App-Supervisor vertraut dem Schlüssel dieser Quelle nicht“. Der offizielle
Schlüssel ist eingebaut. Marktplatz-Apps brauchen ein Image mit Digest; ein reiner Tag wird abgelehnt.

### Installieren, Updates, Zurück

- Nur eine Installation gleichzeitig („Es läuft schon eine Installation“). Fortschritt: laden, prüfen (Hash aus dem
  Index), entpacken, aktivieren.
- **Plugins:** Vor der Installation zeigt eine Bestätigung, was das Plugin mitbringt (Seiten, Widgets, Aktionen mit Stufe,
  MQTT-Bereiche, Laufzeit; Plugins haben Netzwerkzugriff). Marktplatz-Plugins liegen root-eigen unter
  `<Datenverzeichnis>/market/plugins/<id>` (die vorige Version in `<id>.prev`) und laufen wie alle Plugins unter eigener
  UID; im Container legt sie der Launcher ab, der das Archiv selbst noch einmal prüft. Nach der ersten Installation ist
  ein Plugin **deaktiviert**: unter Verwaltung → Erweiterungen → Plugins aktivieren und konfigurieren. Manifest mit
  `builtin: true` (und damit serielle Geräte) ist Marktplatz-Plugins verwehrt.
- **MQTT-Bereiche** (`mqtt_topics`) dürfen sich mit keinem anderen Plugin überschneiden: Installation und Bestätigung
  lehnen ein solches Plugin ab („MQTT-Themen überschneiden sich“). Treffen sich Bereiche trotzdem (z. B. ein mitgeliefertes
  Plugin bekommt in einer neuen Version den Bereich eines Marktplatz-Plugins), gilt der Vorrang mitgeliefert vor von Hand
  abgelegt vor Marktplatz: nur das nachrangige Plugin startet nicht (Status „Fehlgeschlagen“ mit Grund); unter
  Plugins gleicher Herkunft starten beide nicht.
- **Updates** einzeln je Paket (bewusst kein „Alle aktualisieren“: vor einem Update wird nicht automatisch gesichert).
  Konfiguration und Daten eines Plugins bleiben. Startet ein Plugin nach dem Update nicht mehr, zeigt der Marktplatz das
  am Paket; „Zurück auf <Version>“ stellt die vorige Version mit einem Klick wieder her (Plugins und Widgets).
- **Entfernen:** Die Plugin-Daten (`<Datenverzeichnis>/plugins/<id>`) bleiben, außer „Daten auch löschen“ ist gewählt.
  Gelöscht werden nur Daten eines entfernten Marktplatz-Plugins (nie die eines mitgelieferten oder von Hand abgelegten);
  seine UID vergibt der Launcher danach nie wieder.
- **Fehlermeldungen** eines Auftrags nennen Gründe aus Paket, Quelle oder MQTT-Prüfung; andere Fehler (Dateisystem,
  Datenbank, Launcher) erscheinen als „interner Fehler (Details im Protokoll)“, die Einzelheiten stehen im Protokoll des
  Kerns.
- Die Plattform-Version (`min_platform` im Index) setzt der Build (`make docker VERSION=…`, Standard `0.6.0-dev`).

### Abschottung fremder Widgets und Plugin-Seiten

Seiten und Widgets von Marktplatz-Plugins sowie alle Widget-Pakete laufen in einem Rahmen
(`<iframe sandbox="allow-scripts">`, eigener undurchsichtiger Ursprung, CSP ohne Netzwerkzugriff). Mitgelieferte und von
Hand unter `--plugin-dir` abgelegte Plugins laufen weiter im Ursprung des Kerns. Im Rahmen gilt:

- keine Cookies, kein `fetch` (auch nicht auf die Plattform), keine Formulare, Popups oder Navigation der Hauptseite;
- Widgets erreichen über die Brücke nur ihre gebundenen Fähigkeiten (Zustand, Befehle, Verlauf, Schnappschüsse),
  Plugin-Seiten nur die Aktionen des eigenen Plugins – mit den Rechten des angemeldeten Benutzers;
- **kein Kamera-Livebild:** `stream()` liefert im Rahmen `null`, fremde Kamera-Widgets zeigen nur Schnappschüsse;
- höchstens 64 KiB je Nachricht und 50 Nachrichten pro Sekunde (bei Dauerüberlast wird der Rahmen neu geladen);
  Plugin-Seiten höchstens 20 000 px hoch;
- die Dateien laufen über einen Token-Pfad (`/sandbox/<token>/…`), der an Sitzung, Benutzer und Herkunft gebunden ist,
  höchstens 12 Stunden gilt und mit dem Abmelden endet.

Widgets, die direkt `/api/v1/…` aufrufen, funktionieren im Rahmen nicht mehr; sie müssen die `host`-Schnittstelle
benutzen.

**Hinweise für Autoren von Plugin-Seiten (Marktplatz-Plugins):**

- **Keine Formulare:** der Rahmen hat kein `allow-forms`, ein `<form>`-Absenden (Enter, Submit-Schaltfläche) tut nichts.
  Seiten reagieren auf `click`-Handler (und bei Eingabefeldern auf `keydown`) und lösen die Aktion selbst aus.
- **Kein direkter API-Zugriff:** `fetch('/api/…')` schlägt fehl (undurchsichtiger Ursprung, CSP ohne Netzwerk). Seiten
  benutzen `window.smarthome.pluginAction(pluginId, action, payload)` für die Aktionen des eigenen Plugins und
  `window.smarthome.navigate(pfad)` für Wechsel innerhalb von `/p/<plugin>/…`.
- **Fehler tragen einen `code`:** schlägt ein Aufruf fehl, hat der abgelehnte `Error` neben `message` (bei Plugin-Aktionen
  immer der allgemeine englische Text) die Eigenschaft `code`, z. B. `plugin_<eigener Code>`. Seiten übersetzen den Code
  selbst. Fehlt der Code oder ist er ungültig (`^[a-z][a-z0-9_]{0,63}$`), gibt es keine Eigenschaft `code`.
- **Externe Seiten über `window.smarthome.openExternal(url)`:** der Rahmen hat kein `allow-popups`, die Plattform öffnet
  die Seite stellvertretend (z. B. Anmeldung bei `accounts.spotify.com`). Erlaubt sind nur `https`-URLs ohne Zugangsdaten
  (`https://nutzer:passwort@…` wird abgelehnt), höchstens 2048 Zeichen, ohne Leer- oder Steuerzeichen. Der Aufruf muss
  die Reaktion auf einen Klick oder Tastendruck in der Seite sein (Benutzeraktivierung; sonst `gesture_required`) und ist
  begrenzt (im Rahmen höchstens eine Anfrage je Sekunde, in der Plattform höchstens 3 je Minute, immer nur eine offene
  Rückfrage). Die Plattform fragt vor jedem Öffnen nach („Externe Seite öffnen: accounts.spotify.com?“, mit dem
  Rechnernamen und der vollständigen Adresse) und öffnet nur bei Bestätigung einen neuen Tab mit
  `window.open(url, '_blank', 'noopener,noreferrer')`: die neue Seite erreicht die Plattform nicht und erfährt nicht,
  woher sie kam. Das Versprechen löst mit `{ opened: true | false }` auf (false: der Benutzer hat abgelehnt); Fehler sind
  `invalid_url`, `gesture_required`, `rate_limited` und `busy`. Nur Plugin-Seiten haben die Methode, Widgets nicht. Eine
  Rückkehr der Antwort der externen Seite (OAuth-Weiterleitung) bekommt die Seite nicht: dafür gehört der Rückweg in eine
  Aktion des Plugins (z. B. Geräte-Code-Verfahren oder eine Rückruf-Adresse des Plugins).
- **Texte über `window.smarthome.t(key)`:** die Plattform lädt die Übersetzungsdateien des Plugins (`translations_url`,
  `de.json`/`en.json`, nur String-Werte, höchstens 64 KiB je Sprache) und gibt sie dem Rahmen vor dem Laden der Seite
  mit; `t()` ist synchron, auch im Top-Level-Code des Moduls. Reihenfolge: Sprache des Benutzers, Deutsch, Englisch, sonst
  der Schlüssel unverändert (der Kern-Katalog steht im Rahmen nicht zur Verfügung, eigene Texte gehören in die Dateien
  des Plugins). Ein Sprachwechsel wirkt auf spätere `t()`-Aufrufe; die Seite muss ihre Texte dafür neu rendern.

### Datensicherung und Wiederherstellung

Die Sicherung enthält die Datenbank mit Quellen, letztem gültigem Index und der Liste der installierten Pakete, nicht die
Paketdateien. Beim Start (also auch nach einer Wiederherstellung auf leerer Platte) gleicht die Plattform die Liste mit der
Platte ab und installiert fehlende Pakete aus ihrer Quelle **in der gespeicherten Version** neu; Plugins behalten
Konfiguration und Aktiviert-Schalter. Gibt es die Version in der Quelle nicht mehr, bleibt das Paket „Fehlgeschlagen“ mit
dem Hinweis, es zu aktualisieren; ebenso bei deaktivierter Quelle oder wenn die Quelle andere Bytes für dieselbe Version
liefert (dann wird nichts installiert). Ein Plugin, dessen ID inzwischen ein mitgeliefertes oder von Hand abgelegtes
Plugin trägt, bleibt „Fehlgeschlagen“ (`id_taken`) statt bei jedem Start neu installiert zu werden. Eine Installation oder
Entfernung, die ein Absturz unterbrochen hat, steht nach dem Start auf „Fehlgeschlagen“ (`interrupted`) und lässt sich
erneut anstoßen. Ein Zurückdrehen merkt sich die Prüfsumme der vorigen Version, so dass die Wiederherstellung auch dann
keine anderen Bytes annimmt, wenn die Quelle die Version zwischendurch nicht mehr angeboten hat. Plugin-Daten
(`<Datenverzeichnis>/plugins/<id>`) und App-Daten deckt das nicht ab (wie bisher: das Datenverzeichnis mitsichern). Zur
Wiederherstellung auf einen Stand vor einer Installation siehe [Hinweise zum Update](#hinweise-zum-update-auf-die-version-mit-marktplatz).

### Restrisiken

- **DNS zwischen Prüfung und Abruf:** Ob eine Quelle „im LAN“ liegt (und ihre Bilder und Pakete dann auf LAN-Adressen
  zeigen dürfen), entscheidet eine eigene Namensauflösung ihres Hosts vor dem Abruf. Ein feindlicher DNS-Server kann dabei
  anders antworten als beim Abruf selbst. Eine öffentliche Quelle erreicht trotzdem keine LAN-Adressen (geprüft wird die
  tatsächlich gewählte Adresse); als „im LAN“ gelten kann nur ein Host, den ein Administrator als Quelle eingetragen hat.
- **Supervisor und Index:** Der Index einer Quelle mit Apps geht nach jedem Abruf im Hintergrund an den Supervisor; ist er
  nicht erreichbar, holt die regelmäßige Prüfung der Apps das nach.

## Kiosk-Modus

Für Wanddisplays (z. B. Raspberry Pi mit FullPageOS): Einstellungen → Meine Endgeräte → Kiosk-Modus, **je Endgerät**.
Im Kiosk-Modus fehlt die Navigation, das Start-Dashboard erscheint eingepasst (ohne Scrollen), der Bearbeiten-Knopf ist
weg, der Bildschirm bleibt an (Wake Lock, soweit der Browser es erlaubt) und nach der eingestellten Leerlaufzeit
(Standard 5 Minuten, 1 bis 120) kehrt die Anzeige zum Start-Dashboard zurück. Optional dunkelt ein Zeitfenster (Vorgabe
22:00 bis 06:00) nachts ab; eine Berührung hellt für eine Minute auf. Beenden: 2 Sekunden in die linke obere Ecke
drücken und bestätigen; zur Not den Schalter in den Einstellungen eines anderen Endgeräts ausschalten.

## Kamera-Livebild (go2rtc)

Kamera-Kacheln zeigen ein Livebild, wenn das Plugin der Kamera eine Stream-Quelle liefert (Simulator: MJPEG,
HA-Brücke: HLS) und go2rtc vorhanden ist (Widget „Kamera“, auch im Kiosk-Modus); sonst – und bis das erste Bild ankommt – ein Standbild, das sich alle 2 s
erneuert, solange die Kachel sichtbar ist.

- **go2rtc** (1.9.15, MIT) liegt im Image unter `/usr/local/bin/go2rtc`; ohne Docker den Pfad mit
  `SMARTHOME_GO2RTC=/pfad/zu/go2rtc` setzen. Fehlt es, antwortet `GET /api/v1/capabilities/{id}/stream` mit 503
  `stream_unavailable` und die Kachel bleibt beim Standbild.
- Der Kern startet go2rtc erst beim ersten Livebild, als eigenen Prozess mit erzeugter Konfiguration in einem privaten
  Temp-Verzeichnis: API und WebRTC nur auf `127.0.0.1` mit zufälligen Ports, API mit Zufallspasswort (auch von
  `127.0.0.1` aus, denn Plugins teilen sich das Loopback-Netz), nur `/api/streams` und `/api/ws` erreichbar (keine
  Oberfläche), kein RTSP-Server, keine STUN-Server. Nach außen ist go2rtc nie erreichbar; der Browser spricht nur mit dem
  Kern (WebSocket, MSE bzw. MJPEG), Stream-Adressen mit Zugangsdaten verlassen den Kern nicht. go2rtc schreibt ins
  Kern-Log (`go2rtc: …`, Zugangsdaten und Query-Strings in Adressen maskiert); Tokens, die eine Kamera im Pfad der
  Adresse trägt (z. B. `/live/<token>/stream`), können dort aber im Klartext erscheinen.
- Je Betrachter prüft der Kern das Recht `sehen` auf die Kamera (wie beim Standbild) und während des Zuschauens alle 5 s
  erneut; jeder Start steht im Audit-Protokoll (`camera.stream`). Mehrere Betrachter einer Kamera teilen sich einen
  go2rtc-Stream; er wird 30 s nach dem letzten Betrachter entfernt.
- Stürzt go2rtc ab, startet der Kern es beim nächsten Livebild neu, mit wachsender Wartezeit (1 s bis 1 min). Drei
  Abstürze in 10 Minuten meldet die Gesundheit als `stream_proxy_crashing`.
- **HomeKit-Kameras** (Quellart `homekit`, z. B. über das Plugin „HomeKit-Geräte“): go2rtc verbindet sich selbst mit der
  Kamera. Dafür startet der Kern ein **eigenes go2rtc je lokaler Adresse**
  (Module `homekit` und `srtp`); das normale go2rtc und seine Livebilder bleiben unberührt und haben nie HomeKit. Das
  HomeKit-go2rtc läuft nur, solange ein HomeKit-Livebild besteht, und endet 60 s nach dem letzten; ein erneuter Start
  derselben Adresse frühestens nach 30 s. Der SRTP-Empfänger lauscht auf einem zufälligen UDP-Port **nur auf der einen
  lokalen Adresse, über die die Kamera erreichbar ist** (nie auf allen Schnittstellen), denn die Kamera schickt ihr
  Video an den Kern. Der Port wird vorab sondiert und freigegeben (go2rtc kann keinen Socket übernehmen); nach dem Start
  muss der Kern beweisen, dass er go2rtc gehört (Linux: Socket-Inode in `/proc`; gelingt das nicht, wird go2rtc beendet
  und das Livebild ist nicht verfügbar; nur auf Entwicklungssystemen ohne `/proc` gilt „Port belegt“, mit einer
  Warnung im Log).
  Voraussetzung sind Host-Netzwerk (wie im mitgelieferten `compose.yaml`) und eine Kamera im selben Netz. Die
  Quell-Adresse enthält den privaten Schlüssel der Kopplung: sie bleibt im Kern (Plugin → go2rtc-Konfiguration), geht
  nie an den Browser und nie ins Log; der Kern lässt nur private Unicast-Adressen zu (RFC 1918 / fc00::/7; kein
  Loopback, kein Link-Local, keine IPv4-in-IPv6-Formen, keine Namen).
- Am Reverse Proxy ist nichts weiter einzurichten: das Livebild läuft über denselben WebSocket-Weg wie `/api/v1/ws`.

## Automationen

Verwaltung → Automationen. Es gibt zwei Arten von Regeln:

- **Ereignisregeln** („wenn …, dann …“): Auslöser (Gerätezustand, Taste, Uhrzeit, Sonnenstand, Intervall, Modus,
  Anwesenheit, Gesundheitsproblem, Erreichbarkeit), optionale Bedingungen und Aktionen (Gerät steuern, Modus setzen,
  benachrichtigen, warten, Fallunterscheidung, Skript, beenden).
- **Zustandsregeln** („solange …, soll … sein“): Solange die Bedingung gilt, wird das Ziel gesteuert, sonst das
  Sonst-Ziel. Nach einem Neustart gleicht eine Zustandsregel den Zustand einmal ab, ohne etwas umzuschalten.

Wichtig für den Betrieb:

- **Rechte:** Regeln haben keinen Besitzer. Sie können nur Administratoren anlegen und bearbeiten und laufen mit
  **Systemrechten**: unabhängig von einem Benutzerkonto sehen und steuern sie alle Geräte (ein deaktiviertes Gerät
  nimmt keine Befehle an), Aufgabenlisten und Kalender; auch Einstellungs-Fähigkeiten, die Benutzer nur mit
  Administratorrecht bedienen dürfen (etwa „Kalibrieren“ am Zigbee-Gerät), kann eine Regel auslösen. Ein deaktiviertes, gelöschtes oder herabgestuftes Konto ändert
  an einer Regel nichts. Was Regeln weiterhin begrenzt, sind ihre eigenen Schalter und Schutzmechanismen
  (Freigabe für sicherheitsrelevante Geräte, PIN-Schutz, Prüfung der Verweise, Hin-und-her- und Fehlerschutz, siehe
  unten). In den Protokollen (Befehle, Schalten von Regeln, Timer, MQTT) steht als Akteur „Automation <Name>“ mit der Art
  „system“. Das Gesundheitsproblem `automation_owner_missing` gibt es nicht mehr. Ältere Regeln, die noch mit einem
  Besitzer angelegt wurden, laufen nach dem Update unverändert weiter, jetzt ohne die Rechte ihres früheren Besitzers;
  das Feld `owner_user_id` nehmen API und Import weiter an und ignorieren es.
- **Sicherheitsrelevante Geräte** (Schlösser, Alarmanlagen u. Ä.) steuert nur eine Regel mit der Freigabe „Darf
  sicherheitsrelevante Geräte steuern“ (nur Administratoren können sie setzen). **PIN-geschützte Geräte steuert keine
  Automation, nie.**
- **Handbefehl schlägt Automatik:** Schaltet eine Person ein Gerät von Hand, sperrt das die Befehle von Regeln auf diesem
  Gerät – standardmäßig 60 Minuten, einstellbar je Regel (Minuten, bis Uhrzeit, bis ein Modus wechselt, nie), höchstens
  24 Stunden. Das Ablaufprotokoll nennt den Grund `manual_override`.
- **Ablauf-Modi:** `single`, `restart`, `queued` (Standard, höchstens 10 wartende Läufe), `parallel`. Verworfene Läufe
  werden gezählt und protokolliert.
- **Hin und her:** Befehlen zwei Regeln dasselbe Gerät in entgegengesetzte Richtung öfter als 6-mal in 10 Minuten, werden
  beide pausiert (`automation_flapping`). Fortsetzen: in der Liste „Fortsetzen“.
- **Unbekannt und nicht erreichbar:** Zustandsauslöser feuern nicht bei einem Wechsel von „unbekannt“ oder „nicht
  erreichbar“ (dafür gibt es den Auslöser „Erreichbarkeit“). Eine Bedingung auf ein nicht erreichbares Gerät ist
  „unbestimmt“, die Regel läuft dann nicht, das Protokoll nennt den Grund.
- **Probelauf:** Im Editor führt „Probelauf starten“ die Regel mit einem simulierten Auslöser aus, ohne etwas zu steuern;
  das Ergebnis zeigt je Schritt „würde ausgeführt“ oder den Grund der Ablehnung.
- **Ablaufprotokoll:** Je Regel die letzten 200 Läufe, nicht älter als 30 Tage. Die Liste zeigt je Regel den letzten
  Lauf mit Ergebnis und ob sie pausiert oder von Hand gesperrt ist; der Filter „Probleme“ zeigt Regeln mit Fehler oder
  Ablehnung im letzten Lauf, pausierte und solche mit Gesundheitsproblem.
- **Standort und Zeitzone** (nötig für Sonnenauslöser, auch für Zeitfenster und Wochentage): Verwaltung → Einstellungen
  → Standort und Zeit.
- **Skripte** (Bedingung oder Aktion, nur Administratoren) laufen in einer Sandbox: höchstens 2 s, kein `require`, kein
  Dateisystem, kein Netz, bei jedem Lauf eine frische Laufzeit.
- Änderungen von Administratoren stehen im Protokoll (`automation.*`, `mode.*`, `person.*`, `notify.*`).

### Bausteine für den Umzug aus Home Assistant

Zusätzliche Bausteine der Automationen. Bestehende Regeln bleiben unverändert gültig.

- **Auslöser-Kennung und Bedingung „Auslöser“:** Jeder Auslöser einer Ereignisregel kann eine frei gewählte Kennung
  tragen (Editor: „Erweitert“ am Auslöser; höchstens 64 Zeichen, je Regel eindeutig). Die Bedingung „Auslöser“
  (`{"type":"trigger","ids":["oben","unten"]}`) ist wahr, wenn einer der genannten Auslöser den Lauf gestartet hat; sie
  nennt nur Kennungen, die die Regel selbst vergibt (sonst `unknown_ref`), gilt nur in Ereignisregeln und lässt sich auch
  in „Wenn / sonst“, „Fallunterscheidung“ und „Warten auf“ benutzen. Ein Auslöser ohne Kennung trifft nie zu. Skripte
  lesen die Kennung als `ctx.trigger.id`; das Ablaufprotokoll und der Probelauf (Auslöser per Index oder `id`) tragen
  sie ebenfalls. Beispiel:
  `{"triggers":[{"type":"event","capability_id":"…","events":["press"],"id":"taste"},{"type":"time","at":"07:00","id":"morgens"}],"conditions":[{"type":"trigger","ids":["taste"]}]}`.

- **Automationen ein- und ausschalten:** Die Aktion „Automation ein-/ausschalten“
  (`{"type":"automation","automation_ids":["…"],"enabled":false}` oder `"toggle":true`) schaltet andere Regeln wie der
  Schalter in der Liste; die Bedingung „Automation ist an“ (`{"type":"automation_active","automation_ids":["…"],"enabled":true}`,
  `enabled` fehlt = an) fragt den Schalter ab (eine pausierte Regel zählt nach ihrem Schalter). Beides gibt es nur für
  jede Regel (Regeln laufen mit Systemrechten, siehe „Rechte“). Jede Änderung steht im Protokoll
  (`automation.enable` / `automation.disable`, Akteur „Automation <Name>“, Detail `by_automation`); Schalten auf den
  schon bestehenden Zustand ändert nichts. Ausschalten bricht laufende Läufe der Zielregel ab. **Schutz gegen Schleifen:**
  eine Regel schaltet sich nie selbst (beim Speichern `invalid_value`, zur Laufzeit abgelehnt mit Grund `self`), und eine
  Regel, die Automationen mehr als 10-mal in 10 Minuten schalten, wird bis zum Ablauf des Fensters abgelehnt (Grund
  `rate_limited`). Wird die Zielregel gelöscht, endet der Lauf mit `missing` (Gesundheitsproblem
  `automation_broken_reference`). Eine Zustandsregel wertet „Automation ist an“ nur aus, wenn sich sonst etwas ändert.

- **Platzhalter in Benachrichtigungen** (Titel und Text der Aktion „Benachrichtigen“, ohne Skript): `{device}` (Gerät des
  Auslösers), `{capability}` (Fähigkeit), `{area}` (Raum des Geräts), `{value}` (gemeldeter Wert mit Einheit, in der
  Sprache der Instanz: „21,5 °C“, „offen“; bei einem Gesundheitsproblem der aktuelle Wert, bei einer Taste der
  Ereignisname), `{time}` (HH:MM) und `{date}` (de 24.12.2026, en 2026-12-24) des Auslösers in der Zeitzone der Instanz,
  `{trigger_id}` sowie `{state:<Fähigkeits-ID>}` für den Wert einer beliebigen anderen Fähigkeit. Es gilt eine feste
  Liste; alles andere in geschweiften Klammern bleibt unverändert, und ein Platzhalter, der nichts liefert, wird zu „?“.
  **Sicherheit:** Es wird in einem Durchgang ersetzt, ein eingesetzter Wert (etwa ein Gerätename oder ein gemeldeter
  Text) wird nie noch einmal als Platzhalter gelesen und von Steuerzeichen befreit und auf 200 Zeichen gekürzt. Jeder
  Platzhalter, der etwas über ein Gerät zeigt, macht die Meldung zu einer Meldung über diese Fähigkeit: Sie geht nur an
  Empfänger, die sie sehen dürfen. `{state:<ID>}` liest als System und zeigt „?“, wo die Fähigkeit nicht lesbar ist (etwa ein
  deaktiviertes Gerät; sie wird dann auch nicht als Bezug aufgenommen); die ID muss beim Speichern
  existieren (`unknown_ref`). Die Platzhalter gelten auch für `ctx.notify` in Skripten. Im Editor stehen sie als Liste
  unter dem Text („Platzhalter“) und lassen sich einfügen.

- **Zahlen-Helfer** (Verwaltung → Helfer → Zahlen; wie `input_number`): Name, Minimum, Maximum, Schrittweite (Standard 1),
  Einheit und ein Wert, der einen Neustart übersteht. Eine Zahl ist ein virtuelles Gerät mit einer Fähigkeit vom Typ
  `number` (Befehl `set_value`); wer sie setzen darf, regeln die normalen Rechte. Werte außerhalb von Min und Max lehnt
  der Befehl ab, andere werden auf die Schrittweite gerundet; ändert man die Grenzen, rückt der Wert in den neuen Bereich.
  In Automationen setzt man sie mit der Aktion „Gerät steuern“ (`set_value`) und vergleicht sie mit einer Bedingung oder
  einem Auslöser „Gerätezustand“ (`op`: `gt`, `lt`, …). Die Tabelle ist nach Name sortiert (änderbar).
- **Timer-Helfer** (Verwaltung → Helfer → Timer; wie `timer`): Name und Dauer (1 s bis 7 Tage). Zustände `idle` (bereit),
  `active` (läuft bis `finishes_at`), `paused` (Restzeit bleibt). Als Gerät: eine Auswahl „Zustand“ (`select_option` mit
  `active` = starten/fortsetzen, `paused`, `idle` = abbrechen; gemeldet werden außerdem `remaining`, `duration`,
  `finishes_at`) und ein Ereignis „abgelaufen“ (`finished`). **Aktion „Timer steuern“**
  (`{"type":"timer","timer_id":"…","action":"start|pause|cancel|finish","seconds":90}`, `seconds` nur bei `start`, 0/leer =
  Dauer des Timers): Starten auf einem aktiven Timer startet neu, auf einem pausierten setzt es mit der Restzeit fort (außer
  mit `seconds`); „Abbrechen“ endet ohne Ablauf-Ereignis, „Beenden“ löst es sofort aus. Die Regel steuert den Timer
  mit Systemrechten; die Aktion steht im Protokoll (`timer.<aktion>`, Akteur „Automation <Name>“).
  **Auslöser „Timer läuft ab“** (`{"type":"timer_finished","timer_id":"…"}`; kein „Warten auf“) und **Bedingung
  „Timer-Zustand“** (`{"type":"timer","timer_id":"…","to":"active"}`). **Neustart:** das Ende steht in der Datenbank; ein
  laufender Timer läuft weiter, ein pausierter behält die Restzeit, und einer, der bei ausgeschaltetem Kern ablief, meldet
  genau einmal „abgelaufen“. Beides geschieht erst, wenn die Automationen nach dem Start laufen (`ResumeTimers`): der Start
  des Kerns plant keine Timer ein und meldet nichts, auch kein Ende kurz nach dem Start geht verloren. Der Ereignisname
  des Geräts („… abgelaufen“ / „… finished“) folgt der Sprache der Instanz. In der Helfer-Tabelle zählt die Restzeit live herunter. Löschen eines laufenden Timers endet ihn ohne Ereignis.
  Die Migration `0068_helper_numbers_timers.sql` legt nur zwei neue Tabellen an; vorhandene Daten bleiben unberührt.
- **Dauer an Erreichbarkeit und Gesundheit:** Die Auslöser „Erreichbarkeit“ (`availability`) und „Gesundheitsproblem“
  (`health`) haben ein optionales `for_seconds`: sie feuern erst, wenn das Gerät so lange nicht (bzw. wieder) erreichbar
  bleibt oder das Problem so lange offen bleibt (zum Beispiel „Wasserleck-Sensor 30 Minuten offline“). Wird der Zustand
  vorher beendet (Gerät kommt zurück, Problem gelöst), entfällt der Lauf. Nicht verfügbar für `mass_outage` und
  `command_unconfirmed` (sie werden nie „gelöst“); „Warten auf“ kennt keine Dauer. Nach einem Neustart des Kerns laufen
  wartende Zeiten nicht weiter (wie bei „Gerätezustand“ mit Dauer).

- **Relative Helligkeit und Räume als Ziel:** Die Aktion „Helligkeit ändern (relativ)“
  (`{"type":"brightness_step","capability_id":"…","step":-20}`, `step` ganzzahlig von −100 bis 100, nicht 0) rechnet
  vom **aktuellen** Wert jedes Lichts: ein ausgeschaltetes zählt als 0 %;
  das Ergebnis wird auf 0 bis 100 begrenzt, 0 schaltet das Licht aus (`turn_off`), alles darüber wird als
  `set_brightness` gesendet; ein Licht, dessen Fähigkeit `dimmable: false` angibt, wird übersprungen (Grund `not_dimmable`, auch
  ausgeschaltet); ein eingeschaltetes ohne gemeldete Helligkeit zählt als 100 %, ein Licht ganz ohne Meldung als nicht erreichbar
  (die Validierung lässt nur Lichter und Lichtgruppen zu, keine Steckdosen); ändert sich nichts (schon ganz hell oder aus), wird nichts gesendet (Schritt „übersprungen:
  schon richtig“). Ziel ist ein Licht, eine **Lichtgruppe** (jedes Mitglied geht von seiner eigenen Helligkeit aus) oder mit
  `"area_id":"…"` **alle Lichter eines Raums**. Mit `area_id` statt `capability_id` kann auch die Aktion „Gerät steuern“
  alle Lichter eines Raums schalten (`turn_on`, `turn_off`, `toggle`, `set_brightness`, `set_color_temp`, `set_color`);
  Zielregeln einer Zustandsregel bleiben eine einzelne Fähigkeit. Räume zählen nur die Lichter selbst (keine Gruppen, keine
  Steckdosen, deaktivierte Geräte nicht). Jedes Licht geht den normalen Befehlsweg: erneute
  Sicherheits- und PIN-Prüfung, Handbefehl-Sperre, Hin-und-her-Erkennung und Protokoll (Schritte `actions[n].targets[i]`).
  Findet sich gar kein Licht, ist der Schritt „übersprungen: kein Licht, das die Regel steuern kann“ (`no_target`) und die
  Regel läuft weiter. Ein **nicht erreichbares** Licht eines Raums oder einer
  Gruppe wird mit Hinweis (`unavailable`/`unknown`) übersprungen, die übrigen werden geschaltet; nur ein einzeln genanntes,
  nicht erreichbares Licht lässt den Schritt scheitern. Der Geräte-Befehlssatz (Plugins, SDK-Vertrag) bleibt
  unverändert: der Kern rechnet vor dem Senden auf `set_brightness` um.

- **MQTT-Nachricht senden** (Aktion `mqtt_publish`; der Kern hat den MQTT-Broker eingebaut, Verwaltung → MQTT):
  `{"type":"mqtt_publish","topic":"magicmirror/licht","payload":"{device}: {value}","retain":true,"qos":1,"format":"text"}`.
  Nur **mit der Freigabe
  „Darf sicherheitsrelevante Geräte steuern“** (`allow_security`; sonst `security_not_allowed`, zur Laufzeit abgelehnt).
  Warum: Die Nachricht geht als der Kern selbst in den Broker, also **an den Zugriffsregeln der MQTT-Konten vorbei**, und eine
  MQTT-Nachricht kann Geräte steuern, die über die Befehlswege hinter PIN-Schutz oder Sicherheitsfreigabe liegen (etwa
  `zigbee2mqtt/<Gerät>/set` oder `…/bridge/request/…`). **Gesperrt** sind deshalb alle Topics **auf oder unter den
  `mqtt_topics`-Präfixen der Plugins** (auch deaktivierter; maßgeblich ist, was das Plugin tatsächlich nutzt, also `mqtt_topics` und ein per Konfiguration geändertes `base_topic`, auch bei gestopptem Plugin) und unter denen des Kerns (`smarthome`, `homesphere`); das wird
  beim Speichern (`invalid_value`) und bei jedem Lauf geprüft (Schritt abgelehnt mit Grund `reserved_topic`), denn Plugins
  können nach dem Speichern dazukommen. **Erlaubt** bleibt alles andere, etwa Topics eigener Geräte oder Anzeigen
  (`magicmirror/…`); **Nicht gesperrt** sind Topics, die externe Broker-Konten nutzen (etwa Home Assistant als „Variante B“ mit `homeassistant/…`): der Kern kennt sie nicht, hier sind Administrator und `allow_security` die einzige Schranke. wer ein Plugin-Gerät steuern will, nimmt die Aktion „Gerät steuern“ mit ihren Prüfungen. Das Topic
  ist wörtlich (Platzhalter gelten nur im Inhalt): konkret, ohne `#` und `+`, nicht mit `$` beginnend, höchstens 512 Bytes.
  Der Inhalt darf die Platzhalter der Benachrichtigungen enthalten (siehe oben), höchstens 64 KiB; `retain` speichert die
  Nachricht im Broker (ein leerer Inhalt mit `retain` löscht sie), `qos` ist 0, 1 oder 2 (Standard 0). **`format: "json"`**:
  der Inhalt muss gültiges JSON sein und jeder Platzhalter innerhalb eines Strings stehen; eingesetzte Werte werden für JSON
  maskiert, ein Gerätename mit `"` kann das Dokument also nicht aufbrechen oder Felder einschleusen (beim Speichern geprüft:
  `invalid_value`). Läuft der Broker nicht (abgeschaltet oder nicht gestartet), endet der Schritt mit „nicht verfügbar“. Das
  Protokoll des Laufs nennt Topic und Inhalt, das Audit-Log nur Topic und Größe (`mqtt.publish`, Akteur „Automation <Name>“).

### Standard-Regeln

Beim Start legt der Kern fünf Regeln an: Wasserleck, verstummte Geräte, schwache Batterien, Massenausfall und offene
Türen bei Abwesenheit. Sie sind **ausgeschaltet** (ein Klick schaltet sie ein) und werden nur einmal angelegt; eine
gelöschte Standard-Regel bleibt gelöscht. Die **Wasserleck-Regel übernimmt neue Wassersensoren automatisch, solange sie
unverändert ist**; eine geänderte oder gelöschte Regel wird nicht angefasst, Sensoren, die dann nicht abgedeckt sind,
meldet die Gesundheit als `automation_sensor_uncovered`. Probleme von Regeln (fehlende Verweise, wiederholte Fehler,
wiederholte Ablehnungen (`automation_refused`, ab 3 in einer Stunde), fehlender Standort für Sonnenstand, verworfene
Ereignisse) stehen unter Verwaltung → Gesundheit.

## Modi und Anwesenheit

**Modi:** Verwaltung → Helfer.

- **Modi** sind virtuelle Geräte des Kerns: ein Schalter (an/aus) oder eine Auswahl, etwa „Kino“, „Urlaub“, „Nacht“.
  Sie erscheinen wie jedes Gerät in Dashboards, Verlauf und Automationen; wer sie schalten darf, regeln die normalen
  Rechte. Werte bleiben nach einem Neustart erhalten.

**Anwesenheit gehört zu Benutzern**, nicht zu einem Helfer. Verwaltung → Benutzer → Bearbeiten → „Anwesenheit“:

- Dort wählst du die **Geräte, die Anwesenheit melden** (Präsenzsensoren und andere Binärsensoren mit Präsenz-Hinweis,
  Personen-/Tracker-Zustände aus Home Assistant). Unter „Erweitert“ steht die Entprellzeit (Standard 3 Minuten).
- Ein Benutzer ist **zu Hause**, sobald ein Gerät an ist, und **abwesend** erst, wenn alle Geräte die Entprellzeit lang
  aus waren. **Ein nicht erreichbares Gerät zählt nie als abwesend**: ohne Gerät an und mit einem nicht erreichbaren
  gilt der Zustand als unsicher, der Benutzer bleibt, wie er war.
- **Handys sind automatisch dabei:** Ein iPhone, das ein Benutzer mit der HomeSphere-App registriert, zählt ohne
  weiteren Schritt für dessen Anwesenheit (in der Liste „automatisch“, nicht abwählbar); wird das Handy entfernt,
  verschwindet es auch aus der Anwesenheit.
- Das Gerät „Anwesenheit“ (für Automationen und Dashboards) hat eine Fähigkeit pro Benutzer mit Anzeigename und die
  Fähigkeit „Jemand zu Hause“, die alle zusammenfasst. Die Benutzerliste zeigt eine Spalte „Anwesenheit“ (Zu Hause,
  Abwesend, unsicher). Jeder Benutzer sieht unter Einstellungen → Profil, welche Geräte für ihn zählen (nur lesend).
- **Frühere Personen** (Anwesenheit war einmal ein Helfer): Ist eine Person mit einem Benutzer verknüpft, ist sie nun
  dessen Anwesenheit; Quellen, Entprellzeit und die Kennung der Fähigkeit bleiben, Automationen und Widgets laufen
  unverändert weiter. Mehrere Personen für denselben Benutzer: die älteste bleibt zugeordnet, die übrigen werden
  „nicht zugeordnet“. Personen ohne Benutzer arbeiten weiter und erscheinen unter Verwaltung → Helfer →
  „Nicht zugeordnete Anwesenheit“ (Hinweis auch in der Benutzerliste); dort ordnest du sie einem Benutzer zu (Quellen
  bleiben) oder löschst sie. Es wird nichts stillschweigend gelöscht.

## HomeSphere-App als Gerät

Jedes iPhone, das die HomeSphere-App registriert, ist ein Gerät seines Benutzers (Quelle `mobile_app`, Kachel
„HomeSphere App“ unter Verwaltung → Geräte & Dienste → Integrationen; ein Klick zeigt die Geräteliste, gefiltert).
Registriert wird in der App (Einstellungen → „Dieses iPhone in HomeSphere“) über die angemeldete Sitzung.

- **Fähigkeiten:** Anwesenheit (zu Hause = in einem Bereich, der „zählt als Zuhause“ ist; der primäre gehört immer
  dazu), Zone (Wert: `home` für den **primären Bereich**, `away` oder die Bereichs-ID der übrigen Bereiche; in
  Automationen als Auswahl mit Namen, `home` trägt den Namen des primären Bereichs), Standort (Breite, Länge, Genauigkeit, Zeitpunkt), Akku, Ladezustand,
  Letzte Meldung und Erreichbarkeit. Zustandswechsel lassen sich wie bei jedem Gerät als Auslöser und Bedingung
  nutzen; die Anwesenheit des Handys zählt automatisch für die Anwesenheit seines Benutzers
  (siehe [Modi und Anwesenheit](#modi-und-anwesenheit)).
- **Zonen:** alle Bereiche mit Ort (Verwaltung → Räume → Bereiche), der primäre zuerst (Feld `primary`, `home` ist bei
  ihm und bei jedem Bereich mit „zählt als Zuhause“ gesetzt). Die App erhält sie bei Registrierung und mit jeder
  Antwort. Ohne Bereich mit „zählt als Zuhause“ bleibt die Anwesenheit „nicht verfügbar“. Entscheidung: Mittelpunkt und Radius (Haversine); eine Meldung mit Genauigkeit über 500 m
  ändert die Zone nicht; verlassen wird eine Zone erst ab Radius plus Genauigkeit (höchstens 100 m); bei Überlappung
  gewinnt die kleinste Zone. Eine ältere Standortmeldung als die letzte wird ignoriert.
- **Erreichbarkeit:** Meldet das Gerät länger als das Dreifache des Meldeintervalls (`mobile.report_interval_s`,
  Standard 900 s) nichts, steht „Erreichbarkeit“ auf aus; die übrigen Werte behalten ihren letzten Stand (ein
  schweigendes Telefon ist nicht „abwesend“, sondern unerreichbar).
- **Datenschutz:** Der Standort steht **nicht im Verlauf** (Fähigkeits-Attribut `history: false`) und ist nur für den
  Besitzer (Recht „Ansehen“ auf dem Gerät, wird bei der Registrierung gesetzt) und Administratoren sichtbar. Gibt ein
  Administrator das Gerät weiteren Benutzern frei, sehen sie auch den Standort; das Rechtemodell kennt keine
  Ausnahme je Fähigkeit außer einem eigenen Recht „kein Zugriff“ auf die Fähigkeit Standort für diesen Benutzer.
- **Token:** Die Registrierung liefert einmalig ein Gerätetoken (`shm_…`, 256 Bit zufällig). Es gilt nur für dieses
  Gerät (Melden, Zonen, Abmelden), wird nur als SHA-256 gespeichert und steht in keinem Log, Audit-Eintrag oder
  einer späteren Antwort. Dieselbe `app_id` desselben Benutzers erneut registriert dasselbe Gerät mit neuem Token
  (das alte ist ungültig). Löschen des Geräts (Benutzer unter Einstellungen → Endgeräte, Administrator, Geräteliste
  oder die App selbst), Löschen des Benutzers oder Deaktivieren des Benutzers entzieht das Token. Audit:
  `mobile.register`, `mobile.remove`.
- **Schnittstelle** (alle unter `/api/v1`): `POST /mobile/devices` (Sitzung mit Origin oder unbeschränktes
  API-Token), `POST /mobile/devices/{id}/report` und `GET /mobile/devices/{id}/zones` (Gerätetoken, 60 Meldungen je
  Minute und Gerät), `DELETE /mobile/devices/{id}` (Besitzer, Administrator oder Gerätetoken),
  `GET /me/mobile-devices` (eigene Apps, für Einstellungen → Endgeräte).

## Benachrichtigungen

Jede Meldung steht in der **Mitteilungszentrale** (Glocke oben in der Oberfläche, live aktualisiert). Zusätzlich gibt es
optional Web Push und Telegram. Stufen: `info`, `warning`, `critical`.

- **Doppelte Meldungen:** Dieselbe Meldung (gleicher Schlüssel) innerhalb von 10 Minuten wird zusammengefasst („3×“). Wechselt
  eine Meldung öfter als 4-mal in 15 Minuten, gibt es eine Sammelmeldung und 30 Minuten Ruhe.
- **Kritisch** bleibt offen, bis sie bestätigt wird, und wird alle 5 Minuten wiederholt, höchstens 6-mal.
- **Ruhezeiten** (je Benutzer in den Einstellungen) unterdrücken Push nur für `info` und `warning`, nie für `critical`.
- **Sichtrecht:** Eine Meldung, die Geräte nennt, bekommt nur, wer auf **alle** genannten Geräte mindestens Sichtrecht
  hat. Ein Gast ohne Recht auf die Lampe erfährt weder, dass sie etwas gemeldet hat, noch, wie sie heißt.

### Web Push

- **HTTPS ist Pflicht**: Browser erlauben Push nur über HTTPS, also hinter dem Reverse Proxy (siehe
  [Reverse Proxy](#reverse-proxy-zoraxy)), nicht über `http://<IP-Adresse>:8080`.
- **Kontakt-E-Mail:** In den Einstellungen (Verwaltung → Einstellungen, `notify.push_contact`, z. B.
  `mailto:name@example.org`) einen Kontakt für Push-Benachrichtigungen eintragen. **Ohne ihn lehnt Apples Push-Dienst
  die Nachrichten ab** (Safari, iPhone, iPad, Mac).
- **iPhone und iPad:** Push funktioniert nur in der **Homescreen-App**: Seite in Safari öffnen, Teilen → „Zum
  Home-Bildschirm“, die App von dort starten und erst dort Push aktivieren.
- Die Abonnements gelten **je Endgerät**: Jeder Benutzer aktiviert Push selbst unter Einstellungen → Push-Benachrichtigungen.
  Beim **Abmelden** wird das Abonnement des Geräts entfernt. Höchstens **25 Abonnements je Benutzer**; Abonnements, deren
  Zustellung wiederholt scheitert oder die der Push-Dienst nicht mehr kennt, räumt der Kern selbst weg.
- Der private VAPID-Schlüssel liegt im Secrets-Speicher und wird von der Schnittstelle nie ausgegeben.
- Ein Test-Push ist unter Einstellungen möglich. Übersicht der Kanäle: Verwaltung → Benachrichtigungen.

### Telegram

1. Bei `@BotFather` in Telegram einen Bot anlegen und das Token kopieren.
2. Ein Administrator trägt es unter Einstellungen → Telegram → „Bot-Token“ ein. Das Token ist **nur schreibbar**: Es wird
   verschlüsselt gespeichert und nie wieder angezeigt (ersetzen oder entfernen geht jederzeit). Lehnt Telegram das Token
   ab, hält der Kern die Abfrage an und meldet `notify_telegram_token_invalid`.
3. Jeder Benutzer verknüpft sich selbst: Einstellungen → Telegram → „Mit Telegram verknüpfen“ erzeugt einen
   **Einmal-Code, der 10 Minuten gilt**. Ihn in einem **privaten Chat** an den Bot senden (`/start <Code>` oder nur den
   Code); Gruppen werden nicht akzeptiert. Danach kommen Meldungen in diesen Chat; „Verknüpfung lösen“ beendet das. Ein
   Chat, der schon mit einem anderen Benutzer verknüpft ist, wird nie umgehängt (der Code verfällt, der Bot schweigt).

Der Kern holt Nachrichten per Long Polling ab; es ist keine eingehende Verbindung und keine öffentliche Adresse nötig.

## Aufgaben

Aufgabenlisten und Putzplan. Listen und Rechte pflegen Administratoren unter Verwaltung → Aufgaben; abgehakt und
bearbeitet wird nur auf Dashboards, mit den Widgets „Aufgabenliste“ (`task_list`) und „Putzplan“ (`chore_week`).

- **Standard-Dashboard „Aufgaben“** (Vorlage `todo`): Neue Installationen bekommen es automatisch, bestehende legen es
  unter Verwaltung → Dashboards aus der Vorlage an. Es zeigt jedem genau die Listen, die er sehen darf (oben der Putzplan
  über die Listen mit wiederkehrenden Aufgaben), und ist für alle sichtbar, die mindestens eine Liste sehen. Ein
  ausdrückliches Verbot in den Dashboard-Rechten geht vor. Es lässt sich nicht in ein freies Dashboard umwandeln.
- **Datum und Uhrzeit** gelten immer in der Zeitzone der Plattform (Verwaltung → Einstellungen → Standort und Zeit),
  nicht in der des Browsers. Fälligkeiten sind ein Tag (`YYYY-MM-DD`), optional mit Uhrzeit.
- **Überfällig ist tagesgenau:** Eine Aufgabe ist überfällig, sobald ihr Fälligkeitstag vorbei ist. Die Uhrzeit zählt
  dafür nicht – eine Aufgabe „heute, 09:00“ heißt bis Mitternacht „heute“ und erst am Folgetag „überfällig“. Die Uhrzeit
  bestimmt nur den Zeitpunkt der Erinnerung und des Auslösers „Aufgabe fällig“.
- **Personen** sind die Anwesenheiten der Benutzer (Verwaltung → Benutzer → Anwesenheit; ein Benutzer ohne eingerichtete
  Anwesenheit ist hier noch keine Person) und die nicht zugeordneten unter Verwaltung → Helfer. Zuständigkeit und Wechsel beziehen sich auf sie;
  Erinnerungen erreichen eine Person nur über den mit ihr verknüpften Benutzer.

### Listen und Rechte

Jede Liste hat optional einen Raum oder eine Person (nur zur Anzeige) und eigene Einstellungen für Erinnerungen. Rechte
werden je Liste an Benutzer oder Rollen vergeben, in drei Stufen:

| Stufe        | darf                                                                  |
|--------------|-----------------------------------------------------------------------|
| Ansehen      | Liste, Aufgaben und Verlauf sehen                                     |
| Abhaken      | zusätzlich abhaken, rückgängig machen, erledigte wieder öffnen        |
| Bearbeiten   | zusätzlich Aufgaben anlegen, ändern (Wiederholung, Wechsel), löschen  |

- Administratoren dürfen immer alles; deaktivierte Benutzer nichts.
- Ein Eintrag für den Benutzer geht seinen Rollen vor (auch nach unten); sonst gilt die höchste Stufe seiner Rollen.
- **Ohne Eintrag ist die Liste unsichtbar:** Die Schnittstelle antwortet für Liste, Aufgaben und Verlauf mit 404, das
  Widget zeigt nur „Keine Berechtigung“ ohne Listennamen, `tasks_changed` über WebSocket und Erinnerungen kommen nicht an.
- Listen anlegen, umbenennen, löschen und Rechte vergeben nur Administratoren. Löschen entfernt die Aufgaben und ihren
  Verlauf mit. Änderungen stehen im Protokoll (`task_list.*`, `task.*`, nur mit IDs).

### Wiederholung und Wechsel

Eine Aufgabe ist einmalig oder wiederkehrend: täglich, wöchentlich (an gewählten Wochentagen), monatlich (an einem Tag
des Monats; gibt es ihn nicht, am Monatsletzten) oder jährlich, jeweils alle 1–365 Einheiten. Eine wiederkehrende Aufgabe
braucht eine erste Fälligkeit. Es gibt nie zwei offene Vorkommen und nie ein Zurücksetzen von Hand: Abhaken rückt die
Aufgabe selbst weiter.

- **Nach festem Plan:** Die neue Fälligkeit ist der erste Termin des Plans **nach heute**. Wird verspätet abgehakt (die
  Aufgabe „Montags Bad“ erst am Donnerstag der übernächsten Woche), werden die dazwischen verpassten Termine im Verlauf
  als **ausgelassen** vermerkt (höchstens 50) und nicht nachgeholt; der Plan bleibt beim Montag. Ein Termin von heute
  zählt nicht als ausgelassen.
- **Ab dem Tag der Erledigung:** Die neue Fälligkeit ist der Tag des Abhakens plus der Abstand („3 Tage nach
  Erledigung“), egal wann sie fällig war.
- **Wechsel:** Eine geordnete Liste von Personen, die sich abwechseln. Ohne eigene Angabe ist die erste zuständig. Beim
  Abhaken wird die nächste nach der bisher zuständigen dran, zyklisch. Bei einem Termin, der beim verspäteten Abhaken
  ausgelassen wird, rückt der Wechsel **nicht** weiter: Wer dran war und nicht erledigt hat, bleibt bis zum Abhaken
  zuständig, danach folgt die nächste Person. Gelöschte Personen werden übersprungen; ist die bisher zuständige nicht
  mehr im Wechsel, ist die erste dran.
- **Rückgängig:** Bis 10 Minuten nach dem Abhaken (das Widget zeigt dafür 10 Sekunden lang „Rückgängig“; danach geht es
  über die Schnittstelle). Fälligkeit und Zuständigkeit kommen zurück, der Verlaufseintrag samt ausgelassenen Terminen
  verschwindet. Das Abhaken anderer (oder einer Automation) macht nur rückgängig, wer „Bearbeiten“ hat; nach einer
  Änderung an der Aufgabe geht es nicht mehr.
- **Gleichzeitig abhaken:** Haken zwei Personen dieselbe Fälligkeit zugleich ab, rückt die Aufgabe nur einmal weiter; die
  zweite bekommt „Die Aufgabe wurde inzwischen schon erledigt oder geändert.“
- **Bearbeiten während jemand abhakt:** Der Dialog speichert nur die geänderten Felder und nur, solange die Aufgabe
  unverändert ist (`expected_updated_at`, sonst 409 `conflict`). Wurde sie inzwischen abgehakt oder anderswo geändert,
  lädt der Dialog die aktuelle Fassung, behält die eigenen Änderungen und bittet, erneut zu speichern – ein Abhaken wird
  so nie zurückgerollt.
- **Einmalige Aufgaben** bleiben nach dem Abhaken 7 Tage als erledigt sichtbar (`tasks.done_visible_days`) und lassen sich
  wieder öffnen. Den Verlauf hält die Plattform 365 Tage (`tasks.history_days`).
- Der **Putzplan** zeigt je Woche, wer an welchem Tag dran ist, was erledigt, offen, überfällig oder ausgelassen ist; in
  der Spalte von heute wird abgehakt.

### Erinnerungen und Sammelmeldung

Einstellbar je Liste (Verwaltung → Aufgaben → Liste):

- **Bei Fälligkeit erinnern** (Standard an): am Fälligkeitstag zur Uhrzeit der Aufgabe, ohne Uhrzeit zur
  Erinnerungszeit aus den Systemeinstellungen (`tasks.default_reminder_time`, Standard 08:00). Stufe `info`, Text
  „Fällig: <Titel>“ mit der Liste. Ein Tag, an dem die Plattform durchgehend aus war, wird nicht nachgeholt; die Aufgabe
  erscheint dann in der Sammelmeldung.
- **Tägliche Sammelmeldung** zu überfälligen Aufgaben (Standard 18:00): einmal am Tag je Empfänger, etwa
  „3 Aufgaben überfällig“ mit den Listen. Wird nach der Uhrzeit noch eine Aufgabe überfällig gesetzt, folgt eine
  ergänzte Meldung, die wieder alle überfälligen Aufgaben des Tages enthält. **Abschalten:** in der Liste den Haken bei
  „Tägliche Sammelmeldung zu überfälligen Aufgaben“ entfernen und speichern (über die Schnittstelle
  `notify_overdue_time: ""` bei `PATCH /api/v1/admin/tasks/lists/{id}`); die Erinnerung bei Fälligkeit schaltet „Bei
  Fälligkeit erinnern“ getrennt ab.
- **Empfänger:** der mit der zuständigen Person verknüpfte Benutzer, sonst alle mit mindestens „Abhaken“ (also auch
  Administratoren) – immer nur, wer die Liste sehen darf.
- Jede Erinnerung wird einmal je Fälligkeit geschickt, auch über einen Neustart oder eine zurückgestellte Uhr hinweg
  (vermerkt in `task_reminders`). Scheitert der Versand, versucht es der Kern minütlich erneut, längstens bis Mitternacht.

### Automationen mit Aufgaben

- **Auslöser „Aufgabe fällig“** (`task_due`): feuert einmal je Fälligkeit zu ihrer Uhrzeit bzw. zur Erinnerungszeit,
  optional nur für eine Liste, eine Aufgabe oder die zuständige Person. Er feuert **nicht**
  - für eine Fälligkeit, die verstrich, während der Kern aus war (kein Nachholen nach einem Neustart);
  - für eine Aufgabe, die erst angelegt oder geändert wurde, als sie schon fällig war (verhindert, dass eine Regel
    „fällig → Aufgabe anlegen, fällig heute“ sich selbst endlos auslöst); auch Rückgängig löst ihn nicht erneut aus;
- **Auslöser „Aufgabe erledigt“** (`task_completed`): feuert beim Abhaken, optional gefiltert auf Liste, Aufgabe oder
  die Person, die dran war. Rückgängig löst ihn nicht aus.
- **Aktion „Aufgabe anlegen“** (`task_create`): legt in einer Liste eine Aufgabe an (Titel, optional Notiz,
  Fälligkeit „heute“, „in N Tagen“ oder keine, zuständige Person).
- Regeln sehen und bearbeiten jede Aufgabenliste (Systemrechte); die Liste muss beim Speichern existieren. Eine von einer
  Regel angelegte Aufgabe hat keinen Ersteller. Ein „Warten auf“ kann nicht auf einen Aufgaben-Auslöser warten.

### Datensicherung

Der YAML-Export enthält `task_lists.yaml` (Listen, Erinnerungs-Einstellungen, Rechte) und `tasks.yaml` (offene und
wiederkehrende Aufgaben); erledigte einmalige Aufgaben, Verlauf und Helfer-Personen fehlen. Beim Import bleiben
Personenbezüge nur erhalten, wenn die Person im Ziel existiert. **Achtung:** Der Stand der Datei gilt – ein Import einer
älteren Sicherung öffnet einmalige Aufgaben wieder, die seitdem erledigt wurden. Einzelheiten:
[betrieb/datensicherung.md](betrieb/datensicherung.md#exportimport-der-konfiguration).

## Umzug aus Home Assistant

Verwaltung → Automationen → „Aus Home Assistant übernehmen“ (braucht die Brücke, siehe
[Parallelbetrieb zu Home Assistant](#parallelbetrieb-zu-home-assistant)). Der Umzug ist **nur lesend**: In HA wird
nichts verändert, und HA-Automationen laufen dort weiter.

- Die Liste zeigt je HA-Automation, was sich übernehmen lässt, und die **Lücken** nach Schwere: `omit` (ein Teil wurde
  weggelassen, Verhalten geht verloren), `note` (Hinweis) und `loosened`.
- **Übernommen wird nur, was die Regel nie lockerer macht als in HA:** Es wird ausschließlich **weggelassen**, nie
  gelockert oder geraten. Alles, was die Regel lockern würde (etwa eine Bedingung, die sich nicht abbilden lässt), macht
  die Automation **nicht übernehmbar**; ein ausgelassener Wächter, eine Wartezeit oder ein Abbruch schneiden den Rest
  der Aktionsfolge ab.
- **Vorlagen (Templates) werden nie ausgeführt**, und aus HA wird nie ein Skript. Was nur mit Vorlagen ausdrückbar
  ist, wird als Lücke gemeldet.
- **Übernommene Regeln sind immer ausgeschaltet.** Erst nach Durchsicht der Lücken und einem Probelauf im Editor
  einschalten.
- **Schlösser, Alarmanlagen und PIN-Geräte steuert ein Import nie**: Die übernommene Regel hat keine Sicherheitsfreigabe;
  Befehle dafür fallen als Lücke weg.
- Ein HA-„Helfer“ ohne Aktionen (ein Schalter, den andere Automationen setzen) lässt sich besser als Modus anlegen
  (Verwaltung → Helfer).
- **Auslöser-IDs:** Die `id:` eines HA-Auslösers wird zur Kennung des Auslösers; teilen sich mehrere Auslöser eine ID (in HA
  erlaubt), bekommen die weiteren ein Suffix (`aus`, `aus-2`), und `condition: trigger` nennt alle. Eine ID, die kein
  übernommener Auslöser trägt (der Auslöser fiel weg), kann nie zutreffen und wird aus der Liste gestrichen (Hinweis
  `unknown_trigger_id`); bleibt keine übrig, gilt die Bedingung als unvollständig (Lücke, nie gelockert). `choose`-Zweige,
  die nur auf `condition: trigger` prüfen, sind damit übernehmbar. IDs in `wait_for_trigger` entfallen.
- **Automationen schalten:** `automation.turn_on`, `turn_off` und `toggle` auf Automationen (`automation.*`) werden zur
  Aktion „Automation ein-/ausschalten“, `condition: state` auf `automation.*` (`on`/`off`, ohne Attribut und Dauer) zur
  Bedingung „Automation ist an“. Das geht nur für HA-Automationen, die **schon übernommen** wurden (erst die Ziele
  übernehmen, dann die Regel, die sie schaltet); sonst eine Lücke `unknown_entity`. `turn_off` mit `stop_actions: false`,
  `automation.trigger` und andere Daten fallen als Lücke weg. Importierte Regeln haben keinen
  Besitzer (sie laufen mit Systemrechten).
- **Relative Helligkeit:** `light.turn_on` mit `brightness_step_pct` (oder `brightness_step`, 0 bis 255, auf Prozent
  umgerechnet) wird zur Aktion „Helligkeit ändern (relativ)“; Werte außerhalb von −100 bis 100, 0, die Kombination mit
  `brightness_pct` und Vorlagen fallen als Lücke weg. Ziele per `area_id` (Raum) bleiben eine Lücke (`target_scope`): HA-Räume
  lassen sich nicht automatisch HomeSphere-Räumen zuordnen, die Aktion legt man von Hand an.
- **MQTT:** `mqtt.publish` ist eine Lücke (`security_relevant`): die Aktion braucht `allow_security`, das ein Import keiner Regel
  gibt. Der Administrator legt sie von Hand an.
- **Selbstbezug:** schaltet oder fragt eine Automation sich selbst, entfällt der Teil mit der Lücke `self_reference` (eine Regel
  schaltet sich nie selbst); bei einer Bedingung ist die Regel dann nicht übernehmbar.
- **Standard-ID:** Ein Auslöser ohne `id:` hat in HA seinen Listenindex als ID; `condition: trigger` mit `"0"`, `"1"` … wird
  richtig zugeordnet (der Auslöser bekommt dann die Kennung `0`, `1` …).
- **Zahlen und Dauer:** `input_number.set_value` wird zu `set_value` auf der Zahl, wenn die Brücke die Entität als Gerät
  kennt; `state … to: unavailable` mit `for` wird zum Auslöser „Erreichbarkeit“ mit Dauer (`for_seconds`). `timer.*`-Aufrufe
  gibt es als Lücke (`unsupported_service`): Timer-Helfer lassen sich nicht automatisch zuordnen, die Aktion „Timer
  steuern“ legt man von Hand an.

## Kalender

Quellen und Rechte: Verwaltung → Kalender (CalDAV, iCloud, ICS-Abo). Termine zeigt und bearbeitet das Dashboard „Kalender“.

- **iCloud** braucht ein app-spezifisches Passwort (unter appleid.apple.com erzeugen), nicht das Apple-Passwort.
- **ICS-Abos** werden nur gelesen; Termine daraus lassen sich nicht ändern.
- **Passwörter** der Quellen werden verschlüsselt abgelegt und stehen nicht im YAML-Export. Nach einem Import das Passwort
  der Quelle neu eintragen (Verwaltung → Kalender → Quelle → „Neues Passwort“).
- **Netz:** Kalenderanfragen ignorieren `HTTP_PROXY` & Co. und gehen nie an Link-Local- oder Metadaten-Adressen
  (z. B. 169.254.169.254). Adressen im privaten LAN sind erlaubt.
- **Passwort über `http://`:** Anmeldedaten gehen über unverschlüsseltes HTTP nur an lokale Adressen (Loopback und privates
  LAN, z. B. 192.168.x.x, 10.x.x.x). Tailscale/CGNAT-Adressen (100.64.0.0/10) zählen nicht als lokal – dort HTTPS
  verwenden. Löst ein Name in mehrere Adressen auf, werden sie nacheinander probiert (kein „Happy Eyeballs“); eine
  nicht erreichbare erste Adresse verzögert den Abgleich daher bis zu ihrem Timeout.

## Bekannte Grenzen

- Seiten mitgelieferter und von Hand abgelegter Plugins laufen im Origin des Kerns (mit dessen Sitzung); nur
  Marktplatz-Plugins und Widget-Pakete sind abgeschottet (siehe [Marktplatz](#abschottung-fremder-widgets-und-plugin-seiten)).
- Die Web-App baut mit Node 20 / SvelteKit 2; das Update auf Node 22 / SvelteKit 3 steht aus.
- Noch keine Image-Registry und keine Installer-URL.
- HTTPS nur über einen Reverse Proxy; Web Push braucht ihn (siehe [Benachrichtigungen](#benachrichtigungen)).

## Fehlersuche

- **Logs:** `docker compose -f /opt/smarthome/compose.yaml logs -f` (bzw. `journalctl -u smarthome -f`). Zustand von
  Plugins, Verbindungen und Geräten: Verwaltung → Gesundheit.
- **„… is owned by uid 0, not by the user the core runs as“ / „permission denied“ unter `<data>/run` im Dev-Betrieb:**
  Das Datenverzeichnis stammt aus einem Start als root (mit Isolation gehören `<data>`, `run/`, `launcher/` und `plugins/`
  root). Für den Dev-Betrieb ein eigenes Datenverzeichnis nehmen oder – **nur für ein Dev-Datenverzeichnis, nie für
  `/opt/smarthome/data` oder ein anderes produktives** – es zurückgeben: `sudo chown -R "$(id -u)" ./data`. Ein
  produktives Datenverzeichnis nie rekursiv `chown`en: es würde die Trennung zwischen Kern, Launcher und Plugins
  aufheben. Umgekehrt (erst Dev, dann Container) richtet der Kern die Rechte beim Start als root
  selbst ein.
- **macOS, Dev-Betrieb: „socket path … longer than 103 bytes“:** Unix-Socket-Pfade sind unter macOS auf 104 Byte begrenzt;
  `<data>/run/plugins/<id>.sock` wird bei tief liegenden Projektordnern zu lang. Ein kurzes Datenverzeichnis nehmen,
  z. B. `--data-dir /tmp/sh`.
- **Browser kann nichts ändern (403 „origin not allowed“) hinter dem Proxy:** `trusted_proxies` fehlt, siehe
  [Reverse Proxy](#reverse-proxy-zoraxy).
- **Einrichtung meldet „host_not_allowed“:** über `http://<IP-Adresse>:8080` statt über den Proxy-Namen öffnen.
- **„found … at its old location“ beim Start:** Datenbank/Schlüssel liegen noch direkt in `<data>`; nach
  `<data>/core/` verschieben (samt `-wal`/`-shm`).

## Aufgaben und Kalender aus Plugins

Ein Plugin mit `provides: [tasks]` und/oder `provides: [calendar]` in der `plugin.yaml` liefert Listen bzw. Kalender an die
eingebauten Funktionen (Details für Autoren: `sdk/go/pluginsdk`, Typen `TaskProvider`, `CalendarProvider`).

- **Aufgaben:** Verwaltung › Aufgaben › „Listen aus Plugin übernehmen“. Übernommene Listen sehen zunächst nur Admins, Rechte
  vergibt man wie bei lokalen Listen. Die Aufgaben werden gespiegelt (Widgets, Wochenansicht, Erinnerungen und Automationen
  arbeiten unverändert); das Plugin bleibt die Wahrheit. Abgleich alle `tasks.plugin_sync_minutes` Minuten (Standard 5), sofort
  wenn das Plugin Änderungen meldet und nach jedem Schreiben. Anlegen, Bearbeiten, Löschen und Abhaken gehen zuerst an das
  Plugin; schlägt das fehl, bleibt alles unverändert. Ist das Plugin nicht erreichbar, bleibt die Liste mit Hinweis
  „Quelle nicht erreichbar“ und ist nur lesbar.
- **Kalender:** Verwaltung › Kalender › „Quelle hinzufügen“ › Art „Plugin“. Die Termine (30 Tage zurück bis 400 Tage voraus)
  holt die vorhandene Abgleichschleife. Meldet das Plugin einen Kalender als beschreibbar (`CalendarWriter`), lassen sich dort mit Recht „Bearbeiten“ einmalige Termine anlegen, ändern und löschen (das Plugin führt es in der Quelle aus, danach wird sofort abgeglichen); alle anderen Plugin-Kalender sind nur lesbar.
- Sicherung: siehe [Datensicherung](betrieb/datensicherung.md).

### OAuth-Anmeldung für Plugins

Plugins, die sich bei einem Dienst per OAuth anmelden (z. B. Google Kalender), brauchen eine Adresse, zu der der Dienst den
Browser zurückschickt. Die Plattform bietet sie jedem Plugin an, das die Admin-Aktion `oauth_callback` in seiner
`plugin.yaml` deklariert: `GET <Adresse der Plattform>/api/v1/plugins/<id>/oauth/callback`.

- **Adresse:** aus „Öffentliche Adresse der Plattform“ (`apps.platform_url`), wenn gesetzt, sonst die Adresse, unter der die
  Seite aufgerufen wurde (hinter einem Proxy zählen `trusted_proxies` und `X-Forwarded-Proto`); der Host der Anfrage wird
  dafür nur übernommen, wenn er `localhost`/eine Loopback-Adresse ist oder in `allowed_origins` steht – sonst gibt es keine
  Adresse (Hinweis „invalid_host“), damit ein gefälschter Host-Header nie in eine Rücksprungadresse gelangt.
- **State:** Die Plattform vergibt den `state` selbst (Aktion `oauth_redirect_uri`, an Admin-Sitzung und Plugin gebunden,
  einmalig, 10 Minuten gültig) und weist jeden Callback ab, dessen `state` nicht zu dieser Sitzung und diesem Plugin passt,
  bevor das Plugin gefragt wird. Dienste wie Google verlangen
  `https://` (nur `localhost`/`127.0.0.1` dürfen `http` sein) und einen Rechnernamen statt einer IP-Adresse; sonst zeigt die
  Plugin-Seite einen Hinweis. Für den Normalbetrieb deshalb die öffentliche Adresse mit `https://` eintragen.
- **Ablauf:** Der Browser des angemeldeten Admins kommt vom Dienst zurück (Sitzungs-Cookie, `state` wird vom Plugin geprüft).
  Ohne Sitzung leitet die Route zur Anmeldeseite, Nicht-Admins bekommen 403, ein Plugin ohne die Aktion eine Fehlerseite.
  `code`, `state`, `error` und `error_description` gehen unverändert (und längenbegrenzt) an die Aktion; danach landet der
  Browser auf einer Seite des Plugins mit dem Hinweis „Anmeldung abgeschlossen“ bzw. dem Fehlergrund. `code` und `state`
  werden weder protokolliert noch im Audit-Log festgehalten (dort steht nur das Ergebnis).

