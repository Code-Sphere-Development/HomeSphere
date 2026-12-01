#!/bin/sh
# Test of deploy/homesphere (update, rollback, status) in an empty Debian
# container. Docker is faked (a shell script that records builds, keeps a
# container state and reports a health status); git is real, with local
# bare repositories as "GitHub". Needs Docker and internet (apt: git).
#
#   e2e/update-test.sh
# ok never fails, so "test && ok || bad" is safe here.
# shellcheck disable=SC2015
set -eu

DEBIAN_IMAGE="debian:stable@sha256:3f0347f4b50e7a54a91d1beaf6ce6fa5aec392347da6a9184b5bfe4e1b814538"

if [ "${1:-}" != inner ]; then
    ROOT="$(cd "$(dirname "$0")/.." && pwd)"
    exec docker run --rm -v "$ROOT:/repo:ro" "$DEBIAN_IMAGE" sh /repo/e2e/update-test.sh inner
fi

# --- inside the container -------------------------------------------------------

apt-get update -qq >/dev/null && apt-get install -y -qq git >/dev/null

export HOMESPHERE_SRC=/opt/src SMARTHOME_DIR=/opt/smarthome HOMESPHERE_HEALTH_TIMEOUT=6 HOMESPHERE_KEEP=2
F=/fake
mkdir -p $F /opt/src /opt/smarthome/data/core/backups /remote
git config --global user.email test@example.invalid
git config --global user.name test
git config --global init.defaultBranch main

ok() { printf 'ok   %s\n' "$*"; }
bad() { printf 'FAIL %s\n' "$*" >&2; exit 1; }
expect() { [ "$1" = "$2" ] || bad "$3: erwartet \"$2\", ist \"$1\""; ok "$3"; }

# Fake docker: state under /fake.
cat >/usr/local/bin/docker <<'EOF'
#!/bin/sh
F=/fake
case "$1" in
compose)
    file="$3"; sub="$4"
    case "$sub" in
    stop) echo exited >$F/health ;;
    up)
        img="$(sed -n 's/^[[:space:]]*image:[[:space:]]*//p' "$file" | head -n 1)"
        echo "$img" >>$F/started
        # A new version migrates the database and writes a backup.
        echo "migrated-by-$img" >>/opt/smarthome/data/core/smarthome.db
        touch "/opt/smarthome/data/core/backups/during-${img#*:}"
        if grep -qx "$img" $F/bad 2>/dev/null; then echo unhealthy >$F/health; else echo healthy >$F/health; fi ;;
    logs) echo "fake log" ;;
    esac ;;
inspect) cat $F/health 2>/dev/null || echo missing ;;
version) echo amd64 ;;
buildx)
    while [ $# -gt 0 ]; do [ "$1" = -t ] && echo "$2" >>$F/built; shift; done ;;
run)
    while [ $# -gt 0 ]; do
        if [ "$1" = -o ]; then out="/opt/src${2#/src}"; printf '#!/bin/sh\n' >"$out"; fi
        shift
    done ;;
rmi) echo "$2" >>$F/removed ;;
*) echo "fake docker: $*" >&2; exit 1 ;;
esac
EOF
chmod 0755 /usr/local/bin/docker

# Remote repositories and checkouts.
mkrepo() { # name, files are created by the caller in /tmp/w-<name>
    git init -q --bare "/remote/$1.git"
    git -C "/tmp/w-$1" init -q
    git -C "/tmp/w-$1" add -A
    git -C "/tmp/w-$1" commit -qm init
    git -C "/tmp/w-$1" push -q "/remote/$1.git" main
    git clone -q "/remote/$1.git" "/opt/src/$1"
}
commit() { # name, message
    git -C "/tmp/w-$1" add -A
    git -C "/tmp/w-$1" commit -qm "$2"
    git -C "/tmp/w-$1" push -q "/remote/$1.git" main
}

