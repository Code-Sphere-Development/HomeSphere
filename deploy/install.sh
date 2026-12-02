#!/bin/sh
# HomeSphere installer (Debian, Ubuntu, Raspberry Pi OS and other Linux
# systems with Docker).
#
#   curl -fsSL <url>/install.sh | sudo sh            # URL follows with the first release
#   curl -fsSL <url>/install.sh | sudo sh -s -- --yes
#   sudo sh install.sh [--yes]
#
# What it does, step by step:
#   1. checks: Linux, run as root;
#   2. Docker: uses an installed Docker with the compose plugin; otherwise it
#      offers to install Docker with the official script from
#      https://get.docker.com (only after asking; --yes answers yes);
#   3. writes $SMARTHOME_DIR/compose.yaml (kept if it already exists) and
#      creates $SMARTHOME_DIR/data;
#   4. Zigbee/Thread sticks found under /dev/serial/by-id/: with a terminal
#      each one is offered ("durchreichen? [J/n]") and, on yes, written as an
#      active devices: entry; without a terminal (or with --yes) they are
#      listed commented out in the compose file;
#   5. starts the container (docker compose up -d), waits until it answers
#      /api/v1/ping and prints the address of the web UI.
#
# Environment:
#   SMARTHOME_IMAGE  image to run; required. Published images (built by GitHub
#                    Actions): ghcr.io/code-sphere-development/homesphere:<x.y.z>
#                    (a release, see GitHub Releases) or :main (beta); or a
#                    local one (smarthome:dev, built with make docker). After the
#                    installation "homesphere update" takes over and pins the
#                    image by digest.
#   SMARTHOME_DIR    installation directory (default: /opt/smarthome)
#   SMARTHOME_TTY    file to read answers from (default: /dev/tty); for tests
set -eu

# No default image: a release version has to be named (SMARTHOME_IMAGE), there
# is no "latest" tag. The check for the placeholder below asks for it.
PLACEHOLDER_IMAGE="ghcr.io/OWNER/smarthome:latest"
DOCKER_INSTALL_URL="https://get.docker.com"
PORT=8080
WAIT_SECONDS=180

IMAGE="${SMARTHOME_IMAGE:-$PLACEHOLDER_IMAGE}"
DIR="${SMARTHOME_DIR:-/opt/smarthome}"
ASSUME_YES=0
TTY="${SMARTHOME_TTY:-/dev/tty}"

say() { printf '%s\n' "$*"; }
fail() {
    printf 'Fehler: %s\n' "$*" >&2
    exit 1
}

usage() {
    say "Aufruf: install.sh [--yes]"
    say "  --yes   Rückfragen (Docker-Installation) mit Ja beantworten"
    say "Umgebung: SMARTHOME_IMAGE (Image), SMARTHOME_DIR (Verzeichnis, Standard /opt/smarthome)"
}

for arg in "$@"; do
    case "$arg" in
    -y | --yes) ASSUME_YES=1 ;;
    -h | --help)
        usage
        exit 0
        ;;
    *)
        usage >&2
        fail "unbekannte Option: $arg"
        ;;
    esac
done

# have_tty: a terminal to ask on exists. A subshell: a failed redirection
# of the special built-in ":" would end the script itself (POSIX).
have_tty() { (: <"$TTY") 2>/dev/null; }

# ask QUESTION: yes (0) or no (1). Reads from the terminal, because with
# "curl … | sh" standard input is the script itself. The prompt goes to
# standard error.
ask() {
    if [ "$ASSUME_YES" = 1 ]; then
        return 0
    fi
    if ! have_tty; then
        fail "keine Rückfrage möglich (kein Terminal); erneut mit --yes aufrufen"
    fi
    printf '%s [j/N] ' "$1" >&2
    read -r answer <"$TTY" || answer=""
    case "$answer" in
    j | J | ja | Ja | y | Y | yes | Yes) return 0 ;;
    *) return 1 ;;
    esac
}

