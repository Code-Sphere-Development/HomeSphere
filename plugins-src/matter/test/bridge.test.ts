import { afterEach, describe, expect, test, vi } from "vitest";
import type { Device } from "@smarthome/plugin-sdk";
import { Bridge, type EventStore, type Reporter } from "../src/bridge.js";
import type { Controller } from "../src/controller.js";
import { DeviceType, type NodeSnapshot, type Operation } from "../src/mapping.js";

type StateCall = { id: string; avail: string; reason: string; reported?: object };

class FakeReporter implements Reporter {
  devices: Device[] = [];
  removed: string[] = [];
  states: StateCall[] = [];
  async upsertDevice(d: Device) {
    this.devices.push(d);
  }
  async removeDevice(id: string) {
    this.removed.push(id);
  }
  async stateWithReason(id: string, avail: "available" | "unavailable" | "unknown", reason: string, reported?: object) {
    this.states.push({ id, avail, reason, reported });
  }
  log() {}
}

class FakeStore implements EventStore {
  last = new Map<string, bigint>();
  awaiting = new Map<string, number>();
  awaitingSince(nodeId: string) {
    return this.awaiting.get(nodeId);
  }
  async setAwaitingSince(nodeId: string, since: number | undefined) {
    if (since === undefined) this.awaiting.delete(nodeId);
    else this.awaiting.set(nodeId, since);
  }
  lastEvent(id: string) {
    return this.last.get(id) ?? -1n;
  }
  async setLastEvent(id: string, n: bigint) {
    this.last.set(id, n);
  }
  async forgetNode(nodeId: string) {
    for (const k of [...this.last.keys()]) if (k.startsWith(`${nodeId}/`)) this.last.delete(k);
    this.awaiting.delete(nodeId);
  }
}

function lightAndButton(on: boolean): NodeSnapshot {
  return {
    nodeId: "5",
    basic: { productName: "Combo", serialNumber: "S5" },
    endpoints: [
      { number: 1, deviceTypes: [DeviceType.OnOffLight], clusters: { onOff: { onOff: on }, levelControl: { currentLevel: 254 } } },
      {
        number: 2,
        deviceTypes: [DeviceType.GenericSwitch],
        clusters: { switch: { featureMap: { momentarySwitch: true, momentarySwitchMultiPress: true } } },
      },
    ],
  };
}

class FakeController implements Controller {
  snap: NodeSnapshot | undefined = lightAndButton(false);
  connected = true;
  executed: { nodeId: string; endpoint: number; ops: Operation[] }[] = [];
  fail = false;
  nodeIds() {
    return ["5"];
  }
  snapshot(id: string) {
    return id === "5" ? this.snap : undefined;
  }
  isConnected() {
    return this.connected;
  }
  async commission(): Promise<string> {
    return "5";
  }
  async decommission() {}
  async openCommissioningWindow() {
    return { manualCode: "1", qrCode: "MT:", expiresAt: new Date() };
  }
  async fabrics() {
    return [];
  }
  async interview() {}
  async execute(nodeId: string, endpoint: number, ops: Operation[]) {
    if (this.fail) throw new Error("timeout");
    this.executed.push({ nodeId, endpoint, ops });
  }
  async close() {}
}

function setup() {
  const rep = new FakeReporter();
  const store = new FakeStore();
  const ctrl = new FakeController();
  const bridge = new Bridge(rep, store);
  bridge.attach(ctrl);
  return { rep, store, ctrl, bridge };
}

afterEach(() => vi.useRealTimers());

