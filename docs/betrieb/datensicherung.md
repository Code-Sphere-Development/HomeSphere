# Datensicherung, Wiederherstellung, Export/Import

## Sicherungen

- Eine Sicherung ist eine vollständige, konsistente Kopie der Datenbank (`VACUUM INTO`, auch während der Kern schreibt),
  gzip-komprimiert: `<data>/core/backups/smarthome-YYYYMMDD-HHMMSS.db.gz` (Zeit in UTC). Plugin-Konfigurationen sind
  enthalten. Ältere, unkomprimierte Sicherungen (`….db`) bleiben erhalten und werden weiter aufgelistet, heruntergeladen,
  wiederhergestellt und gelöscht; `backup_keep` zählt beide Formate zusammen. Von Hand lässt sich eine Sicherung mit
  `gunzip smarthome-YYYYMMDD-HHMMSS.db.gz` entpacken.
- Zeitplan über Einstellungen (ohne Neustart änderbar):
  - `backup_schedule` – Uhrzeit der täglichen Sicherung, Ortszeit, `"HH:MM"` (Standard `"03:30"`); leer = aus.
  - `backup_keep` – so viele Sicherungen bleiben erhalten (Standard 7, mindestens 1). Gilt auch für manuelle Sicherungen;
    `pre-restore-*`-Kopien werden nie automatisch gelöscht.
  - `backup_target_dir` – optional, absoluter Pfad eines eingehängten Ziels (NAS); jede Sicherung (geplant und manuell) wird
    dorthin kopiert, dort gilt dieselbe Anzahl. Das Verzeichnis muss existieren und für den Kern-Benutzer (UID 10000)
    beschreibbar sein – das wird beim Setzen geprüft (sonst `invalid_input`). Im Container muss das Ziel als eigenes Volume
    eingehängt sein (siehe unten „NAS-Ziel im Container“). Beim Import von `settings.yaml` wird ein auf
    dem neuen Server nicht beschreibbares Ziel stattdessen leer übernommen und in der Änderungsliste als
    `{kind: setting, id: backup_target_dir, action: skipped, reason: not_writable}` gemeldet.
- Fehlschläge erscheinen in der Gesundheitsübersicht: `backup_failed` (Sicherung), `backup_target_failed` (Kopie ins Ziel),
  `backup_old` (letzte Sicherung älter als 48 h).
- API (nur Admins): `GET /api/v1/admin/backups` (neueste zuerst), `POST /api/v1/admin/backups` (sofort),
  `GET /api/v1/admin/backups/{name}/download`, `DELETE /api/v1/admin/backups/{name}`.

### NAS-Ziel im Container

Das Ziel ist ein Pfad **im Container**; ohne zusätzliches Volume landet die Kopie nur im Container-Dateisystem. In
`/opt/smarthome/compose.yaml` ein Volume ergänzen, z. B. für ein auf dem Host unter `/mnt/nas/smarthome` eingehängtes NAS:

```yaml
    volumes:
      - ./data:/data
      - /mnt/nas/smarthome:/backup-target
```

Auf dem Host `chown 10000:10000 /mnt/nas/smarthome` (bzw. bei NFS/SMB die Freigabe für UID 10000 beschreibbar machen),
`docker compose up -d`, dann `backup_target_dir` auf `/backup-target` setzen.

### Cloud-Ziel OneDrive

Neben WebDAV und S3 kann jede Sicherung (verschlüsselt, wie bei den anderen Cloud-Zielen) in den **App-Ordner** eines
OneDrive-Kontos hochgeladen werden (`Dateien › Apps › HomeSphere`). HomeSphere bekommt nur den Scope
`offline_access Files.ReadWrite.AppFolder`, sieht also nichts anderes in OneDrive. Die Anmeldung läuft als
Geräte-Code-Flow, braucht also keine Weiterleitungsadresse und funktioniert auf einem Server ohne Browser.

Einmalig eine kostenlose App registrieren:

1. Auf <https://entra.microsoft.com> anmelden › **Identität › Anwendungen › App-Registrierungen › Neue Registrierung**.
2. Name frei wählen (z. B. „HomeSphere Sicherung“). Unter **Unterstützte Kontotypen** für ein privates Konto
   „Nur persönliche Microsoft-Konten“ wählen (für Arbeits-/Schulkonten zusätzlich: „Konten in einem beliebigen
   Organisationsverzeichnis und persönliche Microsoft-Konten“). Keine Umleitungs-URI eintragen. **Registrieren**.
3. Unter **Authentifizierung** (ggf. „Erweiterte Einstellungen“) **Öffentliche Clientflows zulassen** auf **Ja** stellen,
   speichern.
4. Unter **API-Berechtigungen › Berechtigung hinzufügen › Microsoft Graph › Delegierte Berechtigungen** `Files.ReadWrite.AppFolder`
   und `offline_access` hinzufügen (für persönliche Konten genügt das Einwilligen bei der Anmeldung).