# --- 1. checks ---------------------------------------------------------------
[ "$(uname -s)" = "Linux" ] || fail "nur Linux wird unterstützt (gefunden: $(uname -s))"
if [ "$(id -u)" -ne 0 ]; then
    fail "bitte als root ausführen, z. B.: curl -fsSL <url>/install.sh | sudo sh"
fi
if [ "$IMAGE" = "$PLACEHOLDER_IMAGE" ]; then
    fail "Kein Image angegeben – SMARTHOME_IMAGE setzen, z. B.: sudo SMARTHOME_IMAGE=ghcr.io/code-sphere-development/homesphere:<x.y.z> sh install.sh (Version: GitHub Releases; selbst gebaut: SMARTHOME_IMAGE=smarthome:dev, make docker)"
fi

# --- 2. Docker ---------------------------------------------------------------
have_docker() { command -v docker >/dev/null 2>&1; }
have_compose() { docker compose version >/dev/null 2>&1; }

if ! have_docker; then
    say "Docker ist nicht installiert."
    say "Es kann mit dem offiziellen Skript installiert werden: $DOCKER_INSTALL_URL"
    if ! ask "Docker jetzt installieren?"; then
        fail "Docker fehlt; bitte selbst installieren (https://docs.docker.com/engine/install/) und erneut starten"
    fi
    command -v curl >/dev/null 2>&1 || fail "curl fehlt (für den Download von $DOCKER_INSTALL_URL)"
    tmp="$(mktemp)"
    trap 'rm -f "$tmp"' EXIT
    say "Lade $DOCKER_INSTALL_URL herunter …"
    curl --proto '=https' --tlsv1.2 -fsSL "$DOCKER_INSTALL_URL" -o "$tmp"
    sh "$tmp"
    rm -f "$tmp"
    trap - EXIT
    have_docker || fail "Docker wurde nicht installiert"
fi
docker info >/dev/null 2>&1 || fail "der Docker-Dienst läuft nicht (z. B.: systemctl start docker)"
have_compose || fail "das Docker-Compose-Plugin fehlt (Paket docker-compose-plugin)"

# --- 3./4. compose file and data directory -----------------------------------
mkdir -p "$DIR/data"
COMPOSE="$DIR/compose.yaml"

# ACCEPTED lists (newline-separated, with a newline at both ends) the sticks
# the user chose to pass through; stays empty without a terminal or with --yes.
ACCEPTED="
"
# safe_stick: whether the by-id name has only characters that are safe in
# compose.yaml and in the shell ([A-Za-z0-9._+@=-]); other sticks are
# skipped with a note (to be added by hand).
safe_stick() {
    case "${1#/dev/serial/by-id/}" in
    "" | *[!A-Za-z0-9._+@=-]*) return 1 ;;
    esac
    return 0
}

