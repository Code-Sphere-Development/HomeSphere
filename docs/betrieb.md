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

Umgebungsvariablen: `SMARTHOME_IMAGE` (Image; Pflicht, solange kein Image veröffentlicht ist – z. B. das mit
`make docker` gebaute `smarthome:dev`: `sudo SMARTHOME_IMAGE=smarthome:dev sh install.sh`), `SMARTHOME_DIR`
(Standard `/opt/smarthome`).

Der Container ([`deploy/compose.yaml`](../deploy/compose.yaml)):

- `network_mode: host` – Matter und mDNS (ab Teilprojekt 2) brauchen Multicast im LAN; die Oberfläche hört auf Port 8080.
- `restart: unless-stopped` – nötig für die Wiederherstellung (der Kern endet mit Exit-Code 75 und wird neu gestartet).
- `./data:/data` – alles Veränderliche liegt dort (Datenbank, Schlüssel, Sicherungen, Plugin-Daten).
- `devices:` (auskommentiert) – Funk-Sticks per stabilem Pfad `/dev/serial/by-id/…` durchreichen. Nie `privileged: true`.
- `security_opt: [no-new-privileges:true]`, `cap_drop: [ALL]` und nur die nötigen Capabilities: `CHOWN`, `FOWNER`,
  `DAC_READ_SEARCH` (Datenverzeichnis anlegen und prüfen), `SETUID`, `SETGID` (Kern und Plugins wechseln auf eigene
  Benutzer), `KILL` (Plugins unter fremden UIDs beenden). Ermittelt durch Start mit `cap_drop: ALL` und schrittweises
  Hinzufügen; `no-new-privileges` stört den Benutzerwechsel nicht (er läuft über `setuid()`, nicht über setuid-Programme).

