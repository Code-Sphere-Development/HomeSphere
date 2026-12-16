import { bool, currentState, field, num, str, type Capability, type CapabilityState, type Device } from '$lib/devices';
import { compareNames } from '$lib/floors';
import { formatDate } from '$lib/i18n';
import type { CapState as WsCapState } from '$lib/ws';
import type { HistoryPoint } from './contract';
import { displayName } from '$lib/text';

/**
 * Data preparation of the home widgets (Wetter, Anwesenheit, Temperaturen,
 * Fenster & Türen, Akkus): pure functions over the viewer's own device list
 * and the live states, so what the widgets show and how it is sorted is
 * testable without a component.
 */

export type Translate = (key: string, params?: Record<string, string | number>) => string;
export type Live = (capId: string) => WsCapState | undefined;

/** Who may be shown: capabilities the viewer may see, of real devices (no groups). */
export function visibleCaps(devices: Device[]): { device: Device; cap: Capability }[] {
  const out: { device: Device; cap: Capability }[] = [];
  for (const device of devices) {
    if (device.is_group) continue;
    for (const cap of device.capabilities) if (cap.level !== 'none') out.push({ device, cap });
  }
  return out;
}

const stateOf = (cap: Capability, live: Live): CapabilityState => currentState(cap, live(cap.id));

/** The room name a device is sorted and grouped by ("" without a room). */
export const areaName = (d: Device): string => d.area?.name ?? '';

/** Names compare naturally; empty names (no room) come last. */
export function compareAreaNames(a: string, b: string): number {
  if (!a !== !b) return a ? -1 : 1;
  return compareNames(a, b);
}

/** The area filter of a config (`area_ids`): the ids, empty = every room. */
export function areaFilter(config: Record<string, unknown>): string[] {
  return Array.isArray(config.area_ids) ? config.area_ids.filter((v): v is string => typeof v === 'string' && v !== '') : [];
}

/**
 * Sorts rows into the order of `include` (ids not listed go last). The
 * positions are precomputed in a Map, so the comparator is O(1).
 */
export function sortByIncludeOrder<T extends { capabilityId: string }>(rows: T[], include: string[]): T[] {
  const index = new Map<string, number>();
  include.forEach((id, i) => {
    if (!index.has(id)) index.set(id, i);
  });
  const pos = (r: T) => index.get(r.capabilityId) ?? Number.MAX_SAFE_INTEGER;
  return rows.sort((a, b) => pos(a) - pos(b));
}

export function idList(config: Record<string, unknown>, key: string): string[] {
  const v = config[key];
  return Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string' && x !== '') : [];
}

const inAreas = (d: Device, areas: string[]) => areas.length === 0 || (d.area !== null && areas.includes(d.area.id));

/** The name of a capability's row: the device, plus the capability's own name when the device has several of the kind. */
export function rowName(device: Device, cap: Capability): string {
  const same = device.capabilities.filter((c) => c.display_type === cap.display_type).length;
  return same > 1 && cap.name ? `${displayName(device.name)}: ${cap.name}` : displayName(device.name);
}

/** "seit 14:32" today, else "seit 3. Dez." (empty without a time). */
export function sinceText(iso: string | null | undefined, now: Date, t: Translate): string {
  if (!iso) return '';
  const at = new Date(iso);
  if (Number.isNaN(at.getTime())) return '';
  const sameDay = at.toDateString() === now.toDateString();
  return t('widgets.since', { time: sameDay ? formatDate(at, { timeStyle: 'short' }) : formatDate(at, { day: 'numeric', month: 'short' }) });
}

// ---------------------------------------------------------------- Wetter

export const WEATHER_CONDITIONS = [
  'clear',
  'partly_cloudy',
  'cloudy',
  'fog',
  'drizzle',
  'rain',
  'heavy_rain',
  'freezing_rain',
  'snow',
  'sleet',
  'showers',
  'snow_showers',
  'thunderstorm',
  'hail',
  'windy',
  'unknown'
] as const;
export type WeatherCondition = (typeof WEATHER_CONDITIONS)[number];

