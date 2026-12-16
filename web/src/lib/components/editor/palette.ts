import type { Area, Device } from '$lib/devices';
import { get } from 'svelte/store';
import { compareNames } from '$lib/floors';
import { locale, t } from '$lib/i18n';
import { listWidgets as registryList, type RegisteredWidget } from '$lib/widgets/registry';
import { displayName } from '$lib/text';

/** What a palette entry adds to the layout. */
export interface PaletteRef {
  capability_id?: string;
  device_id?: string;
  area_id?: string;
}

/** The gallery's categories, in the order they are listed. */
export type Category = 'devices' | 'info' | 'calendar' | 'energy' | 'media' | 'plugins' | 'other';
export const CATEGORIES: Category[] = ['devices', 'info', 'calendar', 'energy', 'media', 'plugins', 'other'];

/** The category of a widget type bound to nothing (or an info chip): by what it shows. */
export function categoryOfType(type: string): Category {
  if (/^[px]-/.test(type)) return 'plugins';
  if (/^(calendar_|info_calendar|info_tasks$|task_list$|chore_week$)/.test(type)) return 'calendar';
  if (/^(energy_|power_list$|info_power$|info_energy$)/.test(type)) return 'energy';
  if (/^(media|camera|printer)/.test(type)) return 'media';
  if (/^(weather|presence|health_|battery_list|temperature_list|opening_list|info_)/.test(type)) return 'info';
  return 'other';
}

/** The category of something bound to a device: cameras and players are media, everything else a device. */
function categoryOfDisplayType(displayType: string): Category {
  return displayType === 'media_player' || displayType === 'camera' ? 'media' : 'devices';
}

export interface PaletteEntry {
  key: string;
  category: Category;
  kind: 'capability' | 'group' | 'area' | 'widget';
  label: string;
  /** Second line: device kind, area, display type. */
  detail: string;
  /** The widget types that fit (the suggested one first). */
  types: string[];
  suggested: string;
  ref: PaletteRef;
  /** Lower-case text the search matches against. */
  haystack: string;
}

type List = (f?: { displayType?: string }) => RegisteredWidget[];

/**
 * The widget type to suggest among the `fitting` ones for a display type: one
 * made for it (e.g. `light` for "light"; of several the one that lists most
 * display types, the general one, not a special case such as the timer), else
 * the plain `tile`, which fits every capability.
 */
export function pickSuggested(fitting: RegisteredWidget[], displayType: string): string | undefined {
  const made = fitting
    .filter((w) => w.spec.displayTypes?.includes(displayType))
    .sort((a, b) => b.spec.displayTypes!.length - a.spec.displayTypes!.length)[0];
  return made?.spec.type ?? (fitting.some((w) => w.spec.type === 'tile') ? 'tile' : fitting[0]?.spec.type);
}

/** The widget type to suggest for a capability of a display type (see pickSuggested). */
export function suggestWidgetType(displayType: string, list: List = registryList): string {
  return pickSuggested(list({ displayType }), displayType) ?? 'tile';
}

function displayTypeName(dt: string): string {
  const k = `display_types.${dt}`;
  const s = t(k);
  return s === k ? dt : s;
}

/**
 * Everything that can be added: the capabilities of devices, groups, areas
 * and the widget types bound to nothing. Sorted by label (current language),
 * then key, so the list order is stable.
 */
export function paletteEntries(devices: Device[], areas: Area[], list: List = registryList): PaletteEntry[] {
  const l = get(locale);
  const all = list();
  const title = (type: string) => all.find((w) => w.spec.type === type)?.spec.title[l] ?? type;
  const has = (type: string) => all.some((w) => w.spec.type === type);
  const out: PaletteEntry[] = [];

  for (const d of devices) {
    const area = d.area?.name ?? '';
    if (d.is_group) {
      if (!has('group')) continue;
      out.push({
        key: `g:${d.id}`,
        category: 'devices',
        kind: 'group',
        label: displayName(d.name),
        detail: [t('editor.kind.group'), area].filter(Boolean).join(' · '),
        types: ['group'],
        suggested: 'group',
        ref: { device_id: d.id },
        haystack: ''
      });
      continue;
    }
    for (const c of d.capabilities) {
      if (c.level === 'none') continue;
      const suggested = suggestWidgetType(c.display_type, list);
      const types = [suggested, ...list({ displayType: c.display_type }).map((w) => w.spec.type).filter((x) => x !== suggested)];
      out.push({
        key: `c:${c.id}`,
        category: categoryOfDisplayType(c.display_type),
        kind: 'capability',
        label: c.name ? `${displayName(d.name)}: ${c.name}` : displayName(d.name),
        detail: [displayTypeName(c.display_type), area].filter(Boolean).join(' · '),
        types,
        suggested,
        ref: { capability_id: c.id },
        haystack: title(suggested)
      });
    }
  }
  if (has('area')) {
    for (const a of areas) {
      out.push({
        key: `a:${a.id}`,
        category: 'devices',
        kind: 'area',
        label: a.name,
        detail: t('editor.kind.area'),
        types: ['area'],
        suggested: 'area',
        ref: { area_id: a.id },
        haystack: ''
      });
    }
  }
  for (const w of all) {
    if (w.spec.binding !== 'none') continue;
    out.push({
      key: `w:${w.spec.type}`,
      category: categoryOfType(w.spec.type),
      kind: 'widget',
      label: w.spec.title[l],
      detail: t('editor.kind.widget'),
      types: [w.spec.type],
      suggested: w.spec.type,
      ref: {},
      haystack: ''
    });
  }
  for (const e of out) e.haystack = `${e.label} ${e.detail} ${e.haystack}`.toLocaleLowerCase(l);
  // Names naturally ("Zimmer 2" before "Zimmer 10"), as everywhere rooms are listed.
  return out.sort((a, b) => compareNames(a.label, b.label) || a.key.localeCompare(b.key));
}

/** The entries containing every word of the query (case-insensitive); order kept. */
export function searchPalette(entries: PaletteEntry[], query: string): PaletteEntry[] {
  const words = query.toLocaleLowerCase(get(locale)).split(/\s+/).filter(Boolean);
  if (words.length === 0) return entries;
  return entries.filter((e) => words.every((w) => e.haystack.includes(w)));
}

/** How many entries each category has (only those with entries are shown). */
export function categoryCounts(entries: PaletteEntry[]): Map<Category, number> {
  const m = new Map<Category, number>();
  for (const e of entries) m.set(e.category, (m.get(e.category) ?? 0) + 1);
  return m;
}

/** The entries of one category (`null`: all); order kept. */
export function inCategory(entries: PaletteEntry[], category: Category | null): PaletteEntry[] {
  return category === null ? entries : entries.filter((e) => e.category === category);
}
