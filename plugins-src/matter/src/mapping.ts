// Matter node -> core device. Pure: works on a plain snapshot of the node's
// cached state (see controller.ts), so it can be tested without matter.js.
//
// One capability per endpoint and kind, external ID <nodeId>/<endpoint>/<kind>;
// the device's external ID is the node ID. Cluster state is converted to the
// state keys of sdk/go/pluginsdk (on, brightness 0-100, color_temp in Kelvin,
// color "#rrggbb", locked, position, mode, target_temperature, percentage,
// value; event capabilities only {event, seq}).
import {
  PluginError,
  TypeBinarySensor,
  TypeClimate,
  TypeCover,
  TypeEvent,
  TypeFan,
  TypeGeneric,
  TypeLight,
  TypeLock,
  TypeSelect,
  TypeSensor,
  TypeSwitch,
  type Capability,
  type Device,
  type Identifier,
} from "@smarthome/plugin-sdk";
import { hexToHS, hexToXY, hsToHex, isHexColor, xyToHex } from "./color.js";
import { buttonEvents, EventRotateCCW, EventRotateCW, lockEvents } from "./events.js";

/** State of the clusters of one endpoint, keyed by matter.js behavior ID (onOff, levelControl, …). */
export type Clusters = Record<string, Record<string, unknown> | undefined>;

export interface EndpointSnapshot {
  number: number;
  deviceTypes: number[];
  clusters: Clusters;
}

export interface NodeSnapshot {
  /** Operational node ID as a decimal string. */
  nodeId: string;
  /** BasicInformation state of the root endpoint. */
  basic: Record<string, unknown>;
  endpoints: EndpointSnapshot[];
}

/** Matter device type IDs the mapping distinguishes. */
export const DeviceType = {
  OnOffLight: 0x0100,
  DimmableLight: 0x0101,
  ColorTemperatureLight: 0x010c,
  ExtendedColorLight: 0x010d,
  MountedDimmableLoadControl: 0x0110,
  ContactSensor: 0x0015,
  GenericSwitch: 0x000f,
  DoorLock: 0x000a,
  TemperatureSensor: 0x0302,
  Aggregator: 0x000e,
  WaterLeakDetector: 0x0043,
  RainSensor: 0x0044,
} as const;

const lightTypes = new Set<number>([
  DeviceType.OnOffLight,
  DeviceType.DimmableLight,
  DeviceType.ColorTemperatureLight,
  DeviceType.ExtendedColorLight,
  DeviceType.MountedDimmableLoadControl,
]);

/** Clusters the mapping reads; every other cluster of a snapshot becomes a raw diagnostic capability. */
export const mappedClusters = new Set([
  "descriptor",
  "onOff",
  "levelControl",
  "colorControl",
  "doorLock",
  "windowCovering",
  "thermostat",
  "fanControl",
  "temperatureMeasurement",
  "relativeHumidityMeasurement",
  "illuminanceMeasurement",
  "pressureMeasurement",
  "flowMeasurement",
  "airQuality",
  "smokeCoAlarm",
  "wiFiNetworkDiagnostics",
  "threadNetworkDiagnostics",
  "occupancySensing",
  "booleanState",
  "powerSource",
  "electricalPowerMeasurement",
  "electricalEnergyMeasurement",
  "switch",
  "bridgedDeviceBasicInformation", // reachable of bridged devices
]);

/**
 * Commissioning, security, time and housekeeping clusters: not device data,
 * so neither snapshotted nor shown (BasicInformation is read on its own).
 */
export const infrastructureClusters = new Set([
  "accessControl",
  "administratorCommissioning",
  "basicInformation",
  "binding",
  "diagnosticLogs",
  "ethernetNetworkDiagnostics",
  "fixedLabel",
  "generalCommissioning",
  "generalDiagnostics",
  "groupKeyManagement",
  "groups",
  "icdManagement",
  "identify",
  "localizationConfiguration",
  "networkCommissioning",
  "operationalCredentials",
  "otaSoftwareUpdateProvider",
  "otaSoftwareUpdateRequestor",
  "powerSourceConfiguration",
  "scenesManagement",
  "softwareDiagnostics",
  "timeFormatLocalization",
  "timeSynchronization",
  "unitLocalization",
  "userLabel",
  // Network and fabric credentials (hubs, border routers): never read out.
  "wiFiNetworkManagement",
  "threadBorderRouterManagement",
  "threadNetworkDirectory",
  "commissionerControl",
  "jointFabricAdministrator",
  "jointFabricDatastore",
  "tlsCertificateManagement",
  "tlsClientManagement",
]);

/** Attribute names that may carry secrets or network credentials: redacted in raw data. */
const secretAttribute = /key|secret|pass|credential|dataset|cert|token|pin|ssid|psk/i;

/** A deep copy with secret-looking attributes replaced by "<redacted>" (raw data, node details). */
export function redactSecrets(v: unknown, depth = 0): unknown {
  if (v === null || typeof v !== "object" || depth > 8 || ArrayBuffer.isView(v)) return v;
  if (Array.isArray(v)) return v.map((x) => redactSecrets(x, depth + 1));
  const out: Record<string, unknown> = {};
  for (const [k, x] of Object.entries(v)) out[k] = secretAttribute.test(k) ? "<redacted>" : redactSecrets(x, depth + 1);
  return out;
}

/** Kind of the raw capability of a cluster nothing maps. */
export type RawKind = `raw_${string}`;
const rawPrefix = "raw_";

/** Capability kinds (last part of the external capability ID). */
export type Kind =
  | "light"
  | "switch"
  | "lock"
  | "cover"
  | "climate"
  | "fan"
  | "temperature"
  | "humidity"
  | "illuminance"
  | "pressure"
  | "flow"
  | "air_quality"
  | "occupancy"
  | "smoke"
  | "co"
  | "contact"
  | "battery"
  | "door_state"
  | "auto_relock"
  | "sound_volume"
  | "operating_mode"
  | "power"
  | "energy"
  | "button"
  | "lock_event"
  | "rotary"
  | "rssi"
  | "generic"
  | RawKind;

