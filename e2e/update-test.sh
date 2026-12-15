#!/bin/sh
# Test of deploy/homesphere (update, rollback, status, check, status.json,
# --from-request, install-agent, pull and label check of the images) in an empty
# Debian container. Docker and systemctl are faked (shell scripts that record
# calls, keep a container state and report a health status); git is real, with
# local bare repositories as "GitHub". The registry is faked too (/fake/reg):
# "docker pull" publishes what the CI workflow would have published for the tag
# (revision and version labels, a digest), unless the test put another image
# there or switched that off (/fake/noauto). ghcr.io is never contacted. Needs
# Docker and internet (apt: git, jq).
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

apt-get update -qq >/dev/null && apt-get install -y -qq git jq >/dev/null

export HOMESPHERE_SRC=/opt/src SMARTHOME_DIR=/opt/smarthome HOMESPHERE_HEALTH_TIMEOUT=6 HOMESPHERE_KEEP=2
F=/fake
mkdir -p $F /opt/src /opt/smarthome/data/core/backups /remote
git config --global user.email test@example.invalid
git config --global user.name test
git config --global init.defaultBranch main

ok() { printf 'ok   %s\n' "$*"; }
bad() { printf 'FAIL %s\n' "$*" >&2; exit 1; }
expect() { [ "$1" = "$2" ] || bad "$3: erwartet \"$2\", ist \"$1\""; ok "$3"; }

# Fake docker: state under /fake. The registry is /fake/reg/<ref>/{ref,rev,ver,digest}.
cat >/usr/local/bin/docker <<'EOF'
#!/bin/sh
F=/fake
regdir() { printf '%s/reg/%s' "$F" "$(printf '%s' "$1" | tr '/:' '__')"; }
recstep() {
    s="$(sed -n 's/.*"step":"\([a-z]*\)".*/\1/p' /opt/smarthome/update-status/status.json 2>/dev/null)"
    [ -z "$s" ] || echo "$s" >>$F/steps
}
case "$1" in
compose)
    file="$3"; sub="$4"
    s="$(sed -n 's/.*"step":"\([a-z]*\)".*/\1/p' /opt/smarthome/update-status/status.json 2>/dev/null)"
    [ -z "$s" ] || echo "$s" >>$F/steps
    case "$sub" in
    stop) [ -e $F/stopfail ] && { echo "fake docker: stop failed" >&2; exit 1; }; echo exited >$F/health ;;
    up)
        img="$(sed -n 's/^[[:space:]]*image:[[:space:]]*//p' "$file" | head -n 1)"
        echo "$img" >>$F/started
        # A new version migrates the database and writes a backup.
        echo "migrated-by-$img" >>/opt/smarthome/data/core/smarthome.db
        touch "/opt/smarthome/data/core/backups/during-${img#*:}"
        if grep -qx "$img" $F/bad 2>/dev/null; then
            echo unhealthy >$F/health
            # a core that cannot be stopped afterwards (test 7i)
            [ -e $F/arm_stopfail ] && touch $F/stopfail
        elif grep -qx "$img" $F/slow 2>/dev/null; then
            # unhealthy at first (a core that restarts), healthy after two inspects (test 10h)
            echo unhealthy >$F/health
            echo 2 >$F/slowleft
        else echo healthy >$F/health; fi ;;
    logs) echo "fake log" ;;
    esac ;;
inspect)
    s="$(sed -n 's/.*"step":"\([a-z]*\)".*/\1/p' /opt/smarthome/update-status/status.json 2>/dev/null)"
    [ -z "$s" ] || echo "$s" >>$F/steps
    if [ -f $F/slowleft ]; then
        n="$(cat $F/slowleft)"
        if [ "$n" -le 0 ]; then echo healthy >$F/health; rm -f $F/slowleft; else echo $((n - 1)) >$F/slowleft; fi
    fi
    cat $F/health 2>/dev/null || echo missing ;;
version) echo amd64 ;;
pull)
    recstep
    for a; do ref="$a"; done
    echo "$ref" >>$F/pulls
    d="$(regdir "$ref")"
    if [ ! -d "$d" ] && [ ! -e $F/noauto ]; then
        # What CI publishes: :sha-<commit> (beta) and :<x.y.z> (release).
        tagname="${ref##*:}"
        case "$tagname" in
        sha-*) rev="${tagname#sha-}"; ver="$(sh /repo/deploy/image-version.sh "$rev" /tmp/w-HomeSphere 2>/dev/null)" || ver="" ;;
        *) rev="$(git -C /tmp/w-HomeSphere rev-list -n 1 "v$tagname" 2>/dev/null)" || rev=""; ver="$tagname" ;;
        esac
        if [ -n "$rev" ] && [ -n "$ver" ]; then
            mkdir -p "$d"
            echo "$ref" >"$d/ref"; echo "$rev" >"$d/rev"; echo "$ver" >"$d/ver"
            printf '%s %s' "$rev" "$ver" | sha256sum | cut -d' ' -f1 >"$d/digest"
        fi
    fi
    [ -d "$d" ] || { echo "Error response from daemon: manifest unknown: $ref" >&2; exit 1; }
    echo "$ref" ;;
image)
    [ "$2" = inspect ] || { echo "fake docker: $*" >&2; exit 1; }
    fmt="$4"
    for a; do ref="$a"; done
    d=""
    case "$ref" in
    *@sha256:*)
        want="${ref##*@sha256:}"
        for x in $F/reg/*/; do [ "$(cat "$x/digest" 2>/dev/null)" = "$want" ] && d="${x%/}"; done ;;
    *) d="$(regdir "$ref")" ;;
    esac
    [ -n "$d" ] && [ -d "$d" ] || { echo "Error response from daemon: No such image: $ref" >&2; exit 1; }
    case "$fmt" in
    *image.revision*) cat "$d/rev" ;;
    *image.version*) cat "$d/ver" ;;
    *RepoDigests*) echo "$(sed 's/[@:].*//' "$d/ref")@sha256:$(cat "$d/digest")" ;;
    *RepoTags*) cat "$d/ref" ;;
    *.Id*) echo "sha256:$(cat "$d/digest")" ;;
    *) echo "fake docker: $*" >&2; exit 1 ;;
    esac ;;
buildx)
    s="$(sed -n 's/.*"step":"\([a-z]*\)".*/\1/p' /opt/smarthome/update-status/status.json 2>/dev/null)"
    [ -z "$s" ] || echo "$s" >>$F/steps
    while [ $# -gt 0 ]; do
        [ "$1" = -t ] && echo "$2" >>$F/built
        [ "$1" = --build-arg ] && echo "$2" >>$F/buildargs
        shift
    done ;;
run)
    s="$(sed -n 's/.*"step":"\([a-z]*\)".*/\1/p' /opt/smarthome/update-status/status.json 2>/dev/null)"
    [ -z "$s" ] || echo "$s" >>$F/steps
    while [ $# -gt 0 ]; do
        if [ "$1" = -o ]; then out="/opt/src${2#/src}"; printf '#!/bin/sh\n' >"$out"; fi
        shift
    done ;;
rmi) echo "$2" >>$F/removed ;;
*) echo "fake docker: $*" >&2; exit 1 ;;
esac
EOF
chmod 0755 /usr/local/bin/docker

# git wrapper: records the step status.json shows when a pull starts.
cat >/usr/local/bin/git <<'EOF'
#!/bin/sh
case " $* " in
*" pull "*)
    s="$(sed -n 's/.*"step":"\([a-z]*\)".*/\1/p' /opt/smarthome/update-status/status.json 2>/dev/null)"
    [ -z "$s" ] || echo "$s" >>/fake/steps ;;
esac
exec /usr/bin/git "$@"
EOF
chmod 0755 /usr/local/bin/git

# Fake systemctl: records its calls.
cat >/usr/local/bin/systemctl <<'EOF'
#!/bin/sh
echo "$*" >>/fake/systemctl
EOF
chmod 0755 /usr/local/bin/systemctl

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

REPO=ghcr.io/code-sphere-development/homesphere
fdigest() { printf '%s %s' "$1" "$2" | sha256sum | cut -d' ' -f1; }
# The version CI bakes into the beta image of a main commit (deploy/image-version.sh).
civer() { sh /repo/deploy/image-version.sh "$1" /tmp/w-HomeSphere; }
# The image (by digest) that CI would have published for a commit with a version.
imgref() { echo "$REPO@sha256:$(fdigest "$1" "$2")"; }
# Put an image with these labels in the fake registry.
reg_put() { # ref, revision label, version label
    d="$F/reg/$(printf '%s' "$1" | tr '/:' '__')"
    mkdir -p "$d"
    echo "$1" >"$d/ref"; echo "$2" >"$d/rev"; echo "$3" >"$d/ver"
    printf '%s %s' "$2" "$3" | sha256sum | cut -d' ' -f1 >"$d/digest"
}
cnt() { if [ -f "$1" ]; then wc -l <"$1"; else echo 0; fi; }
img() { sed -n 's/^[[:space:]]*image:[[:space:]]*//p' /opt/smarthome/compose.yaml | sort -u | tr '\n' ' ' | sed 's/ $//'; }
# The image that runs after an update of the checkout's HEAD.
tag() { imgref "$(git -C /opt/src/HomeSphere rev-parse HEAD)" "$(cat /opt/smarthome/installed-version)"; }
# The image CI would publish for a main commit, for the shim's "bad" list.
bad_ref() { imgref "$1" "$(civer "$1")"; }
nsnap() { find /opt/smarthome/snapshots -mindepth 1 -maxdepth 1 -type d | wc -l; }

