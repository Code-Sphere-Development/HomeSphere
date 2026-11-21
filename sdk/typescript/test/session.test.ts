import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { ErrUnavailable, EventPress, PluginError, ReasonBridgeOffline, TypeEvent, TypeSwitch, type Client, type Handler } from "../src/index.js";
import { runSession } from "../src/run.js";
import { TestCore } from "./testcore.js";

let core: TestCore;
let ac: AbortController;
let done: Promise<void>;

beforeEach(async () => {
  core = new TestCore();
  ac = new AbortController();
  await core.ready();
});

afterEach(async () => {
  ac.abort();
  await done?.catch(() => {});
  core.stop();
});

/** Runs a session of h and answers Hello with Welcome; returns the Client from start. */
async function connect(h: Partial<Handler>, welcome: Record<string, unknown> = { configJson: '{"a":1}', locale: "de" }) {
  let client!: Client;
  const handler: Handler = {
    async start(_ctx, c, config) {
      client = c;
      await h.start?.(_ctx, c, config);
    },
    command: h.command ?? (async () => {}),
    action: h.action ?? (async () => undefined),
    snapshot: h.snapshot,
    stream: h.stream,
    configChanged: h.configChanged ?? (async () => {}),
  };
  done = runSession("sim", core.socket, handler, ac.signal);
  const hello = await core.next();
  expect(hello).toEqual({ hello: { protocolVersion: 1, pluginId: "sim" } });
  core.send({ welcome });
  return () => client;
}