/** Links a capability to the endpoint and clusters behind it. */
export interface Binding {
  capId: string;
  nodeId: string;
  endpoint: number;
  kind: Kind;
  type: string;
}

/** Display names by kind, in the system language ("de" is the default). */
const titles: Record<Exclude<Kind, RawKind>, { de: string; en: string }> = {
  light: { de: "Licht", en: "Light" },
  switch: { de: "Schalter", en: "Switch" },
  lock: { de: "Schloss", en: "Lock" },
  cover: { de: "Rollo", en: "Cover" },
  climate: { de: "Thermostat", en: "Climate" },
  fan: { de: "Ventilator", en: "Fan" },
  temperature: { de: "Temperatur", en: "Temperature" },
  humidity: { de: "Luftfeuchtigkeit", en: "Humidity" },
  illuminance: { de: "Helligkeit", en: "Illuminance" },
  pressure: { de: "Luftdruck", en: "Pressure" },
  flow: { de: "Durchfluss", en: "Flow" },
  air_quality: { de: "Luftqualität", en: "Air quality" },
  occupancy: { de: "Bewegung", en: "Occupancy" },
  smoke: { de: "Rauch", en: "Smoke" },
  co: { de: "Kohlenmonoxid", en: "Carbon monoxide" },
  contact: { de: "Kontakt", en: "Contact" },
  battery: { de: "Batterie", en: "Battery" },
  door_state: { de: "Türzustand", en: "Door" },
  auto_relock: { de: "Automatische Verriegelung", en: "Auto-relock time" },
  sound_volume: { de: "Lautstärke", en: "Sound volume" },
  operating_mode: { de: "Betriebsmodus", en: "Operating mode" },
  power: { de: "Leistung", en: "Power" },
  energy: { de: "Energie", en: "Energy" },
  button: { de: "Taste", en: "Button" },
  lock_event: { de: "Schlossereignisse", en: "Lock events" },
  rotary: { de: "Rad", en: "Wheel" },
  rssi: { de: "Signalstärke", en: "Signal strength" },
  generic: { de: "Allgemein", en: "Generic" },
};

/** The supported languages of names; anything else is German, the system default. */
export type Locale = "de" | "en";
const pick = (t: { de: string; en: string }, loc: Locale) => (loc === "en" ? t.en : t.de);
const words = {
  raw: { de: "Rohdaten", en: "Raw" },
  bridge: { de: "Bridge", en: "Bridge" },
  clockwise: { de: "im Uhrzeigersinn", en: "clockwise" },
  counterClockwise: { de: "gegen den Uhrzeigersinn", en: "counter-clockwise" },
};

/**
 * Display texts of raw enum values ("value_labels" for sensor values and
 * select options, "mode_labels" for climate modes). The state keeps the raw
 * value; only the attribute carries the text in the system language.
 */
const valueLabels: Record<string, { de: string; en: string }> = {
  silent: { de: "Stumm", en: "Silent" }, low: { de: "Leise", en: "Low" }, medium: { de: "Mittel", en: "Medium" }, high: { de: "Laut", en: "High" },
  good: { de: "Gut", en: "Good" }, fair: { de: "Ordentlich", en: "Fair" }, moderate: { de: "Mäßig", en: "Moderate" },
  poor: { de: "Schlecht", en: "Poor" }, very_poor: { de: "Sehr schlecht", en: "Very poor" }, extremely_poor: { de: "Extrem schlecht", en: "Extremely poor" },
  normal: { de: "Normal", en: "Normal" }, vacation: { de: "Urlaub", en: "Vacation" }, privacy: { de: "Privat", en: "Privacy" },
  no_remote_lock_unlock: { de: "Kein Fernzugriff", en: "No remote lock/unlock" }, passage: { de: "Durchgang", en: "Passage" },
  off: { de: "Aus", en: "Off" }, heat: { de: "Heizen", en: "Heat" }, cool: { de: "Kühlen", en: "Cool" }, auto: { de: "Automatisch", en: "Auto" },
  emergency_heat: { de: "Notheizung", en: "Emergency heat" }, precooling: { de: "Vorkühlen", en: "Precooling" },
  fan_only: { de: "Nur Lüfter", en: "Fan only" }, dry: { de: "Entfeuchten", en: "Dry" }, sleep: { de: "Schlafen", en: "Sleep" },
};

/** Labels for raw values in the system language; unknown values stay out (the UI shows them as they are). */
export function labelsFor(values: readonly string[], loc: Locale): Record<string, string> {
  const out: Record<string, string> = {};
  for (const v of values) {
    const l = valueLabels[v];
    if (l) out[v] = pick(l, loc);
  }
  return out;
}

/** A cluster id as readable text: "ikeaAirPurifier" -> "Ikea air purifier". */
export function humanizeId(id: string): string {
  const s = id.replace(/([a-z0-9])([A-Z])/g, "$1 $2").toLowerCase();
  return s.charAt(0).toUpperCase() + s.slice(1);
}


// Semantic tags (Descriptor TagList): namespace 0x08 "Common Number" numbers
// a group of controls, namespace 0x43 "Switches" says Up (3) / Down (4); a
// manufacturer label "rotary" marks a scroll wheel (IKEA BILRESA).
const nsCommonNumber = 0x08;
const nsSwitches = 0x43;

