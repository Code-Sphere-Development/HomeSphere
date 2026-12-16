import { get } from 'svelte/store';
import { autoDeviceType, mainCapability } from '$lib/admin/types';
import type { Area, Capability, Device } from '$lib/devices';
import { compareNames, groupByFloor, type Floor } from '$lib/floors';
import type { FormFactor } from '$lib/formfactor';
import { iconPath } from '$lib/icons';
import { locale, t } from '$lib/i18n';
import { TILE_TYPES } from '$lib/layout';
import { displayName } from '$lib/text';
import type { Binding, Size, WidgetSpec } from '$lib/widgets/contract';
import { listWidgets as registryList, type RegisteredWidget } from '$lib/widgets/registry';
import { stripRoom } from '$lib/widgets/room-name';
import { categoryOfType, pickSuggested, type Category } from './palette';
import { defaultSize } from './ops';

/**
 * The model of the "add widget" dialog: what can be added (devices by room,
 * overviews), which widget types fit a device (by the binding rules of the
 * widget specifications, never by names) and the widget entry the choices
 * result in. Pure; the dialog (AddWidget.svelte) only shows it.
 */

type List = (f?: { displayType?: string }) => RegisteredWidget[];

/** A widget reference as stored: what the widget is bound to. */
export interface Ref {
  capability_id?: string;
  device_id?: string;
  area_id?: string;
}

/** A device, group or room that widgets can be bound to. */
export interface DeviceItem {
  key: string;
  kind: 'device' | 'group' | 'area';
  /** The full name (title, accessible name). */
  label: string;
  /** The name without the room it is listed under. */
  short: string;
  /** What it is and what it can, one line. */
  summary: string;
  icon: string;
  device?: Device;
  areaId?: string;
  /** The capabilities a viewer may see (devices only), in device order. */
  caps: Capability[];
  /** Lower-case text the search matches against. */
  haystack: string;
}

/** The devices of one room (or "no room"), in list order. */
export interface RoomGroup {
  key: string;
  /** null: devices without a room (listed last). */
  areaId: string | null;
  name: string;
  floor: string;
  items: DeviceItem[];
}

/** A widget type bound to nothing: an overview. */
export interface OverviewItem {
  key: string;
  type: string;
  title: string;
  description: string;
  category: Category;
  icon: string;
  haystack: string;
}

/** The categories of the overviews, in the order they are listed (devices are the other tab). */
export const OVERVIEW_CATEGORIES: Category[] = ['info', 'calendar', 'energy', 'media', 'other', 'plugins'];

/** A widget type one can choose for a device ("Darstellung"). */
export interface Kind {
  type: string;
  title: string;
  icon: string;
  /** The type suggested for the main capability. */
  suggested: boolean;
  binding: Binding;
  /** Capability widgets: the capabilities it can show (device order). */
  caps: Capability[];
  /** Device widgets that list display types: those the device has (and the widget can show). */
  valueTypes: string[];
}

export const displayTypeName = (dt: string): string => {
  const k = `display_types.${dt}`;
  const s = t(k);
  return s === k ? dt : s;
};

/** Whether a capability widget spec can show a capability of this display type (the binding rules of the specification). */
export const fitsDisplayType = (spec: WidgetSpec, displayType: string): boolean =>
  spec.binding === 'capability' && (!spec.displayTypes || spec.displayTypes.includes(displayType));

/**
 * The type suggested for a capability: a type made for its display type, else
 * the plain tile (which fits every capability).
 */
export function suggestFor(cap: Capability, all: RegisteredWidget[]): string | undefined {
  return pickSuggested(
    all.filter((w) => fitsDisplayType(w.spec, cap.display_type)),
    cap.display_type
  );
}

const lc = (s: string) => s.toLocaleLowerCase(get(locale));

/** The one-line "what is it, what can it" of a device. */
function summaryOf(d: Device, caps: Capability[]): string {
  const main = mainCapability(caps);
  const kind = displayTypeName(autoDeviceType(caps));
  const names: string[] = [];
  for (const c of caps) {
    const n = c.name && c.name.trim() ? c.name.trim() : displayTypeName(c.display_type);
    if (!names.includes(n)) names.push(n);
  }
  if (caps.length <= 1) return kind;
  const list = (ns: string[]) => ns.slice(0, 3).join(', ') + (ns.length > 3 ? ` +${ns.length - 3}` : '');
  // A sensor box is its readings; anything else is its main function with the rest after it.
  if (!main || ['sensor', 'binary_sensor'].includes(main.type)) return list(names);
  const own = main.name?.trim() || displayTypeName(main.display_type);
  const rest = names.filter((n) => n !== own);
  return rest.length > 0 ? `${kind} · ${list(rest)}` : kind;
}

