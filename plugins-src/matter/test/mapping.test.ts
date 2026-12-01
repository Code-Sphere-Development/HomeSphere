import { describe, expect, test } from "vitest";
import { capabilityState, DeviceType, mapNode, parseCapId, planCommand, type NodeSnapshot } from "../src/mapping.js";

const mapEn = (n: NodeSnapshot, name?: string) => mapNode(n, name, "en");

const basic = {
  vendorName: "Acme",
  vendorId: 4447,
  productId: 1234,
  productName: "Bulb X",
  nodeLabel: "",
  serialNumber: "SN123",
  uniqueId: "U-9",
};

const root = { number: 0, deviceTypes: [0x16], clusters: { basicInformation: basic } };

function light(): NodeSnapshot {
  return {
    nodeId: "7",
    basic,
    endpoints: [
      root,
      {
        number: 1,
        deviceTypes: [DeviceType.ExtendedColorLight],
        clusters: {
          onOff: { onOff: true },
          levelControl: { currentLevel: 127 },
          colorControl: {
            featureMap: { hueSaturation: true, xy: true, colorTemperature: true },
            colorMode: 2,
            colorTemperatureMireds: 370,
            colorTempPhysicalMinMireds: 153,
            colorTempPhysicalMaxMireds: 500,
          },
        },
      },
    ],
  };
}