# UPD is the core's own tree (it creates the directory); root only looks at it.
# STAT is the root-owned status directory the core mounts read-only.
UPD=/opt/smarthome/data/core/update
STAT=/opt/smarthome/update-status
mkdir -p "$UPD"
# The tests up to 8 follow main: the channel marker of the web interface selects beta
# (section 9 tests the channels).
touch "$UPD/channel-beta"
st() { jq -r "$1" "$STAT/status.json"; }
under_data() { find /opt/smarthome/data -newer /tmp/data-marker | sort | tr '\n' ' '; }

# 0. Check without anything new: status.json with idle and the current commits.
homesphere check >/tmp/out 2>&1 || { cat /tmp/out; bad "check"; }
expect "$(st .state)" idle "Prüfung: Zustand idle"
expect "$(st .available)" false "Prüfung: nichts Neues"
expect "$(st '.current.HomeSphere')" "$(git -C /opt/src/HomeSphere rev-parse --short=12 HEAD)" "Prüfung: aktueller Commit des Kerns"
expect "$(st '.current | keys | join(",")')" "HSP-Tuya,HomeSphere" "Prüfung: alle Checkouts"
expect "$(st '.checked_at | length')" 20 "Prüfung: Zeitstempel"
expect "$(stat -c %a "$STAT/status.json")" 644 "status.json 0644"
expect "$(stat -c '%a %U' "$STAT")" "755 root" "Statusverzeichnis 0755 root"

# 1. First update: builds core and plugin, switches both services.
homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "erstes Update"; }
T1="$(tag)"
S1="$(git -C /opt/src/HomeSphere rev-parse --short=12 HEAD)"
expect "$(st .state)" "done" "Update: Zustand done"
expect "$(st .step)" "" "Update: kein Schritt mehr"
expect "$(st '.started_at | length')" 20 "Update: Beginn gesetzt"
expect "$(st '.finished_at | length')" 20 "Update: Ende gesetzt"
expect "$(img)" "$T1" "erstes Update: beide Dienste auf $T1"
expect "$(stat -c '%a %U' /opt/smarthome/plugins-extra/tuya/plugin-tuya)" "755 root" "Plugin-Programm 0755 root"
expect "$(stat -c '%a' /opt/smarthome/plugins-extra/tuya/plugin.yaml)" "644" "plugin.yaml 0644"
[ -f /opt/src/HSP-Tuya/go.work ] && ok "go.work angelegt" || bad "go.work fehlt"
[ -z "$(git -C /opt/src/HSP-Tuya status --porcelain)" ] && ok "Plugin-Checkout bleibt sauber" || bad "Plugin-Checkout verändert"
expect "$(nsnap)" 1 "ein Snapshot"
expect "$(tail -n 1 $F/pulls)" "$REPO:sha-$(git -C /opt/src/HomeSphere rev-parse HEAD)" "Beta: Image :sha-<Commit> geladen"
expect "$(cat /opt/smarthome/installed-version)" "0.6.0-beta+$S1" "Beta ohne Release-Tag: Version 0.6.0-beta+<Commit> (aus dem Label des Images)"
case "$T1" in "$REPO@sha256:"*) ok "Image per Digest festgelegt" ;; *) bad "kein Digest: $T1" ;; esac
expect "$(grep -c "image: $REPO@sha256:" /opt/smarthome/compose.yaml)" 2 "beide Dienste laufen auf dem Digest"
[ ! -e $F/built ] && ok "kein Build auf dem Server" || bad "es wurde gebaut"
grep -q "Von GitHub installieren" /tmp/out && ok "Hinweis zu Plugin-Checkouts (Von GitHub installieren)" || { cat /tmp/out; bad "kein Hinweis zu Plugin-Checkouts"; }

# 1b. Every step was written to status.json (the fake docker recorded them).
for step in pull build plugins snapshot switch health; do
    grep -qx "$step" $F/steps && ok "Schritt $step in status.json" || { cat $F/steps; bad "Schritt $step fehlt"; }
done

# 2. Nothing new: no build.
builds="$(cnt $F/pulls)"
homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "zweiter Lauf"; }
grep -q "Bereits aktuell" /tmp/out && ok "ohne Änderungen: bereits aktuell" || { cat /tmp/out; bad "kein 'bereits aktuell'"; }
expect "$(cnt $F/pulls)" "$builds" "ohne Änderungen kein Pull"

# 3. New version does not become healthy: automatic rollback.
echo change >/tmp/w-HomeSphere/README
commit HomeSphere "kaputte Version"
git -C /opt/src/HomeSphere fetch -q
bad_ref "$(git -C /opt/src/HomeSphere rev-parse origin/main)" >$F/bad
db_before="$(cat /opt/smarthome/data/core/smarthome.db)"
# A leftover of an aborted run: unfinished snapshots are removed by the next update.
mkdir -p /opt/smarthome/snapshots/20200101-000000.tmp /opt/smarthome/snapshots/20200102-000000.tmp
echo x >/opt/smarthome/snapshots/20200101-000000.tmp/data.tar.gz
if homesphere update --yes >/tmp/out 2>&1; then cat /tmp/out; bad "kaputtes Update meldet Erfolg"; fi
expect "$(find /opt/smarthome/snapshots -name '*.tmp' | wc -l)" 0 "halbfertige Snapshots (*.tmp) aufgeräumt"
expect "$(nsnap)" 1 "vollständiger Snapshot bleibt beim Aufräumen der *.tmp"
BADIMG="$(bad_ref "$(git -C /opt/src/HomeSphere rev-parse origin/main)")"
grep -qx "$BADIMG" $F/removed && ok "fehlgeschlagenes Image nach dem Rollback entfernt" || { cat $F/removed; bad "fehlgeschlagenes Image nicht entfernt"; }
! grep -qx "$T1" $F/removed && ok "laufendes Image nicht entfernt" || bad "laufendes Image gelöscht"
expect "$(st .state)" rolled_back "kaputtes Update: Zustand rolled_back"
grep -q "vorherige Stand" "$STAT/status.json" && ok "Klartext-Meldung im Status" || { cat "$STAT/status.json"; bad "keine Meldung"; }
# check compares with what runs, not with the checkout: it is already pulled, but not built.
expect "$(st .available)" true "nach dem Fehlversuch: Checkout gezogen, aber nicht gebaut = verfügbar"
expect "$(st '.commits[0].subject')" "kaputte Version" "nach dem Fehlversuch: Commit seit dem laufenden Stand gelistet"
expect "$(img)" "$T1" "kaputtes Update: zurück auf $T1"
expect "$(cat /opt/smarthome/data/core/smarthome.db | head -n -1)" "$db_before" "Datenbank zurückgespielt (plus Neustart des alten Stands)"
[ -f "/opt/smarthome/data/core/backups/during-$(sed 's/.*://' $F/bad)" ] && ok "Sicherungen aus dem Fehlversuch bleiben" || bad "Sicherung verloren"
expect "$(nsnap)" 1 "Snapshot des Fehlversuchs entfernt"
expect "$(cat $F/health)" healthy "alter Stand läuft"

# 3b. A check after the failed update keeps its result.
homesphere check >/tmp/out 2>&1 || bad "check nach Fehlversuch"
expect "$(st .state)" rolled_back "Prüfung behält das Ergebnis des letzten Updates"

# 4. Same commit again after a failed update: not "already up to date".
: >$F/bad
homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "Update nach Fehlversuch"; }
T2="$(tag)"
S2="$(git -C /opt/src/HomeSphere rev-parse --short=12 HEAD)"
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
rm0="$(cnt $F/removed)"
homesphere rollback --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "Rollback"; }
tail -n +$((rm0 + 1)) $F/removed >/tmp/removed-now 2>/dev/null || true
expect "$(img)" "$T2" "Rollback auf $T2"
grep -qx "$T3" /tmp/removed-now && ok "Image des zurückgerollten Updates entfernt" || { cat $F/removed; bad "Image des zurückgerollten Updates nicht entfernt"; }
! grep -qx "$T2" /tmp/removed-now && ok "Image des wiederhergestellten Stands nicht entfernt" || bad "wiederhergestelltes Image gelöscht"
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

