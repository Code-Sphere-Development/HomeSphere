import type { Device } from '$lib/devices';
import type { FormFactor } from '$lib/formfactor';
import { move, place, resize, sectionCols, sectionRows, type LayoutV2, type SectionV2, type SizeLimits, type SubWidgetV3, type WidgetV2 } from '$lib/layout';
import type { WidgetSpec } from '$lib/widgets/contract';

/**
 * Pure edits of a v2 layout for the dashboard editor. Every function returns
 * a new layout (the input is never changed), so each edit can be pushed onto
 * the undo history as is. Positions are never compacted here: the admin edits
 * the true positions.
 */

/** Size limits for a widget whose type is not known here (a broken tile can still be moved). */
export const ANY_SIZE: SizeLimits = { min: { w: 1, h: 1 } };

export const limitsOf = (spec: WidgetSpec | undefined): SizeLimits => spec?.sizes ?? ANY_SIZE;

export function findWidget(l: LayoutV2, id: string): { section: SectionV2; widget: WidgetV2 } | undefined {
  for (const section of l.sections) {
    const widget = section.widgets.find((w) => w.id === id);
    if (widget) return { section, widget };
  }
  return undefined;
}

const STEP: Record<string, [number, number]> = {
  ArrowLeft: [-1, 0],
  ArrowRight: [1, 0],
  ArrowUp: [0, -1],
  ArrowDown: [0, 1]
};

/**
 * Keyboard editing of a tile: an arrow key moves it by one cell, with Shift
 * it grows/shrinks by one cell (clamped to the type's limits and the grid;
 * tiles in the way are pushed down by the layout engine). null: not an
 * arrow key, or the widget is unknown.
 */
export function keyEdit(
  l: LayoutV2, id: string, key: string, shift: boolean, cols: number, limits: SizeLimits
): LayoutV2 | null {
  const step = STEP[key];
  if (!step) return null;
  const placed = place(l, cols);
  const w = findWidget(placed, id)?.widget;
  if (!w || w.x === undefined || w.y === undefined) return null;
  const [dx, dy] = step;
  return shift ? resize(placed, id, w.w + dx, w.h + dy, cols, limits) : move(placed, id, w.x + dx, w.y + dy, cols);
}

export function updateWidget(l: LayoutV2, id: string, fn: (w: WidgetV2) => WidgetV2): LayoutV2 {
  return {
    ...l,
    sections: l.sections.map((s) =>
      s.widgets.some((w) => w.id === id) ? { ...s, widgets: s.widgets.map((w) => (w.id === id ? fn(w) : w)) } : s
    )
  };
}

export function removeWidget(l: LayoutV2, id: string): LayoutV2 {
  return { ...l, sections: l.sections.map((s) => ({ ...s, widgets: s.widgets.filter((w) => w.id !== id) })) };
}

/**
 * Adds a widget (without x/y) to a section; it gets the first free spot,
 * and is at most as wide as the section.
 */
export function addWidget(l: LayoutV2, sectionId: string, w: WidgetV2, cols: number): LayoutV2 {
  const c = { ...w };
  delete c.x;
  delete c.y;
  const next = {
    ...l,
    sections: l.sections.map((s) => (s.id === sectionId ? { ...s, widgets: [...s.widgets, { ...c, w: Math.min(c.w, sectionCols(s, cols)) }] } : s))
  };
  return place(next, cols);
}

/**
 * A copy of widget `id` (same type, binding, settings and size) in the same
 * section, with the new id `newId`, at the first free spot. Unknown id:
 * the layout as it is.
 */
export function duplicateWidget(l: LayoutV2, id: string, newId: string, cols: number): LayoutV2 {
  const found = findWidget(l, id);
  if (!found) return l;
  const copy: WidgetV2 = { ...found.widget, id: newId };
  if (found.widget.config !== undefined) copy.config = structuredClone(found.widget.config);
  return addWidget(l, found.section.id, copy, cols);
}

/** Moves a widget into another section, where it gets the first free spot (narrowed to the section if needed). */
export function moveToSection(l: LayoutV2, id: string, sectionId: string, cols: number): LayoutV2 {
  const found = findWidget(l, id);
  if (!found || found.section.id === sectionId || !l.sections.some((s) => s.id === sectionId)) return l;
  return addWidget(removeWidget(l, id), sectionId, found.widget, cols);
}

/**
 * A new id not used by any section or widget of the layout, nor in `more`
 * (the ids of the other tabs: the core wants them unique in the whole layout).
 */
export function newId(l: LayoutV2, prefix: string, more: Iterable<string> = []): string {
  const used = new Set([...l.sections.flatMap((s) => [s.id, ...s.widgets.map((w) => w.id)]), ...more]);
  for (;;) {
    const id = `${prefix}-${Math.random().toString(36).slice(2, 10)}`;
    if (!used.has(id)) return id;
  }
}

