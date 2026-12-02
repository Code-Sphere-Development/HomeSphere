// Types and constants of the plugin SDK. The string values are the same as
// in the Go SDK (sdk/go/pluginsdk).
import type { Client } from "./client.js";

/** Protocol constants. */
export const ProtocolVersion = 1;
/** Bytes per protocol message. */
export const MaxMessageSize = 8 << 20;
/** Bytes per snapshot image. */
export const MaxSnapshotSize = 4 << 20;

/** Environment variables set by the core. */
export const EnvSocket = "SMARTHOME_PLUGIN_SOCKET";
export const EnvData = "SMARTHOME_PLUGIN_DATA";
export const EnvID = "SMARTHOME_PLUGIN_ID";

/** Whether a capability can currently be reached. */
export type Availability = "available" | "unavailable" | "unknown";

/** Log levels of Client.log. */
export type LogLevel = "debug" | "info" | "warn" | "error";

/** Availability reasons for Client.stateWithReason; any other text is shown as is. */
export const ReasonNoResponse = "no_response";
export const ReasonLeftNetwork = "left_network";
export const ReasonBatteryEmpty = "battery_empty";
export const ReasonCoordinatorOffline = "coordinator_offline";
export const ReasonBridgeOffline = "bridge_offline";
export const ReasonInterviewFailed = "interview_failed";

/** Capability types (Capability.type). */
export const TypeSwitch = "switch";
export const TypeLight = "light";
export const TypeLock = "lock";
export const TypeCover = "cover";
export const TypeClimate = "climate";
export const TypeFan = "fan";
export const TypeVacuum = "vacuum";
export const TypeAlarm = "alarm";
export const TypeSensor = "sensor";
export const TypeBinarySensor = "binary_sensor";
export const TypeNumber = "number";
export const TypeSelect = "select";
export const TypeCamera = "camera";
export const TypeMediaPlayer = "media_player";
export const TypeButton = "button";
export const TypeText = "text";
export const TypeEvent = "event";
export const TypeGeneric = "generic";

/**
 * Event names reported with capabilities of type TypeEvent (state key
 * "event"); vendor specific names may be passed through unchanged.
 */
export const EventPress = "press";
export const EventDoublePress = "double_press";
export const EventTriplePress = "triple_press";
export const EventLongPress = "long_press";
export const EventLongRelease = "long_release";

/** One identifying property of a device; kind is mac, ieee, serial, matter, name or ip. */
export interface Identifier {
  kind: string;
  value: string;
}

/** One controllable or observable aspect of a device. */
export interface Capability {
  externalId: string;
  key: string;
  name: string;
  /** One of the Type constants; cannot change for a capability. */
  type: string;
  /** Suggests how to show the capability. */
  displayHint?: string;
  confirmsState?: boolean;
  /** Raw data or counters: the core creates it disabled; an administrator can enable it. */
  diagnostic?: boolean;
  /** Type-specific details (e.g. ranges), encoded as a JSON object. */
  attributes?: Record<string, unknown>;
}

/** A device with all its capabilities; capabilities left out are removed. */
export interface Device {
  externalId: string;
  name: string;
  manufacturer?: string;
  model?: string;
  suggestedArea?: string;
  /** The floor of the suggested area and its level (basement -1, ground 0, first 1 …). */
  suggestedFloor?: string;
  suggestedFloorLevel?: number;
  identifiers?: Identifier[];
  capabilities: Capability[];
}

/** Passed to every handler call; the signal aborts on Shutdown or SIGTERM/SIGINT. */
export interface Context {
  readonly signal: AbortSignal;
}

/** Error with a snake_case code the core understands. */
export class PluginError extends Error {
  readonly code: string;
  constructor(code: string, message: string) {
    super(message);
    this.name = "PluginError";
    this.code = code;
  }
}

/** Says the device cannot be reached. */
export const ErrUnavailable = new PluginError("unavailable", "device unavailable");

/** Kinds of live video sources. */
export const StreamRTSP = "rtsp";
export const StreamHLS = "hls";
export const StreamMJPEG = "mjpeg";
export const StreamWebRTCWHEP = "webrtc-whep";

/**
 * Where the core can pull the live video of a camera from. `url` must use
 * rtsp:// for `rtsp` and http(s):// for the other kinds; the core keeps it to
 * itself. No `expiresAt`: no expiry.
 */
export interface StreamSource {
  url: string;
  kind: typeof StreamRTSP | typeof StreamHLS | typeof StreamMJPEG | typeof StreamWebRTCWHEP;
  expiresAt?: Date;
}

/**
 * Implemented by a plugin; see README.md for when each method is called.
 * Command, action, snapshot and stream calls run concurrently; the core waits 10
 * seconds for the answer.
 */
export interface Handler {
  start(ctx: Context, client: Client, config: unknown): Promise<void>;
  command(ctx: Context, extCapId: string, name: string, args: Record<string, unknown>): Promise<void>;
  action(ctx: Context, action: string, payload: unknown): Promise<unknown>;
  snapshot?(ctx: Context, extCapId: string): Promise<{ image: Uint8Array; contentType: string }>;
  /** Optional: live video; without it stream requests are answered "unsupported". */
  stream?(ctx: Context, extCapId: string): Promise<StreamSource>;
  configChanged(ctx: Context, config: unknown): Promise<void>;
}

/** Code and message reported to the core for a failed handler call. */
export function errorCode(err: unknown): { code: string; message: string } {
  if (err instanceof PluginError) {
    return { code: err.code, message: err.message };
  }
  return { code: "plugin_error", message: err instanceof Error ? err.message : String(err) };
}
