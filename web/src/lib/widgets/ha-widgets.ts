import { bool, field, num, str, type Capability, type CapabilityState } from '$lib/devices';
import { formatNumber } from '$lib/i18n';
import { namedIcon } from '$lib/icons';
import type { BoundCapability } from './contract';

/**
 * Data preparation of the widgets that rebuild typical Home Assistant cards
 * (timer countdown, room card): pure functions, testable without a component.
 */

type Translate = (key: string, params?: Record<string, string | number>) => string;

// ------------------------------------------------------- Media shortcuts

export interface Shortcut {
  name: string;
  /** Play this media id at once. */
  id?: string;
  /** The `kind` sent with the id, if given. */
  itemKind?: string;
  /** Open the player's media list of this kind (playlists, artists, albums, tracks). */
  kind?: string;
}

export const SHORTCUT_KINDS = ['playlists', 'artists', 'albums', 'tracks'] as const;

/** The shortcuts of a media card config: at most 8 with a name and an id or a known kind; the rest is ignored. */
export function shortcutsOf(config: Record<string, unknown>): Shortcut[] {
  const raw = config.shortcuts;
  if (!Array.isArray(raw)) return [];
  const out: Shortcut[] = [];
  for (const e of raw) {
    if (out.length >= 8) break;
    if (!e || typeof e !== 'object') continue;
    const r = e as Record<string, unknown>;
    const name = typeof r.name === 'string' ? r.name.trim() : '';
    const id = typeof r.id === 'string' && r.id.trim() !== '' ? r.id.trim() : undefined;
    const kind = typeof r.kind === 'string' && (SHORTCUT_KINDS as readonly string[]).includes(r.kind) ? r.kind : undefined;
    if (!name || (id === undefined && kind === undefined)) continue;
    // With an id the kind (when given) tells the player what the id is: sent in its singular, like a media_list entry's kind.
    out.push(id !== undefined ? { name, id, ...(kind ? { itemKind: kind.replace(/s$/, '') } : {}) } : { name, kind });
  }
  return out;
}

/** The media list entries of a kind ("playlists" matches entries of kind "playlist" or "playlists"), in the player's order. */
export function shortcutItems<T extends { kind: string }>(items: T[], kind: string | undefined): T[] {
  if (!kind) return [];
  const one = kind.replace(/s$/, '');
  return items.filter((i) => i.kind === kind || i.kind === one);
}

// ------------------------------------------------------------- Tile look

/** The accents `active_color` knows; "amber" (stored name, shown as "Standard") is the default: the theme's one "on" colour. */
export const ACTIVE_COLORS = ['amber', 'accent', 'blue', 'green', 'red', 'purple', 'orange'] as const;
export type ActiveColor = (typeof ACTIVE_COLORS)[number];

/**
 * The look options of the tile family (tile, light, climate): `style` "pill", `layout` "vertical", `active_color`.
 * fallback: the accent without an own `active_color` (the default look).
 */
export function tileStyle(
  config: Record<string, unknown>,
  fallback: ActiveColor = 'amber'
): { pill: boolean; vertical: boolean; accent: ActiveColor } {
  const c = config.active_color;
  const accent = (ACTIVE_COLORS as readonly unknown[]).includes(c) ? (c as ActiveColor) : fallback;
  return { pill: config.style === 'pill', vertical: config.layout === 'vertical', accent };
}

/**
 * Whether a thermostat is heating now: `hvac_action` (or `action`) when it
 * reports one ("heating"); else mode "heat" while it is colder than the
 * target (or either is unknown, then the mode alone says it).
 */
export function climateHeating(reported: unknown): boolean {
  const action = str(reported, 'hvac_action') ?? str(reported, 'action');
  if (action !== undefined) return action === 'heating';
  if (str(reported, 'mode') !== 'heat') return false;
  const now = num(reported, 'current_temperature');
  const target = num(reported, 'target_temperature');
  return now === undefined || target === undefined || now < target;
}

/**
 * Whether a thermostat tile is tinted (all sizes alike): only when the tile
 * has an `active_color` set AND the thermostat is heating (`climateHeating`).
 * Without `active_color` no size is ever tinted (a thermostat is "on" all the
 * time; the state line already says "Heizen").
 */
