import * as grpc from "@grpc/grpc-js";
import { Client } from "./client.js";
import { CoreClient, type ActionRequest, type Command, type CoreMessage, type PluginMessage, type SnapshotRequest, type SnapshotResult, type StreamRequest, type StreamResult } from "./gen/plugin/v1/plugin.js";
import {
  EnvSocket,
  MaxMessageSize,
  MaxSnapshotSize,
  PluginError,
  ProtocolVersion,
  errorCode,
  type Context,
  type Handler,
} from "./types.js";

/**
 * Connects to the core at SMARTHOME_PLUGIN_SOCKET and serves the handler
 * until the core sends Shutdown or the process receives SIGTERM or SIGINT,
 * then exits the process (status 0). Status 1 if the session fails.
 */
export function run(id: string, handler: Handler): void {
  const ac = new AbortController();
  const onSignal = () => ac.abort();
  process.once("SIGTERM", onSignal);
  process.once("SIGINT", onSignal);
  runSession(id, process.env[EnvSocket] ?? "", handler, ac.signal).then(
    () => process.exit(0),
    (err: unknown) => {
      console.error(`plugin ${id} stopped: ${err instanceof Error ? err.message : String(err)}`);
      process.exit(1);
    },
  );
}

/** Calls f; a throw or rejection becomes a rejection. */
function safeCall<T>(f: () => Promise<T> | T): Promise<T> {
  return Promise.resolve().then(f);
}

function parseJSON(s: string): unknown {
  return s === "" ? undefined : JSON.parse(s);
}

/**
 * One session against the core socket; resolves on a clean end (Shutdown,
 * abort, stream end) and rejects when the session fails. Exported for tests;
 * plugins use run().
 */
export function runSession(id: string, socket: string, h: Handler, signal: AbortSignal): Promise<void> {
  if (socket === "") {
    return Promise.reject(new Error(`pluginsdk: ${EnvSocket} not set`));
  }
  return new Promise<void>((resolve, reject) => {
    const conn = new CoreClient(`unix:${socket}`, grpc.credentials.createInsecure(), {
      "grpc.max_receive_message_length": MaxMessageSize,
      "grpc.max_send_message_length": MaxMessageSize,
    });
    const stream = conn.session();
    const ac = new AbortController();
    const ctx: Context = { signal: ac.signal };
    let finished = false;
    const finish = (err?: Error) => {
      if (finished) return;
      finished = true;
      signal.removeEventListener("abort", onAbort);
      ac.abort();
      stream.end();
      conn.close();
      if (err) reject(err);
      else resolve();
    };
    const onAbort = () => finish();
    if (signal.aborted) {
      finish();
      return;
    }
    signal.addEventListener("abort", onAbort);

    const send = (m: PluginMessage) =>
      new Promise<void>((res, rej) => {
        if (finished) {
          rej(new Error("pluginsdk: session closed"));
          return;
        }
        stream.write(m, (err?: Error | null) => (err ? rej(err) : res()));
      });

    let client: Client | undefined;
    stream.on("error", (err: Error) => {
      // Our own cancellation or a closing core is no failure.
      finish(finished || ac.signal.aborted ? undefined : err);
    });
    stream.on("end", () => finish());
    stream.on("data", (m: CoreMessage) => {
      if (client === undefined) {
        if (!m.welcome) {
          finish(new Error("pluginsdk: expected welcome"));
          return;
        }
        const w = m.welcome;
        const c = new Client(send, w.locale, w.mqtt ? { url: w.mqtt.url, username: w.mqtt.username, password: w.mqtt.password } : undefined);
        client = c;
        safeCall(async () => {
          await h.start(ctx, c, w.configJson === "" ? {} : JSON.parse(w.configJson));
          if (!c.wasReady) await c.ready();
        }).catch((err: unknown) => {
          if (ac.signal.aborted) return;
          c.log("error", `start failed: ${errorCode(err).message}`);
          // Give the log line a chance to leave before the stream closes.
          setImmediate(() => finish(new Error(`pluginsdk: start: ${errorCode(err).message}`)));
        });
        return;
      }
      const c = client;
      if (m.command) void command(ctx, h, send, m.command);
      else if (m.actionRequest) void action(ctx, h, c, send, m.actionRequest);
      else if (m.snapshotRequest) void snapshot(ctx, h, c, send, m.snapshotRequest);
      else if (m.streamRequest) void streamSource(ctx, h, c, send, m.streamRequest);
      else if (m.configChanged) {
        const cfg = m.configChanged.configJson;
        safeCall(() => h.configChanged(ctx, cfg === "" ? {} : JSON.parse(cfg))).catch((err: unknown) =>
          c.log("error", `config change failed: ${errorCode(err).message}`),
        );
      } else if (m.shutdown) {
        finish();
      }
    });

    send({ hello: { protocolVersion: ProtocolVersion, pluginId: id } }).catch((err: Error) => finish(err));
  });
}

