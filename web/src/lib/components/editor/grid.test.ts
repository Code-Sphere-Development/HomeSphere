import { expect, test } from 'vitest';
import type { LayoutV2, SizeLimits, WidgetV2 } from '$lib/layout';
import {
  cellAfterDrag,
  cellInGrid,
  HOLD_MS,
  HOLD_SLOP,
  holdDecision,
  previewMove,
  previewResize,
  pushedIds,
  rectOf,
  rowCount,
  snapSize
} from './grid';
import { createHistory } from './undo';
import { duplicateWidget, keyEdit, reorderChip } from './ops';

const w = (id: string, x: number, y: number, ww = 2, h = 1): WidgetV2 => ({ id, type: 'text', x, y, w: ww, h });
const layout = (...sections: WidgetV2[][]): LayoutV2 => ({
  version: 2,
  fit: false,
  sections: sections.map((widgets, i) => ({ id: `s${i + 1}`, title: '', area_id: '', collapsible: false, widgets }))
});
const limits: SizeLimits = { min: { w: 1, h: 1 }, max: { w: 4, h: 3 } };
const at = (l: LayoutV2, id: string) => rectOf(l, id)!;

// --- pointer to cell -------------------------------------------------------

test('cellAfterDrag rounds to whole cells, stays inside the columns and above row 0 never', () => {
  const step = { colW: 100, rowH: 80 };
  const from = { x: 2, y: 2, w: 2 };
  expect(cellAfterDrag(from, 49, 39, 0, step, 12)).toEqual({ x: 2, y: 2 });
  expect(cellAfterDrag(from, 51, 41, 0, step, 12)).toEqual({ x: 3, y: 3 });
  expect(cellAfterDrag(from, 5000, 0, 0, step, 12)).toEqual({ x: 10, y: 2 }); // 12 columns, 2 wide
  expect(cellAfterDrag(from, -5000, -5000, 0, step, 12)).toEqual({ x: 0, y: 0 });
  // the page scrolled by 160px while dragging: two more rows
  expect(cellAfterDrag(from, 0, 0, 160, step, 12)).toEqual({ x: 2, y: 4 });
});

test('cellInGrid: top left corner of the tile in the target grid, rows below the content clamp to the first free row', () => {
  const step = { colW: 130, rowH: 72 };
  const grid = { left: 100, top: 200 };
  expect(cellInGrid({ x: 380, y: 292 }, { x: 20, y: 20 }, grid, step, 5)).toEqual({ x: 2, y: 1 });
  expect(cellInGrid({ x: 380, y: 5000 }, { x: 20, y: 20 }, grid, step, 2).y).toBe(2);
  expect(cellInGrid({ x: NaN, y: NaN }, { x: 0, y: 0 }, grid, step, 2)).toEqual({ x: 0, y: 0 });
});

// --- live preview with collision reflow -----------------------------------------

test('previewMove: the dropped tile takes the cell, the tile in the way is pushed below', () => {
  const l = layout([w('a', 0, 0), w('b', 2, 0), w('c', 2, 1)]);
  const p = previewMove(l, 'a', { sectionId: 's1', x: 2, y: 0 }, 12);
  expect(at(p, 'a')).toMatchObject({ x: 2, y: 0 });
  expect(at(p, 'b').y).toBe(1);
  expect(at(p, 'c').y).toBe(2); // cascades
  expect(at(l, 'b').y).toBe(0); // the input is untouched
  expect([...pushedIds(l, p, 'a')].sort()).toEqual(['b', 'c']);
});

test('previewMove keeps the tile inside the grid and does not change anything for a free cell', () => {
  const l = layout([w('a', 0, 0), w('b', 6, 0)]);
  const p = previewMove(l, 'a', { sectionId: 's1', x: 99, y: 3 }, 12);
  expect(at(p, 'a')).toMatchObject({ x: 10, y: 3 });
  expect(pushedIds(l, p, 'a').size).toBe(0);
});

test('previewMove over another section: the tile leaves its section, narrowed to the target, others pushed', () => {
  const l: LayoutV2 = layout([w('a', 0, 0, 4)], [w('b', 0, 0, 1)]);
  l.sections[1].w = 2;
  const p = previewMove(l, 'a', { sectionId: 's2', x: 0, y: 0 }, 12);
  expect(at(p, 'a')).toMatchObject({ sectionId: 's2', x: 0, y: 0, w: 2 });
  expect(at(p, 'b').y).toBe(1);
  expect(p.sections[0].widgets).toHaveLength(0);
});

test('previewMove for an unknown tile gives the layout back', () => {
  const l = layout([w('a', 0, 0)]);
  expect(previewMove(l, 'nope', { sectionId: 's1', x: 1, y: 1 }, 12)).toBe(l);
});

// --- resize snapping -------------------------------------------------------------

test('snapSize clamps to the type limits and to the columns left of the tile', () => {
  expect(snapSize(2.4, 1.6, 0, 12, limits)).toEqual({ w: 2, h: 2 });
  expect(snapSize(9, 9, 0, 12, limits)).toEqual({ w: 4, h: 3 });
  expect(snapSize(0, 0, 0, 12, { min: { w: 2, h: 2 }, max: { w: 6, h: 4 } })).toEqual({ w: 2, h: 2 });
  expect(snapSize(4, 1, 10, 12, limits)).toEqual({ w: 2, h: 1 }); // only 2 columns left
  expect(snapSize(3, 1, 0, 2, limits)).toEqual({ w: 2, h: 1 }); // section of 2 columns
  expect(snapSize(5, 5, 0, 12, { min: { w: 1, h: 1 } })).toEqual({ w: 5, h: 5 }); // no max: unbounded
});