/** A capability of the weather contract (attributes.weather_contract == 1). */
export const isWeatherCap = (c: Capability): boolean => c.attributes?.weather_contract === 1;

export interface DailyForecast {
  date: string;
  condition: WeatherCondition;
  max: number | null;
  min: number | null;
  rain: number | null;
}
export interface HourlyForecast {
  time: string;
  hour: Date;
  condition: WeatherCondition;
  temperature: number | null;
  isDay: boolean;
  rain: number | null;
}
export interface WeatherView {
  condition: WeatherCondition;
  conditionLabel: string;
  isDay: boolean;
  temperature: number | null;
  apparent: number | null;
  humidity: number | null;
  wind: number | null;
  location: string;
  attribution: string;
  daily: DailyForecast[];
  hourly: HourlyForecast[];
}

/** An unknown or missing condition reads as "unknown". */
export function conditionOf(v: unknown): WeatherCondition {
  return typeof v === 'string' && (WEATHER_CONDITIONS as readonly string[]).includes(v) ? (v as WeatherCondition) : 'unknown';
}

const numOrNull = (v: unknown): number | null => (typeof v === 'number' && Number.isFinite(v) ? v : null);
const objects = (v: unknown): Record<string, unknown>[] => (Array.isArray(v) ? v.filter((x): x is Record<string, unknown> => x !== null && typeof x === 'object' && !Array.isArray(x)) : []);

/** The label of a condition from attributes.value_labels ({condition: {de, en}} or {condition: "text"}), else the built-in text. */
function conditionLabel(cap: Capability, c: WeatherCondition, locale: string, t: Translate): string {
  const labels = cap.attributes?.value_labels;
  const entry = labels && typeof labels === 'object' ? (labels as Record<string, unknown>)[c] : undefined;
  if (typeof entry === 'string' && entry.trim()) return entry;
  if (entry && typeof entry === 'object') {
    const e = entry as Record<string, unknown>;
    const v = e[locale] ?? e.de ?? e.en;
    if (typeof v === 'string' && v.trim()) return v;
  }
  return t(`widgets.weather.conditions.${c}`);
}

/**
 * The weather as the widget shows it, from the state (live) of a weather-contract capability.
 * Forecasts come from the state if it carries them, else from the capability's attributes.
 * Daily entries are in date order (the first of today), hourly in time order.
 */
export function weatherView(cap: Capability, s: CapabilityState, locale: string, t: Translate): WeatherView {
  const r = s.reported;
  const condition = conditionOf(str(r, 'value'));
  const forecast = (key: string) => objects(field(r, key) ?? cap.attributes?.[key]);
  const daily = forecast('forecast_daily')
    .flatMap((e) => (typeof e.date === 'string' && /^\d{4}-\d{2}-\d{2}/.test(e.date) ? [{ date: e.date.slice(0, 10), condition: conditionOf(e.condition), max: numOrNull(e.temp_max), min: numOrNull(e.temp_min), rain: numOrNull(e.precipitation_probability) }] : []))
    .sort((a, b) => a.date.localeCompare(b.date));
  const hourly = forecast('forecast_hourly')
    .flatMap((e) => {
      const hour = typeof e.time === 'string' ? new Date(e.time) : null;
      if (!hour || Number.isNaN(hour.getTime())) return [];
      return [{ time: e.time as string, hour, condition: conditionOf(e.condition), temperature: numOrNull(e.temperature), isDay: e.is_day !== false, rain: numOrNull(e.precipitation_probability) }];
    })
    .sort((a, b) => a.hour.getTime() - b.hour.getTime());
  const attr = (k: string) => (typeof cap.attributes?.[k] === 'string' ? (cap.attributes[k] as string) : '');
  return {
    condition,
    conditionLabel: conditionLabel(cap, condition, locale, t),
    isDay: bool(r, 'is_day') !== false,
    temperature: num(r, 'temperature') ?? null,
    apparent: num(r, 'apparent_temperature') ?? null,
    humidity: num(r, 'humidity') ?? null,
    wind: num(r, 'wind_speed') ?? null,
    location: attr('location_name'),
    attribution: attr('attribution'),
    daily,
    hourly
  };
}