/** What the tags of a switch endpoint say: the wheel direction and a name. */
function switchTags(ep: EndpointSnapshot, loc: Locale): { rotation?: string; name?: string } {
  const list = ep.clusters.descriptor?.tagList;
  if (!Array.isArray(list)) return {};
  const tags = list.filter((t): t is Record<string, unknown> => !!t && typeof t === "object");
  const has = (ns: number, tag: number) => tags.some((t) => t.namespaceId === ns && t.tag === tag);
  const rotary = tags.some((t) => t.namespaceId === nsSwitches && typeof t.label === "string" && t.label.toLowerCase() === "rotary");
  const group = tags.find((t) => t.namespaceId === nsCommonNumber);
  const num = typeof group?.label === "string" && group.label !== "" ? group.label : group ? String(group.tag) : "";
  if (rotary && (has(nsSwitches, 3) || has(nsSwitches, 4))) {
    const cw = has(nsSwitches, 3);
    return { rotation: cw ? EventRotateCW : EventRotateCCW, name: `${pick(titles.rotary, loc)}${num ? ` ${num}` : ""} ${pick(cw ? words.clockwise : words.counterClockwise, loc)}` };
  }
  return num ? { name: `${pick(titles.button, loc)} ${num}` } : {};
}

// Average RSSI above this is not a real Thread link (the IKEA BILRESA reports
// -10 dBm next to a last RSSI of -75): the last RSSI counts then.
const plausibleRssiMax = -20;

// Global attributes of every cluster: no device data.
const globalAttributes = new Set(["attributeList", "acceptedCommandList", "generatedCommandList", "eventList", "featureMap", "clusterRevision"]);
const rawMaxLength = 500;

/** A cluster's attributes as one line ("a=1; b=\"x\""), shortened; undefined without any. */
function rawSummary(raw: Record<string, unknown> | undefined): string | undefined {
  if (!raw) return undefined;
  const cluster = redactSecrets(raw) as Record<string, unknown>;
  const parts = Object.keys(cluster)
    .filter((k) => !globalAttributes.has(k) && cluster[k] !== undefined)
    .sort()
    .map((k) => `${k}=${JSON.stringify(cluster[k], (_k, v) => (typeof v === "bigint" ? v.toString() : ArrayBuffer.isView(v) ? "<bytes>" : v))}`);
  if (parts.length === 0) return undefined;
  const line = parts.join("; ");
  return line.length > rawMaxLength ? `${line.slice(0, rawMaxLength - 1)}…` : line;
}

/** The strongest link of a Thread neighbour table (average, else last RSSI). */
function bestNeighbourRssi(table: unknown): number | undefined {
  if (!Array.isArray(table)) return undefined;
  let best: number | undefined;
  for (const n of table) {
    if (!n || typeof n !== "object") continue;
    const e = n as Record<string, unknown>;
    const avg = num(e.averageRssi);
    const v = avg !== undefined && avg <= plausibleRssiMax ? avg : num(e.lastRssi);
    if (v !== undefined && (best === undefined || v > best)) best = v;
  }
  return best;
}

/** SmokeCoAlarm AlarmState values. */
const alarmLevels = ["normal", "warning", "critical"] as const;

/** AirQuality enum values 1..6 (0 is unknown). */
const airQualities = ["good", "fair", "moderate", "poor", "very_poor", "extremely_poor"] as const;

const isRaw = (k: Kind): k is RawKind => k.startsWith(rawPrefix);
const titleOf = (k: Kind, loc: Locale) => (isRaw(k) ? `${pick(words.raw, loc)}: ${humanizeId(k.slice(rawPrefix.length))}` : pick(titles[k], loc));

export function capId(nodeId: string, endpoint: number, kind: Kind): string {
  return `${nodeId}/${endpoint}/${kind}`;
}

/** Parses an external capability ID; undefined if it is malformed. */
export function parseCapId(id: string): { nodeId: string; endpoint: number; kind: Kind } | undefined {
  const m = /^(\d+)\/(\d+)\/([a-z_]+|raw_[A-Za-z0-9]+)$/.exec(id);
  if (!m || !(m[3]! in titles || m[3]!.startsWith(rawPrefix))) return undefined;
  return { nodeId: m[1]!, endpoint: Number(m[2]), kind: m[3] as Kind };
}

function str(v: unknown): string {
  return typeof v === "string" ? v.trim() : "";
}

function num(v: unknown): number | undefined {
  if (typeof v === "number" && Number.isFinite(v)) return v;
  if (typeof v === "bigint") return Number(v);
  return undefined;
}

function features(c: Record<string, unknown> | undefined): Record<string, unknown> {
  const f = c?.featureMap;
  return f && typeof f === "object" ? (f as Record<string, unknown>) : {};
}

/** The display name of a node: its label, else the product name, else "Matter <id>". */
export function nodeName(n: NodeSnapshot): string {
  return str(n.basic.nodeLabel) || str(n.basic.productName) || str(n.basic.productLabel) || `Matter ${n.nodeId}`;
}

/** Identifiers: serial (if the device has one) and matter = <vendorId>:<productId>:<uniqueId or serial>. */
export function nodeIdentifiers(n: NodeSnapshot): Identifier[] {
  const ids: Identifier[] = [];
  const serial = str(n.basic.serialNumber);
  if (serial) ids.push({ kind: "serial", value: serial });
  const unique = str(n.basic.uniqueId) || serial;
  const vendor = num(n.basic.vendorId);
  const product = num(n.basic.productId);
  if (unique && vendor !== undefined && product !== undefined) ids.push({ kind: "matter", value: `${vendor}:${product}:${unique}` });
  return ids;
}

interface Candidate {
  endpoint: number;
  kind: Kind;
  type: string;
  displayHint?: string;
  confirms?: boolean;
  attributes?: Record<string, unknown>;
  /** A name from the endpoint's semantic tags, instead of the kind's title. */
  name?: string;
  /** Raw data: created disabled. */
  diagnostic?: boolean;
}

