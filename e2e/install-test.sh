#!/bin/sh
# Acceptance test "fresh installation" (spec 7.11): runs deploy/install.sh
# in an empty container and checks that the platform answers and still
# needs its setup. IMAGE (default smarthome:dev, built by make docker) is
# the image the installer starts.
#
#   e2e/install-test.sh debian   empty Debian stable with systemd (like a
#                                fresh VM): install.sh first refuses to
#                                install Docker without a terminal, then
#                                installs it with --yes from
#                                https://get.docker.com (needs internet)
#   e2e/install-test.sh dind     docker:dind (Docker preinstalled, works
#                                without downloading Docker)
#   e2e/install-test.sh          both
#
# There is no registry yet: the image reaches the inner Docker through
# "docker load" (dind) or a throwaway registry on localhost (debian). A fake
# stick (a device node, so Docker can pass it through) under
# /dev/serial/by-id/ checks its detection.
set -eu

IMAGE="${IMAGE:-smarthome:dev}"
DIND_IMAGE="docker:29.9.3-dind@sha256:7bf70dcb85c822e3fa6f2d332143e474b99147b9d7b39102b0cfe8b04a7dd61b"
DEBIAN_IMAGE="debian:stable@sha256:3f0347f4b50e7a54a91d1beaf6ce6fa5aec392347da6a9184b5bfe4e1b814538"
REGISTRY_IMAGE="registry:3@sha256:82f6ff4a7f982960c8aa51617fea3aabc485df6e55cce80d22deb1de36f1bc3c"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
STICK=/dev/serial/by-id/usb-E2E_Test_Stick-if00-port0
NAME="smarthome-install-$$"
ERR="$(mktemp)" # stderr of runs expected to fail
VM_IMAGE="smarthome-install-vm:$$"
PUSHED=""

cleanup() {
    status=$?
    if [ "$status" -ne 0 ]; then
        echo "--- inner smarthome log ---" >&2
        docker exec "$NAME" docker logs smarthome 2>&1 | tail -n 60 >&2 || true
    fi
    docker rm -f -v "$NAME-registry" "$NAME" >/dev/null 2>&1 || true
    docker rmi "$VM_IMAGE" ${PUSHED:+"$PUSHED"} >/dev/null 2>&1 || true
    rm -f "$ERR"
    exit "$status"
}
trap cleanup EXIT INT TERM

fail() {
    echo "FAIL: $*" >&2
    exit 1
}

# check_installation verifies a finished installation in container $NAME.
check_installation() {
    state="$(docker exec "$NAME" sh -c 'wget -qO- http://127.0.0.1:8080/api/v1/auth/state 2>/dev/null ||
        curl -fsS http://127.0.0.1:8080/api/v1/auth/state')"
    echo "  /api/v1/auth/state: $state"
    case "$state" in
    *'"setup_required":true'*) ;;
    *) fail "setup_required is not true" ;;
    esac
    compose="$(docker exec "$NAME" cat /opt/smarthome/compose.yaml)"
    case "$compose" in
    *"#   - '$STICK:$STICK'"*) ;;
    *) fail "stick $STICK not listed in compose.yaml: $compose" ;;
    esac
    case "$compose" in
    *"network_mode: host"*"restart: unless-stopped"*"no-new-privileges:true"*"- ALL"*"./data:/data"*) ;;
    *) fail "compose.yaml lacks host network, restart policy or data volume: $compose" ;;
    esac
    docker exec "$NAME" test -d /opt/smarthome/data/core || fail "data directory not laid out"
    [ "$(docker exec "$NAME" docker inspect --format '{{.HostConfig.Privileged}}' smarthome)" = "false" ] ||
        fail "smarthome container is privileged"
    [ "$(docker exec "$NAME" docker inspect --format '{{.HostConfig.CapDrop}}' smarthome)" = "[ALL]" ] ||
        fail "smarthome container keeps the default capabilities"
    docker exec "$NAME" docker logs smarthome 2>&1 | grep -q 'plugin_isolation=true' ||
        fail "plugins do not run isolated"
}