describe("Bridge", () => {
  test("reports the device and its states on attach", () => {
    const { rep } = setup();
    expect(rep.devices.map((d) => d.capabilities.map((c) => c.externalId))).toEqual([["5/1/light", "5/2/button"]]);
    expect(rep.states).toEqual([
      { id: "5/1/light", avail: "available", reason: "", reported: { on: false, brightness: 100 } },
      { id: "5/2/button", avail: "available", reason: "", reported: undefined },
    ]);
  });

  test("subscription lost: unavailable with no_response, then available again", () => {
    const { rep, ctrl, bridge } = setup();
    rep.states = [];
    ctrl.connected = false;
    bridge.connectionChanged("5", false);
    expect(rep.states).toEqual([
      { id: "5/1/light", avail: "unavailable", reason: "no_response", reported: undefined },
      { id: "5/2/button", avail: "unavailable", reason: "no_response", reported: undefined },
    ]);
    rep.states = [];
    ctrl.connected = true;
    ctrl.snap = lightAndButton(true);
    bridge.connectionChanged("5", true);
    expect(rep.states[0]).toEqual({ id: "5/1/light", avail: "available", reason: "", reported: { on: true, brightness: 100 } });
  });

  test("attribute changes are coalesced per node and reported for their endpoint", () => {
    vi.useFakeTimers();
    const { rep, ctrl, bridge } = setup();
    rep.states = [];
    ctrl.snap = lightAndButton(true);
    bridge.attributesChanged("5", 1);
    bridge.attributesChanged("5", 1);
    vi.runAllTimers();
    expect(rep.states).toEqual([{ id: "5/1/light", avail: "available", reason: "", reported: { on: true, brightness: 100 } }]);
  });

  test("button events: one per press sequence, persisted, duplicates dropped", () => {
    const { rep, store, bridge } = setup();
    rep.states = [];
    bridge.clusterEvent("5", 2, { cluster: "switch", name: "initialPress", number: 10 });
    bridge.clusterEvent("5", 2, { cluster: "switch", name: "multiPressComplete", payload: { totalNumberOfPressesCounted: 2 }, number: 12 });
    bridge.clusterEvent("5", 2, { cluster: "switch", name: "multiPressComplete", payload: { totalNumberOfPressesCounted: 2 }, number: 12 });
    bridge.clusterEvent("5", 2, { cluster: "switch", name: "multiPressComplete", payload: { totalNumberOfPressesCounted: 2 }, number: 15 });
    expect(rep.states).toEqual([
      { id: "5/2/button", avail: "available", reason: "", reported: { event: "double_press", seq: 12 } },
      { id: "5/2/button", avail: "available", reason: "", reported: { event: "double_press", seq: 15 } },
    ]);
    expect(store.lastEvent("5/2/button")).toBe(15n);
  });

  test("lock events go to the lock's event capability, with their source", () => {
    const { rep, ctrl, store, bridge } = setup();
    ctrl.snap = { nodeId: "5", basic: { productName: "Lock" }, endpoints: [{ number: 1, deviceTypes: [DeviceType.DoorLock], clusters: { doorLock: { lockState: 1 } } }] };
    bridge.syncNode("5");
    rep.states = [];
    bridge.clusterEvent("5", 1, { cluster: "doorLock", name: "lockOperation", payload: { lockOperationType: 1, operationSource: 3 }, number: 4 });
    bridge.clusterEvent("5", 1, { cluster: "doorLock", name: "doorLockAlarm", payload: { alarmCode: 0 }, number: 5 });
    expect(rep.states).toEqual([
      { id: "5/1/lock_event", avail: "available", reason: "", reported: { event: "unlocked", seq: 4, source: "keypad" } },
      { id: "5/1/lock_event", avail: "available", reason: "", reported: { event: "jammed", seq: 5 } },
    ]);
    expect(store.lastEvent("5/1/lock_event")).toBe(5n);
  });

  test("wheel detents go to the wheel's event capability with their steps", () => {
    const { rep, ctrl, bridge } = setup();
    const descriptor = { tagList: [{ namespaceId: 8, tag: 6, label: "1" }, { namespaceId: 67, tag: 4 }, { namespaceId: 67, tag: 8, label: "rotary" }] };
    ctrl.snap = { nodeId: "5", basic: { productName: "Wheel" }, endpoints: [{ number: 2, deviceTypes: [15], clusters: { descriptor, switch: { featureMap: { momentarySwitch: true, momentarySwitchMultiPress: true } } } }] };
    bridge.syncNode("5");
    rep.states = [];
    bridge.clusterEvent("5", 2, { cluster: "switch", name: "initialPress", number: 1 });
    bridge.clusterEvent("5", 2, { cluster: "switch", name: "multiPressOngoing", payload: { currentNumberOfPressesCounted: 4 }, number: 2 });
    expect(rep.states).toEqual([
      { id: "5/2/rotary", avail: "available", reason: "", reported: { event: "rotate_ccw", seq: 1, steps: 1 } },
      { id: "5/2/rotary", avail: "available", reason: "", reported: { event: "rotate_ccw", seq: 2, steps: 3 } },
    ]);
  });

  test("events at or below the stored number are not reported again after a restart", () => {
    const rep = new FakeReporter();
    const store = new FakeStore();
    store.last.set("5/2/button", 20n);
    const bridge = new Bridge(rep, store);
    bridge.attach(new FakeController());
    rep.states = [];
    bridge.clusterEvent("5", 2, { cluster: "switch", name: "multiPressComplete", payload: { totalNumberOfPressesCounted: 1 }, number: 20 });
    bridge.clusterEvent("5", 2, { cluster: "switch", name: "multiPressComplete", payload: { totalNumberOfPressesCounted: 1 }, number: 21 });
    expect(rep.states.map((s) => s.reported)).toEqual([{ event: "press", seq: 21 }]);
  });

  test("events of a known node that is not synced yet are reported once it is (no loss at startup)", () => {
    const rep = new FakeReporter();
    const store = new FakeStore();
    const ctrl = new FakeController();
    ctrl.snap = undefined; // structure not known yet when the first report comes in
    const bridge = new Bridge(rep, store);
    bridge.attach(ctrl);
    bridge.clusterEvent("5", 2, { cluster: "switch", name: "multiPressComplete", payload: { totalNumberOfPressesCounted: 2 }, number: 30 });
    bridge.clusterEvent("5", 2, { cluster: "switch", name: "multiPressComplete", payload: { totalNumberOfPressesCounted: 2 }, number: 30 });
    expect(rep.states).toEqual([]);
    ctrl.snap = lightAndButton(false);
    bridge.syncNode("5");
    expect(rep.states.filter((s) => s.reported && "event" in s.reported)).toEqual([
      { id: "5/2/button", avail: "available", reason: "", reported: { event: "double_press", seq: 30 } },
    ]);
    expect(store.lastEvent("5/2/button")).toBe(30n);
  });

  test("events of a node being commissioned now are not reported (presses from before pairing)", () => {
    const rep = new FakeReporter();
    const ctrl = new FakeController();
    ctrl.snap = undefined;
    const ids = ctrl.nodeIds;
    ctrl.nodeIds = () => []; // not commissioned when the bridge was attached
    const bridge = new Bridge(rep, new FakeStore());
    bridge.attach(ctrl);
    ctrl.nodeIds = ids;
    bridge.clusterEvent("5", 2, { cluster: "switch", name: "longPress", number: 4 });
    ctrl.snap = lightAndButton(false);
    bridge.syncNode("5");
    expect(rep.states.filter((s) => s.reported && "event" in s.reported)).toEqual([]);
  });

  test("events of unknown nodes or endpoints are ignored", () => {
    const { rep, bridge } = setup();
    rep.states = [];
    bridge.clusterEvent("6", 2, { cluster: "switch", name: "longPress", number: 1 });
    bridge.clusterEvent("5", 1, { cluster: "switch", name: "longPress", number: 2 });
    expect(rep.states).toEqual([]);
  });

  test("commands: executed with the memo, unavailable when disconnected, errors mapped", async () => {
    const { ctrl, bridge } = setup();
    await bridge.command("5/1/light", "set_brightness", { value: 40 });
    expect(ctrl.executed[0]).toEqual({
      nodeId: "5",
      endpoint: 1,
      ops: [{ op: "invoke", cluster: "levelControl", command: "moveToLevelWithOnOff", request: { level: 102, transitionTime: null, optionsMask: {}, optionsOverride: {} } }],
    });
    await expect(bridge.command("5/9/light", "turn_on", {})).rejects.toMatchObject({ code: "unknown_capability" });
    await expect(bridge.command("5/2/button", "turn_on", {})).rejects.toMatchObject({ code: "unsupported_command" });
    ctrl.fail = true;
    await expect(bridge.command("5/1/light", "turn_on", {})).rejects.toMatchObject({ code: "device_error" });
    ctrl.connected = false;
    await expect(bridge.command("5/1/light", "turn_on", {})).rejects.toMatchObject({ code: "unavailable" });
  });

  test("a removed node is removed from the core and forgotten", () => {
    const { rep, store, bridge } = setup();
    bridge.clusterEvent("5", 2, { cluster: "switch", name: "longPress", number: 3 });
    bridge.nodeRemoved("5");
    expect(rep.removed).toEqual(["5"]);
    expect(store.lastEvent("5/2/button")).toBe(-1n);
    expect(bridge.nodeInfo("5")).toBeUndefined();
  });

  test("an unchanged device is not reported again", () => {
    const { rep, bridge } = setup();
    bridge.syncNode("5");
    expect(rep.devices).toHaveLength(1);
  });
});