/** The local calendar day "YYYY-MM-DD" of a date. */
export const localDay = (d: Date): string => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;

/** The days to show: from today on (past days of a stale forecast are dropped), at most `n`. */
export function upcomingDays(daily: DailyForecast[], now: Date, n: number): DailyForecast[] {
  const today = localDay(now);
  return daily.filter((d) => d.date >= today).slice(0, n);
}

/** The next hours of today's strip: from the current hour on, at most `n`. */
export function upcomingHours(hourly: HourlyForecast[], now: Date, n: number): HourlyForecast[] {
  const from = now.getTime() - 30 * 60_000;
  return hourly.filter((h) => h.hour.getTime() >= from).slice(0, n);
}

/** The weather capability to show: the configured one if visible, else the first (by device name) of the contract. */
export function pickWeather(devices: Device[], capabilityId: unknown): { device: Device; cap: Capability } | null {
  const all = visibleCaps(devices).filter((x) => isWeatherCap(x.cap));
  if (typeof capabilityId === 'string' && capabilityId) return all.find((x) => x.cap.id === capabilityId) ?? null;
  return all.sort((a, b) => compareNames(displayName(a.device.name), displayName(b.device.name)) || a.cap.id.localeCompare(b.cap.id))[0] ?? null;
}

// ---------------------------------------------------------------- Anwesenheit

export type PresenceKind = 'home' | 'away' | 'unknown';
export interface PresenceRow {
  capabilityId: string;
  /** A person of the helpers (otherwise a device, e.g. the HomeSphere app). */
  person: boolean;
  name: string;
  kind: PresenceKind;
  uncertain: boolean;
  zone: string;
  since: string | null;
  /** Of a person: the capability IDs of its sources (its phones), as the core lists them; empty for devices. */
  sources: string[];
}

/** A line of the widget: a person with the devices that are its sources, or a device without a person. */
export type PresenceEntry = PresenceRow & { devices: PresenceRow[] };

/**
 * One entry per person: the device rows that are a source of a person move
 * under it (a phone is the person's, not a second guest); devices of nobody
 * stay entries of their own. The order of `rows` is kept.
 */
export function presenceEntries(rows: PresenceRow[]): PresenceEntry[] {
  const owner = new Map<string, PresenceRow>();
  for (const r of rows) if (r.person) for (const id of r.sources) if (!owner.has(id)) owner.set(id, r);
  const out: PresenceEntry[] = rows.filter((r) => r.person || !owner.has(r.capabilityId)).map((r) => ({ ...r, devices: [] }));
  for (const r of rows) {
    const o = owner.get(r.capabilityId);
    if (!r.person && o) out.find((e) => e.capabilityId === o.capabilityId)?.devices.push(r);
  }
  return out;
}

/** Initials for the avatar: first letters of up to two words. */
export function initials(name: string): string {
  const words = name.trim().split(/\s+/).filter(Boolean);
  if (words.length === 0) return '?';
  const first = [...words[0]][0] ?? '';
  const last = words.length > 1 ? ([...words[words.length - 1]][0] ?? '') : '';
  return (first + last).toLocaleUpperCase();
}

const KIND_ORDER: Record<PresenceKind, number> = { home: 0, away: 1, unknown: 2 };

/**
 * Persons (the helpers' presence capabilities "person:<id>") and devices with a
 * presence binary sensor (the HomeSphere app), home first, then by name.
 * "Jemand zu Hause" (anyone) is no person. The zone of a device is its zone
 * sensor on the same device, shown with the plugin's label.
 */
