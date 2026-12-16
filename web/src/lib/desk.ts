import { num, str, type Capability, type CapabilityState } from '$lib/devices';
import { formatNumber } from '$lib/i18n';
import { displayName } from '$lib/text';

/**
 * The extra values of a height-adjustable desk. The desk itself is a capability of type `cover` with the
 * display type `desk` (up / stop / down, a position in percent); a desk controller (ESPHome) reports
 * more next to it: the height in cm (a sensor), a target height to set (a number) and the stored
 * heights of the positions (numbers). All live on the same device as the cover.
 */

export const MAX_DESK_POSITIONS = 4;

/** The units of a length, in metres. */
const LENGTH_UNITS: Record<string, number> = { mm: 0.001, cm: 0.01, m: 1 };

/** The normalised unit ("cm", "mm", "m") of a capability, from its attributes or its state; undefined: not a length. */
export function lengthUnit(cap: Capability, state?: CapabilityState): string | undefined {
  const raw = typeof cap.attributes?.unit === 'string' ? cap.attributes.unit : (str((state ?? cap.state)?.reported, 'unit') ?? '');
  const u = raw.trim().toLowerCase();
  return Object.hasOwn(LENGTH_UNITS, u) ? u : undefined;
}

/** A length in another unit ("mm" to "cm"); unknown units are taken as they are. */
export function convertLength(v: number, from: string | undefined, to: string | undefined): number {
  const f = from ? LENGTH_UNITS[from] : undefined;
  const t = to ? LENGTH_UNITS[to] : undefined;
  return f && t ? v * (f / t) : v;
}

const HEIGHT_WORDS = /position|höhe|hoehe|height/i;
const TARGET_WORDS = /ziel|target/i;
const POSITION_WORDS = /preset|position|memory|speicher|stored/i;

/** What the capability is called: its name and its key, one text to match words against. */
const words = (c: Capability) => `${c.name ?? ''} ${c.key ?? ''}`;

const byName = (a: Capability, b: Capability) =>
  (a.name ?? '').localeCompare(b.name ?? '', undefined, { numeric: true, sensitivity: 'base' }) || a.key.localeCompare(b.key);

/** The settings that point at a capability: '' (automatic), 'none' (leave it out) or a capability id. */
export interface DeskPick {
  height?: string;
  target?: string;
  /** One entry per position slot (1 to 4). */
  positions?: string[];
}

/** The capabilities that make up one desk. */
export interface DeskSetup {
  cover: Capability;
  /** The measured height (a sensor with a length unit). */
  height?: Capability;
  /** Where the target height is written (a number with a length unit and `set_value`). */
  target?: Capability;
  /** The stored heights (numbers with a length unit), at most four. */
  positions: Capability[];
}

/** The picks of a widget config (`height_capability_id`, `target_capability_id`, `position_1_capability_id` …). */
export function deskPick(config: Record<string, unknown>): DeskPick {
  const id = (k: string) => (typeof config[k] === 'string' ? (config[k] as string).trim() : '');
  return {
    height: id('height_capability_id'),
    target: id('target_capability_id'),
    positions: Array.from({ length: MAX_DESK_POSITIONS }, (_, i) => id(`position_${i + 1}_capability_id`))
  };
}

/**
 * Finds the values of a desk among the capabilities of its device (pure).
 *  - height: a sensor with a length unit (cm, mm, m), by preference named "position" / "höhe" / "height";
 *  - target: a number with a length unit that accepts `set_value`, named "ziel" / "target";
 *  - positions: the other numbers with a length unit named "preset" / "position" / "memory", by name, at most four.
 * `pick` overrides: an id (of a capability of the same device) wins, 'none' leaves the value out, '' is the automatic choice
 * (an id that is not found counts as automatic). A position slot that is picked takes the place of the automatic one at its index.
 */
