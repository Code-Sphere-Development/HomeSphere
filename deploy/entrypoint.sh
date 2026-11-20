#!/bin/sh
# Entrypoint of the smarthome image.
#
# Runs as root: "smarthome serve" lays out /data itself, forks the plugin
# launcher (which stays root to start every plugin as its own user) and
# then drops the core to the user smarthome (UID/GID 10000). Do not chown
# /data here; the core checks and fixes ownership of its layout itself.
#
# Arguments are passed on to "smarthome serve", e.g. --listen :8081.
set -eu

CORE_ID=10000

# The core user, so that "docker exec -u smarthome …" and file listings
# show a name. Kept if it exists already.
if ! getent group smarthome >/dev/null 2>&1; then
    groupadd --gid "$CORE_ID" smarthome
fi
if ! getent passwd smarthome >/dev/null 2>&1; then
    useradd --uid "$CORE_ID" --gid "$CORE_ID" --no-create-home \
        --home-dir /nonexistent --shell /usr/sbin/nologin smarthome
fi

# tini reaps zombies and forwards signals; it exits with the core's exit
# code (75 after a staged restore: the restart policy starts it again).
exec /usr/bin/tini -- /usr/local/bin/smarthome serve \
    --data-dir /data \
    --plugin-dir /opt/smarthome/plugins \
    "$@"