# offer_sticks asks for each stick found (default yes).
offer_sticks() {
    if [ "$ASSUME_YES" = 1 ] || ! have_tty; then
        return 0
    fi
    for dev in /dev/serial/by-id/*; do
        [ -e "$dev" ] || continue
        safe_stick "$dev" || continue
        printf 'Zigbee-Stick %s durchreichen? [J/n] ' "$dev" >&2
        read -r answer <"$TTY" || answer=""
        case "$answer" in
        n | N | nein | Nein | no | No) ;;
        *) ACCEPTED="$ACCEPTED$dev
" ;;
        esac
    done
}
accepted() {
    case "$ACCEPTED" in
    *"
$1
"*) return 0 ;;
    esac
    return 1
}

# device_lines prints the devices: block: accepted sticks active, the others
# commented out.
device_lines() {
    found=0
    for dev in /dev/serial/by-id/*; do
        [ -e "$dev" ] || continue
        safe_stick "$dev" || continue
        if accepted "$dev"; then
            if [ "$found" = 0 ]; then
                say "    devices:"
                found=1
            fi
            say "      - '$dev:$dev'"
        fi
    done
    for dev in /dev/serial/by-id/*; do
        [ -e "$dev" ] || continue
        safe_stick "$dev" || continue
        accepted "$dev" && continue
        if [ "$found" = 0 ]; then
            say "    # Gefundene Funk-Sticks. Zum Durchreichen die beiden Zeilen unten"
            say "    # einkommentieren und neu starten: docker compose up -d"
            say "    # devices:"
            found=2
        fi
        say "    #   - '$dev:$dev'"
    done
    if [ "$found" = 0 ]; then
        say "    # Funk-Sticks (Zigbee/Thread): per stabilem Pfad durchreichen, nie privileged."
        say "    # devices:"
        say "    #   - '/dev/serial/by-id/usb-BEISPIEL-if00-port0:/dev/serial/by-id/usb-BEISPIEL-if00-port0'"
    fi
}

WROTE=0
if [ -e "$COMPOSE" ]; then
    say "$COMPOSE existiert bereits und bleibt unverändert."
    existing="$(sed -n 's/^[[:space:]]*image:[[:space:]]*//p' "$COMPOSE" | head -n 1)"
    # shellcheck disable=SC2016 # a literal ${…} in the file, not expanded here
    case "$existing" in
    '${SMARTHOME_IMAGE'*) existing="$IMAGE" ;; # the template: takes SMARTHOME_IMAGE from the environment
    esac
    if [ "$existing" != "$IMAGE" ]; then
        say "Achtung: $COMPOSE startet das Image \"$existing\", nicht \"$IMAGE\" (SMARTHOME_IMAGE)."
        say "         Zum Wechseln die Zeile \"image:\" in $COMPOSE anpassen und erneut starten."
        IMAGE="$existing"
    fi
else
    offer_sticks
    {
        say "# HomeSphere – geschrieben von install.sh (Vorlage: deploy/compose.yaml)."
        say "services:"
        say "  smarthome:"
        say "    image: $IMAGE"
        say "    container_name: smarthome"
        say "    # Host-Netzwerk: Matter und mDNS brauchen Multicast im LAN."
        say "    network_mode: host"
        say "    # Anderer Port: hier setzen (gilt auch für den Healthcheck des Images), nicht per --listen."
        say "    # environment:"
        say "    #   SMARTHOME_LISTEN: \":8081\""
        say "    #   # Portbereich für Apps im Port-Modus (Standard 8100-8199); Host-Netzwerk: die Ports liegen direkt am Host."
        say "    #   SMARTHOME_APP_PORTS: \"8100-8199\""
        say "    # Nötig für die Wiederherstellung: der Kern endet mit Exit-Code 75 und wird neu gestartet."
        say "    restart: unless-stopped"
        say "    # Beenden: 10 s für HTTP-Anfragen, danach wird ein laufender Marktplatz-Auftrag abgebrochen und aufgeräumt."
        say "    stop_grace_period: 30s"
        say "    # Nur die Rechte, die der Kern zum Anlegen des Datenverzeichnisses und der Launcher"
        say "    # zum Starten der Plugins unter eigenen Benutzern braucht."
        say "    security_opt:"
        say "      - no-new-privileges:true"
        say "    cap_drop:"
        say "      - ALL"
        say "    cap_add:"
        say "      - CHOWN"
        say "      - DAC_READ_SEARCH"
        say "      - FOWNER"
        say "      - KILL"
        say "      - SETGID"
        say "      - SETUID"
        say "    volumes:"
        say "      - ./data:/data"
        say "      - ./update-status:/run/homesphere-update:ro"
        device_lines
        say ""
        say "  # App-Supervisor: der einzige Prozess mit Zugriff auf Docker (Katalog-Apps). Ohne Docker-Apps"
        say "  # den Dienst entfernen; eingebundene Apps laufen auch ohne ihn."
        say "  supervisor:"
        say "    image: $IMAGE"
        say "    container_name: smarthome-supervisor"
        say "    # Das Binary direkt, nicht der entrypoint.sh des Kerns. Läuft als root (docker.sock, chown auf GID 10000)."
        say "    entrypoint: [\"/usr/local/bin/smarthome-supervisor\"]"
        say "    restart: unless-stopped"
        say "    read_only: true"
        say "    # Kein Netzwerk: nur Unix-Sockets; Images lädt dockerd."
        say "    network_mode: none"
        say "    # Der Health-Check des Images prüft den Kern auf :8080 und gilt hier nicht."
        say "    healthcheck:"
        say "      disable: true"
        say "    # Laufende Aufträge dürfen beim Beenden bis zu 2 Minuten fertig werden."
        say "    stop_grace_period: 3m"
        say "    security_opt:"
        say "      - no-new-privileges:true"
        say "    # Nur CHOWN (Socket an eine fremde Gruppe)."
        say "    cap_drop:"
        say "      - ALL"
        say "    cap_add:"
        say "      - CHOWN"
        say "    # Apps aus privaten Marktplatz-Quellen: der Supervisor installiert nur aus Indizes, die mit dem"
        say "    # offiziellen oder einem hier eingetragenen Schlüssel signiert sind (kommagetrennt)."
        say "    # environment:"
        say "    #   SMARTHOME_SUPERVISOR_MARKET_KEYS: \"smarthome-market-v1:<base64>\""
        say "    volumes:"
        say "      - /var/run/docker.sock:/var/run/docker.sock"
        say "      - ./data/supervisor:/run/smarthome-supervisor"
    } >"$COMPOSE"
    WROTE=1
    say "$COMPOSE geschrieben."