mkdir -p /tmp/w-HomeSphere/deploy /tmp/w-HomeSphere/sdk/go /tmp/w-HSP-Tuya/plugin/i18n
cp /repo/deploy/homesphere /tmp/w-HomeSphere/deploy/homesphere
echo "FROM scratch" >/tmp/w-HomeSphere/deploy/Dockerfile
printf 'id: tuya\nname: {de: Tuya}\nversion: 0.1.0\nexecutable: plugin-tuya   # built\n' >/tmp/w-HSP-Tuya/plugin/plugin.yaml
echo '{}' >/tmp/w-HSP-Tuya/plugin/schema.json
echo 'go.work' >/tmp/w-HSP-Tuya/.gitignore
mkrepo HomeSphere
mkrepo HSP-Tuya
install -m 0755 /opt/src/HomeSphere/deploy/homesphere /usr/local/bin/homesphere

cat >/opt/smarthome/compose.yaml <<'EOF'
services:
  smarthome:
    image: smarthome:dev
    container_name: smarthome
  supervisor:
    image: smarthome:dev
EOF
echo v1 >/opt/smarthome/data/core/smarthome.db
touch /opt/smarthome/data/core/backups/before
echo healthy >$F/health

img() { sed -n 's/^[[:space:]]*image:[[:space:]]*//p' /opt/smarthome/compose.yaml | sort -u | tr '\n' ' ' | sed 's/ $//'; }
tag() { echo "smarthome:$(git -C /opt/src/HomeSphere rev-parse --short=12 HEAD)"; }
nsnap() { find /opt/smarthome/snapshots -mindepth 1 -maxdepth 1 -type d | wc -l; }

# 1. First update: builds core and plugin, switches both services.
homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "erstes Update"; }
T1="$(tag)"
expect "$(img)" "$T1" "erstes Update: beide Dienste auf $T1"
expect "$(stat -c '%a %U' /opt/smarthome/plugins-extra/tuya/plugin-tuya)" "755 root" "Plugin-Programm 0755 root"
expect "$(stat -c '%a' /opt/smarthome/plugins-extra/tuya/plugin.yaml)" "644" "plugin.yaml 0644"
[ -f /opt/src/HSP-Tuya/go.work ] && ok "go.work angelegt" || bad "go.work fehlt"
[ -z "$(git -C /opt/src/HSP-Tuya status --porcelain)" ] && ok "Plugin-Checkout bleibt sauber" || bad "Plugin-Checkout verändert"
expect "$(nsnap)" 1 "ein Snapshot"

# 2. Nothing new: no build.
builds="$(wc -l <$F/built)"
homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "zweiter Lauf"; }
grep -q "Bereits aktuell" /tmp/out && ok "ohne Änderungen: bereits aktuell" || { cat /tmp/out; bad "kein 'bereits aktuell'"; }
expect "$(wc -l <$F/built)" "$builds" "ohne Änderungen kein Build"

# 3. New version does not become healthy: automatic rollback.
echo change >/tmp/w-HomeSphere/README
commit HomeSphere "kaputte Version"
git -C /opt/src/HomeSphere fetch -q
echo "smarthome:$(git -C /opt/src/HomeSphere rev-parse --short=12 origin/main)" >$F/bad
db_before="$(cat /opt/smarthome/data/core/smarthome.db)"
if homesphere update --yes >/tmp/out 2>&1; then cat /tmp/out; bad "kaputtes Update meldet Erfolg"; fi
expect "$(img)" "$T1" "kaputtes Update: zurück auf $T1"
expect "$(cat /opt/smarthome/data/core/smarthome.db | head -n -1)" "$db_before" "Datenbank zurückgespielt (plus Neustart des alten Stands)"
[ -f "/opt/smarthome/data/core/backups/during-$(sed 's/.*://' $F/bad)" ] && ok "Sicherungen aus dem Fehlversuch bleiben" || bad "Sicherung verloren"
expect "$(nsnap)" 1 "Snapshot des Fehlversuchs entfernt"
expect "$(cat $F/health)" healthy "alter Stand läuft"

# 4. Same commit again after a failed update: not "already up to date".
: >$F/bad
homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "Update nach Fehlversuch"; }
T2="$(tag)"
expect "$(img)" "$T2" "nach Fehlversuch erneut aktualisiert auf $T2"