# --- Docker-in-Docker ---------------------------------------------------------
test_dind() {
    echo "=== install.sh in docker:dind ==="
    # --privileged is what Docker-in-Docker needs; it applies to the outer
    # test container only, not to the smarthome container inside.
    docker run -d --privileged --name "$NAME" -e DOCKER_TLS_CERTDIR= "$DIND_IMAGE" >/dev/null
    i=0
    until docker exec "$NAME" docker info >/dev/null 2>&1; do
        i=$((i + 1))
        [ "$i" -le 60 ] || fail "inner Docker did not start"
        sleep 1
    done
    docker save "$IMAGE" | docker exec -i "$NAME" docker load >/dev/null
    docker cp "$ROOT/deploy/install.sh" "$NAME:/root/install.sh"
    docker exec "$NAME" sh -c "mkdir -p /dev/serial/by-id && mknod $STICK c 1 3"

    # Without SMARTHOME_IMAGE (no image is published yet) it stops before
    # writing anything.
    if docker exec "$NAME" sh /root/install.sh --yes >/dev/null 2>"$ERR"; then
        fail "install.sh ran without SMARTHOME_IMAGE"
    fi
    grep -q 'SMARTHOME_IMAGE setzen' "$ERR" || fail "no hint about SMARTHOME_IMAGE: $(cat "$ERR")"
    docker exec "$NAME" test ! -e /opt/smarthome || fail "install.sh wrote files without an image"

    docker exec -e SMARTHOME_IMAGE="$IMAGE" "$NAME" sh /root/install.sh --yes
    check_installation

    # Run again with another image: compose.yaml is kept, and it says so.
    out="$(docker exec -e SMARTHOME_IMAGE=example.invalid/smarthome:other "$NAME" sh /root/install.sh --yes 2>&1)" ||
        fail "second run failed: $out"
    case "$out" in
    *"Achtung"*"\"$IMAGE\""*"example.invalid/smarthome:other"*) ;;
    *) fail "second run with another image did not warn: $out" ;;
    esac
    case "$out" in
    *"auskommentiert eingetragen"*) fail "second run claims to have written the stick: $out" ;;
    esac

    # With a terminal the stick is offered: "j" passes it through as an
    # active devices: entry, "n" keeps it commented out. SMARTHOME_TTY
    # stands in for /dev/tty (the scripted answer).
    for answer in j n; do
        docker exec "$NAME" docker rm -f smarthome >/dev/null
        docker exec "$NAME" sh -c "rm -rf /opt/smarthome-tty && echo $answer >/root/answer"
        out="$(docker exec -e SMARTHOME_IMAGE="$IMAGE" -e SMARTHOME_DIR=/opt/smarthome-tty -e SMARTHOME_TTY=/root/answer \
            "$NAME" sh /root/install.sh 2>&1)" || fail "interactive run ($answer) failed: $out"
        case "$out" in
        *"Zigbee-Stick $STICK durchreichen? [J/n]"*) ;;
        *) fail "stick not offered interactively: $out" ;;
        esac
        compose="$(docker exec "$NAME" cat /opt/smarthome-tty/compose.yaml)"
        if [ "$answer" = j ]; then
            case "$compose" in
            *"
    devices:
      - '$STICK:$STICK'"*) ;;
            *) fail "accepted stick is not an active devices: entry: $compose" ;;
            esac
        else
            case "$compose" in
            *"
    devices:"*) fail "declined stick became active: $compose" ;;
            *"#   - '$STICK:$STICK'"*) ;;
            *) fail "declined stick is not listed commented out: $compose" ;;
            esac
        fi
    done
    docker rm -f -v "$NAME" >/dev/null
    echo "PASS: fresh installation with install.sh (docker:dind)"
}

