import { move, moveToSectionAt, place, resize, type LayoutV2, type SizeLimits, type WidgetV2 } from '$lib/layout';

/**
 * Pure helpers of the drag and drop editing of the grid: where a pointer
 * puts a tile, what the layout looks like while a tile is held (live
 * preview with the tiles in the way pushed down), size snapping and the
 * long-press rule of touch screens. The layout engine itself ($lib/layout)
 * stays authoritative for collisions; nothing here changes its inputs.
 */

/** A tile's cell rectangle on the grid of one section. */
export interface Rect {
  sectionId: string;
  x: number;
  y: number;
  w: number;
  h: number;
}

/** Size of one grid step in px (a cell plus its gap), per axis. */
export interface Step {
  colW: number;
  rowH: number;
}

/** Where `id` is in the layout (its section and cells); undefined: not there or not placed. */
export function rectOf(l: LayoutV2, id: string): Rect | undefined {
  for (const s of l.sections) {
    const w = s.widgets.find((x) => x.id === id);
    if (w && w.x !== undefined && w.y !== undefined) return { sectionId: s.id, x: w.x, y: w.y, w: w.w, h: w.h };
  }
  return undefined;
}

/** Rows a section's tiles take (its grid shows one more while editing: room to drop below). */
export function rowCount(widgets: Pick<WidgetV2, 'y' | 'h'>[]): number {
  return widgets.reduce((m, w) => Math.max(m, (w.y ?? 0) + w.h), 0);
}

/**
 * The cell a pointer movement of dxPx/dyPx (plus the page scrolling by
 * `scrollPx` meanwhile) moves a tile to from `from`: rounded to whole
 * cells, within the section's `cols` columns (a tile never leaves the grid
 * sideways), never above the first row.
 */
export function cellAfterDrag(
  from: { x: number; y: number; w: number }, dxPx: number, dyPx: number, scrollPx: number, step: Step, cols: number
): { x: number; y: number } {
  const dx = Math.round(dxPx / (step.colW || 1));
  const dy = Math.round((dyPx + scrollPx) / (step.rowH || 1));
  return { x: Math.min(Math.max(0, from.x + dx), Math.max(0, cols - from.w)), y: Math.max(0, from.y + dy) };
}

/**
 * The cell of another section's grid under a tile's top left corner (the
 * pointer minus where the tile was grabbed). A row below the section's
 * content counts as its first free row (`rows`); non-finite input gives 0.
 */
export function cellInGrid(
  pointer: { x: number; y: number }, grab: { x: number; y: number }, grid: { left: number; top: number },
  step: Step, rows: number
): { x: number; y: number } {
  const x = Math.round((pointer.x - grab.x - grid.left) / (step.colW || 1));
  const y = Math.round((pointer.y - grab.y - grid.top) / (step.rowH || 1));
  return { x: Number.isFinite(x) ? x : 0, y: Math.min(rows, Number.isFinite(y) ? y : 0) };
}

/**
 * The layout while tile `id` is held over `target` (a cell of a section's
 * grid): the tile there, the tiles in the way pushed down. Within its own
 * section this is `move`, over another section `moveToSectionAt`.
 */
export function previewMove(l: LayoutV2, id: string, target: { sectionId: string; x: number; y: number }, cols: number): LayoutV2 {
  const from = rectOf(place(l, cols), id);
  if (!from) return l;
  return from.sectionId === target.sectionId
    ? move(place(l, cols), id, target.x, target.y, cols)
    : moveToSectionAt(l, id, target.sectionId, target.x, target.y, cols);
}

/**
 * The size a resize drag snaps to: whole cells, within the type's min and
 * max and the section's columns from the tile's column `x` on.
 */
export function snapSize(
  w: number, h: number, x: number, sectionColumns: number, limits: SizeLimits
): { w: number; h: number } {
  const maxW = Math.max(1, Math.min(sectionColumns - x, limits.max?.w || sectionColumns));
  const maxH = Math.max(1, limits.max?.h || Infinity);
  const minW = Math.min(Math.max(1, limits.min.w), maxW);
  const minH = Math.min(Math.max(1, limits.min.h), maxH);
  return {
    w: Math.min(maxW, Math.max(minW, Math.round(w))),
    h: Math.min(maxH, Math.max(minH, Math.round(h)))
  };
}

/** The layout while tile `id` is resized by a drag to w×h cells (snapped; others pushed down). */
export function previewResize(l: LayoutV2, id: string, w: number, h: number, cols: number, limits: SizeLimits): LayoutV2 {
  return resize(place(l, cols), id, w, h, cols, limits);
}

/** The ids of the tiles whose cells (or section) differ between two layouts, except `ignore`: the ones pushed aside. */
export function pushedIds(before: LayoutV2, after: LayoutV2, ignore: string): Set<string> {
  const out = new Set<string>();
  for (const s of after.sections) {
    for (const w of s.widgets) {
      if (w.id === ignore) continue;
      const b = rectOf(before, w.id);
      if (!b || b.sectionId !== s.id || b.x !== w.x || b.y !== w.y || b.w !== w.w || b.h !== w.h) out.add(w.id);
    }
  }
  return out;
}

/** px a touch may drift during a long press before it counts as scrolling. */
export const HOLD_SLOP = 8;
/** ms a touch must rest on a tile to start dragging it. */
export const HOLD_MS = 350;

/**
 * Touch screens: a finger that rests on a tile for HOLD_MS starts dragging
 * it, one that moves first is scrolling the page. 'wait': not decided yet.
 */
export function holdDecision(elapsedMs: number, movedPx: number): 'wait' | 'drag' | 'scroll' {
  if (movedPx > HOLD_SLOP) return 'scroll';
  return elapsedMs >= HOLD_MS ? 'drag' : 'wait';
}

/** Whether a widget of `zone` may be dropped in `target`: grid tiles stay in sections, info chips in the subheader. */
export function zoneAccepts(zone: 'subheader' | undefined, target: 'grid' | 'subheader'): boolean {
  return (zone ?? 'grid') === target;
}
