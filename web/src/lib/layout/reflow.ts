import { intersects } from './overlap';
import { place } from './place';
import { MAX_WIDGET_H, MAX_Y, sectionCols, type LayoutV2, type SectionV2, type SizeLimits, type WidgetV2 } from './types';

const finiteOr1 = (n: number) => (Number.isFinite(n) ? n : 1);
const reading = (a: WidgetV2, b: WidgetV2) => a.y! - b.y! || a.x! - b.x!;

/** A reflowed section narrower than this many columns takes the full width (two 2-column halves on a phone help nobody). */
export const MIN_SECTION_COLS = 4;

/** A section's width on another grid: scaled, full width when that leaves fewer than MIN_SECTION_COLS columns. */
export function scaledSectionW(s: SectionV2, fromCols: number, toCols: number): number {
  const from = sectionCols(s, fromCols);
  if (from >= fromCols) return 0;
  const w = Math.round((from * toCols) / fromCols);
  return w < MIN_SECTION_COLS || w >= toCols ? 0 : w;
}

/**
 * Moves a layout to another grid width. Section widths scale by
 * toCols/fromCols (full width below MIN_SECTION_COLS); within a section, x
 * and w scale with the section's grid, w is clamped to [1, section columns],
 * then every widget is placed again in reading order (top to bottom, left to
 * right; unpositioned ones keep their list order at the end) with a cursor,
 * so the reading order is kept. The result fits the grid and has no overlap.
 * Also used for an inherited layout (`inherited_from`): fromCols = columns
 * of the source form factor, toCols = columns of the current one.
 */
export function reflow(
  l: LayoutV2, fromCols: number, toCols: number, limits?: (type: string) => SizeLimits | undefined
): LayoutV2 {
  const sections = l.sections.map((s): SectionV2 => {
    const fromSC = sectionCols(s, fromCols);
    const w = scaledSectionW(s, fromCols, toCols);
    const toSC = sectionCols({ w }, toCols);
    const ratio = toSC / fromSC;
    const positioned = s.widgets.filter((w) => w.x !== undefined && w.y !== undefined).sort(reading);
    const rest = s.widgets.filter((w) => w.x === undefined || w.y === undefined);
    const widgets = [...positioned, ...rest].map((w) => {
      const c: WidgetV2 = {
        ...w,
        w: reflowWidth(w, ratio, toSC, limits?.(w.type)),
        h: Math.min(MAX_WIDGET_H, Math.max(1, finiteOr1(w.h)))
      };
      delete c.x;
      delete c.y;
      return c;
    });
    const out: SectionV2 = { ...s, widgets };
    if (w > 0) out.w = w;
    else delete out.w;
    return out;
  });
  return { ...l, sections: sections.map((s) => flowSection(s, sectionCols(s, toCols))) };
}

/**
 * The width of a widget on the target grid. Scaled by the grid ratio; when
 * shrinking onto a narrow grid (at most MIN_SECTION_COLS columns, a phone)
 * it snaps to half or full width — a 3-of-12 clock must not become a
 * 1-column sliver. Never below the widget type's minimum width (capped by
 * the grid) nor above its maximum.
 */
function reflowWidth(w: WidgetV2, ratio: number, cols: number, lim: SizeLimits | undefined): number {
  const scaled = w.w * ratio;
  let n = finiteOr1(Math.round(scaled));
  if (ratio < 1 && cols <= MIN_SECTION_COLS) {
    const half = Math.ceil(cols / 2);
    n = Number.isFinite(scaled) && scaled > half ? cols : half;
  }
  if (lim) n = Math.max(n, Math.min(lim.min.w, cols));
  const max = Math.min(cols, lim?.max?.w || cols);
  return Math.min(max, Math.max(1, n));
}

/**
 * Places the widgets one after the other: each starts at or after the cell of
 * its predecessor (no back-filling into earlier gaps), so reading order holds.
 */
export function flowSection(s: SectionV2, cols: number): SectionV2 {
  const occ = new Set<number>();
  const free = (x: number, y: number, w: number, h: number) => {
    for (let dy = 0; dy < h; dy++) for (let dx = 0; dx < w; dx++) if (occ.has((y + dy) * cols + x + dx)) return false;
    return true;
  };
  let cy = 0;
  let cx = 0;
  const widgets = s.widgets.map((w) => {
    for (let y = cy; ; y++) {
      for (let x = y === cy ? cx : 0; x + w.w <= cols; x++) {
        if (!free(x, y, w.w, w.h)) continue;
        for (let dy = 0; dy < w.h; dy++) for (let dx = 0; dx < w.w; dx++) occ.add((y + dy) * cols + x + dx);
        cy = y;
        cx = x;
        return { ...w, x, y };
      }
    }
  });
  return { ...s, widgets };
}

/**
 * For view mode when tiles were filtered out for the viewer: moves tiles up to
 * close vertical gaps. x and the relative order stay, tiles never overlap.
 */
export function compact(l: LayoutV2, cols: number): LayoutV2 {
  const sections = place(l, cols).sections.map((s): SectionV2 => {
    const placed: WidgetV2[] = [];
    const moved = new Map<string, number>();
    for (const w of s.widgets.filter((w) => w.x !== undefined).sort(reading)) {
      let y = w.y!;
      while (y > 0 && !placed.some((p) => intersects({ ...w, y: y - 1 }, p))) y--;
      placed.push({ ...w, y });
      moved.set(w.id, y);
    }
    return { ...s, widgets: s.widgets.map((w) => (moved.has(w.id) ? { ...w, y: moved.get(w.id) } : w)) };
  });
  return { ...l, sections };
}

