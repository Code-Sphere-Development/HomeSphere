# @smarthome/plugin-sdk

TypeScript SDK for smarthome plugins (Node >= 20, ESM). It speaks the same
protocol (`proto/plugin/v1/plugin.proto`) with the same semantics as the Go
SDK in `sdk/go/pluginsdk`; see its package documentation for the state keys,
actions and limits.

```ts
import { run, TypeSwitch, type Handler } from "@smarthome/plugin-sdk";

const handler: Handler = {
  async start(ctx, client, config) {
    await client.upsertDevice({
      externalId: "d1",
      name: "Lamp",
      capabilities: [{ externalId: "d1/power", key: "power", name: "Power", type: TypeSwitch, confirmsState: true }],
    });
    await client.state("d1/power", "available", { on: false });
  },
  async command(ctx, extCapId, name, args) {
    // throw new PluginError("busy", "…") or ErrUnavailable to give the core an error code
  },
  async action(ctx, action, payload) {
    return { ok: true }; // JSON-serializable, or undefined for no payload
  },
  async configChanged(ctx, config) {},
};

run("my-plugin", handler);
```

- `run(id, handler)` dials `SMARTHOME_PLUGIN_SOCKET`, sends Hello, calls
  `start` with the parsed configuration and sends Ready after `start`
  resolved, unless `start` called `client.ready()` itself. It exits the
  process with status 0 on Shutdown, SIGTERM or SIGINT and with status 1 if
  the session fails (including a rejecting `start`).
- `command`, `action` and the optional `snapshot` and `stream` run concurrently; the core
  waits 10 seconds. Errors map to `error_code`: `PluginError.code`, otherwise
  `plugin_error`. Other codes set by the SDK: `invalid_args`,
  `invalid_payload`, `invalid_result`, `snapshot_too_large` (> 4 MiB) and
  `unsupported` (no `snapshot` or `stream` method). `stream` returns
  `{ url, kind, expiresAt? }` (kind `rtsp`, `hls`, `mjpeg` or `webrtc-whep`;
  `rtsp://` for rtsp, `http(s)://` otherwise); the core keeps the URL to itself.
- `ctx.signal` aborts on Shutdown or SIGTERM/SIGINT.
- `client.mqtt` is `{ url, username, password }` only for plugins that
  declare `needs: [mqtt]`; `client.locale` is the system language and
  `client.dataDir` the private data directory.
- Messages are limited to 8 MiB.
- Naming: `Device`/`Capability`/`Identifier` use camelCase field names
  (`externalId`, `suggestedArea`, `displayHint`, `confirmsState`, ...).
  Type, event and reason constants have the Go SDK's names and values
  (`TypeEvent = "event"`, `EventPress = "press"`, `ReasonBridgeOffline = ...`).

## Development

- `make sdk-ts` builds, `make sdk-ts-test` runs the tests (Vitest). The
  integration tests build `cmd/sdk-testcore` (a minimal core serving one
  session; messages as protojson lines on stdin/stdout) with Go.
- `src/gen` holds the generated stubs (ts-proto, grpc-js) and is committed;
  regenerate with `make proto-ts` after changing the proto.