# --- empty Debian with systemd -------------------------------------------------
test_debian() {
    echo "=== install.sh on an empty Debian (stable) ==="
    # Debian as on a fresh VM: systemd as init, curl for the one-liner.
    docker build -q -t "$VM_IMAGE" - >/dev/null <<EOF
FROM $DEBIAN_IMAGE
RUN apt-get update && apt-get install -y --no-install-recommends systemd systemd-sysv dbus curl ca-certificates iproute2 && rm -rf /var/lib/apt/lists/*
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
EOF
    # /var/lib/docker and /var/lib/containerd on volumes: overlayfs cannot
    # stack on the container's own overlay root.
    # The registry's port on the host's loopback: the first free one from a
    # per-run start. (A port chosen by Docker, -p 127.0.0.1::5000, does not
    # work: Docker Desktop's daemon then cannot push to it.)
    REGISTRY_PORT=$((20000 + $$ % 10000))
    tries=0
    until docker run -d --privileged --cgroupns=host --name "$NAME" \
        -v /sys/fs/cgroup:/sys/fs/cgroup:rw --tmpfs /run --tmpfs /run/lock \
        -v /var/lib/docker -v /var/lib/containerd \
        -p "127.0.0.1:$REGISTRY_PORT:5000" "$VM_IMAGE" >/dev/null 2>&1; do
        docker rm -f -v "$NAME" >/dev/null 2>&1 || true
        tries=$((tries + 1))
        [ "$tries" -le 20 ] || fail "no free port for the test registry"
        REGISTRY_PORT=$((REGISTRY_PORT + 1))
    done
    # A registry in the VM's network namespace: localhost:5000 inside (no TLS
    # needed for localhost), pushed to through the published port.
    docker run -d --name "$NAME-registry" --network "container:$NAME" "$REGISTRY_IMAGE" >/dev/null
    i=0
    until docker exec "$NAME" systemctl is-system-running 2>/dev/null | grep -Eq 'running|degraded'; do
        i=$((i + 1))
        [ "$i" -le 60 ] || fail "systemd did not start"
        sleep 1
    done
    PUSHED="localhost:$REGISTRY_PORT/smarthome:e2e-$$"
    docker tag "$IMAGE" "$PUSHED"
    i=0
    until docker push -q "$PUSHED" >/dev/null 2>&1; do
        i=$((i + 1))
        [ "$i" -le 15 ] || fail "push to the test registry failed"
        sleep 1
    done
    docker cp "$ROOT/deploy/install.sh" "$NAME:/root/install.sh"
    docker exec "$NAME" sh -c "mkdir -p /dev/serial/by-id && mknod $STICK c 1 3"

    # Without a terminal and without --yes it must not install anything,
    # and say how to go on (Debian's sh is dash).
    if docker exec -e SMARTHOME_IMAGE="localhost:5000/smarthome:e2e-$$" "$NAME" sh /root/install.sh </dev/null >/dev/null 2>"$ERR"; then
        fail "install.sh installed Docker without asking"
    fi
    grep -q -- '--yes' "$ERR" || fail "no hint about --yes on stderr: $(cat "$ERR")"
    docker exec "$NAME" sh -c '! command -v docker' >/dev/null || fail "Docker installed without consent"

    log="$(mktemp)"
    if ! docker exec -e SMARTHOME_IMAGE="localhost:5000/smarthome:e2e-$$" "$NAME" sh /root/install.sh --yes >"$log" 2>&1; then
        cat "$log" >&2
        rm -f "$log"
        fail "install.sh --yes failed"
    fi
    grep -v -E 'Download|Extract|Pull|Waiting|Verif' "$log" || true # without the pull progress
    rm -f "$log"
    docker exec "$NAME" systemctl is-active --quiet docker || fail "Docker service not running"
    check_installation
    docker rm -f -v "$NAME-registry" "$NAME" >/dev/null
    echo "PASS: fresh installation with install.sh (Debian stable, Docker installed by install.sh)"
}

case "${1:-all}" in
dind) test_dind ;;
debian) test_debian ;;
all)
    test_dind
    test_debian
    ;;
*) fail "unknown mode $1 (debian, dind or nothing for both)" ;;
esac
