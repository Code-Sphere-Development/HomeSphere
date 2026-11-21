import { spawn } from "node:child_process";
import { resolve } from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { TestCore } from "./testcore.js";

const fixture = resolve(import.meta.dirname, "fixtures/plugin.mjs");
let core: TestCore;

beforeEach(async () => {
  core = new TestCore();
  await core.ready();
});
afterEach(() => core.stop());

function startPlugin() {
  const proc = spawn(process.execPath, [fixture], {
    env: { ...process.env, SMARTHOME_PLUGIN_SOCKET: core.socket, SMARTHOME_PLUGIN_ID: "fixture" },
    stdio: ["ignore", "inherit", "inherit"],
  });
  const exit = new Promise<number | null>((r) => proc.on("exit", (code) => r(code)));
  return { proc, exit };
}

async function handshake() {
  const p = startPlugin();
  expect((await core.next()).hello.pluginId).toBe("fixture");
  core.send({ welcome: { configJson: "{}" } });
  expect(await core.next()).toEqual({ ready: {} });
  return p;
}

describe("run", () => {
  it("shutdown exits", async () => {
    const { exit } = await handshake();
    core.send({ shutdown: {} });
    expect(await exit).toBe(0);
  });

  it("SIGTERM exits cleanly", async () => {
    const { proc, exit } = await handshake();
    proc.kill("SIGTERM");
    expect(await exit).toBe(0);
  });

  it("fails with status 1 without a socket", async () => {
    const proc = spawn(process.execPath, [fixture], { env: { PATH: process.env.PATH }, stdio: ["ignore", "ignore", "ignore"] });
    expect(await new Promise((r) => proc.on("exit", r))).toBe(1);
  });
});
