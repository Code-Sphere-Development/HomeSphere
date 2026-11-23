import type { Area, Device } from '$lib/devices';
import { get } from 'svelte/store';
import { compareNames } from '$lib/floors';
import { locale, t } from '$lib/i18n';
import { listWidgets as registryList, type RegisteredWidget } from '$lib/widgets/registry';

/** What a palette entry adds to the layout. */
export interface PaletteRef {
  capability_id?: string;
  device_id?: string;
  area_id?: string;
}

export interface PaletteEntry {
  key: string;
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
 * The widget type to suggest for a capability of a display type: a type
 * made for that display type (e.g. `light` for "light"), else the plain
 * `tile`, which fits every capability.
 */
export function suggestWidgetType(displayType: string, list: List = registryList): string {
  const fitting = list({ displayType });
  const made = fitting.find((w) => w.spec.displayTypes?.includes(displayType));
  return made?.spec.type ?? (fitting.some((w) => w.spec.type === 'tile') ? 'tile' : (fitting[0]?.spec.type ?? 'tile'));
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
        kind: 'group',
        label: d.name,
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
        kind: 'capability',
        label: c.name ? `${d.name}: ${c.name}` : d.name,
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