# 5. Changed update script: continues with the new version.
echo "# neu" >>/tmp/w-HomeSphere/deploy/homesphere
commit HomeSphere "Skript geändert"
homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "Update mit neuem Skript"; }
grep -q "neuen Fassung" /tmp/out && ok "neues Update-Skript übernommen" || { cat /tmp/out; bad "kein Re-Exec"; }
cmp -s /usr/local/bin/homesphere /opt/src/HomeSphere/deploy/homesphere && ok "installierte Fassung aktuell" || bad "alte Fassung installiert"
T3="$(tag)"
expect "$(img)" "$T3" "auf $T3"
expect "$(nsnap)" 2 "nur HOMESPHERE_KEEP=2 Snapshots"
grep -qx "smarthome:dev" $F/removed && ! grep -qx "$T1" $F/removed && ok "nur das Image des verworfenen Snapshots gelöscht" || bad "altes Image nicht gelöscht"

# 6. Rollback to the state before the last update.
homesphere rollback --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "Rollback"; }
expect "$(img)" "$T2" "Rollback auf $T2"
expect "$(nsnap)" 1 "Snapshot verbraucht"
homesphere status >/tmp/out 2>&1 || bad "status"
grep -q "Image:     $T2" /tmp/out && ok "status zeigt das Image" || { cat /tmp/out; bad "status"; }

# 7. Local changes in a checkout stop the update.
echo dirty >>/opt/src/HSP-Tuya/plugin/schema.json
if homesphere update --yes >/tmp/out 2>&1; then bad "Update trotz lokaler Änderungen"; fi
grep -q "lokale Änderungen" /tmp/out && ok "lokale Änderungen verhindern das Update" || { cat /tmp/out; bad "falsche Meldung"; }
git -C /opt/src/HSP-Tuya checkout -q -- .

# 7b. Symlinks in a plugin are refused before anything is stopped.
ln -s /etc/passwd /opt/src/HSP-Tuya/plugin/evil
if homesphere update --yes --force >/tmp/out 2>&1; then bad "Update trotz Symlink"; fi
grep -q "symbolische Links" /tmp/out && ok "Symlinks im Plugin abgelehnt" || { cat /tmp/out; bad "falsche Meldung"; }
expect "$(stat -c '%U' /etc/passwd)" root "Ziel des Symlinks unverändert"
expect "$(img)" "$T2" "dabei nichts umgestellt"
rm /opt/src/HSP-Tuya/plugin/evil

# 7c. A planted go.work symlink is replaced, its target stays untouched.
echo secret >/tmp/target
ln -sf /tmp/target /opt/src/HSP-Tuya/go.work
homesphere update --yes --force >/tmp/out 2>&1 || { cat /tmp/out; bad "Update mit go.work-Symlink"; }
expect "$(cat /tmp/target)" secret "Ziel des go.work-Symlinks unverändert"
[ ! -L /opt/src/HSP-Tuya/go.work ] && ok "go.work neu geschrieben" || bad "go.work bleibt Symlink"
homesphere rollback --yes >/dev/null 2>&1 || bad "Rollback nach 7c"

# 7d. A stale copy outside /usr/local/bin refuses instead of running old code.
cp /usr/local/bin/homesphere /tmp/homesphere-old && echo "# alt" >>/tmp/homesphere-old
if sh /tmp/homesphere-old update --yes >/tmp/out 2>&1; then bad "veraltete Kopie läuft"; fi
grep -q "veraltet" /tmp/out && ok "veraltete Kopie verweigert" || { cat /tmp/out; bad "falsche Meldung"; }

# 8. Without a terminal and without --yes it refuses before stopping.
echo x >/tmp/w-HSP-Tuya/README
commit HSP-Tuya "neu"
if homesphere update </dev/null >/tmp/out 2>&1; then bad "Update ohne --yes ohne Terminal"; fi
grep -q "nur mit --yes" /tmp/out && ok "ohne Terminal nur mit --yes" || { cat /tmp/out; bad "falsche Meldung"; }
expect "$(img)" "$T2" "dabei nichts umgestellt"
[ ! -d /run/homesphere-update.lock ] && ok "Sperre aufgehoben" || bad "Sperre bleibt"

echo "update-test: alles ok"