export function presenceRows(devices: Device[], live: Live, opts: { devices?: boolean; include_ids?: string[]; exclude_ids?: string[] } = {}): PresenceRow[] {
  const rows: PresenceRow[] = [];
  const include = opts.include_ids ?? [];
  const exclude = new Set(opts.exclude_ids ?? []);
  for (const { device, cap } of visibleCaps(devices)) {
    if (cap.display_type !== 'presence' || cap.key === 'anyone') continue;
    if (exclude.has(cap.id) || (include.length > 0 && !include.includes(cap.id))) continue;
    const person = cap.key.startsWith('person:');
    if (!person && opts.devices === false) continue;
    const s = stateOf(cap, live);
    const on = s.availability === 'unavailable' ? undefined : bool(s.reported, 'on');
    // The zone the capability itself reports (state key `zone`, e.g. from the HA bridge): shown when not home.
    const own = str(s.reported, 'zone')?.trim() ?? '';
    const ownLabels = cap.attributes?.value_labels;
    const ownLabel = own && ownLabels && typeof ownLabels === 'object' ? (ownLabels as Record<string, unknown>)[own] : undefined;
    let zone = on === false && own !== '' && own !== 'home' && own !== 'not_home' ? (typeof ownLabel === 'string' && ownLabel ? ownLabel : own) : '';
    if (!person && zone === '') {
      const z = device.capabilities.find((c) => c.key === 'zone' && c.level !== 'none');
      if (z) {
        const v = str(stateOf(z, live).reported, 'value');
        const labels = z.attributes?.value_labels;
        const label = v && labels && typeof labels === 'object' ? (labels as Record<string, unknown>)[v] : undefined;
        zone = typeof label === 'string' && label ? label : (v ?? '');
      }
    }
    rows.push({
      capabilityId: cap.id,
      person,
      name: person ? cap.name || displayName(device.name) : displayName(device.name),
      kind: on === undefined ? 'unknown' : on ? 'home' : 'away',
      uncertain: bool(s.reported, 'uncertain') === true,
      zone,
      since: s.reported_at,
      sources: person && Array.isArray(cap.attributes?.sources) ? cap.attributes.sources.filter((v): v is string => typeof v === 'string') : []
    });
  }
  // include_ids: exactly this order; otherwise home first, then by name.
  if (include.length > 0) return sortByIncludeOrder(rows, include);
  return rows.sort((a, b) => KIND_ORDER[a.kind] - KIND_ORDER[b.kind] || compareNames(a.name, b.name) || a.capabilityId.localeCompare(b.capabilityId));
}

// ---------------------------------------------------------------- Temperaturen

export interface TempRow {
  capabilityId: string;
  name: string;
  /** Display type of the sensor: temperature, or humidity / pressure when listed explicitly. */
  kind: string;
  value: number | null;
  unit: string;
  humidity: number | null;
}
export interface TempGroup {
  areaId: string;
  area: string;
  /** Position of the room's floor in the core's order (devices come sorted by floor); rooms without floor or room last. */
  floorRank: number;
  rows: TempRow[];
}

/** Temperature sensors: display type "temperature" (a sensor of device class temperature). */
export const isTemperature = (c: Capability): boolean => c.type === 'sensor' && c.display_type === 'temperature';

/** Other sensor kinds a temperature list may show when they are named in `include_ids`. */
export const MEASURE_KINDS = ['humidity', 'pressure'] as const;
export const isMeasure = (c: Capability): boolean => c.type === 'sensor' && (MEASURE_KINDS as readonly string[]).includes(c.display_type);
const DEFAULT_UNITS: Record<string, string> = { temperature: '°C', humidity: '%', pressure: 'hPa' };

const unitOfCap = (cap: Capability, s: CapabilityState): string =>
  str(s.reported, 'unit') ?? (typeof cap.attributes?.unit === 'string' ? cap.attributes.unit : (DEFAULT_UNITS[cap.display_type] ?? ''));

/**
 * All temperature sensors grouped by room (rooms by floor, then name, "ohne Raum"
 * last, the sensors of a room by name), with the humidity of the same device if it has
 * one. config: area_ids (empty: every room), include_ids (non-empty: only
 * these sensors, which may also be humidity or pressure sensors), exclude_ids.
 * Rooms without sensors are not listed.
 */