fi
for dev in /dev/serial/by-id/*; do
    [ -e "$dev" ] || continue
    if ! safe_stick "$dev"; then
        # The name is not printed: it may hold terminal control characters.
        say "Hinweis: Ein Funk-Stick unter /dev/serial/by-id/ hat Sonderzeichen im Namen und wurde übersprungen; bei Bedarf selbst in $COMPOSE unter devices: eintragen."
        continue
    fi
    if [ "$WROTE" = 1 ] && accepted "$dev"; then
        say "Funk-Stick $dev wird durchgereicht (in $COMPOSE unter devices: eingetragen)."
    elif [ "$WROTE" = 1 ]; then
        say "Hinweis: Funk-Stick gefunden: $dev (in $COMPOSE auskommentiert eingetragen)."
    else
        say "Hinweis: Funk-Stick gefunden: $dev (zum Durchreichen in $COMPOSE unter devices: eintragen)."
    fi
done

# --- 5. start ------------------------------------------------------------------
say "Starte HomeSphere ($IMAGE) …"
SMARTHOME_IMAGE="$IMAGE" docker compose -f "$COMPOSE" up -d

say "Warte auf den Start (höchstens $WAIT_SECONDS s) …"
waited=0
status=""
while [ "$waited" -lt "$WAIT_SECONDS" ]; do
    # The image's health check requests /api/v1/ping.
    status="$(docker inspect --format '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' smarthome 2>/dev/null || true)"
    [ "$status" = "healthy" ] && break
    sleep 2
    waited=$((waited + 2))
done
if [ "$status" != "healthy" ]; then
    docker compose -f "$COMPOSE" logs --tail 50 >&2 || true
    fail "HomeSphere antwortet nicht (Status: ${status:-unbekannt}); Protokoll: docker compose -f $COMPOSE logs"
fi

# primary_ip prints the address of the default route's interface.
primary_ip() {
    ip=""
    if command -v ip >/dev/null 2>&1; then
        ip="$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{for (i = 1; i < NF; i++) if ($i == "src") { print $(i + 1); exit }}')"
    fi
    if [ -z "$ip" ] && command -v hostname >/dev/null 2>&1; then
        ip="$(hostname -I 2>/dev/null | awk '{print $1}')"
    fi
    say "${ip:-<IP-Adresse>}"
}

say ""
say "HomeSphere läuft: http://$(primary_ip):$PORT"
say "Die Einrichtung (erstes Administratorkonto) ist nur über die IP-Adresse, localhost"
say "oder einen .local-Namen möglich, nicht über einen Reverse Proxy mit eigenem Namen."
say "Daten: $DIR/data · Update: homesphere update (lädt das Image von ghcr.io, siehe docs/betrieb.md)"