# 7e. check: new commits of both repositories, newest first; the subject is
# cut at 120 characters; the checkouts stay unchanged.
before="$(git -C /opt/src/HomeSphere rev-parse HEAD)"
echo a >/tmp/w-HomeSphere/a
commit HomeSphere "Kern neu"
sleep 1
long="$(printf 'x%.0s' $(seq 1 200))"
echo b >/tmp/w-HSP-Tuya/b
commit HSP-Tuya "$long \"quoted\" \\ back"
homesphere check >/tmp/out 2>&1 || { cat /tmp/out; bad "check mit Neuem"; }
expect "$(st .available)" true "Prüfung: Update verfügbar"
expect "$(st '.commits | length')" 3 "Prüfung: drei Commits seit dem laufenden Stand (Skript, Kern, Plugin)"
expect "$(st '.commits[0].repo')" HSP-Tuya "Prüfung: neuester Commit zuerst"
expect "$(st ".commits[0].subject | length > 120")" true "Prüfung: Betreff nicht im Host gekürzt (das tut der Kern)"
expect "$(st '.commits[1].subject')" "Kern neu" "Prüfung: Betreff des Kerns"
expect "$(st '.commits[1].sha | length')" 12 "Prüfung: Commit-ID 12 Zeichen"
expect "$(git -C /opt/src/HomeSphere rev-parse HEAD)" "$before" "Prüfung ändert den Checkout nicht"
# check does not depend on request files and touches nothing under data/.
# shellcheck disable=SC2016 # the single quotes are the point: nothing may expand
echo '{"requested_by":"$(touch /tmp/pwned)"}' >"$UPD/check-request"
touch /tmp/data-marker
sleep 1
homesphere check --from-request >/tmp/out 2>&1 || { cat /tmp/out; bad "check --from-request"; }
[ -e "$UPD/check-request" ] && ok "check-request bleibt (root löscht dort nichts)" || bad "check-request gelöscht"
homesphere check --from-request >/tmp/out 2>&1 || bad "zweiter check --from-request"
grep -q "Keine neue Anforderung" /tmp/out && ok "dieselbe Prüfanforderung läuft nicht zweimal" || { cat /tmp/out; bad "Prüfanforderung zweimal bearbeitet"; }
[ ! -e /tmp/pwned ] && ok "Inhalt der Anforderung nie ausgewertet" || bad "Inhalt ausgeführt"
expect "$(under_data)" "" "Prüfung schreibt nichts unter data/"
rm -f "$UPD/check-request"
# while an update holds the lock, a check does nothing
mkdir /run/homesphere-update.lock
cp "$STAT/status.json" /tmp/status-before
homesphere check >/tmp/out 2>&1 || { cat /tmp/out; bad "check bei laufendem Update"; }
grep -q "übersprungen" /tmp/out && cmp -s "$STAT/status.json" /tmp/status-before && ok "Prüfung bei laufendem Update übersprungen" || bad "Prüfung lief trotz Sperre"
rmdir /run/homesphere-update.lock

# 7f. update --from-request: one update per new request, no loop. Root only
# looks at the file's metadata; the request stays where the core put it.
builds="$(cnt $F/pulls)"
homesphere update --yes --from-request >/tmp/out 2>&1 || { cat /tmp/out; bad "update --from-request ohne Anforderung"; }
grep -q "Keine neue Anforderung" /tmp/out && ok "ohne Anforderung passiert nichts" || { cat /tmp/out; bad "lief ohne Anforderung"; }
expect "$(cnt $F/pulls)" "$builds" "ohne Anforderung kein Build"
sleep 1
cat >"$UPD/request" <<'EOF'
{"requested_at":"x","requested_by":"--force; touch /tmp/pwned"}
EOF
touch /tmp/data-marker2
homesphere update --yes --from-request >/tmp/out 2>&1 || { cat /tmp/out; bad "update --from-request"; }
[ -f "$UPD/request" ] && ok "request bleibt liegen (der Kern räumt auf)" || bad "request von root gelöscht"
[ ! -e /tmp/pwned ] && ok "Inhalt von request nie ausgewertet" || bad "Inhalt ausgeführt"
expect "$(st .state)" "done" "Update über Anforderung: Zustand done"
expect "$(st .available)" false "danach ist nichts mehr neu"
expect "$(st '.commits | length')" 0 "danach keine Commits"
expect "$(img)" "$(tag)" "Update über Anforderung eingespielt"
expect "$(find /opt/smarthome/data -newer /tmp/data-marker2 -not -path '/opt/smarthome/data/core/backups*' -not -name smarthome.db | sort | tr '\n' ' ')" "" "update schreibt nichts unter data/ (außer dem Stand des Kerns)"
# the same request file again: nothing happens
cp "$STAT/status.json" /tmp/status-before
homesphere update --yes --from-request >/tmp/out 2>&1 || bad "zweiter Lauf"
grep -q "Keine neue Anforderung" /tmp/out && cmp -s "$STAT/status.json" /tmp/status-before && ok "dieselbe Anforderung läuft nicht zweimal" || { cat /tmp/out; bad "Anforderung zweimal bearbeitet"; }
# a new request (fresh content, newer file): handled once more ("already current")
sleep 1
echo '{"requested_at":"y"}' >"$UPD/request"
homesphere update --yes --from-request >/tmp/out 2>&1 || { cat /tmp/out; bad "neue Anforderung"; }
grep -q "Bereits aktuell" /tmp/out && ok "neue Anforderung wird bearbeitet" || { cat /tmp/out; bad "neue Anforderung ignoriert"; }
homesphere update --yes --from-request >/tmp/out 2>&1
grep -q "Keine neue Anforderung" /tmp/out && ok "danach wieder Ruhe" || bad "Schleife"
rm -f "$UPD/request"
homesphere rollback --yes >/dev/null 2>&1 || bad "Rollback nach 7f"
expect "$(img)" "$T2" "Rollback nach 7f auf den Stand davor"

# 7h. The core owns update/ and could plant links there: root never follows
# them and writes, chmods, deletes nothing there.
echo precious >/tmp/victim
chmod 0600 /tmp/victim
sleep 1
rm -f "$UPD/request"
ln -s /tmp/victim "$UPD/request"
touch /tmp/data-marker3
builds="$(cnt $F/pulls)"
homesphere update --yes --from-request >/tmp/out 2>&1 || { cat /tmp/out; bad "update mit Link als request"; }
grep -q "Keine neue Anforderung" /tmp/out && ok "request als Link zählt nicht" || { cat /tmp/out; bad "Link als Anforderung bearbeitet"; }
expect "$(cnt $F/pulls)" "$builds" "Link als request löst kein Update aus"
[ -L "$UPD/request" ] && expect "$(cat /tmp/victim)" precious "Ziel des Links unverändert" && expect "$(stat -c %a /tmp/victim)" 600 "Rechte des Ziels unverändert"
rm "$UPD/request"
# update/ itself replaced by a link to a foreign directory
mkdir -p /tmp/evildir
chmod 0755 /tmp/evildir
echo '{}' >/tmp/evildir/request
sleep 1
echo '{}' >/tmp/evildir/request
mv "$UPD" /tmp/update-real
ln -s /tmp/evildir "$UPD"
homesphere update --yes --from-request >/tmp/out 2>&1 || { cat /tmp/out; bad "update mit Link als update/"; }
grep -q "Keine neue Anforderung" /tmp/out && ok "Link als update/ zählt nicht" || { cat /tmp/out; bad "Link als update/ bearbeitet"; }
homesphere check >/tmp/out 2>&1 || bad "check mit Link als update/"
expect "$(ls -A /tmp/evildir)" "request" "Ziel des update/-Links unberührt"
expect "$(stat -c %a /tmp/evildir)" 755 "Rechte des Ziels von update/ unverändert"
[ -L "$UPD" ] && ok "update/-Link bleibt" || bad "update/-Link verändert"
# find -P does not follow a link given as the start point
expect "$(find -P "$UPD" -maxdepth 1 -name request -type f | wc -l)" 0 "find -P folgt dem Link nicht"
rm "$UPD"
mv /tmp/update-real "$UPD"
expect "$(stat -c %a /tmp/evildir/request)" 644 "Datei im Ziel unverändert"

# 7i. A request dated in the future is ignored; a normal one still works.
rm -f "$UPD/request"
echo '{}' >"$UPD/request"
touch -d "now + 10 minutes" "$UPD/request"
homesphere update --yes --from-request >/tmp/out 2>&1 || { cat /tmp/out; bad "update mit Anforderung aus der Zukunft"; }
grep -q "Keine neue Anforderung" /tmp/out && ok "Anforderung aus der Zukunft ignoriert" || { cat /tmp/out; bad "Anforderung aus der Zukunft bearbeitet"; }
echo '{}' >"$UPD/check-request"
touch -d "now + 10 minutes" "$UPD/check-request"
homesphere check --from-request >/tmp/out 2>&1
grep -q "Keine neue Anforderung" /tmp/out && ok "Prüfanforderung aus der Zukunft ignoriert" || { cat /tmp/out; bad "Prüfanforderung aus der Zukunft bearbeitet"; }
rm -f "$UPD/request" "$UPD/check-request"