export function detectDesk(caps: Capability[], cover: Capability, pick: DeskPick = {}): DeskSetup {
  const usable = caps.filter((c) => c.id !== cover.id && c.level !== 'none');
  const find = (id: string | undefined) => (id && id !== 'none' ? usable.find((c) => c.id === id) : undefined);

  const sensors = usable.filter((c) => c.type === 'sensor' && lengthUnit(c)).sort(byName);
  const numbers = usable.filter((c) => c.type === 'number' && lengthUnit(c)).sort(byName);

  let height: Capability | undefined;
  if (pick.height === 'none') height = undefined;
  else height = find(pick.height) ?? sensors.find((c) => HEIGHT_WORDS.test(words(c))) ?? sensors[0];

  let target: Capability | undefined;
  if (pick.target === 'none') target = undefined;
  else target = find(pick.target) ?? numbers.find((c) => (c.commands ?? []).includes('set_value') && TARGET_WORDS.test(words(c)));

  const auto = numbers.filter((c) => c.id !== target?.id && !TARGET_WORDS.test(words(c)) && POSITION_WORDS.test(words(c))).slice(0, MAX_DESK_POSITIONS);
  const positions: Capability[] = [];
  for (let i = 0; i < MAX_DESK_POSITIONS; i++) {
    const p = pick.positions?.[i];
    if (p === 'none') continue;
    const c = find(p) ?? auto[i];
    if (c && c.id !== target?.id && !positions.some((x) => x.id === c.id)) positions.push(c);
  }
  return { cover, height, target, positions };
}

/** A number: min, max and step of a number capability (the desk's target: 72 to 122 in steps of 0,5). */
export function numberBounds(cap: Capability): { min: number; max: number; step: number } {
  const n = (k: string): number | undefined => {
    const v = cap.attributes?.[k];
    return typeof v === 'number' && Number.isFinite(v) ? v : undefined;
  };
  let min = n('min') ?? 0;
  let max = n('max') ?? 100;
  if (!(max > min)) {
    min = 0;
    max = 100;
  }
  const step = n('step');
  return { min, max, step: step !== undefined && step > 0 ? step : 1 };
}

/** The value of a sensor or number capability from its state (`{value}`), undefined while it reports nothing. */
export function valueOf(state: CapabilityState | undefined): number | undefined {
  if (!state || state.availability === 'unavailable') return undefined;
  return num(state.reported, 'value');
}

/** What the cover reports it is doing: its "operation" (ESPHome) or its state. */
export function deskMotion(reported: unknown): 'up' | 'down' | 'idle' | undefined {
  for (const k of ['operation', 'current_operation', 'state']) {
    const v = str(reported, k)?.toLowerCase();
    if (v === 'opening' || v === 'is_opening') return 'up';
    if (v === 'closing' || v === 'is_closing') return 'down';
    if (v === 'idle' || v === 'stopped') return 'idle';
  }
  return undefined;
}

/**
 * The default name of a stored position: "Sitzen" for the lowest and "Stehen" for the highest of exactly two,
 * else the capability's name without the word "Position" and the device's name ("Preset 1 Position" gives "Preset 1").
 */
export function positionNames(
  positions: Capability[],
  values: (number | undefined)[],
  deviceName: string,
  config: Record<string, unknown>,
  t: (key: string) => string
): string[] {
  const own = (i: number) => (typeof config[`position_${i + 1}_name`] === 'string' ? (config[`position_${i + 1}_name`] as string).trim() : '');
  const known = values.length === 2 && values[0] !== undefined && values[1] !== undefined;
  const lowFirst = !known || (values[0] as number) <= (values[1] as number);
  const dev = displayName(deviceName).toLowerCase();
  return positions.map((c, i) => {
    if (own(i)) return own(i);
    if (positions.length === 2) return t(i === 0 === lowFirst ? 'widgets.desk.sit' : 'widgets.desk.stand');
    const cleaned = (c.name ?? '')
      .replace(/\bposition\b/gi, '')
      .replace(new RegExp(dev.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'gi'), '')
      .replace(/\s+/g, ' ')
      .trim();
    return cleaned || c.name || c.key;
  });
}

/** The index of the position the height has reached (within `tolerance`, the closest one), or -1. All values in one unit. */
export function reachedPosition(height: number | undefined, values: (number | undefined)[], tolerance: number): number {
  if (height === undefined) return -1;
  let best = -1;
  let bestDiff = Infinity;
  values.forEach((v, i) => {
    if (v === undefined) return;
    const d = Math.abs(v - height);
    if (d <= tolerance + 1e-9 && d < bestDiff) {
      best = i;
      bestDiff = d;
    }
  });
  return best;
}