test('previewResize pushes the tiles below and matches what the engine accepts', () => {
  const l = layout([w('a', 0, 0), w('b', 0, 1)]);
  const p = previewResize(l, 'a', 3, 2, 12, limits);
  expect(at(p, 'a')).toMatchObject({ w: 3, h: 2 });
  expect(at(p, 'b').y).toBe(2);
  const capped = previewResize(l, 'a', 50, 50, 12, limits);
  expect(at(capped, 'a')).toMatchObject({ w: 4, h: 3 });
});

test('rowCount counts the rows the tiles take', () => {
  expect(rowCount([])).toBe(0);
  expect(rowCount([w('a', 0, 0), w('b', 0, 3, 1, 2)])).toBe(5);
});

// --- long press (touch) ------------------------------------------------------------

test('holdDecision: resting starts a drag, moving first means scrolling', () => {
  expect(holdDecision(10, 0)).toBe('wait');
  expect(holdDecision(HOLD_MS - 1, HOLD_SLOP)).toBe('wait');
  expect(holdDecision(HOLD_MS, 2)).toBe('drag');
  expect(holdDecision(100, HOLD_SLOP + 1)).toBe('scroll');
  expect(holdDecision(HOLD_MS + 500, HOLD_SLOP + 1)).toBe('scroll');
});

// --- keyboard moves ---------------------------------------------------------------

test('keyboard moves stop at the grid edges and never above the first row', () => {
  const l = layout([w('a', 0, 0), w('b', 10, 0)]);
  const lim: SizeLimits = { min: { w: 1, h: 1 } };
  const left = keyEdit(l, 'a', 'ArrowLeft', false, 12, lim)!;
  expect(at(left, 'a').x).toBe(0);
  const up = keyEdit(l, 'a', 'ArrowUp', false, 12, lim)!;
  expect(at(up, 'a').y).toBe(0);
  const right = keyEdit(l, 'b', 'ArrowRight', false, 12, lim)!;
  expect(at(right, 'b').x).toBe(10); // 2 wide: already at the right edge
  // shrinking never goes below the type's minimum
  const small = keyEdit(l, 'a', 'ArrowLeft', true, 12, { min: { w: 2, h: 1 } })!;
  expect(at(small, 'a').w).toBe(2);
});

// --- duplicate, chips, undo/redo ------------------------------------------------------

test('duplicateWidget copies type, binding, settings and size to the first free spot, with an independent config', () => {
  const src: WidgetV2 = { id: 'a', type: 'text', x: 0, y: 0, w: 2, h: 1, capability_id: 'c1', config: { text: 'Hallo' } };
  const l = layout([src]);
  const d = duplicateWidget(l, 'a', 'a2', 12);
  const copy = d.sections[0].widgets.find((x) => x.id === 'a2')!;
  expect(copy).toMatchObject({ type: 'text', w: 2, h: 1, capability_id: 'c1', config: { text: 'Hallo' } });
  expect(rectOf(d, 'a2')).toMatchObject({ x: 2, y: 0 }); // next to the original, not on it
  (copy.config as { text: string }).text = 'geändert';
  expect((src.config as { text: string }).text).toBe('Hallo');
  expect(duplicateWidget(l, 'missing', 'x', 12)).toBe(l);
});

test('reorderChip moves a chip before or after another; nothing for unknown ids or no change', () => {
  const chips = [{ id: 'a' }, { id: 'b' }, { id: 'c' }];
  expect(reorderChip(chips, 'a', 'c', false).map((c) => c.id)).toEqual(['b', 'c', 'a']);
  expect(reorderChip(chips, 'c', 'a', true).map((c) => c.id)).toEqual(['c', 'a', 'b']);
  expect(reorderChip(chips, 'a', 'b', true)).toBe(chips);
  expect(reorderChip(chips, 'a', 'a', true)).toBe(chips);
  expect(reorderChip(chips, 'x', 'a', true)).toBe(chips);
});

test('a drag that ends is one undo step: undo restores, redo repeats, a new edit drops the redo branch', () => {
  const l0 = layout([w('a', 0, 0), w('b', 2, 0)]);
  const h = createHistory(l0);
  h.push(previewMove(h.current, 'a', { sectionId: 's1', x: 2, y: 0 }, 12));
  h.push(previewResize(h.current, 'a', 3, 2, 12, limits));
  expect(at(h.current, 'a')).toMatchObject({ x: 2, w: 3, h: 2 });
  expect(at(h.undo(), 'a')).toMatchObject({ x: 2, w: 2, h: 1 });
  expect(at(h.undo(), 'a')).toMatchObject({ x: 0, y: 0 });
  expect(h.canUndo()).toBe(false);
  expect(at(h.redo(), 'a').x).toBe(2);
  h.push(previewMove(h.current, 'a', { sectionId: 's1', x: 5, y: 0 }, 12));
  expect(h.canRedo()).toBe(false);
});