# 7j. The core does not stop after a failed start: nothing is restored (fail closed).
echo more >/tmp/w-HomeSphere/more
commit HomeSphere "kaputt, Kern nicht stoppbar"
git -C /opt/src/HomeSphere fetch -q
bad_ref "$(git -C /opt/src/HomeSphere rev-parse origin/main)" >$F/bad
touch $F/arm_stopfail
before="$(img)"
snaps="$(nsnap)"
if homesphere update --yes >/tmp/out 2>&1; then cat /tmp/out; bad "Update meldet Erfolg trotz kaputtem Start"; fi
expect "$(st .state)" "failed" "nicht stoppbar: Zustand failed (nicht rolled_back)"
grep -q "homesphere rollback" "$STAT/status.json" && ok "Status verweist auf den manuellen Rollback" || { cat "$STAT/status.json"; bad "kein Hinweis"; }
[ "$(img)" != "$before" ] && ok "nichts zurückgespielt" || bad "trotzdem zurückgespielt"
expect "$(nsnap)" "$((snaps + 1))" "Snapshot bleibt für den Rollback"
rm -f $F/stopfail $F/arm_stopfail
: >$F/bad
homesphere rollback --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "manueller Rollback"; }
expect "$(img)" "$before" "manueller Rollback stellt den Stand her"
expect "$(nsnap)" "$snaps" "Snapshot verbraucht"

# 7g. Agent units are written and enabled with the paths from the environment.
UNITD=/tmp/units
mkdir -p $UNITD
# without the read-only mount in compose.yaml the agent is refused
if HOMESPHERE_SYSTEMD_DIR=$UNITD homesphere install-agent >/tmp/out 2>&1; then bad "install-agent ohne Status-Mount"; fi
grep -q "update-status:/run/homesphere-update:ro" /tmp/out && ok "install-agent nennt die fehlende Zeile" || { cat /tmp/out; bad "keine Anleitung"; }
[ -z "$(ls $UNITD)" ] && ok "ohne Mount keine Units" || bad "Units ohne Mount"
# a mount only at another service does not count
cp /opt/smarthome/compose.yaml /tmp/compose-orig
printf '    volumes:\n      - ./update-status:/run/homesphere-update:ro\n' >>/opt/smarthome/compose.yaml
if HOMESPHERE_SYSTEMD_DIR=$UNITD homesphere install-agent >/tmp/out 2>&1; then bad "install-agent mit Mount am falschen Dienst"; fi
ok "Mount am falschen Dienst abgelehnt"
cp /tmp/compose-orig /opt/smarthome/compose.yaml
sed -i 's|^\(    container_name: smarthome\)$|\1\n    volumes:\n      - ./update-status:/run/homesphere-update:ro|' /opt/smarthome/compose.yaml
touch /tmp/data-marker4
HOMESPHERE_SYSTEMD_DIR=$UNITD homesphere install-agent >/tmp/out 2>&1 || { cat /tmp/out; bad "install-agent"; }
grep -qx "PathChanged=$UPD" $UNITD/homesphere-update.path && ok "update.path beobachtet update/" || bad "update.path"
grep -qx "PathChanged=$UPD" $UNITD/homesphere-check.path && ok "check.path beobachtet update/" || bad "check.path"
grep -qx "ExecStart=/usr/local/bin/homesphere update --yes --from-request" $UNITD/homesphere-update.service && ok "update.service" || bad "update.service"
grep -qx "ExecStart=/usr/local/bin/homesphere check --from-request" $UNITD/homesphere-check.service && ok "check.service" || bad "check.service"
grep -qx "ExecStart=/usr/local/bin/homesphere check" $UNITD/homesphere-check-timer.service && ok "check-timer.service ohne --from-request" || bad "check-timer.service"
grep -qx "Unit=homesphere-check-timer.service" $UNITD/homesphere-check.timer && ok "Timer startet den eigenen Dienst" || bad "Timer-Dienst"
grep -qx "StartLimitIntervalSec=0" $UNITD/homesphere-update.service && grep -qx "StartLimitIntervalSec=0" $UNITD/homesphere-check.service && ! grep -q "StartLimitBurst" $UNITD/homesphere-*.service && ok "kein Startlimit an den Diensten" || bad "Startlimit gesetzt"
grep -qx "TriggerLimitIntervalSec=0" $UNITD/homesphere-update.path && grep -qx "TriggerLimitIntervalSec=0" $UNITD/homesphere-check.path && ok "kein Trigger-Limit an den Pfad-Units" || bad "Trigger-Limit gesetzt"
grep -qx "OnBootSec=5min" $UNITD/homesphere-check.timer && grep -qx "OnUnitActiveSec=6h" $UNITD/homesphere-check.timer && ok "check.timer" || bad "check.timer"
grep -qx "Environment=SMARTHOME_DIR=/opt/smarthome" $UNITD/homesphere-update.service && ok "Pfade aus der Umgebung" || bad "Umgebung"
grep -qx "Environment=HOME=/root" $UNITD/homesphere-update.service && grep -qx "Environment=HOME=/root" $UNITD/homesphere-check.service && grep -qx "Environment=HOME=/root" $UNITD/homesphere-check-timer.service && ok "HOME für git (Credential-Helper in ~/.gitconfig)" || bad "HOME fehlt"
grep -qx "Environment=PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin" $UNITD/homesphere-update.service && grep -qx "Environment=PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin" $UNITD/homesphere-check.service && ok "PATH mit /usr/local/bin und /usr/bin (gh)" || bad "PATH fehlt"
[ "$(grep -c '^Environment=' $UNITD/homesphere-update.service)" = 4 ] && ok "sonst keine Umgebung" || bad "zusätzliche Umgebung"
grep -qx "enable --now homesphere-update.path homesphere-check.path homesphere-check.timer" $F/systemctl && ok "Units aktiviert" || { cat $F/systemctl; bad "nicht aktiviert"; }
expect "$(stat -c '%a %U' "$STAT")" "755 root" "Statusverzeichnis 0755 root"
expect "$(stat -c '%a' "$STAT/status.json")" 644 "status.json 0644"
expect "$(find /opt/smarthome/data -newer /tmp/data-marker4 | wc -l)" 0 "install-agent fasst data/ nicht an"
if HOMESPHERE_SRC='/opt/src x' HOMESPHERE_SYSTEMD_DIR=$UNITD homesphere install-agent >/tmp/out 2>&1; then bad "Pfad mit Leerzeichen akzeptiert"; fi
ok "Pfad mit Leerzeichen abgelehnt"
HOMESPHERE_SYSTEMD_DIR=$UNITD homesphere uninstall-agent >/tmp/out 2>&1 || { cat /tmp/out; bad "uninstall-agent"; }
[ -z "$(ls $UNITD)" ] && ok "uninstall-agent entfernt die Units" || bad "Units bleiben"
grep -qx "stop homesphere-update.service homesphere-check.service homesphere-check-timer.service" $F/systemctl && ok "uninstall-agent stoppt erst die Dienste" || bad "Dienste nicht gestoppt"
[ ! -e "$STAT/status.json" ] && [ ! -e /opt/smarthome/update-state ] && ok "uninstall-agent entfernt Status und Zustand" || bad "Status bleibt"

# 8. Without a terminal and without --yes it refuses before stopping.
echo x >/tmp/w-HSP-Tuya/README
commit HSP-Tuya "neu"
if homesphere update </dev/null >/tmp/out 2>&1; then bad "Update ohne --yes ohne Terminal"; fi
grep -q "nur mit --yes" /tmp/out && ok "ohne Terminal nur mit --yes" || { cat /tmp/out; bad "falsche Meldung"; }
expect "$(img)" "$T2" "dabei nichts umgestellt"
[ ! -d /run/homesphere-update.lock ] && ok "Sperre aufgehoben" || bad "Sperre bleibt"

# 9. Update channels. Tests up to here ran on beta (marker). Plugins follow their main
# on every channel; the core follows the releases on stable.
gb() { git -C /opt/src/HomeSphere "$@"; }
tagrel() { git -C /tmp/w-HomeSphere tag "$1" && git -C /tmp/w-HomeSphere push -q /remote/HomeSphere.git "$1"; }
chk() { homesphere check >/tmp/out 2>&1 || { cat /tmp/out; bad "check ($1)"; }; }

# 9a. The marker selects beta; the fields are in status.json.
chk "beta"
expect "$(st .channel)" beta "Marker: Kanal beta"
expect "$(st .channel_pinned)" false "Marker legt den Kanal nicht fest"
expect "$(st .current_version)" "0.6.0-beta+$S2" "status.json: laufende Version"
expect "$(st .latest_release)" null "ohne Tag kein Release"
expect "$(st .release_url)" "" "ohne Tag keine Release-URL"
expect "$(st '[has("channel"),has("channel_pinned"),has("current_version"),has("target"),has("latest_release"),has("release_url")] | all')" true "status.json: neue Felder vorhanden"

