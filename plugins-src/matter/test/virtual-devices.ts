// Virtual Matter devices for the integration test (make test-matter). One
// process runs one device as a matter.js ServerNode; the Go test drives it:
//
//   node build/test/virtual-devices.js <kind> <storageDir> <port> <passcode> <discriminator> [pressOnStart]
//
// pressOnStart (switch only): presses the button that often before the node
// goes online, so the events exist before any controller can subscribe.
//
// kind: light | lock | switch | sensor. stdout: one JSON object per line
// ({"ready":true,"manualCode":"…"}, {"onOff":true}, {"locked":true},
// {"fabrics":n}); stdin: one command per line ({"press":2} presses the
// switch twice quickly, {"long":true} holds it, {"temperature":2150} sets
// the sensor, {"locked":false} changes the lock locally, {"exit":true} stops
// the device).
import { config } from "@matter/nodejs/config";
import { createInterface } from "node:readline";

const [kind, storageDir, portArg, passcodeArg, discriminatorArg, pressOnStartArg] = process.argv.slice(2);
if (!kind || !storageDir || !portArg || !passcodeArg || !discriminatorArg) {
  console.error("usage: virtual-devices <light|lock|switch|sensor> <storageDir> <port> <passcode> <discriminator>");
  process.exit(2);
}
config.defaultStoragePath = storageDir;
config.loadProcessArgv = false;
config.loadProcessEnv = false;
config.loadConfigFile = false;
config.trapProcessSignals = false;

const { Logger, LogLevel, Millis, ServerNode, VendorId } = await import("@matter/main");
const { OnOffLightDevice } = await import("@matter/main/devices/on-off-light");
const { DoorLockDevice } = await import("@matter/main/devices/door-lock");
const { GenericSwitchDevice } = await import("@matter/main/devices/generic-switch");
const { TemperatureSensorDevice } = await import("@matter/main/devices/temperature-sensor");
const { SwitchServer } = await import("@matter/main/behaviors/switch");
const { DoorLockServer } = await import("@matter/main/behaviors/door-lock");
const { DoorLock } = await import("@matter/main/clusters/door-lock");

Logger.level = LogLevel.WARN;

const emit = (o: object) => process.stdout.write(JSON.stringify(o) + "\n");

const productIds: Record<string, number> = { light: 0x8001, lock: 0x8002, switch: 0x8003, sensor: 0x8004 };
const productId = productIds[kind];
if (productId === undefined) {
  console.error(`unknown kind ${kind}`);
  process.exit(2);
}

const node = await ServerNode.create({
  id: `virtual-${kind}`,
  network: { port: Number(portArg) },
  commissioning: { passcode: Number(passcodeArg), discriminator: Number(discriminatorArg) },
  productDescription: { name: `Virtual ${kind}` },
  basicInformation: {
    vendorName: "Smarthome Test",
    vendorId: VendorId(0xfff1),
    nodeLabel: `Virtual ${kind}`,
    productName: `Virtual ${kind}`,
    productLabel: `Virtual ${kind}`,
    productId,
    serialNumber: `SN-${kind}-0001`,
    hardwareVersion: 1,
    softwareVersion: 1,
    uniqueId: `uid-${kind}-0001`,
  },
});

// Types of the endpoints differ per kind; the test only needs their events and state.
let endpoint: any;
switch (kind) {
  case "light":
    endpoint = await node.add(OnOffLightDevice, { id: "light" });
    endpoint.events.onOff.onOff$Changed.on((v: boolean) => emit({ onOff: v }));
    break;
  case "lock": {
    endpoint = await node.add(
      DoorLockDevice.with(DoorLockServer),
      {
        id: "lock",
        doorLock: {
          lockState: DoorLock.LockState.Locked,
          lockType: DoorLock.LockType.DeadBolt,
          actuatorEnabled: true,
          operatingMode: DoorLock.OperatingMode.Normal,
        },
      } as any,
    );
    endpoint.events.doorLock.lockState$Changed.on((v: number) => emit({ locked: v === DoorLock.LockState.Locked }));
    break;
  }
  case "switch":
    endpoint = await node.add(
      GenericSwitchDevice.with(
        SwitchServer.with("MomentarySwitch", "MomentarySwitchRelease", "MomentarySwitchLongPress", "MomentarySwitchMultiPress"),
      ),
      {
        id: "button",
        switch: { numberOfPositions: 2, multiPressMax: 3, longPressDelay: Millis(800), multiPressDelay: Millis(400) },
      } as any,
    );
    break;
  case "sensor":
    endpoint = await node.add(TemperatureSensorDevice, { id: "temp", temperatureMeasurement: { measuredValue: 2000 } } as any);
    break;
}

node.events.commissioning.fabricsChanged.on(() => {
  emit({ fabrics: Object.keys(node.state.commissioning.fabrics).length });
});

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

async function press(times: number): Promise<void> {
  for (let i = 0; i < times; i++) {
    await endpoint.set({ switch: { rawPosition: 1 } });
    await sleep(60);
    await endpoint.set({ switch: { rawPosition: 0 } });
    await sleep(120);
  }
}

createInterface({ input: process.stdin }).on("line", (line) => {
  let cmd: any;
  try {
    cmd = JSON.parse(line);
  } catch {
    return;
  }
  void (async () => {
    try {
      if (cmd.exit) {
        await node.close();
        process.exit(0);
      }
      if (typeof cmd.press === "number") await press(cmd.press);
      if (cmd.long) {
        await endpoint.set({ switch: { rawPosition: 1 } });
        await sleep(1200);
        await endpoint.set({ switch: { rawPosition: 0 } });
      }
      if (typeof cmd.locked === "boolean")
        await endpoint.set({ doorLock: { lockState: cmd.locked ? DoorLock.LockState.Locked : DoorLock.LockState.Unlocked } });
      if (typeof cmd.temperature === "number") await endpoint.set({ temperatureMeasurement: { measuredValue: cmd.temperature } });
      emit({ done: cmd });
    } catch (e) {
      emit({ error: String(e) });
    }
  })();
});

const pressOnStart = Number(pressOnStartArg ?? 0);
if (kind === "switch" && pressOnStart > 0) {
  await press(pressOnStart);
  await sleep(1000); // multiPressDelay: the sequence completes before going online
}

await node.start();
emit({
  ready: true,
  manualCode: node.state.commissioning.pairingCodes.manualPairingCode,
  qrCode: node.state.commissioning.pairingCodes.qrPairingCode,
  fabrics: Object.keys(node.state.commissioning.fabrics).length,
});