/**
 * Devices, groups and rooms listed per room: floors by level, rooms by name,
 * "no room" last; inside a room the devices by name. One entry per device
 * (devices without a visible capability have nothing to add and are left
 * out); a room offers its own widgets (room cards) first, too.
 */
export function deviceGroups(
  devices: Device[],
  areas: Area[],
  floors: Floor[] = [],
  list: List = registryList
): RoomGroup[] {
  const all = list();
  const has = (b: Binding) => all.some((w) => w.spec.binding === b);
  const rooms = new Map<string, Area>(areas.map((a) => [a.id, a]));
  for (const d of devices) if (d.area && !rooms.has(d.area.id)) rooms.set(d.area.id, d.area);
  const byRoom = new Map<string, DeviceItem[]>();
  const push = (key: string, item: DeviceItem) => byRoom.set(key, [...(byRoom.get(key) ?? []), item]);

  for (const d of devices) {
    const room = d.area?.name ?? '';
    const caps = d.capabilities.filter((c) => c.level !== 'none');
    const label = displayName(d.name);
    const short = stripRoom(label, room);
    const base = { label, short, device: d, areaId: undefined };
    if (d.is_group) {
      if (!all.some((w) => w.spec.binding === 'group')) continue;
      push(d.area?.id ?? '', {
        ...base,
        key: `g:${d.id}`,
        kind: 'group',
        summary: t('editor.kind.group'),
        icon: iconPath(undefined, autoDeviceType(d.capabilities) || 'light'),
        caps: [],
        haystack: lc(`${label} ${room} ${t('editor.kind.group')}`)
      });
      continue;
    }
    if (caps.length === 0) continue;
    const main = mainCapability(caps);
    push(d.area?.id ?? '', {
      ...base,
      key: `d:${d.id}`,
      kind: 'device',
      summary: summaryOf(d, caps),
      icon: iconPath(undefined, main?.display_type),
      caps,
      haystack: lc(
        [label, room, ...caps.flatMap((c) => [c.name, displayTypeName(c.display_type)]), d.manufacturer, d.model].join(' ')
      )
    });
  }

  if (has('area')) {
    for (const a of rooms.values()) {
      push(a.id, {
        key: `a:${a.id}`,
        kind: 'area',
        label: a.name,
        short: a.name,
        summary: t('addwidget.area_summary'),
        icon: iconPath('mdi:door'),
        areaId: a.id,
        caps: [],
        haystack: lc(`${a.name} ${t('editor.kind.area')}`)
      });
    }
  }

  const order = (a: DeviceItem, b: DeviceItem) =>
    // The room's own entry first, then the devices by name.
    Number(b.kind === 'area') - Number(a.kind === 'area') || compareNames(a.label, b.label) || a.key.localeCompare(b.key);
  const out: RoomGroup[] = [];
  for (const g of groupByFloor([...rooms.values()], floors)) {
    for (const a of g.areas) {
      const items = byRoom.get(a.id);
      if (items) out.push({ key: `r:${a.id}`, areaId: a.id, name: a.name, floor: g.floor?.name ?? '', items: [...items].sort(order) });
    }
  }
  const none = byRoom.get('');
  if (none) out.push({ key: 'r:', areaId: null, name: '', floor: '', items: [...none].sort(order) });
  return out;
}

/** The groups with only the items matching every word of the query; empty groups are dropped. */
export function searchGroups(groups: RoomGroup[], query: string): RoomGroup[] {
  const words = lc(query).split(/\s+/).filter(Boolean);
  if (words.length === 0) return groups;
  const inRoom = (g: RoomGroup) => lc(`${g.name} ${g.floor}`);
  return groups
    .map((g) => ({ ...g, items: g.items.filter((i) => words.every((w) => i.haystack.includes(w) || inRoom(g).includes(w))) }))
    .filter((g) => g.items.length > 0);
}

/** Text of a widget type for the overview gallery: one sentence (empty for types without a text, e.g. plugin widgets). */
export function descriptionOf(type: string): string {
  const k = `addwidget.desc.${type}`;
  const s = t(k);
  return s === k ? '' : s;
}