/** Capabilities of one endpoint, in a fixed order. */
function endpointCandidates(ep: EndpointSnapshot, loc: Locale): Candidate[] {
  const c = ep.clusters;
  const out: Candidate[] = [];
  const isLight = ep.deviceTypes.some((t) => lightTypes.has(t));
  if (c.onOff && !c.fanControl) {
    if (isLight || c.levelControl || c.colorControl) {
      out.push({ endpoint: ep.number, kind: "light", type: TypeLight, confirms: true, attributes: lightAttributes(c) });
    } else {
      out.push({ endpoint: ep.number, kind: "switch", type: TypeSwitch, confirms: true });
    }
  }
  // A lock with "unbolting" tells unlocking (bolt back) from unlatching (the
  // door springs open): the core then offers "open" next to "unlock".
  if (c.doorLock)
    out.push({ endpoint: ep.number, kind: "lock", type: TypeLock, confirms: true, attributes: features(c.doorLock).unbolting ? { unlatch: true } : undefined });
  // Everything else the lock reports: door position, auto-relock, volume, mode.
  if (c.doorLock && features(c.doorLock).doorPositionSensor)
    out.push({ endpoint: ep.number, kind: "door_state", type: TypeBinarySensor, displayHint: "door" });
  // Auto-relock and operating mode decide whether the door stays open
  // ("passage", relock 0): read-only until they can go through the lock's
  // confirmation and PIN path like unlocking does.
  if (c.doorLock) out.push({ endpoint: ep.number, kind: "lock_event", type: TypeEvent, attributes: { events: [...lockEvents] } });
  if (c.doorLock && num(c.doorLock.autoRelockTime) !== undefined)
    out.push({ endpoint: ep.number, kind: "auto_relock", type: TypeSensor, attributes: { unit: "s" } });
  if (c.doorLock && num(c.doorLock.soundVolume) !== undefined)
    out.push({ endpoint: ep.number, kind: "sound_volume", type: TypeSelect, attributes: { options: [...soundVolumes], value_labels: labelsFor(soundVolumes, loc) } });
  if (c.doorLock && num(c.doorLock.operatingMode) !== undefined)
    out.push({ endpoint: ep.number, kind: "operating_mode", type: TypeSensor, attributes: { value_labels: labelsFor(operatingModes, loc) } });
  if (c.windowCovering) out.push({ endpoint: ep.number, kind: "cover", type: TypeCover, confirms: true });
  if (c.thermostat) out.push({ endpoint: ep.number, kind: "climate", type: TypeClimate, confirms: true, attributes: climateAttributes(c.thermostat, loc) });
  if (c.fanControl) out.push({ endpoint: ep.number, kind: "fan", type: TypeFan, confirms: true });
  if (c.temperatureMeasurement)
    out.push({ endpoint: ep.number, kind: "temperature", type: TypeSensor, displayHint: "temperature", attributes: { unit: "°C" } });
  if (c.relativeHumidityMeasurement)
    out.push({ endpoint: ep.number, kind: "humidity", type: TypeSensor, displayHint: "humidity", attributes: { unit: "%" } });
  if (c.illuminanceMeasurement) out.push({ endpoint: ep.number, kind: "illuminance", type: TypeSensor, attributes: { unit: "lx" } });
  if (c.pressureMeasurement) out.push({ endpoint: ep.number, kind: "pressure", type: TypeSensor, attributes: { unit: "hPa" } });
  if (c.flowMeasurement) out.push({ endpoint: ep.number, kind: "flow", type: TypeSensor, attributes: { unit: "m³/h" } });
  if (c.airQuality) out.push({ endpoint: ep.number, kind: "air_quality", type: TypeSensor, attributes: { options: [...airQualities], value_labels: labelsFor(airQualities, loc) } });
  // Radio diagnostics of the node (root endpoint): Wi-Fi RSSI or the best
  // Thread neighbour link.
  if (c.wiFiNetworkDiagnostics || c.threadNetworkDiagnostics)
    out.push({ endpoint: ep.number, kind: "rssi", type: TypeSensor, attributes: { unit: "dBm" } });
  if (c.smokeCoAlarm) {
    const f = features(c.smokeCoAlarm);
    if (f.smokeAlarm) out.push({ endpoint: ep.number, kind: "smoke", type: TypeBinarySensor, displayHint: "smoke" });
    if (f.coAlarm) out.push({ endpoint: ep.number, kind: "co", type: TypeBinarySensor, displayHint: "co" });
  }
  if (c.occupancySensing) out.push({ endpoint: ep.number, kind: "occupancy", type: TypeBinarySensor, displayHint: "motion" });
  if (c.booleanState) {
    const contact = ep.deviceTypes.includes(DeviceType.ContactSensor);
    // Leak and rain detectors share the BooleanState cluster: true means water.
    const water = ep.deviceTypes.includes(DeviceType.WaterLeakDetector) || ep.deviceTypes.includes(DeviceType.RainSensor);
    out.push({ endpoint: ep.number, kind: "contact", type: TypeBinarySensor, displayHint: contact ? "door" : water ? "water" : undefined });
  }
  // Created for every battery power source; its state stays unknown until the device reports a percentage.
  if (c.powerSource && features(c.powerSource).battery)
    out.push({ endpoint: ep.number, kind: "battery", type: TypeSensor, displayHint: "battery", attributes: { unit: "%" } });
  if (c.electricalPowerMeasurement) out.push({ endpoint: ep.number, kind: "power", type: TypeSensor, attributes: { unit: "W" } });
  if (c.electricalEnergyMeasurement) out.push({ endpoint: ep.number, kind: "energy", type: TypeSensor, attributes: { unit: "kWh" } });
  if (c.switch && features(c.switch).momentarySwitch) {
    const tag = switchTags(ep, loc);
    if (tag.rotation) out.push({ endpoint: ep.number, kind: "rotary", type: TypeEvent, attributes: { events: [tag.rotation] }, name: tag.name });
    else out.push({ endpoint: ep.number, kind: "button", type: TypeEvent, attributes: { events: buttonEvents(features(c.switch)) }, name: tag.name });
  }
  // Everything else the endpoint has: raw values, disabled until wanted.
  for (const id of Object.keys(c).sort()) {
    if (!mappedClusters.has(id) && !infrastructureClusters.has(id) && /^[A-Za-z0-9]+$/.test(id))
      out.push({ endpoint: ep.number, kind: `${rawPrefix}${id}`, type: TypeSensor, diagnostic: true });
  }
  return out;
}

