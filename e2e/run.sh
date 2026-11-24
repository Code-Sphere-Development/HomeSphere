#!/bin/sh
# Runs the Playwright acceptance tests against a fresh container of IMAGE
# (default smarthome:dev, built by make docker) with the test hooks on.
# The simulator plugin is not built in: it is built here from its own
# repository against the SDK in sdk/go of this checkout, and added to IMAGE
# in a derived image (e2e/Dockerfile.simulator, removed afterwards). Source:
# SIMULATOR_SRC if set, else the checkout ../HSP-Simulator next to this one
# if it exists (both used as they are), else a fresh clone of SIMULATOR_URL
# at SIMULATOR_REF (default main) in the work directory, removed afterwards.
# SIMULATOR_REF applies only to that clone.
# Zigbee and hardware cases need two things the image does not carry, both
# made here: cmd/fake-z2m (a Zigbee2MQTT stand-in, built for Linux with the
# Docker server's architecture and started by the tests inside the
# Playwright container, which talks to the core's embedded MQTT broker on
# 127.0.0.1:1883) and a fake Zigbee stick (a by-id link below /dev and a
# sysfs tree with USB IDs 10c4:ea60), mounted read-only into the core
# container and found through SMARTHOME_HARDWARE_SERIAL_DIR/_SYSFS.
# cmd/fake-app (an upstream web app on 127.0.0.1:18200 for apps.spec.ts) is
# started in the Playwright container the same way, and so is
# cmd/fake-market (a marketplace source on 127.0.0.1:18300 serving
# /tmp/market for market.spec.ts, which builds and signs the source there
# with the smarthome binary built here and packs cmd/fake-market-plugin as
# the plugin for MARKET_PLATFORM), and cmd/fake-caldav (a CalDAV/ICS server on
# 127.0.0.1:18400 for calendar.spec.ts).
# Playwright runs in its official image inside the container's network
# namespace, so the tests reach the core at 127.0.0.1:8080 (setup is only
# allowed via an IP address or localhost).
set -eu

IMAGE="${IMAGE:-smarthome:dev}"
PLAYWRIGHT_IMAGE="mcr.microsoft.com/playwright:v1.64.1-noble@sha256:2f05f8a734509a7b3f26a912639488ee08f58a7b292d14d62271bcff9038768f"
NAME="smarthome-e2e-$$"
E2E_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_DIR="$(dirname "$E2E_DIR")"
# Below the repository (not /tmp): Docker Desktop shares it with the VM.
WORK="$E2E_DIR/.work.$$"
SIMULATOR_SRC="${SIMULATOR_SRC:-}"
SIMULATOR_REF="${SIMULATOR_REF:-main}"
SIMULATOR_URL="${SIMULATOR_URL:-git@github.com:Code-Sphere-Development/HSP-Simulator.git}"
E2E_IMAGE="smarthome-e2e:$$"

cleanup() {
    status=$?
    if [ "$status" -ne 0 ]; then
        echo "--- container log ($NAME) ---" >&2
        docker logs "$NAME" 2>&1 | tail -n 100 >&2 || true
    fi
    docker rm -f -v "$NAME" >/dev/null 2>&1 || true
    docker rmi -f "$E2E_IMAGE" >/dev/null 2>&1 || true
    rm -rf "$WORK"
    exit "$status"
}
trap cleanup EXIT INT TERM

mkdir -p "$WORK/bin"
GOARCH="$(docker version --format '{{.Server.Arch}}')"

# The simulator from its repository, built against this checkout's SDK: the
# repository's go.mod requires the SDK at a placeholder version, which the
# workspace replaces (a plain use is not enough).
if [ -z "$SIMULATOR_SRC" ]; then
    if [ -d "$REPO_DIR/../HSP-Simulator" ]; then
        SIMULATOR_SRC="$REPO_DIR/../HSP-Simulator"
    else
        SIMULATOR_SRC="$WORK/simulator-src"
        echo "cloning the simulator ($SIMULATOR_URL, $SIMULATOR_REF) into $SIMULATOR_SRC …"
        if ! git clone --depth 1 --branch "$SIMULATOR_REF" "$SIMULATOR_URL" "$SIMULATOR_SRC"; then
            echo "no simulator source: set SIMULATOR_SRC to an HSP-Simulator checkout, or SIMULATOR_URL and SIMULATOR_REF (a branch or tag) for the clone (SIMULATOR_URL=$SIMULATOR_URL, SIMULATOR_REF=$SIMULATOR_REF)" >&2
            exit 1
        fi
    fi
fi
if [ ! -f "$SIMULATOR_SRC/plugin/plugin.yaml" ] || [ ! -f "$SIMULATOR_SRC/go.mod" ]; then
    echo "SIMULATOR_SRC=$SIMULATOR_SRC is no simulator checkout (plugin/plugin.yaml or go.mod missing): set SIMULATOR_SRC to an HSP-Simulator checkout" >&2
    exit 1
fi
SIM="$(cd "$SIMULATOR_SRC" && pwd)"
cat >"$WORK/go.work" <<EOF
go 1.27

use "$SIM"
use "$REPO_DIR/sdk/go"