/** The widget types bound to nothing, as overview entries: by category, then title. */
export function overviewItems(list: List = registryList): OverviewItem[] {
  const l = get(locale);
  const out: OverviewItem[] = [];
  for (const w of list()) {
    if (w.spec.binding !== 'none') continue;
    const description = descriptionOf(w.spec.type);
    const title = w.spec.title[l] ?? w.spec.type;
    out.push({
      key: `w:${w.spec.type}`,
      type: w.spec.type,
      title,
      description,
      category: categoryOfType(w.spec.type),
      icon: iconPath(w.spec.icon),
      haystack: lc(`${title} ${description} ${t(`editor.palette.cat.${categoryOfType(w.spec.type)}`)}`)
    });
  }
  const rank = (c: Category) => OVERVIEW_CATEGORIES.indexOf(c);
  return out.sort((a, b) => rank(a.category) - rank(b.category) || compareNames(a.title, b.title) || a.key.localeCompare(b.key));
}

export function searchOverviews(items: OverviewItem[], query: string): OverviewItem[] {
  const words = lc(query).split(/\s+/).filter(Boolean);
  return words.length === 0 ? items : items.filter((i) => words.every((w) => i.haystack.includes(w)));
}

/** The reference a choice binds to. */
export function refOf(item: DeviceItem, kind: Kind, capId: string): Ref {
  if (item.kind === 'area') return { area_id: item.areaId };
  if (item.kind === 'group' || kind.binding === 'device') return { device_id: item.device!.id };
  return { capability_id: capId };
}

/**
 * The widget types one can choose for an item ("Darstellung"), the suggested
 * one first, the others by title. By the binding rules of the specifications:
 * capability widgets for a capability whose display type they list (or any,
 * where they list none), device widgets that list display types for a device
 * that has one of them, group and area widgets for groups and rooms.
 */
export function kindsFor(item: DeviceItem, list: List = registryList): Kind[] {
  const l = get(locale);
  const all = list();
  const mk = (w: RegisteredWidget, o: Partial<Kind>): Kind => ({
    type: w.spec.type,
    title: w.spec.title[l] ?? w.spec.type,
    icon: iconPath(w.spec.icon),
    suggested: false,
    binding: w.spec.binding,
    caps: [],
    valueTypes: [],
    ...o
  });
  const kinds: Kind[] = [];
  if (item.kind === 'area') {
    for (const w of all) if (w.spec.binding === 'area') kinds.push(mk(w, {}));
    return withSuggestion(kinds, 'area');
  }
  if (item.kind === 'group') {
    for (const w of all) if (w.spec.binding === 'group') kinds.push(mk(w, {}));
    return withSuggestion(kinds, 'group');
  }
  for (const w of all) {
    if (w.spec.binding === 'capability') {
      const caps = item.caps.filter((c) => fitsDisplayType(w.spec, c.display_type));
      if (caps.length > 0) kinds.push(mk(w, { caps }));
    } else if (w.spec.binding === 'device' && w.spec.displayTypes) {
      const have = [...new Set(item.caps.map((c) => c.display_type))].filter((dt) => w.spec.displayTypes!.includes(dt));
      if (have.length > 0) kinds.push(mk(w, { valueTypes: have, caps: item.caps.filter((c) => have.includes(c.display_type)) }));
    }
  }
  const main = mainCapability(item.caps);
  return withSuggestion(kinds, main ? suggestFor(main, all) : undefined);
}

function withSuggestion(kinds: Kind[], suggested: string | undefined): Kind[] {
  const first = kinds.find((k) => k.type === suggested) ?? kinds[0];
  if (first) first.suggested = true;
  return first ? [first, ...kinds.filter((k) => k !== first)] : kinds;
}

/** The capability a kind shows by default: the main one when it fits, else the first that does. */
export function defaultCapability(item: DeviceItem, kind: Kind): string {
  const main = mainCapability(item.caps);
  return (main && kind.caps.some((c) => c.id === main.id) ? main : kind.caps[0])?.id ?? '';
}

// --- shape and size ----------------------------------------------------------

export type Shape = 'default' | 'pill';
export type SizeStep = 'S' | 'M' | 'L';

/** Whether the widget has the tile style option (square or pill). */
export const hasStyle = (spec: WidgetSpec): boolean =>
  !!(spec.configSchema as { properties?: Record<string, unknown> } | undefined)?.properties?.style;

