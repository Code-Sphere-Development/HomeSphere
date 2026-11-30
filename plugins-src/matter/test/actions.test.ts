import { describe, expect, test } from "vitest";
import { Actions, parsePairingCode, sortNodes } from "../src/actions.js";
import { UnknownNodeError, type Controller, type FabricInfo, type PairingPayload } from "../src/controller.js";
import type { NodeSnapshot } from "../src/mapping.js";

describe("parsePairingCode", () => {
  test("manual codes with 11 digits, with separators", () => {
    expect(parsePairingCode("3497-011-2332")).toEqual({ pairingCode: "34970112332" });
    expect(parsePairingCode(" 349 701 12332 ")).toEqual({ pairingCode: "34970112332" });
    expect(parsePairingCode("3497–011—2332")).toEqual({ pairingCode: "34970112332" });
  });

  test("QR payload", () => {
    expect(parsePairingCode("MT:-24J0AFN00KA0648G00")).toEqual({ passcode: 20202021, discriminator: 3840, vendorId: 65521, productId: 32769 });
  });

  test("rejects", () => {
    for (const bad of ["", "1234", "34970112333", "MT:garbage", "abcdefghijk", 42, undefined]) {
      expect(() => parsePairingCode(bad), String(bad)).toThrow(expect.objectContaining({ code: "invalid_code" }));
    }
  });
});

describe("sortNodes", () => {
  test("by name, case-insensitive, then by node ID", () => {
    const list = [
      { name: "b", node_id: "1" },
      { name: "A", node_id: "10" },
      { name: "a", node_id: "9" },
    ];
    expect(sortNodes(list).map((n) => n.node_id)).toEqual(["9", "10", "1"]);
  });
});

function snap(id: string, name: string, serial: string): NodeSnapshot {
  return { nodeId: id, basic: { productName: name, serialNumber: serial, vendorName: "V" }, endpoints: [] };
}

class FakeController implements Controller {
  nodes = new Map<string, NodeSnapshot>([
    ["2", snap("2", "Zeta", "S2")],
    ["1", snap("1", "alpha", "S1")],
  ]);
  connected = true;
  commissionResult: Promise<string> = Promise.resolve("3");
  decommissioned: string[] = [];
  lastPayload: PairingPayload | undefined;
  nodeIds() {
    return [...this.nodes.keys()];
  }
  snapshot(id: string) {
    return this.nodes.get(id);
  }
  isConnected() {
    return this.connected;
  }
  async commission(p: PairingPayload) {
    this.lastPayload = p;
    const id = await this.commissionResult;
    this.nodes.set(id, snap(id, "New", "S3"));
    return id;
  }
  async decommission(id: string) {
    if (!this.nodes.has(id)) throw new UnknownNodeError(id);
    this.decommissioned.push(id);
  }
  async openCommissioningWindow() {
    return { manualCode: "12345678901", qrCode: "MT:X", expiresAt: new Date("2026-11-21T12:00:00Z") };
  }
  liveReads: boolean[] = [];
  async fabrics(_id: string, live = true): Promise<FabricInfo[]> {
    this.liveReads.push(live);
    return [
      { label: "Smarthome", vendor_id: 65521 },
      { label: "Home Assistant", vendor_id: 4939 },
    ];
  }
  async interview() {}
  async execute() {}
  async close() {}
}

const names = { nodeInfo: () => undefined, syncNode: () => {} };

function setup(waitMs = 50) {
  const ctrl = new FakeController();
  const actions = new Actions(() => ctrl, names, new AbortController().signal, waitMs);
  return { ctrl, actions };
}

