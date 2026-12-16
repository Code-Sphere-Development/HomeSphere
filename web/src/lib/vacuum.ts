import { num, str, type Capability, type CapabilityState } from '$lib/devices';

/**
 * What the operation of a robot vacuum is made of. The vacuum itself is a capability of type `vacuum`
 * (state identifier; start, pause, stop, return_home and, when the device reports rooms, clean_rooms).
 * What a robot reports next to it (battery, error, suction, water, "find me", the area and time of the
 * cleaning, wear of the parts, the docking station …) are capabilities of the same device, found by
 * their keys (the keys of the Dreame plugin; a battery also by its display type). Pure, so it is tested
 * without the UI.
 */

/** States in which the robot is working: the main key pauses. */
const ACTIVE = new Set(['cleaning', 'sweeping', 'mopping', 'sweeping_and_mopping', 'building', 'segment_cleaning', 'spot_cleaning', 'zone_cleaning']);
/** The robot is on its way to the station. */
const RETURNING = new Set(['returning', 'returning_to_wash']);
/** Values of an error capability that mean "no error". */
const NO_ERROR = new Set(['', 'none', 'no_error', 'ok', 'no error', 'kein fehler']);

/** Keys of the capabilities that choose how to clean, in the order they are shown. */
export const MODE_KEYS = ['suction', 'water_volume', 'cleaning_mode', 'mop_pad_humidity'] as const;

/** What a room's id may look like (the core accepts the same for clean_rooms, which joins the chosen ids by commas). */
const ROOM_ID = /^[A-Za-z0-9_.:-]{1,64}$/;

export type VacuumPhase = 'cleaning' | 'paused' | 'returning' | 'docked' | 'error' | 'idle' | 'unknown';

/** What the robot is doing, from its state identifier. */
export function vacuumPhase(state: string | undefined): VacuumPhase {
  if (!state) return 'unknown';
  if (ACTIVE.has(state)) return 'cleaning';
  if (RETURNING.has(state)) return 'returning';
  if (state === 'paused') return 'paused';
  if (state === 'error') return 'error';
  if (['docked', 'charging', 'charging_completed', 'drying', 'washing'].includes(state)) return 'docked';
  return 'idle';
}

/**
 * The main key: pause while cleaning, "resume" (start) when paused, else start. null when the robot does not
 * offer the command (a vacuum without pause has no main key while cleaning, only stop).
 */
export function vacuumPrimary(commands: readonly string[], state: string | undefined): { command: 'start' | 'pause'; label: 'start' | 'pause' | 'resume' } | null {
  const phase = vacuumPhase(state);
  if (phase === 'cleaning') return commands.includes('pause') ? { command: 'pause', label: 'pause' } : null;
  if (!commands.includes('start')) return null;
  return { command: 'start', label: phase === 'paused' ? 'resume' : 'start' };
}

/** One room (segment) the robot can clean on its own. */
export interface VacuumRoom {
  id: string;
  name: string;
}

/** The rooms of attributes.rooms: entries with a name and an id without a comma, at most 64, in the plugin's order. */
export function vacuumRooms(cap: Pick<Capability, 'attributes'>): VacuumRoom[] {
  const raw = cap.attributes?.rooms;
  if (!Array.isArray(raw)) return [];
  const out: VacuumRoom[] = [];
  for (const e of raw) {
    if (!e || typeof e !== 'object') continue;
    const o = e as Record<string, unknown>;
    const id = typeof o.id === 'string' ? o.id : typeof o.id === 'number' ? String(o.id) : '';
    const name = typeof o.name === 'string' ? o.name.trim() : '';
    if (!ROOM_ID.test(id) || name === '' || out.some((r) => r.id === id)) continue;
    out.push({ id, name });
    if (out.length >= 64) break;
  }
  return out;
}

/** The capabilities that make up one robot. */
export interface VacuumSetup {
  vacuum: Capability;
  /** The battery in percent (a sensor). */
  battery?: Capability;
  /** Whether it is charging (a binary sensor). */
  charging?: Capability;
  /** The error, a stable identifier with its text in value_labels (a sensor). */
  error?: Capability;
  /** Duration (min) and area (m²) of the cleaning (sensors). */
  time?: Capability;
  area?: Capability;
  /** "Find me" (a button). */
  locate?: Capability;
  /** Suction, water, mode, pad humidity (selects), in that order. */
  modes: Capability[];
  /** The remaining life of the parts (sensors named …_life), by name. */
  wear: Capability[];
  /** Every other capability of the device the viewer may see, in the device's order. */
  rest: Capability[];
}

const byName = (a: Capability, b: Capability) => (a.name ?? '').localeCompare(b.name ?? '', undefined, { numeric: true, sensitivity: 'base' });

/** Finds the parts of a robot among the capabilities of its device (pure). */
export function detectVacuum(caps: readonly Capability[], vacuum: Capability): VacuumSetup {
  const usable = caps.filter((c) => c.id !== vacuum.id && c.level !== 'none');
  const byKey = (key: string, type: string) => usable.find((c) => c.key === key && c.type === type);
  const battery = usable.find((c) => c.type === 'sensor' && c.display_type === 'battery') ?? byKey('battery', 'sensor');
  const modes = MODE_KEYS.map((k) => byKey(k, 'select')).filter((c): c is Capability => !!c);
  const wear = usable.filter((c) => c.type === 'sensor' && /_life$/.test(c.key)).sort(byName);
  const setup: VacuumSetup = {
    vacuum,
    battery,
    charging: byKey('charging', 'binary_sensor'),
    error: byKey('error', 'sensor'),
    time: byKey('cleaning_time', 'sensor'),
    area: byKey('cleaned_area', 'sensor'),
    locate: byKey('locate', 'button'),
    modes,
    wear,
    rest: []
  };
  const used = new Set<string>([setup.battery, setup.charging, setup.error, setup.time, setup.area, setup.locate, ...modes, ...wear].filter((c): c is Capability => !!c).map((c) => c.id));
  // The plain "state" sensor repeats the vacuum's own state.
  const twin = usable.find((c) => c.key === 'state' && c.type === 'sensor');
  if (twin) used.add(twin.id);
  setup.rest = usable.filter((c) => !used.has(c.id));
  return setup;
}

/** The options of a select capability (attributes.options, strings), at most 50. */
export function selectOptions(cap: Pick<Capability, 'attributes'>): string[] {
  const o = cap.attributes?.options;
  return Array.isArray(o) ? o.filter((v): v is string => typeof v === 'string' && v !== '').slice(0, 50) : [];
}

/** A sensor's number (`{value}`), undefined while it reports nothing usable. */
export function sensorNumber(s: CapabilityState | undefined): number | undefined {
  if (!s || s.availability === 'unavailable') return undefined;
  return num(s.reported, 'value');
}

/** The error text, or '' when there is none: the sensor's value (its label in value_labels) when it is not "no error". */
export function errorText(cap: Capability | undefined, s: CapabilityState | undefined): string {
  if (!cap || !s || s.availability === 'unavailable') return '';
  const raw = str(s.reported, 'value');
  if (raw === undefined || NO_ERROR.has(raw.toLowerCase())) return '';
  const labels = cap.attributes?.value_labels;
  const text = labels && typeof labels === 'object' && !Array.isArray(labels) ? (labels as Record<string, unknown>)[raw] : undefined;
  return typeof text === 'string' && text.trim() ? text : raw;
}