// ------------------------------------------------------------------ view

export type Translate = (key: string, params?: Record<string, string | number>) => string;

/** One stored position as the desk shows it. */
export interface DeskPosition {
  cap: Capability;
  name: string;
  /** The stored height in the unit of the scale; undefined while it reports nothing. */
  value: number | undefined;
  /** "Sitzen · 72" */
  text: string;
  reached: boolean;
}

/** Everything a desk shows, from the states of its capabilities. */
export interface DeskView {
  /** The bar: a length (min/max/step of the target height) or, without a target, the cover's position in percent. */
  scale: { mode: 'length' | 'percent'; min: number; max: number; step: number; unit: string; decimals: number };
  /** The height as text ("72 cm"), "–" while unknown. */
  heightText: string;
  /** What the bar is filled to, and what is set (both in the unit of the scale). */
  fill: number | undefined;
  target: number | undefined;
  positions: DeskPosition[];
  /** Index into `positions` of the position the height has reached, or -1. */
  reached: number;
  /** "steht still", "fährt hoch", "fährt runter"; empty when the desk reports nothing. */
  motion: string;
  /** Whether the desk is driving (up or down), as opposed to standing or not reporting. */
  moving: boolean;
}

const decimalsOf = (step: number) => {
  const frac = String(step).split('.')[1];
  return frac ? Math.min(frac.length, 3) : 0;
};

/** A length in the language's number format, one decimal at most ("121,5"). */
export const formatLength = (v: number): string => formatNumber(v, { maximumFractionDigits: 1 });

export function deskView(
  setup: DeskSetup,
  stateOf: (capId: string) => CapabilityState | undefined,
  config: Record<string, unknown>,
  t: Translate,
  deviceName: string
): DeskView {
  const { cover, height, target, positions: caps } = setup;
  const coverState = stateOf(cover.id);
  const coverPercent = coverState?.availability === 'unavailable' ? undefined : num(coverState?.reported, 'position');

  let scale: DeskView['scale'];
  let fill: number | undefined;
  let targetValue: number | undefined;
  const heightState = height ? stateOf(height.id) : undefined;
  const heightRaw = valueOf(heightState);
  const heightUnit = height ? (lengthUnit(height, heightState) ?? 'cm') : '';
  if (target) {
    const b = numberBounds(target);
    const unit = lengthUnit(target, stateOf(target.id)) ?? 'cm';
    scale = { mode: 'length', ...b, unit, decimals: decimalsOf(b.step) };
    fill = heightRaw === undefined ? undefined : convertLength(heightRaw, heightUnit, unit);
    targetValue = valueOf(stateOf(target.id));
  } else {
    scale = { mode: 'percent', min: 0, max: 100, step: 1, unit: '%', decimals: 0 };
    fill = coverPercent;
    targetValue = undefined;
  }

  const heightText =
    heightRaw !== undefined
      ? `${formatLength(heightRaw)} ${heightUnit}`
      : !height && coverPercent !== undefined
        ? `${formatNumber(Math.round(coverPercent))} %`
        : '–';

  // The stored heights in the unit of the scale (percent scale: no heights, the buttons are not offered).
  const values = caps.map((c) => {
    const s = stateOf(c.id);
    const v = valueOf(s);
    return v === undefined || scale.mode !== 'length' ? undefined : convertLength(v, lengthUnit(c, s) ?? scale.unit, scale.unit);
  });
  const names = positionNames(caps, values, deviceName, config, t);
  const reached = scale.mode === 'length' ? reachedPosition(fill, values, scale.step) : -1;
  const positions = caps.map(
    (cap, i): DeskPosition => ({
      cap,
      name: names[i],
      value: values[i],
      text: values[i] === undefined ? names[i] : `${names[i]} · ${formatLength(values[i] as number)}`,
      reached: i === reached
    })
  );

  const motionKind = deskMotion(coverState?.reported);
  const motion =
    motionKind === 'up'
      ? t('widgets.desk.moving_up')
      : motionKind === 'down'
        ? t('widgets.desk.moving_down')
        : motionKind === 'idle'
          ? t('widgets.desk.idle')
          : '';
  return { scale, heightText, fill, target: targetValue, positions, reached, motion, moving: motionKind === 'up' || motionKind === 'down' };
}