describe("session", () => {
  it("hello and ready", async () => {
    let started = false;
    let seenConfig: unknown;
    const client = await connect({
      async start(_ctx, _c, config) {
        seenConfig = config;
        await new Promise((r) => setTimeout(r, 50));
        started = true;
      },
    });
    // Ready only arrives once start resolved.
    expect(await core.next()).toEqual({ ready: {} });
    expect(started).toBe(true);
    expect(seenConfig).toEqual({ a: 1 });
    expect(client().locale).toBe("de");
    expect(client().mqtt).toBeUndefined();
  });

  it("start calling ready itself sends no second Ready", async () => {
    const client = await connect({ start: async (_ctx, c) => c.ready() });
    expect(await core.next()).toEqual({ ready: {} });
    await client().state("c1", "available", { on: true });
    expect((await core.next()).stateUpdate).toBeDefined(); // not a second ready
  });

  it("mqtt access from welcome", async () => {
    const client = await connect({}, { configJson: "{}", mqtt: { url: "mqtt://127.0.0.1:1883", username: "u", password: "p" } });
    await core.next();
    expect(client().mqtt).toEqual({ url: "mqtt://127.0.0.1:1883", username: "u", password: "p" });
  });

  it("upsert and state", async () => {
    const client = await connect({});
    await core.next(); // ready
    await client().upsertDevice({
      externalId: "d1",
      name: "Lampe",
      manufacturer: "ACME",
      identifiers: [{ kind: "mac", value: "00:11:22:33:44:55" }],
      capabilities: [
        { externalId: "c1", key: "power", name: "Strom", type: TypeSwitch, confirmsState: true, attributes: { x: 1 } },
        { externalId: "c2", key: "button", name: "Taste", type: TypeEvent },
      ],
    });
    const d = (await core.next()).upsertDevice.device;
    expect(d).toMatchObject({ externalId: "d1", name: "Lampe", manufacturer: "ACME", identifiers: [{ kind: "mac", value: "00:11:22:33:44:55" }] });
    expect(d.capabilities[0]).toMatchObject({ externalId: "c1", key: "power", type: "switch", confirmsState: true, attributesJson: '{"x":1}' });
    expect(d.capabilities[1].attributesJson).toBeUndefined(); // empty string is omitted by protojson

    await client().state("c1", "available", { on: true });
    const su = (await core.next()).stateUpdate;
    expect(su).toMatchObject({ externalCapabilityId: "c1", availability: "AVAILABILITY_AVAILABLE", reportedJson: '{"on":true}' });
    expect(su.at).toBeTypeOf("string");

    await client().state("c2", "available", { event: EventPress, seq: 1 });
    expect((await core.next()).stateUpdate.reportedJson).toBe('{"event":"press","seq":1}');

    await client().stateWithReason("c1", "unavailable", ReasonBridgeOffline);
    const un = (await core.next()).stateUpdate;
    expect(un).toMatchObject({ availability: "AVAILABILITY_UNAVAILABLE", availabilityReason: "bridge_offline" });
    expect(un.reportedJson).toBeUndefined();

    await client().removeDevice("d1");
    expect((await core.next()).removeDevice.externalDeviceId).toBe("d1");
    client().log("warn", "hello");
    expect((await core.next()).log).toEqual({ level: "warn", message: "hello" });
    await expect(client().state("c1", "bogus" as never)).rejects.toThrow(/invalid availability/);
  });

  it("command error code", async () => {
    await connect({
      async command(_ctx, _cap, name, args) {
        if (name === "busy") throw new PluginError("busy", `x ${String(args.why)}`);
        if (name === "gone") throw ErrUnavailable;
        if (name === "plain") throw new Error("plain error");
      },
    });
    await core.next(); // ready
    const cmd = async (id: string, name: string, argsJson = "") => {
      core.send({ command: { requestId: id, externalCapabilityId: "c1", name, argsJson } });
      return (await core.next()).commandResult;
    };
    expect(await cmd("r1", "turn_on")).toEqual({ requestId: "r1", ok: true });
    expect(await cmd("r2", "busy", '{"why":"y"}')).toEqual({ requestId: "r2", errorCode: "busy", message: "x y" });
    expect(await cmd("r3", "gone")).toMatchObject({ requestId: "r3", errorCode: "unavailable" });
    expect(await cmd("r4", "plain")).toEqual({ requestId: "r4", errorCode: "plugin_error", message: "plain error" });
    expect(await cmd("r5", "turn_on", "[1]")).toMatchObject({ errorCode: "invalid_args" });
  });

  it("action payload roundtrip", async () => {
    await connect({
      async action(_ctx, action, payload) {
        if (action === "nothing") return undefined;
        if (action === "fail") throw new PluginError("nope", "no");
        return { action, got: payload };
      },
    });
    await core.next();
    core.send({ actionRequest: { requestId: "a1", action: "go", payloadJson: '{"n":[1,2],"s":"ä"}' } });
    const r = (await core.next()).actionResult;
    expect(r.requestId).toBe("a1");
    expect(r.ok).toBe(true);
    expect(JSON.parse(r.payloadJson)).toEqual({ action: "go", got: { n: [1, 2], s: "ä" } });

    core.send({ actionRequest: { requestId: "a2", action: "nothing" } });
    expect(await core.next()).toEqual({ actionResult: { requestId: "a2", ok: true } });

    core.send({ actionRequest: { requestId: "a3", action: "fail" } });
    expect((await core.next()).actionResult).toEqual({ requestId: "a3", errorCode: "nope" });
    expect((await core.next()).log.level).toBe("warn");
  });

  it("snapshot", async () => {
    let size = 3;
    await connect({
      async snapshot() {
        return { image: new Uint8Array(size).fill(7), contentType: "image/jpeg" };
      },
    });
    await core.next();
    core.send({ snapshotRequest: { requestId: "s1", externalCapabilityId: "c1" } });
    const r = (await core.next()).snapshotResult;
    expect(r).toEqual({ requestId: "s1", image: Buffer.from([7, 7, 7]).toString("base64"), contentType: "image/jpeg" });
    size = 4 * 1024 * 1024 + 1;
    core.send({ snapshotRequest: { requestId: "s2" } });
    expect((await core.next()).snapshotResult).toEqual({ requestId: "s2", errorCode: "snapshot_too_large" });
  });

  it("stream", async () => {
    const expiresAt = new Date("2026-11-21T12:00:00Z");
    let withExpiry = true;
    await connect({
      async stream(_ctx, extCapId) {
        if (extCapId === "none") throw new PluginError("no_stream", "no stream");
        return { url: `rtsp://cam/${extCapId}`, kind: "rtsp", expiresAt: withExpiry ? expiresAt : undefined };
      },
    });
    await core.next();
    core.send({ streamRequest: { requestId: "v1", externalCapabilityId: "c1" } });
    expect((await core.next()).streamResult).toEqual({
      requestId: "v1",
      url: "rtsp://cam/c1",
      kind: "rtsp",
      expiresAt: "2026-11-21T12:00:00Z",
    });
    core.send({ streamRequest: { requestId: "v2", externalCapabilityId: "none" } });
    expect((await core.next()).streamResult).toEqual({ requestId: "v2", errorCode: "no_stream" });
    expect((await core.next()).log.level).toBe("warn");
    withExpiry = false;
    core.send({ streamRequest: { requestId: "v3", externalCapabilityId: "c1" } });
    expect((await core.next()).streamResult).toEqual({ requestId: "v3", url: "rtsp://cam/c1", kind: "rtsp" });
  });

  it("stream without a handler method is unsupported", async () => {
    await connect({});
    await core.next();
    core.send({ streamRequest: { requestId: "v0", externalCapabilityId: "c1" } });
    expect((await core.next()).streamResult).toEqual({ requestId: "v0", errorCode: "unsupported" });
    expect((await core.next()).log.level).toBe("warn");
  });

  it("config changed", async () => {
    const changed: unknown[] = [];
    await connect({ configChanged: async (_ctx, c) => void changed.push(c) });
    await core.next();
    core.send({ configChanged: { configJson: '{"b":2}' } });
    await waitFor(() => changed.length === 1);
    expect(changed[0]).toEqual({ b: 2 });
  });

  it("shutdown ends the session cleanly and aborts the context", async () => {
    let signal!: AbortSignal;
    await connect({ start: async (ctx) => void (signal = ctx.signal) });
    await core.next();
    core.send({ shutdown: {} });
    await expect(done).resolves.toBeUndefined();
    expect(signal.aborted).toBe(true);
  });

  it("a failing start fails the session", async () => {
    await connect({
      start: async () => {
        throw new Error("boom");
      },
    });
    await expect(done).rejects.toThrow(/start: boom/);
  });

  it("expects Welcome first", async () => {
    done = runSession("sim", core.socket, { start: async () => {}, command: async () => {}, action: async () => undefined, configChanged: async () => {} }, ac.signal);
    await core.next();
    core.send({ shutdown: {} });
    await expect(done).rejects.toThrow(/expected welcome/);
  });
});

async function waitFor(cond: () => boolean): Promise<void> {
  for (let i = 0; i < 100 && !cond(); i++) await new Promise((r) => setTimeout(r, 20));
  expect(cond()).toBe(true);
}