# 9b. Without the marker: stable. No tag yet, so the core has nothing; the plugin still follows main.
echo c >/tmp/w-HSP-Tuya/c
commit HSP-Tuya "Plugin neu"
rm "$UPD/channel-beta"
chk "stable ohne Tag"
expect "$(st .channel)" stable "ohne Marker: Kanal stable"
expect "$(st '[.commits[].repo] | unique | join(",")')" "HSP-Tuya" "stable: Plugin folgt main, Kern ohne Release nichts"
expect "$(st .target)" "" "stable ohne Release: kein Ziel"

# 9c. Pre-release tags are ignored.
tagrel v1.0.0-rc.1
tagrel v2.0.0-beta
chk "Vorabversionen"
expect "$(st .latest_release)" null "Vorabversionen zählen nicht als Release"
expect "$(st .available)" true "nur das Plugin ist neu"

# 9d. The highest semver tag wins (0.10.0 over 0.9.0), main after it is ignored.
echo r9 >/tmp/w-HomeSphere/rel
commit HomeSphere "Release-Stand 0.9"
tagrel v0.9.0
echo r10 >/tmp/w-HomeSphere/rel
commit HomeSphere "Release-Stand 0.10"
tagrel v0.10.0
echo after >/tmp/w-HomeSphere/rel
commit HomeSphere "nach dem Release"
chk "Release"
expect "$(st .latest_release.tag)" v0.10.0 "höchstes Release v0.10.0"
expect "$(st '.latest_release.date | length')" 10 "Datum des Release"
expect "$(st .release_url)" "https://github.com/Code-Sphere-Development/HomeSphere/releases/tag/v0.10.0" "Release-URL"
expect "$(st .target)" v0.10.0 "Ziel ist das Release"
expect "$(st .available)" true "neueres Release verfügbar"
expect "$(st '[.commits[].subject] | index("Release-Stand 0.10") != null')" true "Commits bis zum Release"
expect "$(st '[.commits[].subject] | index("nach dem Release")')" null "main nach dem Release zählt auf stable nicht"
expect "$(st '.commits | length <= 30')" true "höchstens 30 Commits"
expect "$(gb symbolic-ref --short HEAD)" main "Prüfung ändert den Checkout nicht"

# 9e. stable update: tag checked out (detached), version without v, plugin from main.
homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "stable-Update"; }
expect "$(gb describe --tags --exact-match)" v0.10.0 "Release-Tag ausgecheckt"
gb symbolic-ref -q HEAD >/dev/null 2>&1 && bad "Checkout nicht detached" || ok "Checkout ist detached"
expect "$(gb log -1 --format=%s)" "Release-Stand 0.10" "Kern steht auf dem Release, nicht auf main"
expect "$(tail -n 1 $F/pulls)" "$REPO:0.10.0" "stable: Image :0.10.0 (Version ohne v)"
case "$(img)" in "$REPO@sha256:"*) ok "stable: per Digest festgelegt" ;; *) bad "stable: kein Digest" ;; esac
expect "$(img)" "$(tag)" "stable: Image des Release"
expect "$(cat /opt/smarthome/installed-version)" "0.10.0" "installierte Version 0.10.0"
chk "nach stable-Update"
expect "$(st .current_version)" "0.10.0" "status.json: Version nach dem Update"
expect "$(st .available)" false "nach dem Update nichts neu"
T9="$(img)"

# 9f. No newer release: nothing changes.
builds="$(cnt $F/pulls)"
homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "stable ohne neueres Release"; }
grep -q "Kein neueres Release" /tmp/out && ok "kein neueres Release gemeldet" || { cat /tmp/out; bad "keine Meldung"; }
expect "$(cnt $F/pulls)" "$builds" "kein Build ohne neueres Release"
expect "$(img)" "$T9" "Image bleibt"

# 9g. beta follows main again (marker back), version <latest tag>-beta+<commit>.
echo b >/tmp/w-HomeSphere/rel
commit HomeSphere "Beta-Stand"
touch "$UPD/channel-beta"
chk "beta nach stable"
expect "$(st .channel)" beta "Marker: wieder beta"
expect "$(st .target)" "$(git -C /tmp/w-HomeSphere rev-parse --short=12 HEAD)" "beta: Ziel ist der Commit auf main"
expect "$(st '[.commits[].subject] | index("nach dem Release") != null')" true "beta: Commits von main"
homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "beta-Update"; }
expect "$(gb symbolic-ref --short HEAD)" main "beta: main ausgecheckt"
expect "$(tail -n 1 $F/pulls)" "$REPO:sha-$(gb rev-parse HEAD)" "beta: Image :sha-<Commit> von origin/main"
expect "$(cat /opt/smarthome/installed-version)" "0.10.1-beta+$(gb rev-parse --short=12 HEAD)" "beta: Version <nächster Patch nach dem Tag>-beta+<Commit> (Label)"
expect "$(img)" "$(tag)" "beta: Image von main"
T9B="$(img)"
VB="$(cat /opt/smarthome/installed-version)"

# 9h. Back on stable after beta: the running version is not older than the release, so no downgrade.
rm "$UPD/channel-beta"
chk "stable nach beta"
expect "$(st .available)" false "nach beta kein Downgrade angeboten"
expect "$(st .target)" "" "nach beta kein Ziel"
builds="$(cnt $F/pulls)"
homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "stable nach beta"; }
grep -q "Kein neueres Release" /tmp/out && ok "nach beta: kein neueres Release" || { cat /tmp/out; bad "keine Meldung"; }
expect "$(cnt $F/pulls)" "$builds" "nach beta kein Build"
expect "$(img)" "$T9B" "Image bleibt auf dem beta-Stand"
expect "$(gb rev-parse HEAD)" "$(git -C /tmp/w-HomeSphere rev-parse HEAD)" "Checkout bleibt auf dem beta-Stand"

# 9i. A newer release moves stable forward again; rollback restores the version.
tagrel v0.11.0
chk "neues Release"
expect "$(st .target)" v0.11.0 "neues Release als Ziel"
homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "Update auf v0.11.0"; }
expect "$(tail -n 1 $F/pulls)" "$REPO:0.11.0" "Image :0.11.0"
expect "$(cat /opt/smarthome/installed-version)" "0.11.0" "Version 0.11.0"
expect "$(gb describe --tags --exact-match)" v0.11.0 "v0.11.0 ausgecheckt"
homesphere rollback --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "Rollback nach 9i"; }
expect "$(cat /opt/smarthome/installed-version)" "$VB" "Rollback stellt die Version wieder her"
expect "$(img)" "$T9B" "Rollback auf den beta-Stand"

# 9j. A dirty core checkout stops a stable update.
echo dirty >>/opt/src/HomeSphere/README
if homesphere update --yes >/tmp/out 2>&1; then bad "stable-Update trotz lokaler Änderungen"; fi
grep -q "lokale Änderungen" /tmp/out && ok "stable: lokale Änderungen verhindern das Update" || { cat /tmp/out; bad "falsche Meldung"; }
gb checkout -q -- .

# 9k. A link or directory as marker does not count (find -P -type f); nothing is touched.
echo precious >/tmp/victim
ln -s /tmp/victim "$UPD/channel-beta"
chk "Marker als Link"
expect "$(st .channel)" stable "Marker als Link zählt nicht"
expect "$(cat /tmp/victim)" precious "Ziel des Marker-Links unverändert"
rm "$UPD/channel-beta"
mkdir "$UPD/channel-beta"
chk "Marker als Verzeichnis"
expect "$(st .channel)" stable "Marker als Verzeichnis zählt nicht"
rmdir "$UPD/channel-beta"