export function climateTinted(config: Record<string, unknown>, reported: unknown): boolean {
  return (ACTIVE_COLORS as readonly unknown[]).includes(config.active_color) && climateHeating(reported);
}

// ------------------------------------------------------------------- Timer

export type TimerStatus = 'idle' | 'active' | 'paused';

export interface TimerView {
  status: TimerStatus;
  /** Remaining seconds: counting down while active, frozen while paused, undefined when idle. */
  remaining?: number;
  /** While active: when the timer ends (epoch ms), the countdown's reference. */
  finishesAt?: number;
}

const TIMER_KEYS = ['finishes_at', 'remaining'] as const;

/**
 * A timer sensor is recognised by its state keys (`finishes_at` while active,
 * `remaining`), in the reported state or the attributes, never by the plugin
 * that delivers it.
 */
export function isTimerCap(cap: Pick<Capability, 'type' | 'attributes'>, reported: unknown): boolean {
  if (cap.type !== 'sensor') return false;
  return TIMER_KEYS.some((k) => field(reported, k) !== undefined || (cap.attributes ?? {})[k] !== undefined);
}

/** Seconds from a number, a numeric string or "H:MM:SS" (HA style); undefined otherwise. */
export function parseSeconds(v: unknown): number | undefined {
  if (typeof v === 'number') return Number.isFinite(v) && v >= 0 ? v : undefined;
  if (typeof v !== 'string' || v.trim() === '') return undefined;
  const parts = v.trim().split(':');
  if (parts.length > 3) return undefined;
  let total = 0;
  for (const p of parts) {
    const n = Number(p);
    if (!Number.isFinite(n) || n < 0) return undefined;
    total = total * 60 + n;
  }
  return total;
}

/** The timer state at `nowMs`. Active without a usable `finishes_at` falls back to the static `remaining`. */
export function timerView(reported: unknown, nowMs: number): TimerView {
  const value = str(reported, 'value') ?? str(reported, 'option'); // sensor timers report value, the helper timer (a select) option
  const remaining = parseSeconds(field(reported, 'remaining'));
  if (value === 'active') {
    const at = Date.parse(str(reported, 'finishes_at') ?? '');
    if (Number.isFinite(at)) return { status: 'active', finishesAt: at, remaining: Math.max(0, (at - nowMs) / 1000) };
    return { status: 'active', remaining };
  }
  if (value === 'paused') return { status: 'paused', remaining };
  return { status: 'idle' };
}

/** mm:ss, from one hour h:mm:ss; rounds up so the display reaches 00:00 exactly when the timer ends. */
export function formatCountdown(seconds: number): string {
  const s = Math.max(0, Math.ceil(seconds));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const pad = (n: number) => String(n).padStart(2, '0');
  return h > 0 ? `${h}:${pad(m)}:${pad(s % 60)}` : `${pad(m)}:${pad(s % 60)}`;
}

/** The text of a timer: countdown (active), remaining + "Pausiert" (paused), else the idle text ("Aus"). */
export function timerText(view: TimerView, t: Translate, idleText = ''): string {
  if (view.status === 'idle') return idleText.trim() || t('widgets.timer.idle');
  const time = view.remaining === undefined ? '–' : formatCountdown(view.remaining);
  return view.status === 'paused' ? `${time} · ${t('widgets.timer.paused')}` : time;
}

// -------------------------------------------------------------------- Raum

export type Occupancy = 'occupied' | 'free' | 'bed' | 'offline';

export interface RoomView {
  occupancy: Occupancy;
  temperature?: number;
  humidity?: number;
}

/** What a room card may show as occupancy by default: presence and motion binary sensors. */
const isOccupancyCap = (c: Capability) => c.type === 'binary_sensor' && (c.display_type === 'presence' || c.display_type === 'motion');

export type Lookup = (capId: string) => { cap: Capability; state: CapabilityState | undefined } | undefined;

const idOf = (config: Record<string, unknown>, key: string): string => (typeof config[key] === 'string' ? (config[key] as string).trim() : '');

