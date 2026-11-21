import { intersects } from './overlap';
import { place } from './place';
import { MAX_WIDGET_H, MAX_Y, type LayoutV2, type SectionV2, type SizeLimits, type WidgetV2 } from './types';

const finiteOr1 = (n: number) => (Number.isFinite(n) ? n : 1);
const reading = (a: WidgetV2, b: WidgetV2) => a.y! - b.y! || a.x! - b.x!;

/**
 * Moves a layout to another grid width: x and w scale by toCols/fromCols, w is
 * clamped to [1, toCols], then every widget is placed again in reading order
 * (top to bottom, left to right; unpositioned ones keep their list order at
 * the end) with a cursor, so the reading order is kept. The result fits the
 * grid and has no overlap. Also used for an
 * inherited layout (`inherited_from`): fromCols = columns of the source form
 * factor, toCols = columns of the current one.
 */
export function reflow(l: LayoutV2, fromCols: number, toCols: number): LayoutV2 {
  const ratio = toCols / fromCols;
  const sections = l.sections.map((s): SectionV2 => {
    const positioned = s.widgets.filter((w) => w.x !== undefined && w.y !== undefined).sort(reading);
    const rest = s.widgets.filter((w) => w.x === undefined || w.y === undefined);
    const widgets = [...positioned, ...rest].map((w) => {
      const c: WidgetV2 = {
        ...w,
        w: Math.min(toCols, Math.max(1, finiteOr1(Math.round(w.w * ratio)))),
        h: Math.min(MAX_WIDGET_H, Math.max(1, finiteOr1(w.h)))
      };
      delete c.x;
      delete c.y;
      return c;
    });
    return { ...s, widgets };
  });
  return { ...l, sections: sections.map((s) => flowSection(s, toCols)) };
}

/**
 * Places the widgets one after the other: each starts at or after the cell of
 * its predecessor (no back-filling into earlier gaps), so reading order holds.
 */
function flowSection(s: SectionV2, cols: number): SectionV2 {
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
 * Puts `widgetId` at x/y (clamped into the grid); tiles it collides with are
 * pushed down below it, cascading. Unknown id: layout unchanged.
 */
export function move(l: LayoutV2, widgetId: string, x: number, y: number, cols: number): LayoutV2 {
  return change(l, widgetId, cols, (w) => {
    const nx = Math.min(Math.max(0, Math.round(x)), cols - w.w);
    return { ...w, x: nx, y: Math.min(Math.max(0, Math.round(y)), MAX_Y - w.h) };
  });
}

/**
 * Resizes `widgetId`, clamped to the widget type's limits and the grid
 * (the minimum width is capped by the grid, as on the server); tiles in the
 * way are pushed down. Unknown id: layout unchanged.
 */
export function resize(
  l: LayoutV2, widgetId: string, w: number, h: number, cols: number, spec: SizeLimits
): LayoutV2 {
  const maxW = Math.min(cols, spec.max?.w || cols);
  const maxH = Math.min(MAX_WIDGET_H, spec.max?.h || MAX_WIDGET_H);
  const nw = Math.min(maxW, Math.max(Math.min(spec.min.w, cols), 1, Math.round(w)));
  const nh = Math.min(maxH, Math.max(spec.min.h, 1, Math.round(h)));
  return change(l, widgetId, cols, (cur) => ({
    ...cur,
    w: nw,
    h: nh,
    x: Math.min(cur.x!, cols - nw)
  }));
}

function change(l: LayoutV2, widgetId: string, cols: number, fn: (w: WidgetV2) => WidgetV2): LayoutV2 {
  const placed = place(l, cols);
  return {
    ...placed,
    sections: placed.sections.map((s) => {
      const target = s.widgets.find((w) => w.id === widgetId);
      if (!target || target.x === undefined) return s;
      return { ...s, widgets: settle(s.widgets, fn(target)) };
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
