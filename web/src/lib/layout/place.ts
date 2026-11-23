import { MAX_WIDGET_H, MAX_Y, sectionCols, type LayoutV2, type SectionV2, type WidgetV2 } from './types';

/**
 * Gives every widget without x/y (or with only one of them) the first free
 * spot in its section's grid (sectionCols of `cols`), scanning rows top to
 * bottom and columns left to right, around the widgets that have positions.
 * Widgets that cannot fit the grid (w or h below 1, w above the section's
 * columns) stay unplaced. Same algorithm as dashboards.Place in Go; the
 * input is not changed.
 */
export function place(l: LayoutV2, cols: number): LayoutV2 {
  return { ...l, sections: l.sections.map((s) => placeSection(s, sectionCols(s, cols))) };
}

function inBounds(w: WidgetV2, cols: number): boolean {
  return (
    w.w >= 1 && w.w <= cols && w.h >= 1 && w.h <= MAX_WIDGET_H &&
    w.x !== undefined && w.y !== undefined &&
    w.x >= 0 && w.x < cols && w.y >= 0 && w.y < MAX_Y
  );
}

function placeSection(s: SectionV2, cols: number): SectionV2 {
  const occ = new Set<number>();
  const key = (x: number, y: number) => y * cols + x;
  const mark = (x: number, y: number, w: number, h: number) => {
    for (let dy = 0; dy < h; dy++) for (let dx = 0; dx < w; dx++) occ.add(key(x + dx, y + dy));
  };
  const widgets = s.widgets.map((w) => {
    const c = { ...w };
    if (c.x === undefined || c.x === null || c.y === undefined || c.y === null) {
      delete c.x;
      delete c.y;
    }
    return c;
  });
  for (const w of widgets) if (inBounds(w, cols)) mark(w.x!, w.y!, w.w, w.h);
  for (const w of widgets) {
    if (w.x !== undefined || w.w < 1 || w.h < 1 || w.w > cols) continue;
    const [x, y] = firstFit(occ, w.w, w.h, cols, key);
    w.x = x;
    w.y = y;
    mark(x, y, w.w, w.h);
  }
  return { ...s, widgets };
}

function firstFit(
  occ: Set<number>, w: number, h: number, cols: number, key: (x: number, y: number) => number
): [number, number] {
  for (let y = 0; ; y++) {
    for (let x = 0; x + w <= cols; x++) {
      let free = true;
      for (let dy = 0; dy < h && free; dy++) {
        for (let dx = 0; dx < w; dx++) {
          if (occ.has(key(x + dx, y + dy))) {
            free = false;
            break;
          }
        }
      }
      if (free) return [x, y];
    }
  }
}