describe("Actions", () => {
  test("commission done within the wait", async () => {
    const { ctrl, actions } = setup();
    expect(await actions.handle("commission", { code: "34970112332" })).toEqual({ state: "done", node_id: "3", name: "New" });
    expect(ctrl.lastPayload).toEqual({ pairingCode: "34970112332" });
    expect(await actions.handle("commission_status", {})).toEqual({ state: "done", node_id: "3", name: "New" });
  });

  test("slow commission answers running, then status reports the result; a second one is refused", async () => {
    const { ctrl, actions } = setup(10);
    let resolve!: (id: string) => void;
    ctrl.commissionResult = new Promise((r) => (resolve = r));
    expect(await actions.handle("commission", { code: "34970112332" })).toEqual({ state: "running" });
    await expect(actions.handle("commission", { code: "34970112332" })).rejects.toMatchObject({ code: "busy" });
    resolve("4");
    await actions.settled();
    expect(await actions.handle("commission_status", {})).toMatchObject({ state: "done", node_id: "4" });
  });

  test("failed commission keeps the error", async () => {
    const { ctrl, actions } = setup();
    ctrl.commissionResult = Promise.reject(new Error("Passcode mismatch"));
    expect(await actions.handle("commission", { code: "34970112332" })).toMatchObject({ state: "failed", error_code: "wrong_code" });
  });

  test("bad code is rejected before anything happens", async () => {
    const { ctrl, actions } = setup();
    await expect(actions.handle("commission", { code: "12" })).rejects.toMatchObject({ code: "invalid_code" });
    expect(ctrl.lastPayload).toBeUndefined();
  });

  test("list_nodes uses the cached fabrics unless live is asked for", async () => {
    const { actions, ctrl } = setup();
    await actions.handle("list_nodes", {});
    expect(ctrl.liveReads.every((l) => l === false)).toBe(true);
    ctrl.liveReads.length = 0;
    await actions.handle("list_nodes", { live: true });
    expect(ctrl.liveReads.length > 0 && ctrl.liveReads.every((l) => l === true)).toBe(true);
  });

  test("list_nodes sorted by name with fabrics", async () => {
    const { actions } = setup();
    const list = (await actions.handle("list_nodes", {})) as { node_id: string; name: string; fabrics: FabricInfo[] }[];
    expect(list.map((n) => n.name)).toEqual(["alpha", "Zeta"]);
    expect(list[0]).toEqual({
      node_id: "1",
      name: "alpha",
      vendor: "V",
      product: "alpha",
      serial: "S1",
      reachable: true,
      fabrics: [
        { label: "Home Assistant", vendor_id: 4939 },
        { label: "Smarthome", vendor_id: 65521 },
      ],
    });
  });

  test("decommission, window, interview: validation and unreachable nodes", async () => {
    const { ctrl, actions } = setup();
    await expect(actions.handle("decommission", { node_id: "x" })).rejects.toMatchObject({ code: "invalid_args" });
    await expect(actions.handle("decommission", { node_id: "9" })).rejects.toMatchObject({ code: "unknown_node" });
    expect(await actions.handle("decommission", { node_id: 1 })).toEqual({ ok: true });
    expect(ctrl.decommissioned).toEqual(["1"]);
    expect(await actions.handle("open_commissioning_window", { node_id: "2" })).toEqual({
      manual_code: "12345678901",
      qr_code: "MT:X",
      expires_at: "2026-11-21T12:00:00.000Z",
    });
    ctrl.connected = false;
    await expect(actions.handle("decommission", { node_id: "2" })).rejects.toMatchObject({ code: "unreachable" });
    await expect(actions.handle("interview", { node_id: "2" })).rejects.toMatchObject({ code: "unreachable" });
  });

  test("takeover_candidates returns our serials; unknown actions fail", async () => {
    const { actions } = setup();
    expect(await actions.handle("takeover_candidates", {})).toEqual({ serials: ["S1", "S2"] });
    await expect(actions.handle("nope", {})).rejects.toMatchObject({ code: "unknown_action" });
  });

  test("without a running controller", async () => {
    const actions = new Actions(() => undefined, names, new AbortController().signal);
    await expect(actions.handle("list_nodes", {})).rejects.toMatchObject({ code: "unavailable" });
  });
});

describe("node_details", () => {
  test("the raw snapshot as plain JSON, big numbers as strings", async () => {
    const { ctrl, actions } = setup();
    ctrl.nodes.set("1", { nodeId: "1", basic: { productName: "alpha" }, endpoints: [
      { number: 2, deviceTypes: [15], clusters: { switch: { featureMap: { momentarySwitch: true }, x: 5n, operationalDataset: "secret" } } },
      { number: 0, deviceTypes: [22], clusters: {} },
    ] });
    expect(await actions.handle("node_details", { node_id: "1" })).toEqual({
      node_id: "1",
      basic: { productName: "alpha" },
      endpoints: [
        { number: 0, device_types: [22], clusters: {} },
        { number: 2, device_types: [15], clusters: { switch: { featureMap: { momentarySwitch: true }, x: "5", operationalDataset: "<redacted>" } } },
      ],
    });
    await expect(actions.handle("node_details", { node_id: "9" })).rejects.toMatchObject({ code: "unknown_node" });
  });
});