export function addSection(l: LayoutV2, title: string, more: Iterable<string> = []): { layout: LayoutV2; id: string } {
  const id = newId(l, 's', more);
  return { id, layout: { ...l, sections: [...l.sections, { id, title, area_id: '', collapsible: false, widgets: [] }] } };
}

export function renameSection(l: LayoutV2, id: string, title: string): LayoutV2 {
  return { ...l, sections: l.sections.map((s) => (s.id === id ? { ...s, title } : s)) };
}

/** Moves a section up (delta -1) or down (+1); unchanged at either end. */
export function moveSection(l: LayoutV2, id: string, delta: number): LayoutV2 {
  const i = l.sections.findIndex((s) => s.id === id);
  const j = i + delta;
  if (i < 0 || j < 0 || j >= l.sections.length) return l;
  const sections = [...l.sections];
  [sections[i], sections[j]] = [sections[j], sections[i]];
  return { ...l, sections };
}

/**
 * Moves section `id` before or after section `targetId` (dragging in the
 * editor). Unknown ids or no change: the layout as it is.
 */
export function reorderSection(l: LayoutV2, id: string, targetId: string, before: boolean): LayoutV2 {
  const moving = l.sections.find((s) => s.id === id);
  if (!moving || id === targetId || !l.sections.some((s) => s.id === targetId)) return l;
  const rest = l.sections.filter((s) => s.id !== id);
  const at = rest.findIndex((s) => s.id === targetId) + (before ? 0 : 1);
  const sections = [...rest.slice(0, at), moving, ...rest.slice(at)];
  return sections.every((s, i) => s === l.sections[i]) ? l : { ...l, sections };
}

/**
 * The widths a section can be given on a grid of `cols` columns: full (0),
 * then 2/3, 1/2 and 1/3, rounded to whole columns (duplicates and the full
 * width left out).
 */
export function widthChoices(cols: number): { w: number; label: string }[] {
  const out = [{ w: 0, label: 'full' }];
  for (const [num, den, label] of [[2, 3, '2/3'], [1, 2, '1/2'], [1, 3, '1/3']] as const) {
    const w = Math.round((cols * num) / den);
    if (w >= 1 && w < cols && !out.some((c) => c.w === w)) out.push({ w, label });
  }
  return out;
}

export function removeSection(l: LayoutV2, id: string): LayoutV2 {
  return { ...l, sections: l.sections.filter((s) => s.id !== id) };
}

/** The default size of a widget type on a form factor, never wider than the grid. */
export function defaultSize(spec: WidgetSpec, ff: FormFactor, cols: number): { w: number; h: number } {
  const d = spec.sizes.default[ff] ?? spec.sizes.min;
  return { w: Math.min(cols, Math.max(1, d.w)), h: Math.max(1, d.h) };
}

/** Why a tile cannot be shown: its type is not registered, or what it refers to does not exist (any more). */
/** Why a tile cannot be shown; 'loading': a foreign widget type whose script is still loading (not broken). */
export type Broken = 'unknown_type' | 'unknown_ref' | 'loading';

/**
 * Whether a widget is broken (Review Focus 3): an unknown type, a missing
 * required reference, or a capability/device/area that no longer exists.
 * `areaIds` null: areas are not known (not checked).
 */
export function brokenReason(
  w: WidgetV2,
  spec: WidgetSpec | undefined,
  devices: Device[],
  areaIds: Set<string> | null,
  /** Foreign widgets (p-…, x-…) are still being loaded: their types are not known yet. */
  foreignLoading = false
): Broken | null {
  if (!spec) return foreignLoading && /^[px]-/.test(w.type) ? 'loading' : 'unknown_type';
  const needs =
    spec.binding === 'capability'
      ? !!w.capability_id
      : spec.binding === 'device'
        ? !!w.device_id
        : spec.binding === 'group'
          ? !!(w.device_id || w.capability_id)
          : spec.binding === 'area'
            ? !!w.area_id
            : true;
  if (!needs) return 'unknown_ref';
  if (w.capability_id && !devices.some((d) => d.capabilities.some((c) => c.id === w.capability_id))) return 'unknown_ref';
  if (w.device_id && !devices.some((d) => d.id === w.device_id)) return 'unknown_ref';
  if (w.area_id && areaIds && !areaIds.has(w.area_id)) return 'unknown_ref';
  return null;
}

/**
 * Estimated height in px of the shown content: per row of sections (on a
 * grid of `cols` columns, sections side by side share a row) the tallest
 * section, i.e. its tile rows (with gaps) plus `headingPx` when titled, and
 * `sectionGapPx` between rows. Used for the fit/kiosk overflow warning.
 */
