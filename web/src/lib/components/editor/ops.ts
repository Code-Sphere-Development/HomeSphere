import type { Device } from '$lib/devices';
import type { FormFactor } from '$lib/formfactor';
import { move, place, resize, type LayoutV2, type SectionV2, type SizeLimits, type WidgetV2 } from '$lib/layout';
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

/** Adds a widget (without x/y) to a section; it gets the first free spot. */
export function addWidget(l: LayoutV2, sectionId: string, w: WidgetV2, cols: number): LayoutV2 {
  const c = { ...w };
  delete c.x;
  delete c.y;
  const next = { ...l, sections: l.sections.map((s) => (s.id === sectionId ? { ...s, widgets: [...s.widgets, c] } : s)) };
  return place(next, cols);
}

/** Moves a widget into another section, where it gets the first free spot. */
export function moveToSection(l: LayoutV2, id: string, sectionId: string, cols: number): LayoutV2 {
  const found = findWidget(l, id);
  if (!found || found.section.id === sectionId || !l.sections.some((s) => s.id === sectionId)) return l;
  return addWidget(removeWidget(l, id), sectionId, found.widget, cols);
}

/** A new id not used by any section or widget of the layout. */
export function newId(l: LayoutV2, prefix: string): string {
  const used = new Set(l.sections.flatMap((s) => [s.id, ...s.widgets.map((w) => w.id)]));
  for (;;) {
    const id = `${prefix}-${Math.random().toString(36).slice(2, 10)}`;
    if (!used.has(id)) return id;
  }
}

export function addSection(l: LayoutV2, title: string): { layout: LayoutV2; id: string } {
  const id = newId(l, 's');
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
 * Estimated height in px of the shown content: the rows of each section
 * (with gaps) plus `headingPx` for each titled section and `sectionGapPx`
 * between sections. Used for the fit/kiosk overflow warning.
 */
export function contentHeight(l: LayoutV2, rowPx: number, gapPx: number, headingPx: number, sectionGapPx: number): number {
  let total = 0;
  let shown = 0;
  for (const s of l.sections) {
    const rows = s.widgets.reduce((m, w) => Math.max(m, (w.y ?? 0) + w.h), 0);
    if (rows === 0) continue;
    total += rows * rowPx + (rows - 1) * gapPx + (s.title ? headingPx : 0) + (shown > 0 ? sectionGapPx : 0);
    shown++;
  }
  return total;
}
