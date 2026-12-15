import { describe, expect, it } from 'vitest';
import { findOverlaps, minCells, widenNarrow } from './index';
import type { LayoutV2, WidgetV2 } from './index';

const w = (id: string, x: number, y: number, ww = 1, type = 'value'): WidgetV2 => ({ id, type, x, y, w: ww, h: 1 });
const layout = (widgets: WidgetV2[], sw?: number): LayoutV2 => ({ version: 2, fit: false, sections: [{ id: 's', title: '', area_id: '', collapsible: false, w: sw, widgets }] });
const tiles = new Set(['value', 'tile']);

describe('minCells', () => {
  it('turns a minimum width into cells', () => {
    // 390 px phone: 4 columns of (366 - 3*8)/4 = 85.5 px; 160 px need two cells (2*85.5 + 8 = 179).
    expect(minCells(160, 85.5, 8)).toBe(2);
    // 1200 px desktop: cells of ~88 px: a 2-cell tile (184 px) is wide enough.
    expect(minCells(160, 88, 8)).toBe(2);
    expect(minCells(160, 200, 8)).toBe(1);
  });
  it('is 1 while the size is unknown', () => {
    expect(minCells(160, 0, 8)).toBe(1);
    expect(minCells(0, 80, 8)).toBe(1);
  });
});

describe('widenNarrow', () => {
  it('returns the same layout when nothing is narrower', () => {
    const l = layout([w('a', 0, 0, 2), w('b', 2, 0, 2)]);
    expect(widenNarrow(l, 4, 2, tiles)).toBe(l);
    expect(widenNarrow(l, 4, 1, tiles)).toBe(l);
  });
  it('widens single-cell tiles to two per row on four columns and keeps the saved layout', () => {
    const l = layout([w('a', 0, 0), w('b', 1, 0), w('c', 2, 0)]);
    const before = JSON.stringify(l);
    const r = widenNarrow(l, 4, 2, tiles);
    expect(JSON.stringify(l)).toBe(before);
    const ws = r.sections[0].widgets;
    expect(ws.every((x) => x.w === 2)).toBe(true);
    expect(findOverlaps(r, 4)).toEqual([]);
    expect(ws.map((x) => [x.x, x.y])).toEqual([[0, 0], [2, 0], [0, 1]]);
  });
  it('keeps a tile in place when it fits and moves the ones in the way', () => {
    const r = widenNarrow(layout([w('a', 0, 0, 2), w('b', 2, 0), w('c', 3, 0)]), 4, 2, tiles);
    const at = (id: string) => r.sections[0].widgets.find((x) => x.id === id)!;
    expect([at('a').x, at('a').y]).toEqual([0, 0]);
    expect([at('b').x, at('b').y]).toEqual([2, 0]);
    expect(at('c').y).toBe(1);
    expect(findOverlaps(r, 4)).toEqual([]);
  });
  it('leaves other widget types alone', () => {
    const r = widenNarrow(layout([w('a', 0, 0, 1, 'clock')]), 4, 2, tiles);
    expect(r.sections[0].widgets[0].w).toBe(1);
  });
  it('never exceeds the section grid', () => {
    const r = widenNarrow(layout([w('a', 0, 0)], 1), 4, 2, tiles);
    expect(r.sections[0].widgets[0].w).toBe(1);
  });
  it('widens tiles without a saved position too', () => {
    const l = layout([{ id: 'a', type: 'tile', w: 1, h: 1 }, { id: 'b', type: 'tile', w: 1, h: 1 }]);
    const r = widenNarrow(l, 4, 2, tiles);
    expect(r.sections[0].widgets.map((x) => [x.w, x.x, x.y])).toEqual([[2, 0, 0], [2, 2, 0]]);
  });
});