5. Auf der Übersichtsseite die **Anwendungs-(Client-)ID** kopieren.

In HomeSphere: Verwaltung › Sicherung › Cloud-Sicherung › Art „OneDrive“, Client-ID einfügen, Kontotyp passend zur
Registrierung wählen, **Mit Microsoft anmelden**. Der Dialog zeigt Adresse und Code; auf einem beliebigen Gerät die
Adresse öffnen, den Code eingeben und zustimmen. Der Dialog meldet „Angemeldet“, sobald Microsoft bestätigt hat. Das
Refresh-Token wird wie ein Passwort versiegelt gespeichert und nicht protokolliert. Aufbewahrung (`backup_keep`),
Verbindungstest und Fehleranzeige verhalten sich wie bei den anderen Cloud-Zielen. Wird die Anmeldung widerrufen
oder läuft sie ab, meldet die Cloud-Sicherung das und der Schritt „Mit Microsoft anmelden“ ist zu wiederholen.

## Kommandozeile im Container

`smarthome restore`, `export` und `import` laufen als Kern-Benutzer (UID 10000), sonst lehnen sie ab (die Dateien unter
`/data/core` gehören ihm); Datenverzeichnis und Plugins wie bei `serve` angeben:

```sh
docker exec -u 10000 smarthome smarthome export --data-dir /data --plugin-dir /opt/smarthome/plugins /data/export
docker exec -u 10000 smarthome smarthome import --data-dir /data --plugin-dir /opt/smarthome/plugins --dry-run /data/export
```

Alle Dateien (Sicherung für `restore`, Export-/Import-Verzeichnis) müssen **im Container** liegen und für UID 10000
lesbar bzw. beschreibbar sein – am einfachsten unter `/data` (auf dem Host `/opt/smarthome/data`), z. B.
`cp sicherung.db.gz /opt/smarthome/data/ && chown 10000:10000 /opt/smarthome/data/sicherung.db.gz`, dann
`docker exec -u 10000 smarthome smarthome restore --data-dir /data /data/sicherung.db.gz`. Ein Import (ohne `--dry-run`)
verlangt einen gestoppten Server (siehe unten); dafür den Container mit `docker compose run --rm --no-deps --entrypoint
smarthome -u 10000 smarthome import …` statt `docker exec` nutzen, nachdem `docker compose stop` ihn beendet hat.

## Wiederherstellungsschlüssel

`secret.key` wird **nicht** mitgesichert. Ohne ihn sind die verschlüsselten Geheimnisse einer Sicherung (Plugin-Passwörter,
TOTP-Geheimnisse) auf einer anderen Installation nicht lesbar. Den Schlüssel einmal abrufen und getrennt von den Sicherungen
aufbewahren: `POST /api/v1/admin/recovery-key` mit `{"password": "…"}` (erneute Passworteingabe, gedrosselt wie die Anmeldung,
protokolliert). Die Antwort enthält den Schlüssel Base64-kodiert.

## Wiederherstellen

1. Über die API: `POST /api/v1/admin/backups/{name}/restore` oder Upload `POST /api/v1/admin/backups/upload`
   (Datei als Request-Body, höchstens 1 GiB; `.db.gz` oder unkomprimiertes `.db`, erkannt am Inhalt, nicht am Namen; die
   Grenze gilt auch für die entpackte Datenbank). Per Kommandozeile: `smarthome restore [--data-dir DIR] DATEI`.
2. Die Datei wird geprüft (SQLite, `PRAGMA integrity_check`, `PRAGMA foreign_key_check`, Schema nicht neuer als die laufende
   Version) und als `<data>/core/restore-pending.db` bereitgelegt.
3. Über die API beendet sich der Kern danach mit Exit-Code 75; die Restart-Policy des Containers startet ihn neu. Beim Start
   wird die aktuelle Datenbank als `backups/pre-restore-*.db.gz` behalten, dann ersetzt; die Migrationen bringen eine ältere
   Sicherung auf den aktuellen Stand. Eine beim Start ungültige Datei wird als `restore-pending.db.rejected` beiseitegelegt,
   die bisherige Datenbank bleibt.

### Sicherung auf einer anderen Installation

Vor dem ersten Start mit der wiederhergestellten Datenbank den Wiederherstellungsschlüssel als `secret.key` ablegen:

```sh
echo '<schlüssel>' | base64 -d > /data/core/secret.key
chown 10000:10000 /data/core/secret.key && chmod 600 /data/core/secret.key
```

Ohne passenden Schlüssel startet der Kern trotzdem und meldet das Problem `secrets_unreadable`; die betroffenen Geheimnisse
(Plugin-Passwörter, 2FA) müssen dann neu eingegeben werden.

## Export/Import der Konfiguration