describe("Bridge connect grace (no false mass outage at start)", () => {
  function startDisconnected(graceMs = 1000, store = new FakeStore()) {
    vi.useFakeTimers();
    const rep = new FakeReporter();
    const ctrl = new FakeController();
    ctrl.connected = false; // still connecting right after the start
    const bridge = new Bridge(rep, store, graceMs);
    bridge.attach(ctrl);
    return { rep, ctrl, bridge, store };
  }

  test("a node that never connects becomes unavailable after the grace, also across restarts", () => {
    const { rep, bridge, store } = startDisconnected(1000);
    expect(rep.states.map((s) => s.avail)).toEqual(["unknown", "unknown"]);
    expect(store.awaiting.has("5")).toBe(true);
    // The plugin restarts after 600 ms: the grace continues, it does not start over.
    vi.advanceTimersByTime(600);
    bridge.close();
    const again = startDisconnected(1000, store);
    expect(again.rep.states.map((s) => s.avail)).toEqual(["unknown", "unknown"]);
    again.rep.states = [];
    vi.advanceTimersByTime(400);
    expect(again.rep.states.map((s) => [s.avail, s.reason])).toEqual([
      ["unavailable", "no_response"],
      ["unavailable", "no_response"],
    ]);
    // Restarted once more after the grace: unavailable at once.
    again.bridge.close();
    const third = startDisconnected(1000, store);
    expect(third.rep.states.map((s) => s.avail)).toEqual(["unavailable", "unavailable"]);
  });

  test("connecting clears the persisted grace", () => {
    const { ctrl, bridge, store } = startDisconnected(1000);
    ctrl.connected = true;
    bridge.connectionChanged("5", true);
    expect(store.awaiting.has("5")).toBe(false);
  });

  test("a node not connected yet is unknown until the grace is over, then no_response", () => {
    const { rep } = startDisconnected();
    expect(rep.states.map((s) => s.avail)).toEqual(["unknown", "unknown"]);
    rep.states = [];
    vi.advanceTimersByTime(1000);
    expect(rep.states).toEqual([
      { id: "5/1/light", avail: "unavailable", reason: "no_response", reported: undefined },
      { id: "5/2/button", avail: "unavailable", reason: "no_response", reported: undefined },
    ]);
  });

  test("a node that connects within the grace is available and stays so after it", () => {
    const { rep, ctrl, bridge } = startDisconnected();
    bridge.connectionChanged("5", false); // a failed first attempt: still unknown
    expect(rep.states.every((s) => s.avail === "unknown")).toBe(true);
    ctrl.connected = true;
    bridge.connectionChanged("5", true);
    rep.states = [];
    vi.advanceTimersByTime(1000);
    expect(rep.states).toEqual([]);
    // Lost later: unavailable at once.
    ctrl.connected = false;
    bridge.connectionChanged("5", false);
    expect(rep.states.map((s) => [s.avail, s.reason])).toEqual([
      ["unavailable", "no_response"],
      ["unavailable", "no_response"],
    ]);
  });

  test("a lost subscription within the grace is unavailable at once", () => {
    const { rep, ctrl, bridge } = setup();
    rep.states = [];
    ctrl.connected = false;
    bridge.connectionChanged("5", false);
    expect(rep.states.map((s) => s.avail)).toEqual(["unavailable", "unavailable"]);
  });
});