export function temperatureGroups(devices: Device[], live: Live, config: Record<string, unknown>): TempGroup[] {
  const areas = areaFilter(config);
  const include = idList(config, 'include_ids');
  const exclude = new Set(idList(config, 'exclude_ids'));
  const groups = new Map<string, TempGroup>();
  // The floors in the order of the device list (the core sorts it by floor level, then room name).
  const floorRank = new Map<string, number>();
  for (const d of devices) if (d.area?.floor_id && !floorRank.has(d.area.floor_id)) floorRank.set(d.area.floor_id, floorRank.size);
  for (const { device, cap } of visibleCaps(devices)) {
    const listed = include.includes(cap.id);
    if (!(isTemperature(cap) || (listed && isMeasure(cap))) || !inAreas(device, areas) || exclude.has(cap.id)) continue;
    if (include.length > 0 && !listed) continue;
    const s = stateOf(cap, live);
    const hum = device.capabilities.find((c) => c.display_type === 'humidity' && c.level !== 'none');
    const hs = hum ? stateOf(hum, live) : undefined;
    const row: TempRow = {
      capabilityId: cap.id,
      name: rowName(device, cap),
      kind: cap.display_type,
      value: s.availability === 'unavailable' ? null : (num(s.reported, 'value') ?? null),
      unit: unitOfCap(cap, s),
      humidity: cap.display_type === 'temperature' && hs && hs.availability !== 'unavailable' ? (num(hs.reported, 'value') ?? null) : null
    };
    const key = device.area?.id ?? '';
    const g = groups.get(key) ?? { areaId: key, area: areaName(device), floorRank: floorRank.get(device.area?.floor_id ?? '') ?? Number.MAX_SAFE_INTEGER, rows: [] };
    g.rows.push(row);
    groups.set(key, g);
  }
  const out = [...groups.values()];
  for (const g of out) g.rows.sort((a, b) => compareNames(a.name, b.name) || a.capabilityId.localeCompare(b.capabilityId));
  return out.sort((a, b) => (!a.area !== !b.area ? (a.area ? -1 : 1) : a.floorRank - b.floorRank || compareAreaNames(a.area, b.area) || a.areaId.localeCompare(b.areaId)));
}

export type Trend = 'up' | 'down' | 'flat';

/** Direction of the change over the history points against the current value (±0.3 degrees is flat). */
export function trendOf(points: HistoryPoint[], current: number | null): Trend | null {
  if (current === null) return null;
  const values = points.map((p) => num(p.reported, 'value')).filter((v): v is number => v !== undefined);
  if (values.length < 2) return null;
  const early = values.slice(0, Math.max(1, Math.floor(values.length / 3)));
  const base = early.reduce((a, b) => a + b, 0) / early.length;
  const diff = current - base;
  return diff > 0.3 ? 'up' : diff < -0.3 ? 'down' : 'flat';
}

// ---------------------------------------------------------------- Fenster & Türen

export const OPENING_TYPES = ['door', 'window'] as const;
export type OpeningState = 'open' | 'closed' | 'unknown';
export interface OpeningMember {
  capabilityId: string;
  name: string;
  state: OpeningState;
  since: string | null;
}
export interface OpeningRow {
  capabilityId: string;
  name: string;
  area: string;
  kind: 'door' | 'window';
  state: OpeningState;
  since: string | null;
  /** Only for a contact group: the visible contacts (nested groups resolved), open ones first. */
  members?: OpeningMember[];
}

const OPENING_ORDER: Record<OpeningState, number> = { open: 0, closed: 1, unknown: 2 };

const isOpeningCap = (cap: Capability): boolean => cap.type === 'binary_sensor' && (cap.display_type === 'door' || cap.display_type === 'window');

/**
 * Doors and windows (binary sensors of display type door/window), open ones
 * first (longest open first), then closed ones by room and name, unknown last.
 * config: area_ids, include_ids (non-empty: only these, in this order),
 * exclude_ids, `combine_groups` (default on): a contact group the viewer sees
 * is ONE row (open if one member is open, the time is that of the earliest
 * open member) and its members are not listed again; a contact in no shown
 * group stays a row of its own, one in two groups is in both. Of nested
 * groups only the outermost shows (a group whose members all belong to a
 * larger shown group is that group's member). A group is in a room if it or
 * one of its members is.
 */
