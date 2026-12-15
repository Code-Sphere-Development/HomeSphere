import { intersects } from './overlap';
import { place } from './place';
import { sectionCols, type LayoutV2, type SectionV2, type WidgetV2 } from './types';

/**
 * The widest cell count a tile of `minPx` needs on a grid whose cells are
 * `cellPx` wide with `gapPx` between them (a tile of n cells is
 * n * cellPx + (n - 1) * gapPx wide). Unknown sizes (<= 0): 1.
 */
export function minCells(minPx: number, cellPx: number, gapPx: number): number {
  if (!(minPx > 0) || !(cellPx > 0)) return 1;
  return Math.max(1, Math.ceil((minPx + gapPx) / (cellPx + gapPx)));
}

/**
 * Display only: tiles of the given types that are narrower than `min` cells are
 * shown `min` cells wide (at most the section's grid), so a tile never gets so
 * narrow that its name and state would be cut (390 px phone: two per row, not
 * three). The saved layout is not touched; this works on the copy that is
 * rendered. A tile that grows keeps its place; one it would overlap is placed
 * again with all that follow it, first free spot in reading order.
 * Layouts that already satisfy `min` come back unchanged.
 */
export function widenNarrow(l: LayoutV2, cols: number, min: number, types: ReadonlySet<string>): LayoutV2 {
  if (min <= 1) return l;
  let changed = false;
  const sections = l.sections.map((s): SectionV2 => {
    const sc = sectionCols(s, cols);
    const target = Math.min(min, sc);
    if (!s.widgets.some((w) => types.has(w.type) && w.w < target)) return s;
    changed = true;
    const placed: WidgetV2[] = [];
    const out = new Map<string, WidgetV2>();
    const ordered = [...s.widgets].sort((a, b) => (a.y ?? 1e9) - (b.y ?? 1e9) || (a.x ?? 1e9) - (b.x ?? 1e9));
    // Once a tile has lost its spot, the ones after it in reading order are placed again too (the order stays).
    let displaced = false;
    for (const w of ordered) {
      const c: WidgetV2 = types.has(w.type) && w.w < target ? { ...w, w: target } : { ...w };
      if (c.x !== undefined && c.y !== undefined) {
        if (c.x + c.w > sc) c.x = sc - c.w;
        if (displaced || placed.some((p) => intersects(c, p))) {
          displaced = true;
          delete c.x;
          delete c.y;
        } else placed.push(c);
      }
      out.set(w.id, c);
    }
    const next: SectionV2 = { ...s, widgets: ordered.map((w) => out.get(w.id)!) };
    // The ones without a spot find the first free one around the others.
    return place({ ...l, sections: [next] }, cols).sections[0];
  });
  return changed ? { ...l, sections } : l;
}