/**
 * The sizes offered as small / medium / large: medium is the default size,
 * small half of it, large twice (the height one and a half), each kept
 * within the minimum and maximum of the type and the grid. Steps that come
 * out equal are left out, so a type with one fixed size has one step.
 */
export function sizeSteps(spec: WidgetSpec, ff: FormFactor, cols: number): Partial<Record<SizeStep, Size>> {
  const d = defaultSize(spec, ff, cols);
  const { min, max } = spec.sizes;
  // A tile with a face is never narrower than two cells (the view widens it anyway).
  const minWidth = TILE_TYPES.has(spec.type) ? Math.min(2, cols) : 1;
  const clamp = (w: number, h: number): Size => ({
    w: Math.min(cols, Math.max(min.w, minWidth, Math.min(max.w, Math.round(w)))),
    h: Math.max(min.h, Math.min(max.h, Math.round(h)))
  });
  const steps: Partial<Record<SizeStep, Size>> = {};
  const add = (k: SizeStep, s: Size) => {
    if (!Object.values(steps).some((x) => x.w === s.w && x.h === s.h)) steps[k] = s;
  };
  // The default is the medium step; the others only when they differ from it and from each other.
  add('M', d);
  add('S', clamp(Math.ceil(d.w / 2), Math.ceil(d.h / 2)));
  add('L', clamp(d.w * 2, Math.ceil(d.h * 1.5)));
  return steps;
}

/** What the choices make of a widget: the entry to add (same shape as every placed widget). */
export interface Draft {
  type: string;
  ref: Ref;
  config?: Record<string, unknown>;
  w: number;
  h: number;
}

export interface Choice {
  kind: Kind;
  capId: string;
  /** Device widgets: the display types shown. */
  valueTypes: string[];
  shape: Shape;
  step: SizeStep;
}

/** The widget entry for the choices of a device, group or room. */
export function draftOf(item: DeviceItem, c: Choice, spec: WidgetSpec, ff: FormFactor, cols: number): Draft {
  const steps = sizeSteps(spec, ff, cols);
  const size = steps[c.step] ?? steps.M ?? defaultSize(spec, ff, cols);
  const config: Record<string, unknown> = {};
  if (c.shape === 'pill' && hasStyle(spec)) config.style = 'pill';
  // Fewer values than the device has: the widget lists them.
  if (c.kind.binding === 'device' && c.kind.valueTypes.length > 0 && c.valueTypes.length < c.kind.valueTypes.length) {
    config.display_types = c.kind.valueTypes.filter((v) => c.valueTypes.includes(v));
  }
  return { type: c.kind.type, ref: refOf(item, c.kind, c.capId), ...(Object.keys(config).length > 0 ? { config } : {}), w: size.w, h: size.h };
}

/** The draft of an overview (nothing bound). */
export function overviewDraft(item: OverviewItem, spec: WidgetSpec, ff: FormFactor, cols: number, step: SizeStep, shape: Shape = 'default'): Draft {
  const steps = sizeSteps(spec, ff, cols);
  const size = steps[step] ?? steps.M ?? defaultSize(spec, ff, cols);
  return { type: item.type, ref: {}, ...(shape === 'pill' && hasStyle(spec) ? { config: { style: 'pill' } } : {}), w: size.w, h: size.h };
}

/**
 * Everything the old palette could add, as "<what it binds to>|<type>" pairs
 * of the new model (to compare the offers).
 */
export function reachable(devices: Device[], areas: Area[], list: List = registryList): Set<string> {
  const out = new Set<string>();
  const key = (r: Ref, type: string) => `${r.capability_id ?? ''}/${r.device_id ?? ''}/${r.area_id ?? ''}|${type}`;
  for (const g of deviceGroups(devices, areas, [], list)) {
    for (const item of g.items) {
      for (const k of kindsFor(item, list)) {
        if (item.kind === 'device' && k.binding === 'capability') for (const c of k.caps) out.add(key({ capability_id: c.id }, k.type));
        else out.add(key(refOf(item, k, ''), k.type));
      }
    }
  }
  for (const o of overviewItems(list)) out.add(key({}, o.type));
  return out;
}

/** The pair of an old palette entry type, as `reachable` writes it. */
export const pairOf = (ref: Ref, type: string) => `${ref.capability_id ?? ''}/${ref.device_id ?? ''}/${ref.area_id ?? ''}|${type}`;