function lightAttributes(c: Clusters): Record<string, unknown> | undefined {
  const cc = c.colorControl;
  if (!cc) return undefined;
  const f = features(cc);
  const attrs: Record<string, unknown> = {};
  const modes: string[] = [];
  if (f.colorTemperature) {
    modes.push("color_temp");
    const minM = num(cc.colorTempPhysicalMinMireds);
    const maxM = num(cc.colorTempPhysicalMaxMireds);
    if (minM && maxM && maxM > minM) {
      attrs.min_kelvin = Math.round(1e6 / maxM);
      attrs.max_kelvin = Math.round(1e6 / minM);
    }
  }
  if (f.hueSaturation) modes.push("hs");
  if (f.xy) modes.push("xy");
  if (modes.length > 0) attrs.color_modes = modes;
  return Object.keys(attrs).length > 0 ? attrs : undefined;
}

function climateAttributes(t: Record<string, unknown>, loc: Locale): Record<string, unknown> | undefined {
  const attrs: Record<string, unknown> = {};
  const lo = num(t.absMinHeatSetpointLimit) ?? num(t.minHeatSetpointLimit);
  const hi = num(t.absMaxHeatSetpointLimit) ?? num(t.maxHeatSetpointLimit);
  if (lo !== undefined) attrs.min_temperature = lo / 100;
  if (hi !== undefined) attrs.max_temperature = hi / 100;
  const f = features(t);
  const modes = ["off"];
  if (f.heating) modes.push("heat");
  if (f.cooling) modes.push("cool");
  if (f.heating && f.cooling) modes.push("auto");
  attrs.modes = modes;
  attrs.mode_labels = labelsFor(modes, loc);
  return attrs;
}

/**
 * Maps a node to a core device and the bindings of its capabilities. A node
 * with nothing mappable gets one generic capability, so it is still listed.
 * name overrides the name from BasicInformation.
 */
export function mapNode(n: NodeSnapshot, name?: string, loc: Locale = "de"): { device: Device; bindings: Binding[] } {
  const cands = [...n.endpoints].sort((a, b) => a.number - b.number).flatMap((ep) => endpointCandidates(ep, loc));
  const perKind = new Map<Kind, number>();
  for (const c of cands) perKind.set(c.kind, (perKind.get(c.kind) ?? 0) + 1);
  const capabilities: Capability[] = [];
  const bindings: Binding[] = [];
  for (const c of cands) {
    const id = capId(n.nodeId, c.endpoint, c.kind);
    const title = c.name ?? ((perKind.get(c.kind) ?? 0) > 1 ? `${titleOf(c.kind, loc)} ${c.endpoint}` : titleOf(c.kind, loc));
    const cap: Capability = { externalId: id, key: `${c.endpoint}_${c.kind}`, name: title, type: c.type };
    if (c.displayHint) cap.displayHint = c.displayHint;
    if (c.confirms) cap.confirmsState = true;
    if (c.attributes) cap.attributes = c.attributes;
    if (c.diagnostic) cap.diagnostic = true;
    capabilities.push(cap);
    bindings.push({ capId: id, nodeId: n.nodeId, endpoint: c.endpoint, kind: c.kind, type: c.type });
  }
  // Diagnostics alone do not make a device: a hub still says "Bridge".
  if (bindings.every((b) => b.kind === "rssi" || isRaw(b.kind))) {
    const id = capId(n.nodeId, 0, "generic");
    // A hub that only bridges other devices (e.g. Aqara M3) says so instead of "Generic".
    const bridge = n.endpoints.some((ep) => ep.deviceTypes.includes(DeviceType.Aggregator));
    capabilities.push({ externalId: id, key: "0_generic", name: bridge ? pick(words.bridge, loc) : pick(titles.generic, loc), type: TypeGeneric });
    bindings.push({ capId: id, nodeId: n.nodeId, endpoint: 0, kind: "generic", type: TypeGeneric });
  }
  const device: Device = {
    externalId: n.nodeId,
    name: name?.trim() || nodeName(n),
    capabilities,
    identifiers: nodeIdentifiers(n),
  };
  const vendor = str(n.basic.vendorName);
  const model = str(n.basic.productName);
  if (vendor) device.manufacturer = vendor;
  if (model) device.model = model;
  return { device, bindings };
}

// --- state ---------------------------------------------------------------

/** Values of the last confirmable command per capability, so reports round-trip exactly. */
export interface CommandMemo {
  brightness?: { value: number; level: number };
  kelvin?: { value: number; mireds: number };
  color?: { hex: string; hue?: number; saturation?: number; x?: number; y?: number };
}