describe("mapNode", () => {
  test("OnOffLight with Level and Color is one light capability", () => {
    const { device, bindings } = mapEn(light());
    expect(device.externalId).toBe("7");
    expect(device.name).toBe("Bulb X");
    expect(device.manufacturer).toBe("Acme");
    expect(device.identifiers).toEqual([
      { kind: "serial", value: "SN123" },
      { kind: "matter", value: "4447:1234:U-9" },
    ]);
    expect(device.capabilities).toHaveLength(1);
    const cap = device.capabilities[0]!;
    expect(cap).toMatchObject({ externalId: "7/1/light", type: "light", confirmsState: true });
    expect(cap.attributes).toEqual({ min_kelvin: 2000, max_kelvin: 6536, color_modes: ["color_temp", "hs", "xy"] });
    const st = capabilityState(bindings[0]!, light().endpoints[1]!.clusters);
    expect(st).toEqual({ on: true, brightness: 50, color_temp: 2703, color_mode: "color_temp" });
  });

  test("a plain OnOffLight is a light, a plug a switch", () => {
    const n: NodeSnapshot = {
      nodeId: "3",
      basic: { productName: "P" },
      endpoints: [
        { number: 1, deviceTypes: [DeviceType.OnOffLight], clusters: { onOff: { onOff: false } } },
        { number: 2, deviceTypes: [0x010a], clusters: { onOff: { onOff: true } } },
      ],
    };
    const { device } = mapEn(n);
    expect(device.capabilities.map((c) => [c.externalId, c.type])).toEqual([
      ["3/1/light", "light"],
      ["3/2/switch", "switch"],
    ]);
    expect(device.identifiers).toEqual([]);
  });

  test("DoorLock is a lock", () => {
    const n: NodeSnapshot = {
      nodeId: "9",
      basic: { productName: "Lock", serialNumber: "L1" },
      endpoints: [{ number: 1, deviceTypes: [DeviceType.DoorLock], clusters: { doorLock: { lockState: 1 } } }],
    };
    const { device, bindings } = mapEn(n);
    expect(device.capabilities[0]).toEqual({ externalId: "9/1/lock", key: "1_lock", name: "Lock", type: "lock", confirmsState: true });
    // Its operations and alarms come as events.
    expect(device.capabilities[1]).toMatchObject({ externalId: "9/1/lock_event", type: "event", attributes: { events: expect.arrayContaining(["unlocked", "jammed", "forced_open"]) } });
    expect(capabilityState(bindings[0]!, { doorLock: { lockState: 1 } })).toEqual({ locked: true, lock_state: "locked" });
    expect(capabilityState(bindings[0]!, { doorLock: { lockState: 2 } })).toEqual({ locked: false, lock_state: "unlocked" });
    expect(capabilityState(bindings[0]!, { doorLock: { lockState: null } })).toEqual({ locked: null });
    // without vendor and product ID there is no matter identifier
    expect(device.identifiers).toEqual([{ kind: "serial", value: "L1" }]);
  });

  test("contact sensor: on means open", () => {
    const clusters = {
      descriptor: { deviceTypeList: [{ deviceType: DeviceType.ContactSensor, revision: 1 }] },
      booleanState: { stateValue: true },
    };
    const n: NodeSnapshot = { nodeId: "4", basic: {}, endpoints: [{ number: 1, deviceTypes: [DeviceType.ContactSensor], clusters }] };
    const { device, bindings } = mapEn(n);
    expect(device.name).toBe("Matter 4");
    expect(device.capabilities[0]).toMatchObject({ externalId: "4/1/contact", type: "binary_sensor", displayHint: "door" });
    expect(capabilityState(bindings[0]!, clusters)).toEqual({ on: false });
    expect(capabilityState(bindings[0]!, { ...clusters, booleanState: { stateValue: false } })).toEqual({ on: true });
  });

  test("temperature sensor in °C", () => {
    const clusters = { temperatureMeasurement: { measuredValue: 2150 } };
    const n: NodeSnapshot = { nodeId: "5", basic: {}, endpoints: [{ number: 1, deviceTypes: [DeviceType.TemperatureSensor], clusters }] };
    const { device, bindings } = mapEn(n);
    expect(device.capabilities[0]).toMatchObject({ externalId: "5/1/temperature", type: "sensor", displayHint: "temperature", attributes: { unit: "°C" } });
    expect(capabilityState(bindings[0]!, clusters)).toEqual({ value: 21.5 });
    expect(capabilityState(bindings[0]!, { temperatureMeasurement: { measuredValue: null } })).toBeUndefined();
  });

  test("pressure in hPa, flow in m³/h, air quality as text", () => {
    const clusters = { pressureMeasurement: { measuredValue: 1013 }, flowMeasurement: { measuredValue: 25 }, airQuality: { airQuality: 3 } };
    const n: NodeSnapshot = { nodeId: "6", basic: {}, endpoints: [{ number: 1, deviceTypes: [], clusters }] };
    const { device, bindings } = mapEn(n);
    expect(device.capabilities.map((c) => [c.externalId, c.attributes?.unit])).toEqual([
      ["6/1/pressure", "hPa"],
      ["6/1/flow", "m³/h"],
      ["6/1/air_quality", undefined],
    ]);
    expect(bindings.map((b) => capabilityState(b, clusters))).toEqual([{ value: 1013 }, { value: 2.5 }, { value: "moderate" }]);
    expect(capabilityState(bindings[2]!, { airQuality: { airQuality: 0 } })).toBeUndefined();
  });

  test("smoke/CO alarm: one binary sensor per feature, warning and interconnect count", () => {
    const alarm = (over: Record<string, unknown>) => ({
      smokeCoAlarm: { featureMap: { smokeAlarm: true, coAlarm: true }, smokeState: 0, coState: 0, interconnectSmokeAlarm: 0, interconnectCoAlarm: 0, hardwareFaultAlert: false, endOfServiceAlert: 0, testInProgress: false, ...over },
    });
    const n: NodeSnapshot = { nodeId: "7", basic: {}, endpoints: [{ number: 1, deviceTypes: [], clusters: alarm({}) }] };
    const { device, bindings } = mapEn(n);
    expect(device.capabilities.map((c) => [c.externalId, c.type, c.displayHint])).toEqual([
      ["7/1/smoke", "binary_sensor", "smoke"],
      ["7/1/co", "binary_sensor", "co"],
    ]);
    const [smoke, co] = bindings;
    expect(capabilityState(smoke!, alarm({}))).toEqual({ on: false, level: "normal", test: false, fault: false, end_of_service: false });
    expect(capabilityState(smoke!, alarm({ smokeState: 1 }))).toMatchObject({ on: true, level: "warning" });
    expect(capabilityState(smoke!, alarm({ interconnectSmokeAlarm: 2 }))).toMatchObject({ on: true, level: "critical" });
    expect(capabilityState(co!, alarm({ smokeState: 2 }))).toMatchObject({ on: false });
    expect(capabilityState(co!, alarm({ coState: 2, endOfServiceAlert: 1 }))).toMatchObject({ on: true, end_of_service: true });
    expect(capabilityState(smoke!, { smokeCoAlarm: {} })).toBeUndefined();
    // Only the features the detector has.
    const smokeOnly: NodeSnapshot = { nodeId: "8", basic: {}, endpoints: [{ number: 1, deviceTypes: [], clusters: { smokeCoAlarm: { featureMap: { smokeAlarm: true } } } }] };
    expect(mapEn(smokeOnly).device.capabilities.map((c) => c.externalId)).toEqual(["8/1/smoke"]);
  });

  test("signal strength: Wi-Fi RSSI or the best Thread neighbour; a hub stays a Bridge", () => {
    const wifi: NodeSnapshot = { nodeId: "10", basic: {}, endpoints: [
      { number: 0, deviceTypes: [], clusters: { wiFiNetworkDiagnostics: { rssi: -61 } } },
      { number: 1, deviceTypes: [], clusters: { onOff: { onOff: true } } },
    ] };
    const w = mapEn(wifi);
    expect(w.device.capabilities.map((c) => [c.externalId, c.attributes?.unit])).toEqual([["10/0/rssi", "dBm"], ["10/1/switch", undefined]]);
    expect(capabilityState(w.bindings[0]!, wifi.endpoints[0]!.clusters)).toEqual({ value: -61 });
    const thread = { threadNetworkDiagnostics: { neighborTable: [{ averageRssi: -80, lastRssi: -79 }, { averageRssi: null, lastRssi: -70 }] } };
    expect(capabilityState(w.bindings[0]!, thread)).toEqual({ value: -70 });
    expect(capabilityState(w.bindings[0]!, { threadNetworkDiagnostics: { neighborTable: [] } })).toBeUndefined();
    // An implausible average (BILRESA: -10 dBm) gives way to the last RSSI.
    expect(capabilityState(w.bindings[0]!, { threadNetworkDiagnostics: { neighborTable: [{ averageRssi: -10, lastRssi: -75 }] } })).toEqual({ value: -75 });

    const hub: NodeSnapshot = { nodeId: "11", basic: {}, endpoints: [
      { number: 0, deviceTypes: [], clusters: { wiFiNetworkDiagnostics: { rssi: -50 } } },
      { number: 1, deviceTypes: [DeviceType.Aggregator], clusters: {} },
    ] };
    expect(mapEn(hub).device.capabilities.map((c) => [c.externalId, c.name])).toEqual([["11/0/rssi", "Signal strength"], ["11/0/generic", "Bridge"]]);
  });

  test("scroll wheel (BILRESA): tagged endpoints become wheel directions and numbered buttons", () => {
    const sw = (longPress: boolean) => ({ featureMap: { momentarySwitch: true, momentarySwitchMultiPress: true, momentarySwitchLongPress: longPress } });
    const tags = (n: string, ...rest: Record<string, unknown>[]) => ({ tagList: [{ mfgCode: null, namespaceId: 8, tag: 6, label: n }, ...rest] });
    const n: NodeSnapshot = { nodeId: "12", basic: {}, endpoints: [
      { number: 1, deviceTypes: [15], clusters: { switch: sw(false), descriptor: tags("1", { namespaceId: 67, tag: 3 }, { namespaceId: 67, tag: 8, label: "rotary" }) } },
      { number: 2, deviceTypes: [15], clusters: { switch: sw(false), descriptor: tags("1", { namespaceId: 67, tag: 4 }, { namespaceId: 67, tag: 8, label: "rotary" }) } },
      { number: 3, deviceTypes: [15], clusters: { switch: sw(true), descriptor: tags("1", { namespaceId: 67, tag: 2 }, { namespaceId: 67, tag: 8, label: "button" }) } },
      { number: 4, deviceTypes: [15], clusters: { switch: sw(true) } },
    ] };
    expect(mapEn(n).device.capabilities.map((c) => [c.externalId, c.name, c.attributes?.events])).toEqual([
      ["12/1/rotary", "Wheel 1 clockwise", ["rotate_cw"]],
      ["12/2/rotary", "Wheel 1 counter-clockwise", ["rotate_ccw"]],
      ["12/3/button", "Button 1", ["press", "double_press", "triple_press", "long_press", "long_release"]],
      ["12/4/button", "Button 4", ["press", "double_press", "triple_press", "long_press", "long_release"]],
    ]);
  });

  test("unmapped clusters become disabled raw capabilities; infrastructure stays out", () => {
    const clusters = {
      onOff: { onOff: true },
      ikeaAirPurifier: { featureMap: {}, clusterRevision: 1, filterLife: 80, mode: "auto", serial: 5n },
      identify: { identifyTime: 0 },
      emptyOne: { attributeList: [0] },
    };
    const n: NodeSnapshot = { nodeId: "13", basic: {}, endpoints: [{ number: 1, deviceTypes: [], clusters }] };
    const { device, bindings } = mapEn(n);
    expect(device.capabilities.map((c) => [c.externalId, c.name, c.type, c.diagnostic ?? false])).toEqual([
      ["13/1/switch", "Switch", "switch", false],
      ["13/1/raw_emptyOne", "Raw: Empty one", "sensor", true],
      ["13/1/raw_ikeaAirPurifier", "Raw: Ikea air purifier", "sensor", true],
    ]);
    expect(capabilityState(bindings[2]!, clusters)).toEqual({ value: 'filterLife=80; mode="auto"; serial="5"' });
    expect(capabilityState(bindings[1]!, clusters)).toBeUndefined();
    expect(parseCapId("13/1/raw_ikeaAirPurifier")).toEqual({ nodeId: "13", endpoint: 1, kind: "raw_ikeaAirPurifier" });
    // Secret-looking attributes never leave the plugin.
    const secret = { vendorNet: { networkKey: "abc", nested: { wifiPassphrase: "p" }, channel: 15 } };
    expect(capabilityState({ ...bindings[2]!, kind: "raw_vendorNet" }, secret)).toEqual({ value: 'channel=15; nested={"wifiPassphrase":"<redacted>"}; networkKey="<redacted>"' });
    // Long values are cut.
    const long = { big: { text: "x".repeat(600) } };
    const v = capabilityState({ ...bindings[2]!, kind: "raw_big" }, long)!.value as string;
    expect(v.length).toBe(500);
    expect(v.endsWith("…")).toBe(true);
    // Raw data alone does not make a device: a bare hub still says "Bridge".
    const hub: NodeSnapshot = { nodeId: "14", basic: {}, endpoints: [{ number: 1, deviceTypes: [DeviceType.Aggregator], clusters: { vendorThing: { a: 1 } } }] };
    expect(mapEn(hub).device.capabilities.map((c) => c.name)).toEqual(["Raw: Vendor thing", "Bridge"]);
  });

  test("generic switch with two endpoints has two event capabilities", () => {
    const sw = (multi: boolean) => ({
      switch: { featureMap: { momentarySwitch: true, momentarySwitchRelease: true, momentarySwitchLongPress: true, momentarySwitchMultiPress: multi } },
    });
    const n: NodeSnapshot = {
      nodeId: "11",
      basic: { productName: "Remote" },
      endpoints: [
        { number: 2, deviceTypes: [DeviceType.GenericSwitch], clusters: sw(false) },
        { number: 1, deviceTypes: [DeviceType.GenericSwitch], clusters: sw(true) },
      ],
    };
    const { device, bindings } = mapEn(n);
    expect(device.capabilities).toEqual([
      {
        externalId: "11/1/button",
        key: "1_button",
        name: "Button 1",
        type: "event",
        attributes: { events: ["press", "double_press", "triple_press", "long_press", "long_release"] },
      },
      { externalId: "11/2/button", key: "2_button", name: "Button 2", type: "event", attributes: { events: ["press", "long_press", "long_release"] } },
    ]);
    expect(capabilityState(bindings[0]!, sw(true))).toBeUndefined();
  });

  test("a battery power source is a capability even before it reports a percentage", () => {
    const clusters = { powerSource: { featureMap: { battery: true }, batPercentRemaining: null } };
    const n: NodeSnapshot = { nodeId: "8", basic: {}, endpoints: [{ number: 0, deviceTypes: [0x16, 0x11], clusters }] };
    const { device, bindings } = mapEn(n);
    expect(device.capabilities).toEqual([
      { externalId: "8/0/battery", key: "0_battery", name: "Battery", type: "sensor", displayHint: "battery", attributes: { unit: "%" } },
    ]);
    expect(capabilityState(bindings[0]!, clusters)).toBeUndefined();
    expect(capabilityState(bindings[0]!, { powerSource: { featureMap: { battery: true }, batPercentRemaining: 170 } })).toEqual({ value: 85 });
    // a mains power source is none
    expect(mapEn({ nodeId: "8", basic: {}, endpoints: [{ number: 0, deviceTypes: [], clusters: { powerSource: { featureMap: { wired: true } } } }] }).device.capabilities.map((c) => c.type)).toEqual(["generic"]);
  });

  test("a node with nothing mappable gets a generic capability", () => {
    const { device } = mapEn({ nodeId: "2", basic: { nodeLabel: "Odd" }, endpoints: [root] });
    expect(device.name).toBe("Odd");
    expect(device.capabilities).toEqual([{ externalId: "2/0/generic", key: "0_generic", name: "Generic", type: "generic" }]);
  });
});