# 9l. Host-side pin: environment > update.conf > marker; parsed, never sourced.
CONF=/opt/smarthome/update.conf
printf '# Kanal\nHOMESPHERE_CHANNEL=beta   # festgelegt\n' >"$CONF"
chmod 0600 "$CONF"
chk "update.conf beta"
expect "$(st .channel)" beta "update.conf legt beta fest (ohne Marker)"
expect "$(st .channel_pinned)" true "festgelegt gemeldet"
printf 'HOMESPHERE_CHANNEL="stable"\n' >"$CONF"
touch "$UPD/channel-beta"
chk "update.conf stable"
expect "$(st .channel)" stable "update.conf schlägt den Marker"
expect "$(st .channel_pinned)" true "festgelegt trotz Marker"
HOMESPHERE_CHANNEL=beta homesphere check >/tmp/out 2>&1 || bad "check mit Umgebung"
expect "$(st .channel)" beta "Umgebung schlägt update.conf"
rm "$CONF"
HOMESPHERE_CHANNEL=stable homesphere check >/tmp/out 2>&1 || bad "check mit Umgebung stable"
expect "$(st .channel)" stable "Umgebung schlägt den Marker"
if HOMESPHERE_CHANNEL=nightly homesphere check >/tmp/out 2>&1; then bad "ungültiger Kanal akzeptiert"; fi
ok "ungültiger Kanal abgelehnt"
rm "$UPD/channel-beta"
# shellcheck disable=SC2016 # nothing may expand
printf 'HOMESPHERE_CHANNEL=beta; touch /tmp/pwned2\n' >"$CONF"
chmod 0600 "$CONF"
if homesphere check >/tmp/out 2>&1; then bad "Befehl in update.conf akzeptiert"; fi
# shellcheck disable=SC2016
printf 'HOMESPHERE_CHANNEL=$(touch /tmp/pwned2)\n' >"$CONF"
if homesphere check >/tmp/out 2>&1; then bad "Substitution in update.conf akzeptiert"; fi
[ ! -e /tmp/pwned2 ] && ok "update.conf wird nie ausgeführt" || bad "update.conf ausgeführt"
printf 'HOMESPHERE_CHANNEL=beta\n' >"$CONF"
chmod 0664 "$CONF"
if homesphere check >/tmp/out 2>&1; then bad "für die Gruppe beschreibbare update.conf akzeptiert"; fi
grep -q "root gehören" /tmp/out && ok "beschreibbare update.conf abgelehnt" || { cat /tmp/out; bad "falsche Meldung"; }
rm "$CONF"
printf 'HOMESPHERE_CHANNEL=beta\n' >/tmp/conf-target
chmod 0600 /tmp/conf-target
ln -s /tmp/conf-target "$CONF"
if homesphere check >/tmp/out 2>&1; then bad "update.conf als Link akzeptiert"; fi
ok "update.conf als Link abgelehnt"
rm "$CONF"
chk "ohne Festlegung"
expect "$(st .channel_pinned)" false "ohne update.conf nicht festgelegt"
# 9m. Release guard: a tag is taken only if the running commit is an ancestor of it.
OLD="$(git -C /tmp/w-HomeSphere rev-list -n 1 v0.9.0)"
# A: a release on the running commit (beta -> stable): the version moves to the release.
chk "vor stable"
expect "$(st .available)" true "beta-Stand auf dem Release-Commit: Release v0.11.0 ist neu"
homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "stable auf dem laufenden Commit"; }
expect "$(cat /opt/smarthome/installed-version)" "0.11.0" "Release auf dem laufenden Commit: Version 0.11.0"
# B: a tag with a higher number on an older commit than the installed one: no downgrade.
git -C /tmp/w-HomeSphere tag v0.12.0 "$OLD"
git -C /tmp/w-HomeSphere push -q /remote/HomeSphere.git v0.12.0
head_before="$(gb rev-parse HEAD)"
builds="$(cnt $F/pulls)"
chk "älterer Tag"
expect "$(st .latest_release.tag)" v0.12.0 "höheres Release gemeldet"
expect "$(st .target)" "" "Tag auf älterem Commit ist kein Ziel"
expect "$(st .available)" false "Tag auf älterem Commit: nichts verfügbar"
expect "$(st .blocked_release)" "" "Tag, den der laufende Stand schon enthält: nicht blockiert"
expect "$(st .needs_attention)" "" "Tag, den der laufende Stand schon enthält: kein Hinweis"
homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "stable mit älterem Tag"; }
grep -q "Kein neueres Release" /tmp/out && ok "älterer Tag: kein neueres Release" || { cat /tmp/out; bad "keine Meldung"; }
expect "$(cnt $F/pulls)" "$builds" "älterer Tag: kein Build"
expect "$(gb rev-parse HEAD)" "$head_before" "älterer Tag: Checkout bleibt (kein Downgrade)"
# C: a fresh install from main (no installed-commits/-version), main beyond all tags: stays on main's commit.
echo late >/tmp/w-HomeSphere/rel
commit HomeSphere "nach allen Tags"
gb fetch -q
gb checkout -q main
gb merge -q --ff-only origin/main
head_before="$(gb rev-parse HEAD)"
rm /opt/smarthome/installed-commits /opt/smarthome/installed-version
chk "frische Installation"
expect "$(st .target)" "" "frische Installation: älterer Tag ist kein Ziel"
expect "$(st .blocked_release)" "" "frische Installation vor den Tags: nichts blockiert"
expect "$(st .needs_attention)" "" "frische Installation vor den Tags: kein Hinweis"
expect "$(st .available)" false "frische Installation vor den Tags: nichts neu"
expect "$(st .current_version)" "0.12.1-beta+$(gb rev-parse --short=12 HEAD)" "frische Installation: Version aus dem höchsten enthaltenen Release"
homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "frische Installation mit älterem Tag"; }
expect "$(gb rev-parse HEAD)" "$head_before" "frische Installation: bleibt auf dem Commit von main"
expect "$(cat /opt/smarthome/installed-version)" "0.12.1-beta+$(gb rev-parse --short=12 HEAD)" "frische Installation: Version aus dem Commit und dem enthaltenen Release"
# D: beta on the same commit still moves the version (a tag appeared since): check and update agree.
tagrel v0.12.1
touch "$UPD/channel-beta"
chk "beta, neuer Tag"
expect "$(st .target)" "" "beta: kein neuer Commit"
# The version of a beta image is set when CI builds it: a tag that appears
# afterwards does not make the same commit "available" (stable still compares versions).
expect "$(st .available)" false "beta: gleiche Commits, nur ein neuer Tag = nichts verfügbar"
homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "beta mit neuem Tag"; }
grep -q "Bereits aktuell" /tmp/out && ok "beta: Tag auf dem laufenden Commit ändert nichts" || { cat /tmp/out; bad "beta lud neu"; }
homesphere update --yes --force >/tmp/out 2>&1 || { cat /tmp/out; bad "beta mit --force"; }
# The image of that commit exists already (built before the tag): its version stays.
expect "$(cat /opt/smarthome/installed-version)" "0.12.1-beta+$(gb rev-parse --short=12 HEAD)" "beta mit --force: Version des schon gebauten Images (Label), nicht neu berechnet"
chk "beta aktuell"
expect "$(st .available)" false "beta: danach nichts neu"
# E0: beta -> stable on the commit that has a release since (the beta image was built before the tag, so it
# reports 0.12.1-beta): the release is taken, same commit, version moves to 0.12.1, image :0.12.1.
rm "$UPD/channel-beta"
chk "beta -> stable, Release auf dem laufenden Commit"
expect "$(st .target)" v0.12.1 "beta -> stable: Release auf dem laufenden Commit ist das Ziel"
homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "beta -> stable auf das Release"; }
expect "$(tail -n 1 $F/pulls)" "$REPO:0.12.1" "beta -> stable: Image :0.12.1"
expect "$(cat /opt/smarthome/installed-version)" "0.12.1" "beta -> stable: Version 0.12.1"
chk "stable auf 0.12.1"
expect "$(st .available)" false "beta -> stable: danach nichts neu"
# E: beta -> stable with an older commit but a higher number than the running version.
git -C /tmp/w-HomeSphere tag v0.13.0 "$OLD"
git -C /tmp/w-HomeSphere push -q /remote/HomeSphere.git v0.13.0
chk "beta -> stable, älterer Tag"
expect "$(st .latest_release.tag)" v0.13.0 "v0.13.0 ist das neueste Release"
expect "$(st .target)" "" "beta -> stable: Tag auf älterem Commit ist kein Ziel"
expect "$(st .blocked_release)" "" "beta -> stable: enthaltenes Release nicht blockiert"
expect "$(st .needs_attention)" "" "beta -> stable: kein Hinweis"
expect "$(st .available)" false "beta -> stable: nichts verfügbar"
builds="$(cnt $F/pulls)"
homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "beta -> stable mit älterem Tag"; }
grep -q "Kein neueres Release" /tmp/out && ok "beta -> stable: kein Downgrade" || { cat /tmp/out; bad "keine Meldung"; }
expect "$(cnt $F/pulls)" "$builds" "beta -> stable: kein Build"
expect "$(gb rev-parse HEAD)" "$head_before" "beta -> stable: Kern bleibt (auch das Host-Skript)"
# Positive control: a release on a descendant commit is accepted.
echo fwd >/tmp/w-HomeSphere/rel
commit HomeSphere "vor dem Release 0.14"
tagrel v0.14.0
chk "Release auf Nachfolger"
expect "$(st .target)" v0.14.0 "Release auf einem Nachfolger-Commit wird angeboten"
# M4: a local main with its own commits stops a beta update; nothing is reset.
touch "$UPD/channel-beta"
gb checkout -q main
gb commit -q --allow-empty -m "lokaler Commit"
local_sha="$(gb rev-parse HEAD)"
if homesphere update --yes >/tmp/out 2>&1; then bad "beta-Update trotz abgewichenem main"; fi
grep -q "abgewichen" /tmp/out && ok "abgewichenes main stoppt das beta-Update" || { cat /tmp/out; bad "falsche Meldung"; }
expect "$(gb rev-parse HEAD)" "$local_sha" "lokaler Commit bleibt (kein Reset)"
gb reset -q --hard origin/main
rm "$UPD/channel-beta"