replace github.com/Code-Sphere-Development/HomeSphere/sdk/go v0.0.0-00010101000000-000000000000 => "$REPO_DIR/sdk/go"
EOF
# The image build context holds only the plugin (not a clone below $WORK).
CTX="$WORK/image"
mkdir -p "$CTX/simulator"
(cd "$SIM" && GOWORK="$WORK/go.work" CGO_ENABLED=0 GOOS=linux GOARCH="$GOARCH" go build -trimpath -o "$CTX/simulator/plugin-simulator" .)
for f in plugin.yaml schema.json i18n ui; do
    cp -R "$SIM/plugin/$f" "$CTX/simulator/"
done
docker build -q -f "$E2E_DIR/Dockerfile.simulator" --build-arg IMAGE="$IMAGE" -t "$E2E_IMAGE" "$CTX" >/dev/null

(cd "$REPO_DIR" && CGO_ENABLED=0 GOOS=linux GOARCH="$GOARCH" go build -trimpath -o "$WORK/bin/fake-z2m" ./cmd/fake-z2m)
(cd "$REPO_DIR" && CGO_ENABLED=0 GOOS=linux GOARCH="$GOARCH" go build -trimpath -o "$WORK/bin/fake-app" ./cmd/fake-app)
for cmd in fake-market fake-market-plugin fake-caldav smarthome; do
    (cd "$REPO_DIR" && CGO_ENABLED=0 GOOS=linux GOARCH="$GOARCH" go build -trimpath -o "$WORK/bin/$cmd" "./cmd/$cmd")
done

# The fake stick: usb-Sonoff…-port0 -> ../../ttyUSB0 (readlink only), and
# class/tty/ttyUSB0/device -> the USB device directory with the IDs.
STICK_LINK="usb-Sonoff_Zigbee_3.0_USB_Dongle_Plus-if00-port0"
mkdir -p "$WORK/serial/by-id" "$WORK/sys/class/tty/ttyUSB0" "$WORK/sys/devices/usb1/1-1/1-1:1.0"
ln -s ../../ttyUSB0 "$WORK/serial/by-id/$STICK_LINK"
ln -s ../../../devices/usb1/1-1/1-1:1.0 "$WORK/sys/class/tty/ttyUSB0/device"
printf '10c4\n' >"$WORK/sys/devices/usb1/1-1/idVendor"
printf 'ea60\n' >"$WORK/sys/devices/usb1/1-1/idProduct"
printf 'Sonoff Zigbee 3.0 USB Dongle Plus\n' >"$WORK/sys/devices/usb1/1-1/product"
chmod -R a+rX "$WORK"

# Same hardening as deploy/compose.yaml (keep in sync).
docker run -d --name "$NAME" -e SMARTHOME_TEST_HOOKS=1 \
    -e SMARTHOME_HARDWARE_SERIAL_DIR=/dev/serial-e2e/by-id -e SMARTHOME_HARDWARE_SYSFS=/e2e-sys \
    -v "$WORK/serial:/dev/serial-e2e:ro" -v "$WORK/sys:/e2e-sys:ro" \
    --stop-timeout 30 --security-opt no-new-privileges:true --cap-drop ALL \
    --cap-add CHOWN --cap-add DAC_READ_SEARCH --cap-add FOWNER --cap-add KILL --cap-add SETGID --cap-add SETUID \
    "$E2E_IMAGE" >/dev/null

echo "waiting for $NAME to become healthy …"
i=0
until [ "$(docker inspect --format '{{.State.Health.Status}}' "$NAME")" = "healthy" ]; do
    i=$((i + 1))
    if [ "$i" -gt 90 ]; then
        echo "container did not become healthy" >&2
        exit 1
    fi
    sleep 1
done

docker run --rm --network "container:$NAME" \
    -v "$E2E_DIR:/e2e" -v smarthome-e2e-node-modules:/e2e/node_modules -w /e2e \
    -v "$WORK/bin:/fake:ro" -v "$REPO_DIR/cmd/plugin-zigbee/testdata:/fixtures:ro" \
    -e FAKE_Z2M_BIN=/fake/fake-z2m -e FAKE_Z2M_FIXTURES=/fixtures \
    -e SMARTHOME_BIN=/fake/smarthome -e MARKET_PLUGIN_BIN=/fake/fake-market-plugin -e MARKET_DIR=/tmp/market \
    -e MARKET_URL=http://127.0.0.1:18300 -e MARKET_PLATFORM="linux/$GOARCH" \
    -e PW_ARGS="${PW_ARGS:-}" -e CI=1 -e BASE_URL=http://127.0.0.1:8080 -e HOST_IDS="$(id -u):$(id -g)" \
    "$PLAYWRIGHT_IMAGE" \
    sh -c '/fake/fake-app & /fake/fake-caldav 127.0.0.1:18400 & mkdir -p /tmp/market && /fake/fake-market -dir /tmp/market -listen 127.0.0.1:18300 & npm ci --no-audit --no-fund --loglevel=error && npx playwright test $PW_ARGS; status=$?
        chown -R "$HOST_IDS" test-results 2>/dev/null || true # results belong to the caller, not root
        exit $status'