/** DoorLock SoundVolume (Matter spec: 0 silent, 1 low, 2 high, 3 medium), explicit so no order is implied. */
const soundVolumeIds: Record<string, number> = { silent: 0, low: 1, medium: 3, high: 2 };
const soundVolumes = Object.keys(soundVolumeIds).sort((a, b) => soundVolumeIds[a]! - soundVolumeIds[b]!);
const soundVolumeName = (v: number) => Object.keys(soundVolumeIds).find((k) => soundVolumeIds[k] === v);
/** DoorLock OperatingMode in enum order (the index is the Matter value). */
const operatingModes = ["normal", "vacation", "privacy", "no_remote_lock_unlock", "passage"] as const;
const lockStates: Record<number, string> = { 0: "not_fully_locked", 1: "locked", 2: "unlocked", 3: "unlatched" };
const systemModes: Record<number, string> = { 0: "off", 1: "auto", 3: "cool", 4: "heat", 5: "emergency_heat", 6: "precooling", 7: "fan_only", 8: "dry", 9: "sleep" };
const systemModeIds: Record<string, number> = { off: 0, auto: 1, cool: 3, heat: 4, fan_only: 7, dry: 8 };

/** Level (1-254) to brightness 0-100. */
export function levelToBrightness(level: number): number {
  return Math.round((level * 100) / 254);
}

function brightnessToLevel(v: number): number {
  return Math.round(Math.min(Math.max(v, 0), 100) * 2.54);
}

/**
 * The state of a capability from its endpoint's clusters; undefined if
 * nothing is known yet. Event capabilities have no state here (events.ts).
 */
export function capabilityState(b: Binding, c: Clusters, memo?: CommandMemo): Record<string, unknown> | undefined {
  const r: Record<string, unknown> = {};
  if (isRaw(b.kind)) {
    const v = rawSummary(c[b.kind.slice(rawPrefix.length)]);
    return v === undefined ? undefined : { value: v };
  }
  switch (b.kind) {
    case "switch":
      if (typeof c.onOff?.onOff === "boolean") r.on = c.onOff.onOff;
      break;
    case "light":
      lightState(c, r, memo);
      break;
    case "lock": {
      const s = num(c.doorLock?.lockState);
      r.locked = s === 1 ? true : s === 2 || s === 3 ? false : null;
      if (s !== undefined && lockStates[s]) r.lock_state = lockStates[s];
      break;
    }
    case "cover": {
      const p = num(c.windowCovering?.currentPositionLiftPercent100ths);
      if (p !== undefined) r.position = Math.round(100 - p / 100);
      break;
    }
    case "climate": {
      const t = c.thermostat ?? {};
      const mode = num(t.systemMode);
      if (mode !== undefined && systemModes[mode]) r.mode = systemModes[mode];
      const sp = num(mode === 3 ? t.occupiedCoolingSetpoint : t.occupiedHeatingSetpoint) ?? num(t.occupiedCoolingSetpoint);
      if (sp !== undefined) r.target_temperature = sp / 100;
      const cur = num(t.localTemperature);
      if (cur !== undefined) r.current_temperature = cur / 100;
      break;
    }
    case "fan": {
      const f = c.fanControl ?? {};
      const pct = num(f.percentSetting) ?? num(f.percentCurrent);
      const mode = num(f.fanMode);
      if (pct !== undefined) r.percentage = pct;
      if (mode !== undefined) r.on = mode !== 0;
      else if (pct !== undefined) r.on = pct > 0;
      break;
    }
    case "temperature":
      setValue(r, num(c.temperatureMeasurement?.measuredValue), (v) => v / 100);
      break;
    case "humidity":
      setValue(r, num(c.relativeHumidityMeasurement?.measuredValue), (v) => v / 100);
      break;
    case "illuminance":
      setValue(r, num(c.illuminanceMeasurement?.measuredValue), (v) => (v <= 0 ? 0 : Math.round(Math.pow(10, (v - 1) / 10000))));
      break;
    case "pressure":
      // 0.1 kPa is one hPa.
      setValue(r, num(c.pressureMeasurement?.measuredValue), (v) => v);
      break;
    case "flow":
      setValue(r, num(c.flowMeasurement?.measuredValue), (v) => v / 10);
      break;
    case "air_quality": {
      // 0 is "unknown": no value then.
      const q = num(c.airQuality?.airQuality);
      if (q !== undefined && q > 0) r.value = airQualities[q - 1] ?? "unknown";
      break;
    }
    case "rssi": {
      const v = num(c.wiFiNetworkDiagnostics?.rssi) ?? bestNeighbourRssi(c.threadNetworkDiagnostics?.neighborTable);
      if (v !== undefined) r.value = v;
      break;
    }
    case "smoke":
    case "co": {
      // AlarmState: 0 normal, 1 warning, 2 critical. An alarm from an
      // interconnected detector counts as well.
      const a = c.smokeCoAlarm;
      const own = num(b.kind === "smoke" ? a?.smokeState : a?.coState);
      const linked = num(b.kind === "smoke" ? a?.interconnectSmokeAlarm : a?.interconnectCoAlarm) ?? 0;
      if (own === undefined) break;
      const level = Math.max(own, linked);
      r.on = level > 0;
      r.level = alarmLevels[level] ?? "critical";
      if (typeof a?.testInProgress === "boolean") r.test = a.testInProgress;
      if (typeof a?.hardwareFaultAlert === "boolean") r.fault = a.hardwareFaultAlert;
      if (num(a?.endOfServiceAlert) !== undefined) r.end_of_service = num(a?.endOfServiceAlert) === 1;
      break;
    }
    case "occupancy": {
      const o = c.occupancySensing?.occupancy;
      if (o && typeof o === "object") r.on = Boolean((o as Record<string, unknown>).occupied);
      break;
    }
    case "door_state": {
      // DoorState: 0 open, 1 closed, 2 jammed, 3 forced open, 4 unspecified error, 5 ajar.
      const d = num(c.doorLock?.doorState);
      if (d !== undefined) {
        r.on = d !== 1; // only "closed" counts as closed (jammed, error, ajar do not)
        r.door_state = ["open", "closed", "jammed", "forced_open", "error", "ajar"][d] ?? "unknown";
      }
      break;
    }
    case "auto_relock": {
      const v = num(c.doorLock?.autoRelockTime);
      if (v !== undefined) r.value = v;
      break;
    }
    case "sound_volume": {
      const v = num(c.doorLock?.soundVolume);
      const name = v === undefined ? undefined : soundVolumeName(v);
      if (name) r.option = name;
      break;
    }
    case "operating_mode": {
      const v = num(c.doorLock?.operatingMode);
      if (v !== undefined && operatingModes[v]) r.value = operatingModes[v];
      break;
    }
    case "contact": {
      const v = c.booleanState?.stateValue;
      // ContactSensor: true = closed; "on" is the alarming side (open).
      if (typeof v === "boolean") r.on = isContact(c) ? !v : v;
      break;
    }
    case "battery": {
      const ps = c.powerSource;
      setValue(r, num(ps?.batPercentRemaining), (v) => Math.round(v / 2));
      // The rest the power source reports: replace hint, charge level (0 ok,
      // 1 warning, 2 critical), voltage in volts.
      if (typeof ps?.batReplacementNeeded === "boolean") r.replace = ps.batReplacementNeeded;
      const level = num(ps?.batChargeLevel);
      if (level !== undefined) r.charge_level = ["ok", "warning", "critical"][level] ?? "unknown";
      const mv = num(ps?.batVoltage);
      if (mv !== undefined) r.voltage = mv / 1000;
      break;
    }
    case "power":
      setValue(r, num(c.electricalPowerMeasurement?.activePower), (v) => v / 1000);
      break;
    case "energy": {
      const e = c.electricalEnergyMeasurement?.cumulativeEnergyImported;
      const mwh = e && typeof e === "object" ? num((e as Record<string, unknown>).energy) : undefined;
      setValue(r, mwh, (v) => v / 1e6);
      break;
    }
    case "button":
    case "rotary":
    case "lock_event":
    case "generic":
      return undefined;
  }
  return Object.keys(r).length > 0 ? r : undefined;
}