# 9o. A release tag that moved on GitHub is not accepted silently (no --force): check and update stop.
tip_before="$(gb rev-parse "v0.14.0^{commit}")"
# a commit on a side line (neither contains the running commit nor the other way round)
git -C /tmp/w-HomeSphere checkout -q -b side "$OLD"
echo side >/tmp/w-HomeSphere/side
git -C /tmp/w-HomeSphere add -A
git -C /tmp/w-HomeSphere commit -qm "Seitenzweig"
DIV="$(git -C /tmp/w-HomeSphere rev-parse HEAD)"
git -C /tmp/w-HomeSphere checkout -q main
git -C /tmp/w-HomeSphere tag -f v0.14.0 "$DIV" >/dev/null
git -C /tmp/w-HomeSphere push -q -f /remote/HomeSphere.git v0.14.0
chk "verschobener Tag"
case "$(st .needs_attention)" in *"v0.14.0 wurde auf GitHub verschoben"*) ok "verschobener Tag: Hinweis in status.json" ;; *) cat "$STAT/status.json"; bad "kein Hinweis" ;; esac
expect "$(st .available)" false "verschobener Tag: nichts verfügbar"
expect "$(st .target)" "" "verschobener Tag: kein Ziel"
expect "$(gb rev-parse "v0.14.0^{commit}")" "$tip_before" "verschobener Tag: lokaler Tag bleibt, wie er war"
builds="$(cnt $F/pulls)"
if homesphere update --yes >/tmp/out 2>&1; then bad "Update trotz verschobenem Tag"; fi
expect "$(st .state)" failed "verschobener Tag: Update fehlgeschlagen"
case "$(st .message)" in *"v0.14.0 wurde auf GitHub verschoben"*) ok "verschobener Tag: Meldung im Status" ;; *) cat "$STAT/status.json"; bad "keine Meldung" ;; esac
expect "$(cnt $F/pulls)" "$builds" "verschobener Tag: kein Build"
expect "$(gb rev-parse "v0.14.0^{commit}")" "$tip_before" "verschobener Tag: auch nach dem Update-Versuch unverändert"
# The same on beta: fail closed as well.
touch "$UPD/channel-beta"
chk "verschobener Tag, beta"
expect "$(st .available)" false "verschobener Tag, beta: nichts verfügbar"
rm "$UPD/channel-beta"
# Manual resolution: after checking, fetch by hand with --force; the note is gone.
gb fetch -q --tags --force
chk "nach manuellem Holen"
expect "$(st .needs_attention | grep -c verschoben)" 0 "nach manuellem fetch --force: kein Hinweis auf verschobenen Tag"

# 9p. The highest release has diverged from the running commit: it is reported, but a lower release
# that is a descendant is offered. v0.14.0 now points to the side line; v0.13.0 (older, contained in
# the running commit) is "nothing newer" and raises no notice of its own.
expect "$(st .blocked_release)" v0.14.0 "höchstes Release blockiert gemeldet"
case "$(st .needs_attention)" in *"v0.14.0 liegt nicht auf dem laufenden Stand (anderer Zweig)"*"nicht installiert") ok "blockiertes Release: Hinweis" ;; *) cat "$STAT/status.json"; bad "kein Hinweis" ;; esac
expect "$(st .target)" "" "ohne passendes Release kein Ziel"
homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "Update mit blockiertem Release"; }
grep -q "nicht installiert" /tmp/out && ok "update nennt das blockierte Release" || { cat /tmp/out; bad "keine Meldung"; }
expect "$(gb rev-parse HEAD)" "$head_before" "blockiertes Release: Kern bleibt"
tagrel v0.12.5
chk "Nachfolger unter dem blockierten Release"
expect "$(st .target)" v0.12.5 "niedrigeres Release auf einem Nachfolger wird angeboten"
expect "$(st .blocked_release)" v0.14.0 "das blockierte höhere Release bleibt sichtbar"
expect "$(st .latest_release.tag)" v0.14.0 "neuestes Release bleibt das höchste"

# 9n. A force-push on main: the installed commit is gone upstream; check still offers the new state.
touch "$UPD/channel-beta"
before_img="$(img)"
git -C /tmp/w-HomeSphere reset -q --hard HEAD~1
echo forced >/tmp/w-HomeSphere/rel
commit_force() { git -C /tmp/w-HomeSphere add -A && git -C /tmp/w-HomeSphere commit -qm "$1" && git -C /tmp/w-HomeSphere push -q -f /remote/HomeSphere.git main; }
commit_force "nach Force-Push"
chk "Force-Push"
expect "$(st .available)" true "nach Force-Push: verfügbar, obwohl der Checkout noch auf dem alten Stand steht"
expect "$(st '[.commits[].subject] | index("nach Force-Push") != null')" true "nach Force-Push: neuer Commit gelistet"
expect "$(img)" "$before_img" "Prüfung ändert nichts am laufenden Stand"
rm "$UPD/channel-beta"

# 10. Images from the registry. On pull the shim publishes what CI would have
# published; the tests below put other images in the registry, or none.
echo ten >/tmp/w-HomeSphere/rel
commit HomeSphere "Stand für 0.20"
TAGC="$(git -C /tmp/w-HomeSphere rev-parse HEAD)"
tagrel v0.20.0
WRONG="$(git -C /tmp/w-HomeSphere rev-list -n 1 v0.9.0)"
chk "Release 0.20"
expect "$(st .target)" v0.20.0 "Release v0.20.0 ist das Ziel"

# 10a. The image of the tag was built from another commit: abort, nothing is switched.
reg_put "$REPO:0.20.0" "$WRONG" 0.20.0
before="$(img)"
snaps="$(nsnap)"
started="$(cnt $F/started)"
iv="$(cat /opt/smarthome/installed-version)"
if homesphere update --yes >/tmp/out 2>&1; then cat /tmp/out; bad "Update trotz falschem Revision-Label"; fi
grep -qx "$REPO:0.20.0" $F/pulls && ok "das Image des Tags wurde geladen" || bad "nicht geladen"
expect "$(st .state)" failed "Revision-Label passt nicht: Zustand failed"
case "$(st .message)" in *"gehört nicht zum erwarteten Commit"*) ok "klare Meldung im Status" ;; *) cat "$STAT/status.json"; bad "keine Meldung" ;; esac
expect "$(img)" "$before" "Revision-Label passt nicht: nichts umgestellt"
expect "$(nsnap)" "$snaps" "Revision-Label passt nicht: kein Snapshot"
expect "$(cnt $F/started)" "$started" "Revision-Label passt nicht: nichts gestartet"
expect "$(cat $F/health)" healthy "Revision-Label passt nicht: der laufende Stand wurde nicht gestoppt"
expect "$(cat /opt/smarthome/installed-version)" "$iv" "Revision-Label passt nicht: Version unverändert"
[ ! -d /run/homesphere-update.lock ] && ok "Sperre aufgehoben" || bad "Sperre bleibt"

# 10b. The revision fits, the version label does not.
reg_put "$REPO:0.20.0" "$TAGC" 0.20.1
if homesphere update --yes >/tmp/out 2>&1; then cat /tmp/out; bad "Update trotz falschem Versions-Label"; fi
case "$(st .message)" in *"hat die Version"*) ok "falsche Version im Label abgelehnt" ;; *) cat "$STAT/status.json"; bad "keine Meldung" ;; esac
expect "$(img)" "$before" "falsche Version: nichts umgestellt"
# no label at all
reg_put "$REPO:0.20.0" "" ""
if homesphere update --yes >/tmp/out 2>&1; then cat /tmp/out; bad "Update ohne Labels"; fi
case "$(st .message)" in *"fehlt"*) ok "Image ohne Labels abgelehnt" ;; *) cat "$STAT/status.json"; bad "keine Meldung" ;; esac
expect "$(img)" "$before" "ohne Labels: nichts umgestellt"

