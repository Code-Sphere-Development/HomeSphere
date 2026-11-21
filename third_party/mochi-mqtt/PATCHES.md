# Patches to mochi-mqtt

Upstream: github.com/mochi-mqtt/server/v2 v2.7.9 (tag of 2025-03-01, MIT,
see LICENSE.md). Vendored here and wired in with a `replace` directive in
the repository's go.mod. Removed from the copy: tests, `cmd/`, `examples/`,
the auth and debug hooks, the Redis/Badger/Bolt/Pebble storage hooks and the upstream go.mod
requirements they need (the broker uses none of them).

## 1. Data race on `particle.retainPath` (topics.go)

`TopicsIndex.RetainMessage` writes a topic node's `retainPath` string while
holding the root lock and the node's own lock, but `TopicsIndex.Messages` / `scanMessages` (called
when a client SUBSCRIBEs, to deliver retained messages) read it without any
lock. A wildcard SUBSCRIBE racing a retained PUBLISH (or a clear) is a data
race on a string header; a torn read can crash the process.

Patch: `Messages` takes `x.root.Lock()` around the scan (3 lines, marked
`PATCH (smarthome)`). `scanMessages` is not called from anywhere that holds
the root lock.

Drop this patch (and the vendored copy, the `replace` in go.mod) once an
upstream release fixes the race. Check upstream when upgrading.