export function openingRows(devices: Device[], live: Live, config: Record<string, unknown>): OpeningRow[] {
  const areas = areaFilter(config);
  const include = idList(config, 'include_ids');
  const exclude = new Set(idList(config, 'exclude_ids'));
  const combine = config.combine_groups !== false;
  const listed = (id: string) => !exclude.has(id) && (include.length === 0 || include.includes(id));
  const toState = (s: CapabilityState): OpeningState => {
    const on = s.availability === 'unavailable' ? undefined : bool(s.reported, 'on');
    return on === undefined ? 'unknown' : on ? 'open' : 'closed';
  };
  const rows: OpeningRow[] = [];
  const byCap = new Map<string, { device: Device; cap: Capability }>();
  for (const e of visibleCaps(devices)) byCap.set(e.cap.id, e);
  for (const { device, cap } of visibleCaps(devices)) {
    if (!isOpeningCap(cap) || !inAreas(device, areas) || !listed(cap.id)) continue;
    const s = stateOf(cap, live);
    rows.push({ capabilityId: cap.id, name: rowName(device, cap), area: areaName(device), kind: cap.display_type as 'door' | 'window', state: toState(s), since: s.reported_at });
  }
  const covered = new Set<string>();
  const groups: OpeningRow[] = [];
  if (combine) {
    for (const device of devices) {
      if (!device.is_group) continue;
      for (const cap of device.capabilities) {
        if (cap.level === 'none' || !isOpeningCap(cap) || !cap.members || cap.members.length === 0 || !listed(cap.id)) continue;
        const members: OpeningMember[] = [];
        let inRoom = inAreas(device, areas);
        for (const id of cap.members) {
          const m = byCap.get(id);
          if (!m) continue;
          const s = stateOf(m.cap, live);
          members.push({ capabilityId: id, name: rowName(m.device, m.cap), state: toState(s), since: s.reported_at });
          if (inAreas(m.device, areas)) inRoom = true;
        }
        if (members.length === 0 || !inRoom) continue;
        const anyOpen = members.some((m) => m.state === 'open');
        const known = members.some((m) => m.state !== 'unknown');
        const state: OpeningState = anyOpen ? 'open' : !known || stateOf(cap, live).availability === 'unavailable' ? 'unknown' : 'closed';
        const times = members.filter((m) => m.state === 'open' && m.since).map((m) => new Date(m.since as string).getTime());
        members.sort((a, b) => OPENING_ORDER[a.state] - OPENING_ORDER[b.state] || compareNames(a.name, b.name) || a.capabilityId.localeCompare(b.capabilityId));
        groups.push({
          capabilityId: cap.id,
          name: rowName(device, cap),
          area: areaName(device),
          kind: cap.display_type as 'door' | 'window',
          state,
          since: times.length > 0 ? new Date(Math.min(...times)).toISOString() : null,
          members
        });
      }
    }
    // Nested: a group whose contacts are all in a larger group is that group's member.
    const sets = groups.map((g) => new Set(g.members!.map((m) => m.capabilityId)));
    groups.forEach((g, i) => {
      if (sets.some((o, j) => j !== i && o.size > sets[i].size && [...sets[i]].every((id) => o.has(id)))) return;
      rows.push(g);
      for (const m of g.members!) covered.add(m.capabilityId);
    });
  }
  const shown = rows.filter((r) => r.members || !covered.has(r.capabilityId));
  const at = (r: OpeningRow) => (r.since ? new Date(r.since).getTime() : Number.POSITIVE_INFINITY);
  if (include.length > 0) return sortByIncludeOrder(shown, include);
  return shown.sort((a, b) => {
    if (a.state !== b.state) return OPENING_ORDER[a.state] - OPENING_ORDER[b.state];
    if (a.state === 'open' && at(a) !== at(b)) return at(a) < at(b) ? -1 : 1;
    return compareAreaNames(a.area, b.area) || compareNames(a.name, b.name) || a.capabilityId.localeCompare(b.capabilityId);
  });
}

/** The number of open doors and windows: physical contacts, each once, however many rows or groups hold it. */
export function openCount(rows: OpeningRow[]): number {
  const ids = new Set<string>();
  for (const r of rows) {
    if (r.members) {
      for (const m of r.members) if (m.state === 'open') ids.add(m.capabilityId);
    } else if (r.state === 'open') ids.add(r.capabilityId);
  }
  return ids.size;
}