Das Image enthält den Kern, die Web-App und die eingebauten Plugins (Simulator, Home-Assistant-Brücke) unter
`/opt/smarthome/plugins/<id>/`. Der Einstiegspunkt ([`deploy/entrypoint.sh`](../deploy/entrypoint.sh)) legt den
Benutzer `smarthome` (UID/GID 10000) an und startet `smarthome serve --data-dir /data --plugin-dir /opt/smarthome/plugins`
als root unter `tini`; der Kern senkt danach selbst die Rechte (siehe [Plugin-Isolation](#plugin-isolation)).
Weitere Argumente hinter dem Image-Namen gehen an `smarthome serve` (z. B. `--listen :8081`).

**Erste Einrichtung:** `http://<IP-Adresse>:8080` öffnen, erstes Administratorkonto anlegen, Zwei-Faktor-Anmeldung
einrichten (für Admins Pflicht) und die Wiederherstellungscodes sichern. Die Einrichtung geht nur über die IP-Adresse,
`localhost` oder einen `.local`-Namen (oder einen in `allowed_origins` eingetragenen Origin) – so kann eine fremde Webseite
per DNS-Rebinding das Admin-Konto nicht vorher anlegen.

## Update

```sh
cd /opt/smarthome
docker compose pull
docker compose up -d
```

Vorher eine Sicherung anlegen (Verwaltung → Datensicherung oder `POST /api/v1/admin/backups`). Migrationen laufen beim
Start automatisch. Ein selbst gebautes Image: `make docker` und dann `docker compose up -d` (der Tag in `compose.yaml`
muss passen).

## Ohne Docker (systemd)

Für das spätere Proxmox-LXC-Skript und Installationen ohne Docker. Bauen: `make web build` (oder die Binaries aus einem
Image kopieren). Der Kern startet als **root**, damit er den Launcher für die Plugin-Isolation abspalten kann; er selbst
wechselt danach auf UID/GID 10000.

```sh
groupadd --gid 10000 smarthome
useradd --uid 10000 --gid 10000 --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin smarthome
install -o root -g root -m 0755 bin/smarthome /usr/local/bin/smarthome
for id in simulator hass; do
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
Description=Smarthome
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
3. In Smarthome: Verwaltung → Plugins → Home Assistant: URL (z. B. `http://192.168.178.44:8123`) und Token eintragen,
   Modus „nur lesen“ lassen, Plugin aktivieren. Das Token wird verschlüsselt gespeichert und nie wieder angezeigt.
4. Erst wenn alles passt, kann der Modus auf „steuern“ gestellt werden.

**Achtung:** Das Token gehört einem HA-Administrator und erlaubt damit **volle Kontrolle über Home Assistant** – der
Modus „nur lesen“ ist eine Einstellung von Smarthome, keine Einschränkung des Tokens. Wird die Brücke nicht mehr gebraucht
oder besteht der Verdacht, dass Server, Sicherung oder Wiederherstellungsschlüssel in fremde Hände gelangt sind: das
Token in HA widerrufen (Profil → Sicherheit → Langlebige Zugriffstoken → löschen) bzw. den HA-Benutzer deaktivieren.

Ist HA nicht erreichbar, startet der Kern trotzdem; HA-Geräte stehen auf „unbekannt“ bzw. „nicht erreichbar“, die Brücke
verbindet sich mit Backoff neu (Gesundheit: `bridge_disconnected`).

## Reverse Proxy (Zoraxy)

HTTPS kommt im Fundament über einen Reverse Proxy (bei Collin Zoraxy):

1. In Zoraxy einen Proxy-Host anlegen, Ziel `http://<IP des Smarthome-Servers>:8080`; WebSockets müssen durchgereicht werden
   (Zoraxy macht das von sich aus). Den `Host`-Header unverändert lassen.
2. In Smarthome unter Verwaltung → Einstellungen → „Vertrauenswürdige Proxys“ (`trusted_proxies`) die Adresse von Zoraxy
   eintragen (Adresse oder CIDR, z. B. `192.168.178.10`).

Warum Schritt 2 nötig ist: Nur von eingetragenen Proxys glaubt der Kern `X-Forwarded-For` und `X-Forwarded-Proto`.
Ohne Eintrag

- stehen im Protokoll die Adresse des Proxys statt der echten Client-IPs, und die Anmelde-Drosselung trifft alle zugleich;
- hält der Kern die Verbindung für `http`, während der Browser `https://…` als Origin sendet – **ändernde Anfragen aus dem
  Browser (Anmelden, Schalten, Speichern) werden dann mit 403 abgelehnt**; Cookies bekommen kein `Secure`.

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

## MQTT-Broker

Der eingebaute MQTT-Broker hört auf `127.0.0.1:1883` (optional auch im Heimnetz, Verwaltung unter Administration → MQTT-Broker). Externe Konten werden nach 10 falschen Passwörtern pro Minute von derselben Adresse bzw. 20 pro Minute für denselben Benutzernamen vorübergehend gesperrt; die Zugänge der Plugins sind davon nicht betroffen.

## Zigbee (eingebauter Modus)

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
  Die Konfigurationsdatei wird bei jedem Start im Kern (Zugang, Port, Kanal, Basis-Topic) überschrieben, alles, was
  Zigbee2MQTT selbst darin ablegt (Gerätenamen, PAN-ID), bleibt erhalten.
- **Netzwerkschlüssel sichern:** `secret.yaml` enthält den Schlüssel des Zigbee-Netzes. Er wird einmal erzeugt und nie
  geändert; wer ihn (und `database.db`) verliert, muss alle Geräte neu anlernen. Die Datensicherung des Kerns sichert die
  Plugin-Verzeichnisse nicht: `<data>/plugins/zigbee/z2m/` selbst sichern (z. B. bei gestopptem Container kopieren) und wie
  ein Geheimnis behandeln; die Berechtigungen (0600) nicht lockern.
- **Zigbee2MQTT fehlt** (z. B. beim Start ohne Image, `SMARTHOME_Z2M_DIR` zeigt ins Leere): Das Plugin meldet einen Fehler
  im Log und alle Geräte als nicht verfügbar (`coordinator_offline`). Node.js wird über `SMARTHOME_NODE`, den `PATH` oder
  `/usr/local/bin/node` gefunden.
- Lizenzen der mitgelieferten Programme: `THIRD_PARTY.md` (Zigbee2MQTT steht unter GPL-3.0 und läuft als eigenes Programm).

## Bekannte Grenzen

- Plugin-Seiten laufen im Origin des Kerns (mit dessen Sitzung). Für die eingebauten Plugins vertretbar; bevor fremde
  Plugins installiert werden können (Marktplatz), müssen ihre Seiten in eine Sandbox.
- Die Web-App baut mit Node 20 / SvelteKit 2; das Update auf Node 22 / SvelteKit 3 steht aus.
- Noch keine Image-Registry und keine Installer-URL.
- HTTPS nur über einen Reverse Proxy.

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
