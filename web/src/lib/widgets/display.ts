import { get } from 'svelte/store';
import type { Choice } from '$lib/admin/schema';
import { batteryRows, BATTERY_PROBLEM, BATTERY_WARNING, type BatteryRow } from '$lib/battery';
import type { Device } from '$lib/devices';
import { powerRows } from '$lib/energy';
import { namedIcon } from '$lib/icons';
import { paletteVar } from '$lib/palette';
import { states } from '$lib/ws';
import { energyData } from './energy-source';
import type { Live } from './home-data';
import { idList, openingRows, presenceRows, sortByIncludeOrder, temperatureGroups } from './home-data';
import { displayName } from '$lib/text';

/**
 * Display options shared by the built-in list widgets (config, all optional):
 *  - `show_<part>` booleans, default true (false hides that part),
 *  - `labels`: {entry id: custom name}, `icons`: {entry id: "mdi:name"} and
 *    `colors`: {entry id: palette colour} (see $lib/palette),
 *    all only for this widget instance; an empty or missing entry means the
 *    original name / the widget's own icon.
 * The entry id is the capability id (battery, temperature, openings,
 * presence) or the device id (power, consumption by device).
 */

/** Where the label of a value stands: above it (default) or below it. */
export type LabelPosition = 'above' | 'below';

/** `label_position` of a widget config: "below", anything else (also missing) is "above". */
export const labelPosition = (config: Record<string, unknown>): LabelPosition => (config.label_position === 'below' ? 'below' : 'above');

/** A `show_*` flag: everything is shown unless the config says `false`. */
export const shows = (config: Record<string, unknown>, key: string): boolean => config[key] !== false;

function stringMap(v: unknown): Record<string, string> {
  const out: Record<string, string> = {};
  if (v && typeof v === 'object' && !Array.isArray(v)) {
    for (const [k, val] of Object.entries(v)) if (typeof val === 'string' && val.trim() !== '') out[k] = val.trim();
  }
  return out;
}

/** The custom name of an entry, else `fallback`. */
export function entryName(config: Record<string, unknown>, id: string, fallback: string): string {
  return stringMap(config.labels)[id] ?? fallback;
}

/** The SVG path of an entry's custom icon (`icons` map), else `fallback`. */
export function entryIcon(config: Record<string, unknown>, id: string, fallback: string): string;
export function entryIcon(config: Record<string, unknown>, id: string): string | undefined;
export function entryIcon(config: Record<string, unknown>, id: string, fallback?: string): string | undefined {
  return namedIcon(stringMap(config.icons)[id]) ?? fallback;
}

/** The CSS colour of an entry's colour (`colors` map, a name of the fixed palette), else undefined. */
export function entryColor(config: Record<string, unknown>, id: string): string | undefined {
  return paletteVar(stringMap(config.colors)[id]);
}

const limitOf = (v: unknown, def: number) => (typeof v === 'number' && Number.isFinite(v) ? Math.min(100, Math.max(1, Math.round(v))) : def);

/**
 * The batteries a `battery_list` shows: lowest first; `include_ids` (non-empty)
 * limits to these and puts them in the listed order; `exclude_ids` drops
 * some; `only_low` keeps those below the warning limit; `limit` N keeps the N
 * weakest (by level, whatever the display order is).
 */
export function pickBatteries(devices: Device[], live: Live, config: Record<string, unknown>): { all: BatteryRow[]; shown: BatteryRow[] } {
  const warn = limitOf(config.warn_below, BATTERY_WARNING);
  const problem = Math.min(limitOf(config.critical_below, BATTERY_PROBLEM), warn);
  const all = batteryRows(devices, live, { warning: warn, problem });
  const include = idList(config, 'include_ids');
  const exclude = new Set(idList(config, 'exclude_ids'));
  let rows = all.filter((b) => !exclude.has(b.capabilityId) && (include.length === 0 || include.includes(b.capabilityId)));
  if (config.only_low === true) rows = rows.filter((b) => b.level === 'warning' || b.level === 'problem');
  if (typeof config.limit === 'number' && config.limit >= 1) {
    const keep = new Set(rows.slice(0, Math.floor(config.limit)).map((b) => b.capabilityId));
    rows = rows.filter((b) => keep.has(b.capabilityId));
  }
  if (include.length > 0) rows = sortByIncludeOrder([...rows], include);
  return { all, shown: rows };
}

/** The options of `presenceRows` from a presence widget's config. */
export const presenceOpts = (config: Record<string, unknown>) => ({
  devices: config.show_devices !== false,
  include_ids: idList(config, 'include_ids'),
  exclude_ids: idList(config, 'exclude_ids')
});

/**
 * The entries a widget of this type currently shows (id and original name),
 * in the order of the widget: what the settings offer to rename. Unknown
 * types and widgets without per-entry options give [].
 */
export function entriesFor(type: string, devices: Device[], config: Record<string, unknown>, live: Live = (id) => get(states).get(id)): Choice[] {
  switch (type) {
    case 'battery_list':
      // The entries to choose among, not only what the options show now: all of the included set.
      return pickBatteries(devices, live, { ...config, limit: undefined, only_low: undefined }).shown.map((b) => ({ value: b.capabilityId, label: b.name }));
    case 'temperature_list':
      return temperatureGroups(devices, live, config).flatMap((g) => g.rows.map((r) => ({ value: r.capabilityId, label: r.name })));
    case 'opening_list':
      return openingRows(devices, live, config).filter((r) => config.show_closed !== false || r.state !== 'closed').map((r) => ({ value: r.capabilityId, label: r.name }));
    case 'presence':
      return presenceRows(devices, live, presenceOpts(config)).map((r) => ({ value: r.capabilityId, label: r.name }));
    case 'power_list':
      return powerRows(devices, live).map((r) => ({ value: r.deviceId, label: r.name }));
    case 'energy_by_device': {
      const s = get(energyData);
      return s.status === 'ready' ? [...s.data.devices].sort((a, b) => b.kwh - a.kwh || a.name.localeCompare(b.name)).map((d) => ({ value: d.device_id, label: displayName(d.name) })) : [];
    }
    default:
      return [];
  }
}
