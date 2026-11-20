#!/bin/sh
# Runs the Playwright acceptance tests against a fresh container of IMAGE
# (default smarthome:dev, built by make docker) with the test hooks on.
# Playwright runs in its official image inside the container's network
# namespace, so the tests reach the core at 127.0.0.1:8080 (setup is only
# allowed via an IP address or localhost).
set -eu

IMAGE="${IMAGE:-smarthome:dev}"
PLAYWRIGHT_IMAGE="mcr.microsoft.com/playwright:v1.64.1-noble@sha256:2f05f8a734509a7b3f26a912639488ee08f58a7b292d14d62271bcff9038768f"
NAME="smarthome-e2e-$$"
E2E_DIR="$(cd "$(dirname "$0")" && pwd)"

cleanup() {
    status=$?
    if [ "$status" -ne 0 ]; then
        echo "--- container log ($NAME) ---" >&2
        docker logs "$NAME" 2>&1 | tail -n 100 >&2 || true
    fi
    docker rm -f -v "$NAME" >/dev/null 2>&1 || true
    exit "$status"
}
trap cleanup EXIT INT TERM

# Same hardening as deploy/compose.yaml (keep in sync).
docker run -d --name "$NAME" -e SMARTHOME_TEST_HOOKS=1 \
    --security-opt no-new-privileges:true --cap-drop ALL \
    --cap-add CHOWN --cap-add DAC_READ_SEARCH --cap-add FOWNER --cap-add KILL --cap-add SETGID --cap-add SETUID \
    "$IMAGE" >/dev/null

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
    -e CI=1 -e BASE_URL=http://127.0.0.1:8080 -e HOST_IDS="$(id -u):$(id -g)" \
    "$PLAYWRIGHT_IMAGE" \
    sh -c 'npm ci --no-audit --no-fund --loglevel=error && npx playwright test; status=$?
        chown -R "$HOST_IDS" test-results 2>/dev/null || true # results belong to the caller, not root
        exit $status'