# 10c. The image does not exist (workflow still running or failed): bounded wait,
# its own step, then a clean failure. Nothing is built on the server.
rm -rf "$F"/reg/*0.20.0
touch $F/noauto
pulls="$(cnt $F/pulls)"
t0="$(date +%s)"
if HOMESPHERE_IMAGE_WAIT=3 HOMESPHERE_IMAGE_POLL=1 homesphere update --yes >/tmp/out 2>&1; then cat /tmp/out; bad "Update ohne Image meldet Erfolg"; fi
elapsed=$(($(date +%s) - t0))
[ "$elapsed" -lt 30 ] && ok "Wartezeit begrenzt (${elapsed} s)" || bad "wartet zu lange: $elapsed s"
attempts=$(($(cnt $F/pulls) - pulls))
[ "$attempts" -ge 2 ] && [ "$attempts" -le 6 ] && ok "mehrere Versuche ($attempts)" || bad "Versuche: $attempts"
grep -q "warte auf den GitHub-Workflow" /tmp/out && ok "Wartemeldung" || { cat /tmp/out; bad "keine Wartemeldung"; }
grep -qx wait $F/steps && ok "Schritt wait in status.json" || { cat $F/steps; bad "Schritt wait fehlt"; }
expect "$(st .state)" failed "Image fehlt: Zustand failed"
case "$(st .message)" in *"nicht verfügbar"*"Nichts geändert"*) ok "klare Meldung im Status" ;; *) cat "$STAT/status.json"; bad "keine Meldung" ;; esac
expect "$(st .step)" "" "Image fehlt: kein Schritt mehr"
expect "$(img)" "$before" "Image fehlt: nichts umgestellt"
expect "$(nsnap)" "$snaps" "Image fehlt: kein Snapshot"
expect "$(cnt $F/started)" "$started" "Image fehlt: nichts gestartet"
[ ! -e $F/built ] && ok "Image fehlt: kein lokaler Build" || bad "lokaler Build ohne --build-local"
[ ! -d /run/homesphere-update.lock ] && ok "Sperre aufgehoben" || bad "Sperre bleibt"
if HOMESPHERE_IMAGE_WAIT=abc homesphere status >/tmp/out 2>&1; then bad "ungültige Wartezeit akzeptiert"; fi
ok "ungültige Wartezeit abgelehnt"

# 10d. The image appears while the host waits: it is taken, pinned by digest.
( sleep 3; reg_put "$REPO:0.20.0" "$TAGC" 0.20.0 ) &
bg=$!
pulls="$(cnt $F/pulls)"
HOMESPHERE_IMAGE_WAIT=30 HOMESPHERE_IMAGE_POLL=1 homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "Update mit nachträglich erscheinendem Image"; }
wait "$bg"
rm -f $F/noauto
[ "$(($(cnt $F/pulls) - pulls))" -ge 2 ] && ok "erst nach Wartezeit geladen" || bad "kein Warten"
expect "$(st .state)" "done" "nachträglich erschienenes Image: Zustand done"
expect "$(img)" "$(imgref "$TAGC" 0.20.0)" "Image per Digest festgelegt"
expect "$(cat /opt/smarthome/installed-version)" "0.20.0" "Version 0.20.0"
expect "$(grep -c "image: $REPO@sha256:" /opt/smarthome/compose.yaml)" 2 "beide Dienste auf dem Digest"

# 10e. Rollback runs exactly the previous image (its digest), which is not removed.
case "$before" in "$REPO@sha256:"*) ok "vorheriger Stand war per Digest festgelegt" ;; *) bad "vorher kein Digest: $before" ;; esac
homesphere rollback --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "Rollback auf den vorherigen Digest"; }
expect "$(img)" "$before" "Rollback: wieder der vorherige Digest"
! grep -qx "$before" $F/removed && ok "Image des vorherigen Stands nicht gelöscht" || bad "vorheriges Image gelöscht"
expect "$(cat /opt/smarthome/installed-version)" "$iv" "Rollback: vorherige Version"

# 10f. beta: image :sha-<commit of origin/main>; the version comes from the image's label.
gb fetch -q --tags
gb checkout -q main
gb reset -q --hard origin/main
touch "$UPD/channel-beta"
echo b10 >/tmp/w-HomeSphere/rel
commit HomeSphere "Beta nach 0.20"
B10="$(git -C /tmp/w-HomeSphere rev-parse HEAD)"
reg_put "$REPO:sha-$B10" "$B10" "7.7.7-beta+$(printf '%s' "$B10" | cut -c1-12)"
chk "beta 10"
expect "$(st .target)" "$(printf '%s' "$B10" | cut -c1-12)" "beta: Ziel ist der Commit auf main"
homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "beta-Update mit Image aus der Registry"; }
expect "$(tail -n 1 $F/pulls)" "$REPO:sha-$B10" "beta: Image :sha-<Commit von origin/main>"
expect "$(cat /opt/smarthome/installed-version)" "7.7.7-beta+$(printf '%s' "$B10" | cut -c1-12)" "beta: Version aus dem Label des Images"
expect "$(img)" "$(imgref "$B10" "7.7.7-beta+$(printf '%s' "$B10" | cut -c1-12)")" "beta: per Digest festgelegt"
chk "beta aktuell 10"
expect "$(st .available)" false "beta: danach nichts neu"
# a beta image whose version names another commit is refused
echo b11 >/tmp/w-HomeSphere/rel
commit HomeSphere "Beta, Image mit falscher Version"
B11="$(git -C /tmp/w-HomeSphere rev-parse HEAD)"
reg_put "$REPO:sha-$B11" "$B11" "0.20.1-beta+deadbeefdead"
before="$(img)"
if homesphere update --yes >/tmp/out 2>&1; then cat /tmp/out; bad "beta-Image mit falscher Version akzeptiert"; fi
case "$(st .message)" in *"unerwartete Version"*) ok "beta: Version muss zum Commit passen" ;; *) cat "$STAT/status.json"; bad "keine Meldung" ;; esac
expect "$(img)" "$before" "beta: falsche Version: nichts umgestellt"
rm -rf "$F/reg/$(printf '%s' "$REPO:sha-$B11" | tr '/:' '__')"
# the image of that commit is missing and the wait is over: the failure names the tag
touch $F/noauto
if HOMESPHERE_IMAGE_WAIT=1 HOMESPHERE_IMAGE_POLL=1 homesphere update --yes >/tmp/out 2>&1; then bad "beta ohne Image meldet Erfolg"; fi
case "$(st .message)" in *"$REPO:sha-$B11"*"nicht verfügbar"*) ok "beta ohne Image: Meldung nennt das Image" ;; *) cat "$STAT/status.json"; bad "keine Meldung" ;; esac
rm -f $F/noauto
homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "beta-Update nach dem Warten"; }
expect "$(cat /opt/smarthome/installed-version)" "$(civer "$B11")" "beta: Version wie CI sie berechnet (image-version.sh)"
expect "$(img)" "$(imgref "$B11" "$(civer "$B11")")" "beta: Image von $B11"

# 10g. Emergency path --build-local: builds on the server as before; the version
# is the rule of image-version.sh (parity of beta_version in deploy/homesphere).
echo b12 >/tmp/w-HomeSphere/rel
commit HomeSphere "Notfall-Build"
B12="$(git -C /tmp/w-HomeSphere rev-parse HEAD)"
before="$(img)"
pulls="$(cnt $F/pulls)"
homesphere update --yes --build-local >/tmp/out 2>&1 || { cat /tmp/out; bad "update --build-local"; }
expect "$(cnt $F/pulls)" "$pulls" "--build-local: kein Pull"
expect "$(tail -n 1 $F/built)" "smarthome:$(printf '%s' "$B12" | cut -c1-12)" "--build-local: Image smarthome:<Commit> gebaut"
expect "$(tail -n 1 $F/buildargs)" "VERSION=$(civer "$B12")" "--build-local: Version wie in image-version.sh"
expect "$(img)" "smarthome:$(printf '%s' "$B12" | cut -c1-12)" "--build-local: auf das lokale Image umgestellt"
homesphere rollback --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "Rollback nach --build-local"; }
expect "$(img)" "$before" "Rollback nach --build-local: wieder der Digest"
expect "$(homesphere --help | grep -c build-local)" 0 "--build-local steht nicht im Hilfetext"

# 10h. A slow start: the core is "unhealthy" for a while (Docker restarts it) and
# becomes healthy within the time limit. The update succeeds, no rollback.
echo b13 >/tmp/w-HomeSphere/rel
commit HomeSphere "Langsamer Start"
B13="$(git -C /tmp/w-HomeSphere rev-parse HEAD)"
bad_ref "$B13" >$F/slow
t0="$(date +%s)"
homesphere update --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "langsamer Start: Update schlägt fehl"; }
elapsed=$(($(date +%s) - t0))
expect "$(st .state)" "done" "langsamer Start: Zustand done"
expect "$(img)" "$(bad_ref "$B13")" "langsamer Start: neuer Stand läuft, kein Rollback"
expect "$(cat $F/health)" healthy "langsamer Start: gesund"
[ ! -e $F/slowleft ] && ok "langsamer Start: erst nach mehreren Abfragen gesund (${elapsed} s)" || bad "slowleft übrig"
: >$F/slow
homesphere rollback --yes >/tmp/out 2>&1 || { cat /tmp/out; bad "Rollback nach langsamem Start"; }

rm "$UPD/channel-beta"
# Pruned snapshots took their images with them: the digest reference and the tag it was pulled under.
grep -q "^$REPO@sha256:" $F/removed && grep -q "^$REPO:" $F/removed && ok "verworfene Images per Digest und Tag entfernt" || { cat $F/removed; bad "Images nicht entfernt"; }

homesphere status >/tmp/out 2>&1 || bad "status"
grep -q "Kanal:     stable" /tmp/out && ok "status zeigt den Kanal" || { cat /tmp/out; bad "status ohne Kanal"; }


echo "update-test: alles ok"