- Export als YAML, eine Datei je Bereich: `settings.yaml`, `roles.yaml`, `floors.yaml`, `deleted_floors.yaml`, `zones.yaml`, `areas.yaml`,
  `devices.yaml`, `groups.yaml`, `users.yaml`, `grants.yaml`, `dashboards.yaml`, `plugins.yaml`, `task_lists.yaml`, `tasks.yaml`. Sortiert nach ID, damit Git-Diffs klein bleiben.
  Ohne Geheimnisse (keine Passwort-/PIN-/TOTP-Daten, keine Token-, Einladungs- oder Vertrauens-Hashes; geheime Plugin-Felder
  als `null`), ohne Historie und Audit-Log.
  Aufgaben: erledigte einmalige Aufgaben fehlen; Personen (Helfer) werden nicht exportiert, der Import behält Personenbezüge nur,
  wenn die Person im Ziel existiert (sonst leer, auch in der Rotation); Zugriffseinträge unbekannter Nutzer/Rollen entfallen.
  Der Stand der Datei gilt: Ein Import älterer Sicherungen öffnet einmalige Aufgaben wieder, die seitdem erledigt wurden.
  Plugin-Listen (Quelle `plugin`) und Plugin-Kalender (`calendars.yaml`, Art `plugin`): Metadaten, Zuordnung zum Plugin und
  Zugriffsregeln werden gesichert, die gespiegelten Aufgaben und die Plugin-Termine nicht – sie kommen beim ersten Abgleich
  nach dem Import neu aus dem Plugin. Aufgaben in `tasks.yaml`, die zu einer Plugin-Liste gehören, werden beim Import ignoriert.
- `GET /api/v1/admin/export` liefert ein ZIP; `smarthome export [--data-dir DIR] [--plugin-dir DIR]… VERZEICHNIS` schreibt
  die Dateien.
- Import: `POST /api/v1/admin/import[?dry_run=true]` mit dem ZIP als Body; `smarthome import [--data-dir DIR]
  [--plugin-dir DIR]… [--dry-run] VERZEICHNIS` (`--plugin-dir` wie bei `serve`, Standard `./plugins`). Ohne `--dry-run`
  verweigert der Befehl die Arbeit, solange ein Server auf demselben Datenverzeichnis läuft (er hält eine exklusive Sperre
  auf `<data>/core/serve.lock`; sie verschwindet mit dem Prozess, auch nach einem Absturz) – Server vorher stoppen. Der
  Trockenlauf ist auch bei laufendem Server möglich. Umgekehrt startet `serve` nicht, solange ein Import läuft. Der Trockenlauf
  liefert die Änderungsliste `{kind, id, action: create|update|unchanged|skipped, reason}`.
- Ziel ist auch eine frisch eingerichtete Installation (nach dem ersten Start und dem Setup).
- Regeln des Imports:
  - Anlegen oder Aktualisieren nach ID in **einer** Transaktion; ist etwas ungültig (unbekannte Rolle, unbekannter Raum oder
    unbekanntes Gerät, …), wird nichts übernommen. Gelöscht wird nichts.
  - Es gelten die Regeln der Fachbereiche: bekannte Fähigkeitstypen, passende Darstellungsarten, Schlösser/Alarme/Kameras
    immer sicherheitsrelevant, Gruppen mit mindestens einem Mitglied aus Licht-, Schalter- oder Gruppenfähigkeiten (der
    Gruppentyp wird neu abgeleitet), gültige Freigaben und Benutzerdaten.
  - Benutzernamen, Rollennamen und Dashboard-Slugs, die in der Zielinstallation zu einer **anderen** ID gehören, führen zum
    Abbruch (Fehlermeldung nennt beide IDs); es wird nichts zusammengeführt.
  - Standard-Dashboards (mit Vorlage) werden über die Vorlage zugeordnet: das Standard-Dashboard der Zielinstallation
    übernimmt die ID aus dem Export (Navigation und Start-Dashboard der Benutzer wandern mit) und wird aus der Datei
    aktualisiert.
  - Anmeldedaten bleiben unberührt: bestehende Benutzer behalten Passwort, PIN und 2FA; neue Benutzer werden **deaktiviert**
    und ohne Passwort angelegt – ein Admin setzt ein Passwort und aktiviert sie. Eine Person ohne Passwort bleibt auch bei
    erneutem Import deaktiviert.
  - Das eigene Admin- oder Deaktiviert-Kennzeichen kann der importierende Admin per Import nicht ändern (keine
    Selbstaussperrung); ein Import, nach dem es keinen aktiven Admin mehr gäbe, wird abgelehnt.
  - Plugin-Konfigurationen werden gegen das Schema des Manifests geprüft; geheime Felder (`null` im Export) behalten ihren
    gespeicherten Wert, ein im Import angegebener Wert wird verschlüsselt gespeichert. Ein geheimes Feld, das weder im Import
    steht noch gespeichert ist, muss nach dem Import in der Oberfläche eingetragen werden. Plugins, die in der
    Zielinstallation nicht installiert sind, können nicht importiert werden.