// A booleanState endpoint counts as contact sensor unless it says otherwise;
// the device type is not part of the clusters, so the descriptor decides.
function isContact(c: Clusters): boolean {
  const list = c.descriptor?.deviceTypeList;
  if (!Array.isArray(list) || list.length === 0) return true;
  return list.some((d) => num((d as Record<string, unknown>)?.deviceType) === DeviceType.ContactSensor);
}

function setValue(r: Record<string, unknown>, v: number | undefined, f: (v: number) => number): void {
  if (v !== undefined) r.value = f(v);
}

function lightState(c: Clusters, r: Record<string, unknown>, memo?: CommandMemo): void {
  if (typeof c.onOff?.onOff === "boolean") r.on = c.onOff.onOff;
  const level = num(c.levelControl?.currentLevel);
  if (level !== undefined) r.brightness = memo?.brightness?.level === level ? memo.brightness.value : levelToBrightness(level);
  const cc = c.colorControl;
  if (!cc) return;
  const f = features(cc);
  const mode = num(cc.colorMode);
  const mireds = num(cc.colorTemperatureMireds);
  if (f.colorTemperature && mireds && (mode === 2 || (!f.hueSaturation && !f.xy))) {
    r.color_temp = memo?.kelvin?.mireds === mireds ? memo.kelvin.value : Math.round(1e6 / mireds);
    r.color_mode = "color_temp";
  }
  if (f.hueSaturation && mode === 0) {
    const hue = num(cc.currentHue);
    const sat = num(cc.currentSaturation);
    if (hue !== undefined && sat !== undefined) {
      const m = memo?.color;
      r.color = m && m.hue === hue && m.saturation === sat ? m.hex : hsToHex((hue * 360) / 254, (sat * 100) / 254);
      r.color_mode = "hs";
    }
  } else if (f.xy && (mode === 1 || (mode === 0 && !f.hueSaturation))) {
    const x = num(cc.currentX);
    const y = num(cc.currentY);
    if (x !== undefined && y !== undefined) {
      const m = memo?.color;
      r.color = m && m.x === x && m.y === y ? m.hex : xyToHex(x / 65536, y / 65536);
      r.color_mode = "xy";
    }
  }
}

// --- commands ------------------------------------------------------------

/** What to do on the endpoint for a command: invoke a cluster command or write attributes. */
export type Operation =
  | { op: "invoke"; cluster: string; command: string; request?: Record<string, unknown> }
  | { op: "write"; cluster: string; values: Record<string, unknown> };

export interface PlannedCommand {
  ops: Operation[];
  /** Memo update for the capability (replaces the given fields). */
  memo?: Partial<CommandMemo>;
}

function invalid(msg: string): PluginError {
  return new PluginError("invalid_args", msg);
}

function numberArg(args: Record<string, unknown>, name: string): number {
  const v = args[name];
  if (typeof v !== "number" || !Number.isFinite(v)) throw invalid(`argument ${name} must be a number`);
  return v;
}

function unsupported(name: string, kind: string): PluginError {
  return new PluginError("unsupported_command", `command ${name} is not supported by ${kind}`);
}

const noOptions = { optionsMask: {}, optionsOverride: {} };

/**
 * Plans a command for a capability given the endpoint's clusters. Throws a
 * PluginError for unknown commands, bad arguments or missing clusters.
 */
