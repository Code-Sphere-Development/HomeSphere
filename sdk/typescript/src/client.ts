import { Availability as PbAvailability, type PluginMessage } from "./gen/plugin/v1/plugin.js";
import type { Availability, Device, LogLevel } from "./types.js";

const availabilities: Record<Availability, PbAvailability> = {
  available: PbAvailability.AVAILABILITY_AVAILABLE,
  unavailable: PbAvailability.AVAILABILITY_UNAVAILABLE,
  unknown: PbAvailability.AVAILABILITY_UNKNOWN,
};

/** The core's MQTT broker access; only plugins that declare needs: [mqtt] get it. */
export interface MqttAccess {
  url: string;
  username: string;
  password: string;
}

/** Sends reports to the core. Created by run(); plugins get it in Handler.start. */
export class Client {
  private isReady = false;

  /** @internal */
  constructor(
    private readonly send: (m: PluginMessage) => Promise<void>,
    private readonly sysLocale: string,
    /** MQTT broker access, undefined unless the manifest declares needs: [mqtt]. */
    readonly mqtt: MqttAccess | undefined,
  ) {}

  /** The system language sent by the core ("de" or "en"). */
  get locale(): string {
    return this.sysLocale;
  }

  /** The plugin's private data directory (SMARTHOME_PLUGIN_DATA). */
  get dataDir(): string {
    return process.env.SMARTHOME_PLUGIN_DATA ?? "";
  }

  /** @internal Whether ready() was called. */
  get wasReady(): boolean {
    return this.isReady;
  }

  /** Reports a device with all its capabilities. */
  async upsertDevice(d: Device): Promise<void> {
    await this.send({
      upsertDevice: {
        device: {
          externalId: d.externalId,
          name: d.name,
          manufacturer: d.manufacturer ?? "",
          model: d.model ?? "",
          suggestedArea: d.suggestedArea ?? "",
          suggestedFloor: d.suggestedFloor ?? "",
          suggestedFloorLevel: d.suggestedFloorLevel ?? 0,
          identifiers: (d.identifiers ?? []).map((i) => ({ kind: i.kind, value: i.value })),
          capabilities: d.capabilities.map((c) => ({
            externalId: c.externalId,
            key: c.key,
            name: c.name,
            type: c.type,
            displayHint: c.displayHint ?? "",
            confirmsState: c.confirmsState ?? false,
            diagnostic: c.diagnostic ?? false,
            attributesJson: c.attributes && Object.keys(c.attributes).length > 0 ? JSON.stringify(c.attributes) : "",
          })),
        },
      },
    });
  }

  /** Removes a device reported before. */
  async removeDevice(extId: string): Promise<void> {
    await this.send({ removeDevice: { externalDeviceId: extId } });
  }

  /**
   * Reports the state of a capability. reported is encoded as a JSON object;
   * undefined keeps the last reported value.
   */
  state(extCapId: string, avail: Availability, reported?: object): Promise<void> {
    return this.stateWithReason(extCapId, avail, "", reported);
  }

  /**
   * state() with the reason a capability is unavailable (one of the Reason
   * constants or free text); the core ignores it unless avail is "unavailable".
   */
  async stateWithReason(extCapId: string, avail: Availability, reason: string, reported?: object): Promise<void> {
    const a = availabilities[avail];
    if (a === undefined) {
      throw new Error(`pluginsdk: invalid availability "${String(avail)}"`);
    }
    await this.send({
      stateUpdate: {
        externalCapabilityId: extCapId,
        availability: a,
        reportedJson: reported === undefined ? "" : JSON.stringify(reported),
        at: new Date(),
        availabilityReason: reason,
      },
    });
  }

  /** Tells the core the plugin accepts commands; run() calls it after start unless start did. */
  async ready(): Promise<void> {
    this.isReady = true;
    await this.send({ ready: {} });
  }

  /** Sends a log line to the core. Never log secrets. */
  log(level: LogLevel, msg: string): void {
    this.send({ log: { level, message: msg } }).catch(() => {});
  }
}