type Send = (m: PluginMessage) => Promise<void>;

async function command(ctx: Context, h: Handler, send: Send, m: Command): Promise<void> {
  const res = { requestId: m.requestId, ok: true, errorCode: "", message: "" };
  try {
    let args: Record<string, unknown> = {};
    if (m.argsJson !== "") {
      let parsed: unknown;
      try {
        parsed = JSON.parse(m.argsJson);
      } catch {
        parsed = null;
      }
      if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
        throw new PluginError("invalid_args", "arguments are not a JSON object");
      }
      args = parsed as Record<string, unknown>;
    }
    await safeCall(() => h.command(ctx, m.externalCapabilityId, m.name, args));
  } catch (err) {
    const e = errorCode(err);
    res.ok = false;
    res.errorCode = e.code;
    res.message = e.message;
  }
  await send({ commandResult: res }).catch(() => {});
}

async function action(ctx: Context, h: Handler, c: Client, send: Send, m: ActionRequest): Promise<void> {
  const res = { requestId: m.requestId, ok: true, payloadJson: "", errorCode: "" };
  let failure: unknown;
  try {
    let payload: unknown;
    try {
      payload = parseJSON(m.payloadJson);
    } catch {
      throw new PluginError("invalid_payload", "action payload is not JSON");
    }
    const out = await safeCall(() => h.action(ctx, m.action, payload));
    if (out !== undefined) {
      try {
        res.payloadJson = JSON.stringify(out) ?? "";
      } catch {
        throw new PluginError("invalid_result", "action result is not JSON");
      }
    }
  } catch (err) {
    failure = err;
    res.ok = false;
    res.payloadJson = "";
    res.errorCode = errorCode(err).code;
  }
  await send({ actionResult: res }).catch(() => {});
  if (failure !== undefined) c.log("warn", `action ${m.action} failed: ${errorCode(failure).message}`);
}

async function snapshot(ctx: Context, h: Handler, c: Client, send: Send, m: SnapshotRequest): Promise<void> {
  const res: SnapshotResult = { requestId: m.requestId, image: Buffer.alloc(0), contentType: "", errorCode: "" };
  let failure: unknown;
  try {
    if (!h.snapshot) throw new PluginError("unsupported", "plugin has no snapshots");
    const snap = h.snapshot.bind(h);
    const out = await safeCall(() => snap(ctx, m.externalCapabilityId));
    if (out.image.length > MaxSnapshotSize) {
      throw new PluginError("snapshot_too_large", `snapshot has ${out.image.length} bytes, at most ${MaxSnapshotSize} allowed`);
    }
    res.image = Buffer.from(out.image);
    res.contentType = out.contentType;
  } catch (err) {
    failure = err;
    res.errorCode = errorCode(err).code;
  }
  await send({ snapshotResult: res }).catch(() => {});
  if (failure !== undefined) {
    c.log("warn", `snapshot of ${m.externalCapabilityId} failed: ${errorCode(failure).message}`);
  }
}

async function streamSource(ctx: Context, h: Handler, c: Client, send: Send, m: StreamRequest): Promise<void> {
  const res: StreamResult = { requestId: m.requestId, url: "", kind: "", expiresAt: undefined, errorCode: "" };
  let failure: unknown;
  try {
    if (!h.stream) throw new PluginError("unsupported", "plugin has no live video");
    const str = h.stream.bind(h);
    const out = await safeCall(() => str(ctx, m.externalCapabilityId));
    res.url = out.url;
    res.kind = out.kind;
    res.expiresAt = out.expiresAt;
  } catch (err) {
    failure = err;
    res.errorCode = errorCode(err).code;
  }
  await send({ streamResult: res }).catch(() => {});
  if (failure !== undefined) {
    c.log("warn", `stream of ${m.externalCapabilityId} failed: ${errorCode(failure).message}`);
  }
}