describe("Bridge bridged devices", () => {
  function bridged(reachable: boolean): NodeSnapshot {
    return {
      nodeId: "5",
      basic: { productName: "Bridge", serialNumber: "B5" },
      endpoints: [
        { number: 1, deviceTypes: [0x000e], clusters: { descriptor: { partsList: [2] } } },
        {
          number: 2,
          deviceTypes: [DeviceType.DoorLock],
          clusters: { bridgedDeviceBasicInformation: { reachable }, doorLock: { lockState: 1 } },
        },
      ],
    };
  }

  test("an unreachable bridged lock is unavailable, not locked", () => {
    vi.useFakeTimers();
    const rep = new FakeReporter();
    const ctrl = new FakeController();
    ctrl.snap = bridged(true);
    const bridge = new Bridge(rep, new FakeStore());
    bridge.attach(ctrl);
    const lock = rep.states.find((s) => s.id.endsWith("/lock"));
    expect(lock).toMatchObject({ avail: "available", reported: { locked: true } });
    rep.states = [];
    ctrl.snap = bridged(false);
    bridge.attributesChanged("5", 2);
    vi.runOnlyPendingTimers();
    expect(rep.states.filter((s) => s.id.endsWith("/lock"))).toEqual([
      { id: lock!.id, avail: "unavailable", reason: "no_response", reported: undefined },
    ]);
  });
});