/**
 * The state of a room card. `bound` are the capabilities of the room; the
 * override ids (`occupancy_capability_id`, `bed_capability_id`,
 * `temperature_capability_id`, `humidity_capability_id`) pick a capability
 * from anywhere via `lookup` instead. Occupancy: occupied when any sensor is
 * on, free when all are off, offline when none reports; an "in bed" sensor
 * that is on wins ("bed"). Temperature and humidity: the override or the
 * mean of the room's sensors.
 */
export function roomView(bound: BoundCapability[], config: Record<string, unknown>, lookup: Lookup, stateOf: (c: Capability) => CapabilityState | undefined): RoomView {
  const pick = (key: string): { cap: Capability; state: CapabilityState | undefined } | undefined => {
    const id = idOf(config, key);
    return id ? lookup(id) : undefined;
  };
  const reading = (cap: Capability, s: CapabilityState | undefined) => (!s || s.availability === 'unavailable' ? undefined : s);

  // occupancy
  const own = pick('occupancy_capability_id');
  const sensors = own ? [own] : bound.filter((b) => isOccupancyCap(b.cap)).map((b) => ({ cap: b.cap, state: stateOf(b.cap) }));
  const ons = sensors.map((x) => {
    const s = reading(x.cap, x.state);
    return s ? bool(s.reported, 'on') : undefined;
  });
  let occupancy: Occupancy = ons.some((v) => v === true) ? 'occupied' : ons.some((v) => v === false) ? 'free' : 'offline';
  const bed = pick('bed_capability_id');
  if (bed && occupancy !== 'offline') {
    const s = reading(bed.cap, bed.state);
    if (s && bool(s.reported, 'on') === true) occupancy = 'bed';
  }

  // temperature / humidity
  const values = (key: string, kind: string): number[] => {
    const o = pick(key);
    const src = o ? [o] : bound.filter((b) => b.cap.type === 'sensor' && b.cap.display_type === kind).map((b) => ({ cap: b.cap, state: stateOf(b.cap) }));
    const out: number[] = [];
    for (const x of src) {
      const s = reading(x.cap, x.state);
      const v = s ? num(s.reported, 'value') : undefined;
      if (v !== undefined) out.push(v);
    }
    return out;
  };
  const mean = (a: number[]) => (a.length ? a.reduce((x, y) => x + y, 0) / a.length : undefined);
  return { occupancy, temperature: mean(values('temperature_capability_id', 'temperature')), humidity: mean(values('humidity_capability_id', 'humidity')) };
}

/** 21,5 °C: one decimal, the language's decimal separator. */
export const formatTemperature = (v: number): string => `${formatNumber(v, { minimumFractionDigits: 1, maximumFractionDigits: 1 })} °C`;
/** 45 %: whole percent. */
export const formatHumidity = (v: number): string => `${formatNumber(v, { maximumFractionDigits: 0 })} %`;

/**
 * The room icon: the configured one when it is known, else a sofa; free
 * rooms use the outline variant ("<name>-outline") when the icon set has it.
 */
export function roomIcon(configured: unknown, occupied: boolean): string {
  const name = typeof configured === 'string' && namedIcon(configured) ? configured : 'mdi:sofa';
  if (occupied) return namedIcon(name)!;
  const outline = name.endsWith('-outline') ? name : `${name}-outline`;
  return namedIcon(outline) ?? namedIcon(name)!;
}

// ------------------------------------------------------------------ Zahlen

export interface SliderBounds {
  min: number;
  max: number;
  step: number;
  /** Decimals of `step` (0,5 gives 1): the precision of the shown value. */
  decimals: number;
}

/** min/max/step of a number capability from its attributes (defaults 0, 100, 1; an unusable range falls back). */
export function sliderBounds(attrs: Record<string, unknown> | undefined): SliderBounds {
  const n = (k: string): number | undefined => {
    const v = attrs?.[k];
    return typeof v === 'number' && Number.isFinite(v) ? v : undefined;
  };
  let min = n('min') ?? 0;
  let max = n('max') ?? 100;
  if (max <= min) {
    min = 0;
    max = 100;
  }
  const given = n('step');
  const step = given !== undefined && given > 0 ? given : 1;
  const frac = String(step).split('.')[1];
  return { min, max, step, decimals: frac ? Math.min(frac.length, 4) : 0 };
}