/**
 * Puts `widgetId` at x/y (clamped into its section's grid); tiles it
 * collides with are pushed down below it, cascading. Unknown id: layout
 * unchanged. `cols`: the dashboard's columns.
 */
export function move(l: LayoutV2, widgetId: string, x: number, y: number, cols: number): LayoutV2 {
  return change(l, widgetId, cols, (w, cols) => {
    const nx = Math.min(Math.max(0, Math.round(x)), cols - w.w);
    return { ...w, x: nx, y: Math.min(Math.max(0, Math.round(y)), MAX_Y - w.h) };
  });
}

/**
 * Resizes `widgetId`, clamped to the widget type's limits and its section's
 * grid (the minimum width is capped by the grid, as on the server); tiles
 * in the way are pushed down. Unknown id: layout unchanged.
 */
export function resize(
  l: LayoutV2, widgetId: string, w: number, h: number, cols: number, spec: SizeLimits
): LayoutV2 {
  return change(l, widgetId, cols, (cur, cols) => {
    const maxW = Math.min(cols, spec.max?.w || cols);
    const maxH = Math.min(MAX_WIDGET_H, spec.max?.h || MAX_WIDGET_H);
    const nw = Math.min(maxW, Math.max(Math.min(spec.min.w, cols), 1, Math.round(w)));
    const nh = Math.min(maxH, Math.max(spec.min.h, 1, Math.round(h)));
    return { ...cur, w: nw, h: nh, x: Math.min(cur.x!, cols - nw) };
  });
}

/**
 * Moves `widgetId` into section `sectionId` at x/y of that section's grid
 * (clamped). A widget wider than the target section becomes as wide as the
 * section; tiles in the way are pushed down. Unknown widget or section, or
 * the widget is already there: layout unchanged (use move).
 */
export function moveToSectionAt(
  l: LayoutV2, widgetId: string, sectionId: string, x: number, y: number, cols: number
): LayoutV2 {
  const placed = place(l, cols);
  const from = placed.sections.find((s) => s.widgets.some((w) => w.id === widgetId));
  const to = placed.sections.find((s) => s.id === sectionId);
  if (!from || !to || from === to) return l;
  const widget = from.widgets.find((w) => w.id === widgetId)!;
  const sc = sectionCols(to, cols);
  const w = Math.min(widget.w, sc);
  const moved: WidgetV2 = {
    ...widget,
    w,
    x: Math.min(Math.max(0, Math.round(x)), sc - w),
    y: Math.min(Math.max(0, Math.round(y)), MAX_Y - widget.h)
  };
  return {
    ...placed,
    sections: placed.sections.map((s) =>
      s === from
        ? { ...s, widgets: s.widgets.filter((x) => x.id !== widgetId) }
        : s === to
          ? { ...s, widgets: settle([...s.widgets, moved], moved) }
          : s
    )
  };
}

/**
 * Sets the width of a section (0: full). Widgets wider than the new grid
 * become as wide as it; widgets that no longer fit where they are get a new
 * spot (first free one), the others keep theirs.
 */
export function setSectionWidth(l: LayoutV2, sectionId: string, w: number, cols: number): LayoutV2 {
  const next: LayoutV2 = {
    ...l,
    sections: place(l, cols).sections.map((s) => {
      if (s.id !== sectionId) return s;
      const out: SectionV2 = { ...s };
      if (w > 0 && w < cols) out.w = Math.round(w);
      else delete out.w;
      const sc = sectionCols(out, cols);
      out.widgets = s.widgets.map((wd) => {
        const c = { ...wd, w: Math.min(wd.w, sc) };
        if (c.x === undefined || c.x + c.w > sc) {
          delete c.x;
          delete c.y;
        }
        return c;
      });
      return out;
    })
  };
  return place(next, cols);
}

function change(l: LayoutV2, widgetId: string, cols: number, fn: (w: WidgetV2, sectionCols: number) => WidgetV2): LayoutV2 {
  const placed = place(l, cols);
  return {
    ...placed,
    sections: placed.sections.map((s) => {
      const target = s.widgets.find((w) => w.id === widgetId);
      if (!target || target.x === undefined) return s;
      return { ...s, widgets: settle(s.widgets, fn(target, sectionCols(s, cols))) };
    })
  };
}

/** `fixed` keeps its cell; every other tile that would overlap is pushed below. */
function settle(widgets: WidgetV2[], fixed: WidgetV2): WidgetV2[] {
  const done = new Map<string, WidgetV2>([[fixed.id, fixed]]);
  const placed: WidgetV2[] = [fixed];
  const others = widgets.filter((w) => w.id !== fixed.id);
  const order = others.filter((w) => w.x !== undefined).sort(reading);
  for (const w of order) {
    let cur = w;
    for (;;) {
      const hit = placed.filter((p) => intersects(cur, p));
      if (hit.length === 0) break;
      cur = { ...cur, y: Math.max(...hit.map((p) => p.y! + p.h)) };
    }
    placed.push(cur);
    done.set(cur.id, cur);
  }
  return widgets.map((w) => done.get(w.id) ?? w);
}