export function planCommand(b: Binding, name: string, args: Record<string, unknown>, c: Clusters): PlannedCommand {
  switch (b.kind) {
    case "switch":
    case "light":
      return planLight(b, name, args, c);
    case "lock":
      if (name === "lock") return { ops: [{ op: "invoke", cluster: "doorLock", command: "lockDoor", request: {} }] };
      // With unbolting, UnlockDoor also pulls the latch: "unlock" then only
      // unbolts and "open" is the one that opens the door.
      if (name === "unlock") {
        const command = features(c.doorLock).unbolting ? "unboltDoor" : "unlockDoor";
        return { ops: [{ op: "invoke", cluster: "doorLock", command, request: {} }] };
      }
      if (name === "open") {
        if (!features(c.doorLock).unbolting) throw new PluginError("unsupported", "the lock cannot unlatch");
        return { ops: [{ op: "invoke", cluster: "doorLock", command: "unlockDoor", request: {} }] };
      }
      break;
    case "sound_volume":
      if (name === "select_option") {
        const i = soundVolumeIds[String(args.option)];
        if (i === undefined || !Object.hasOwn(soundVolumeIds, String(args.option))) throw invalid(`unknown option ${String(args.option)}`);
        return { ops: [{ op: "write", cluster: "doorLock", values: { soundVolume: i } }] };
      }
      break;
    case "cover":
      if (name === "open") return { ops: [{ op: "invoke", cluster: "windowCovering", command: "upOrOpen" }] };
      if (name === "close") return { ops: [{ op: "invoke", cluster: "windowCovering", command: "downOrClose" }] };
      if (name === "stop") return { ops: [{ op: "invoke", cluster: "windowCovering", command: "stopMotion" }] };
      if (name === "set_position") {
        const v = Math.round(Math.min(Math.max(numberArg(args, "value"), 0), 100));
        return { ops: [{ op: "invoke", cluster: "windowCovering", command: "goToLiftPercentage", request: { liftPercent100thsValue: (100 - v) * 100 } }] };
      }
      break;
    case "climate":
      if (name === "set_target_temperature") {
        const v = Math.round(numberArg(args, "value") * 100);
        const cooling = num(c.thermostat?.systemMode) === 3;
        return { ops: [{ op: "write", cluster: "thermostat", values: { [cooling ? "occupiedCoolingSetpoint" : "occupiedHeatingSetpoint"]: v } }] };
      }
      if (name === "set_mode") {
        const mode = args.mode;
        const id = typeof mode === "string" ? systemModeIds[mode] : undefined;
        if (id === undefined) throw invalid(`unknown mode ${String(mode)}`);
        return { ops: [{ op: "write", cluster: "thermostat", values: { systemMode: id } }] };
      }
      break;
    case "fan":
      if (name === "turn_off") return { ops: [{ op: "write", cluster: "fanControl", values: { fanMode: 0 } }] };
      if (name === "turn_on") return { ops: [{ op: "write", cluster: "fanControl", values: { fanMode: 3 } }] };
      if (name === "set_percentage") {
        const v = Math.round(Math.min(Math.max(numberArg(args, "value"), 0), 100));
        return { ops: [{ op: "write", cluster: "fanControl", values: { percentSetting: v } }] };
      }
      break;
  }
  throw unsupported(name, b.kind);
}

function planLight(b: Binding, name: string, args: Record<string, unknown>, c: Clusters): PlannedCommand {
  switch (name) {
    case "turn_on":
      return { ops: [{ op: "invoke", cluster: "onOff", command: "on" }] };
    case "turn_off":
      return { ops: [{ op: "invoke", cluster: "onOff", command: "off" }] };
    case "toggle":
      return { ops: [{ op: "invoke", cluster: "onOff", command: "toggle" }] };
  }
  if (b.kind !== "light") throw unsupported(name, b.kind);
  const cc = c.colorControl;
  const f = features(cc);
  switch (name) {
    case "set_brightness": {
      if (!c.levelControl) throw unsupported(name, "this light");
      const value = numberArg(args, "value");
      if (value < 0 || value > 100) throw invalid("value must be 0-100");
      if (value === 0) return { ops: [{ op: "invoke", cluster: "onOff", command: "off" }] };
      const level = Math.max(brightnessToLevel(value), 1);
      return {
        ops: [{ op: "invoke", cluster: "levelControl", command: "moveToLevelWithOnOff", request: { level, transitionTime: null, ...noOptions } }],
        memo: { brightness: { value, level } },
      };
    }
    case "set_color_temp": {
      if (!cc || !f.colorTemperature) throw unsupported(name, "this light");
      const value = numberArg(args, "kelvin");
      if (value <= 0) throw invalid("kelvin must be positive");
      let mireds = Math.round(1e6 / value);
      const minM = num(cc.colorTempPhysicalMinMireds);
      const maxM = num(cc.colorTempPhysicalMaxMireds);
      if (minM && maxM && maxM > minM) mireds = Math.min(Math.max(mireds, minM), maxM);
      return {
        ops: [{ op: "invoke", cluster: "colorControl", command: "moveToColorTemperature", request: { colorTemperatureMireds: mireds, transitionTime: 0, ...noOptions } }],
        memo: { kelvin: { value, mireds } },
      };
    }
    case "set_color": {
      const hex = typeof args.rgb === "string" ? args.rgb.toLowerCase() : undefined;
      if (!isHexColor(hex)) throw invalid("rgb must be #rrggbb");
      if (cc && f.hueSaturation) {
        const hs = hexToHS(hex)!;
        const hue = Math.round((hs.h * 254) / 360) % 255;
        const saturation = Math.round((hs.s * 254) / 100);
        return {
          ops: [{ op: "invoke", cluster: "colorControl", command: "moveToHueAndSaturation", request: { hue, saturation, transitionTime: 0, ...noOptions } }],
          memo: { color: { hex, hue, saturation } },
        };
      }
      if (cc && f.xy) {
        const xy = hexToXY(hex);
        if (!xy) throw invalid("black has no colour; use turn_off");
        const x = Math.round(xy.x * 65536);
        const y = Math.round(xy.y * 65536);
        return {
          ops: [{ op: "invoke", cluster: "colorControl", command: "moveToColor", request: { colorX: x, colorY: y, transitionTime: 0, ...noOptions } }],
          memo: { color: { hex, x, y } },
        };
      }
      throw unsupported(name, "this light");
    }
  }
  throw unsupported(name, b.kind);
}