export function contentHeight(
  l: LayoutV2, cols: number, rowPx: number, gapPx: number, headingPx: number, sectionGapPx: number
): number {
  let total = 0;
  let shown = 0;
  for (const row of sectionRows(l.sections, cols)) {
    const h = Math.max(
      0,
      ...row.map((s) => {
        const rows = s.widgets.reduce((m, w) => Math.max(m, (w.y ?? 0) + w.h), 0);
        return rows === 0 ? 0 : rows * rowPx + (rows - 1) * gapPx + (s.title ? headingPx : 0);
      })
    );
    if (h === 0) continue;
    total += h + (shown > 0 ? sectionGapPx : 0);
    shown++;
  }
  return total;
}

/**
 * Height in px the dashboard page takes above and below the grid in view
 * mode, for the fit/kiosk overflow warning: `page` is measured in the editor
 * (the title and page padding above it, the padding below), plus the tab bar
 * when the dashboard has more than one tab and the subheader (one row) when
 * the edited tab has chips; the editor shows its own bars instead of these.
 */
export function viewChrome(
  page: { top: number; bottom: number }, tabBarPx: number, subheaderPx: number, tabs: number, chips: number
): number {
  return page.top + page.bottom + (tabs > 1 ? tabBarPx : 0) + (chips > 0 ? subheaderPx : 0);
}

// --- tabs and subheader ------------------------------------------------------

/** Limits shared with the Go side (internal/dashboards): tabs per dashboard, title length, chips per tab. */
export const MAX_TABS = 12;
export const MAX_TAB_TITLE = 40;
export const MAX_CHIPS = 12;

const MAX_TAB_ID = 32;

/**
 * The id of a new tab titled `title`: the title as a slug of [a-z0-9-]
 * (umlauts spelled out), at most 32 characters, made unique among `used`
 * with -2, -3 …; a title with nothing left gives tab-N.
 */
export function tabIdFor(title: string, used: string[]): string {
  const taken = new Set(used);
  const slug = title
    .toLowerCase()
    .replace(/ä/g, 'ae')
    .replace(/ö/g, 'oe')
    .replace(/ü/g, 'ue')
    .replace(/ß/g, 'ss')
    .normalize('NFKD')
    .replace(/[\u0300-\u036f]/g, '')
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, MAX_TAB_ID)
    .replace(/-+$/, '');
  if (!slug) {
    for (let n = used.length + 1; ; n++) if (!taken.has(`tab-${n}`)) return `tab-${n}`;
  }
  if (!taken.has(slug)) return slug;
  for (let n = 2; ; n++) {
    const suffix = `-${n}`;
    const id = `${slug.slice(0, MAX_TAB_ID - suffix.length).replace(/-+$/, '')}${suffix}`;
    if (!taken.has(id)) return id;
  }
}

/** Moves a chip one place left (delta -1) or right (+1); the same list at either end or for an unknown id. */
export function moveChip<T extends { id: string }>(subs: T[], id: string, delta: number): T[] {
  const i = subs.findIndex((s) => s.id === id);
  const j = i + delta;
  if (i < 0 || j < 0 || j >= subs.length) return subs;
  const out = [...subs];
  [out[i], out[j]] = [out[j], out[i]];
  return out;
}

/**
 * Moves chip `id` before or after chip `targetId` (dragging in the
 * subheader); the same list for unknown ids or no change.
 */
export function reorderChip<T extends { id: string }>(subs: T[], id: string, targetId: string, before: boolean): T[] {
  const moving = subs.find((s) => s.id === id);
  if (!moving || id === targetId || !subs.some((s) => s.id === targetId)) return subs;
  const rest = subs.filter((s) => s.id !== id);
  const at = rest.findIndex((s) => s.id === targetId) + (before ? 0 : 1);
  const out = [...rest.slice(0, at), moving, ...rest.slice(at)];
  return out.every((s, i) => s === subs[i]) ? subs : out;
}

/** A new chip id, used by no section, widget or chip of the tab, nor in `more` (the other tabs). */
export function newChipId(l: LayoutV2, subheader: SubWidgetV3[], more: Iterable<string> = []): string {
  return newId(l, 'i', [...subheader.map((s) => s.id), ...more]);
}

/**
 * Settings to start a widget type with: each required property of its
 * config schema that lists allowed values gets the first one (an info
 * count needs a display type before it can be saved). undefined: none.
 */
export function initialConfig(schema: unknown): Record<string, unknown> | undefined {
  const s = schema as { properties?: Record<string, { enum?: unknown[] }>; required?: string[] } | null;
  if (!s?.properties || !s.required) return undefined;
  const out: Record<string, unknown> = {};
  for (const key of s.required) {
    const values = s.properties[key]?.enum;
    if (values && values.length > 0) out[key] = values[0];
  }
  return Object.keys(out).length > 0 ? out : undefined;
}