describe("parseCapId", () => {
  test("round trip and rejects", () => {
    expect(parseCapId("7/1/light")).toEqual({ nodeId: "7", endpoint: 1, kind: "light" });
    expect(parseCapId("7/1/nope")).toBeUndefined();
    expect(parseCapId("x/1/light")).toBeUndefined();
  });
});

describe("planCommand", () => {
  const n = light();
  const { bindings } = mapEn(n);
  const b = bindings[0]!;
  const clusters = n.endpoints[1]!.clusters;

  test("on/off/toggle", () => {
    expect(planCommand(b, "turn_on", {}, clusters).ops).toEqual([{ op: "invoke", cluster: "onOff", command: "on" }]);
    expect(planCommand(b, "toggle", {}, clusters).ops[0]).toMatchObject({ command: "toggle" });
  });

  test("brightness round-trips through the memo", () => {
    const p = planCommand(b, "set_brightness", { value: 33.3 }, clusters);
    expect(p.ops[0]).toMatchObject({ cluster: "levelControl", command: "moveToLevelWithOnOff", request: { level: 85 } });
    const st = capabilityState(b, { ...clusters, levelControl: { currentLevel: 85 } }, p.memo);
    expect(st?.brightness).toBe(33.3);
    // another level: computed, not the memo
    expect(capabilityState(b, { ...clusters, levelControl: { currentLevel: 254 } }, p.memo)?.brightness).toBe(100);
  });

  test("color temperature in Kelvin round-trips", () => {
    const p = planCommand(b, "set_color_temp", { kelvin: 2700 }, clusters);
    expect(p.ops[0]).toMatchObject({ command: "moveToColorTemperature", request: { colorTemperatureMireds: 370 } });
    expect(capabilityState(b, clusters, p.memo)?.color_temp).toBe(2700);
  });

  test("colour via hue/saturation", () => {
    const p = planCommand(b, "set_color", { rgb: "#FF0000" }, clusters);
    expect(p.ops[0]).toMatchObject({ command: "moveToHueAndSaturation", request: { hue: 0, saturation: 254 } });
    const cc = { ...clusters.colorControl, colorMode: 0, currentHue: 0, currentSaturation: 254 };
    expect(capabilityState(b, { ...clusters, colorControl: cc }, p.memo)?.color).toBe("#ff0000");
  });

  test("bad arguments and unknown commands", () => {
    expect(() => planCommand(b, "set_brightness", { value: "x" }, clusters)).toThrow(/number/);
    expect(() => planCommand(b, "set_color", { rgb: "red" }, clusters)).toThrow(/rrggbb/);
    expect(() => planCommand(b, "lock", {}, clusters)).toThrow(/not supported/);
  });

  test("lock commands", () => {
    const lb = { capId: "9/1/lock", nodeId: "9", endpoint: 1, kind: "lock" as const, type: "lock" };
    expect(planCommand(lb, "lock", {}, {}).ops).toEqual([{ op: "invoke", cluster: "doorLock", command: "lockDoor", request: {} }]);
    expect(planCommand(lb, "unlock", {}, {}).ops[0]).toMatchObject({ command: "unlockDoor" });
    expect(() => planCommand(lb, "open", {}, {})).toThrow(/cannot unlatch/);
    // With unbolting: unlock only unbolts, open pulls the latch.
    const ub = { doorLock: { featureMap: { unbolting: true } } };
    expect(planCommand(lb, "unlock", {}, ub).ops[0]).toMatchObject({ command: "unboltDoor" });
    expect(planCommand(lb, "open", {}, ub).ops[0]).toMatchObject({ command: "unlockDoor" });
  });

  test("battery: percent plus replace hint, charge level and voltage", () => {
    const { bindings } = mapEn({ nodeId: "6", basic: {}, endpoints: [{ number: 0, deviceTypes: [], clusters: { powerSource: { featureMap: { battery: true } } } }] } as never);
    const b = bindings.find((x) => x.kind === "battery")!;
    expect(capabilityState(b, { powerSource: { batPercentRemaining: 30, batReplacementNeeded: true, batChargeLevel: 1, batVoltage: 2950 } })).toEqual({
      value: 15,
      replace: true,
      charge_level: "warning",
      voltage: 2.95,
    });
  });

  test("a water leak detector is shown as water, true means a leak", () => {
    const { device, bindings } = mapEn({ nodeId: "5", basic: { productName: "Leak" }, endpoints: [{ number: 1, deviceTypes: [DeviceType.WaterLeakDetector], clusters: { booleanState: { stateValue: true }, descriptor: { deviceTypeList: [{ deviceType: DeviceType.WaterLeakDetector }] } } }] } as never);
    expect(device.capabilities[0]).toMatchObject({ type: "binary_sensor", displayHint: "water" });
    expect(capabilityState(bindings[0]!, { booleanState: { stateValue: true }, descriptor: { deviceTypeList: [{ deviceType: DeviceType.WaterLeakDetector }] } })).toEqual({ on: true });
  });

  test("a hub that only bridges is named Bridge", () => {
    const { device } = mapEn({ nodeId: "1", basic: { productName: "Aqara Hub M3" }, endpoints: [{ number: 1, deviceTypes: [DeviceType.Aggregator], clusters: {} }] } as never);
    expect(device.capabilities).toEqual([{ externalId: "1/0/generic", key: "0_generic", name: "Bridge", type: "generic" }]);
  });

  test("a lock shows all it reports: door, auto-relock, volume, mode", () => {
    const doorLock = { lockState: 1, doorState: 1, autoRelockTime: 30, soundVolume: 1, operatingMode: 0, featureMap: { doorPositionSensor: true } };
    const { device, bindings } = mapEn({ nodeId: "9", basic: { productName: "Lock" }, endpoints: [{ number: 1, deviceTypes: [DeviceType.DoorLock], clusters: { doorLock } }] } as never);
    expect(device.capabilities.map((c) => [c.key, c.type])).toEqual([
      ["1_lock", "lock"],
      ["1_door_state", "binary_sensor"],
      ["1_lock_event", "event"],
      ["1_auto_relock", "sensor"],
      ["1_sound_volume", "select"],
      ["1_operating_mode", "sensor"],
    ]);
    const state = (kind: string) => capabilityState(bindings.find((b) => b.kind === kind)!, { doorLock });
    expect(state("door_state")).toEqual({ on: false, door_state: "closed" });
    expect(state("auto_relock")).toEqual({ value: 30 });
    expect(state("sound_volume")).toEqual({ option: "low" });
    expect(state("operating_mode")).toEqual({ value: "normal" });
    const b = (kind: string) => bindings.find((x) => x.kind === kind)!;
    // Auto-relock and mode decide whether the door stays open: read-only.
    expect(() => planCommand(b("auto_relock"), "set_value", { value: 0 }, { doorLock })).toThrow();
    expect(() => planCommand(b("operating_mode"), "select_option", { option: "passage" }, { doorLock })).toThrow();
    expect(planCommand(b("sound_volume"), "select_option", { option: "silent" }, { doorLock }).ops).toEqual([{ op: "write", cluster: "doorLock", values: { soundVolume: 0 } }]);
    // Matter: 0 silent, 1 low, 2 high, 3 medium.
    for (const [option, value] of [["low", 1], ["high", 2], ["medium", 3]] as const) {
      expect(planCommand(b("sound_volume"), "select_option", { option }, { doorLock }).ops[0]).toMatchObject({ values: { soundVolume: value } });
      expect(capabilityState(b("sound_volume"), { doorLock: { soundVolume: value } })).toEqual({ option });
    }
    expect(() => planCommand(b("sound_volume"), "select_option", { option: "toString" }, { doorLock })).toThrow(/unknown option/);
    // Only "closed" is closed: jammed (2) and error (4) are not.
    for (const d of [2, 4]) expect(capabilityState(b("door_state"), { doorLock: { doorState: d } })).toMatchObject({ on: true });
    expect(() => planCommand(b("sound_volume"), "select_option", { option: "party" }, { doorLock })).toThrow(/unknown option/);
  });

  test("a lock with unbolting offers unlatching", () => {
    const { device } = mapEn({
      nodeId: "9",
      basic: { productName: "Lock" },
      endpoints: [{ number: 1, deviceTypes: [DeviceType.DoorLock], clusters: { doorLock: { lockState: 1, featureMap: { unbolting: true } } } }],
    } as never);
    expect(device.capabilities[0]).toMatchObject({ type: "lock", attributes: { unlatch: true } });
  });
});
