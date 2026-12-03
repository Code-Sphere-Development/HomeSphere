import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import { columns, compact, findOverlaps, fitRowHeight, move, moveToSectionAt, place, reflow, resize, sectionCols, sectionRows, setSectionWidth } from './index';
import type { LayoutV2, SizeLimits, WidgetV2 } from './index';

const dir = join(__dirname, 'fixtures');
const fixtures = readdirSync(dir).filter((f) => f.endsWith('.json')).sort();

/** A layout of version 3 (the shape of the fixtures): tabs, each with a subheader and sections. */
type FixtureLayout = { version: number; fit: boolean; tabs: { id: string; subheader: unknown[]; sections: LayoutV2['sections'] }[] };

/** dashboards.Place: every tab's sections placed on their own, subheaders untouched. */
const placeTabs = (l: FixtureLayout, cols: number): FixtureLayout => ({
  ...l,
  tabs: l.tabs.map((t) => ({ ...t, sections: place({ version: l.version, fit: l.fit, sections: t.sections }, cols).sections }))
});

describe('place: parity with the Go fixtures', () => {
  it('finds fixtures', () => expect(fixtures.length).toBeGreaterThan(0));
  for (const f of fixtures) {
    it(f, () => {
      const c = JSON.parse(readFileSync(join(dir, f), 'utf8'));
      const before = JSON.stringify(c.input);
      expect(placeTabs(c.input, c.cols)).toEqual(c.expected);
      expect(JSON.stringify(c.input)).toBe(before); // input untouched
    });
  }
});

const wd = (id: string, w: number, h: number, x?: number, y?: number): WidgetV2 => {
  const o: WidgetV2 = { id, type: 'tile', w, h };
  if (x !== undefined) o.x = x;
  if (y !== undefined) o.y = y;
  return o;
};
const lay = (...widgets: WidgetV2[]): LayoutV2 => ({
  version: 2,
  fit: false,
  sections: [{ id: 's1', title: '', area_id: '', collapsible: false, widgets }]
});
const ids = (l: LayoutV2) => l.sections[0].widgets.map((w) => w.id);
const at = (l: LayoutV2, id: string) => l.sections[0].widgets.find((w) => w.id === id)!;

describe('columns', () => {
  it('maps form factors', () => {
    expect([columns('phone'), columns('tablet'), columns('desktop')]).toEqual([4, 8, 12]);
  });
});

describe('reflow', () => {
  it('12→4 keeps order and fits', () => {
    const l = lay(
      wd('a', 12, 1, 0, 0), wd('b', 6, 2, 0, 1), wd('c', 6, 2, 6, 1),
      wd('d', 4, 1, 0, 3), wd('e', 4, 1, 4, 3), wd('f', 4, 1, 8, 3)
    );
    const r = reflow(l, 12, 4);
    expect(ids(r)).toEqual(['a', 'b', 'c', 'd', 'e', 'f']);
    for (const w of r.sections[0].widgets) {
      expect(w.w).toBeLessThanOrEqual(4);
      expect(w.x! + w.w).toBeLessThanOrEqual(4);
    }
    expect(findOverlaps(r, 4)).toEqual([]);
    const ys = r.sections[0].widgets.map((w) => w.y! * 4 + w.x!);
    expect(ys).toEqual([...ys].sort((p, q) => p - q));
  });
  it('a narrow tile after a wide one does not back-fill above it', () => {
    const l = lay(wd('a', 6, 1, 0, 0), wd('b', 12, 1, 0, 1), wd('c', 3, 1, 0, 2));
    const r = reflow(l, 12, 4);
    const pos = ['a', 'b', 'c'].map((id) => at(r, id).y! * 4 + at(r, id).x!);
    expect(pos[0]).toBeLessThan(pos[1]);
    expect(pos[1]).toBeLessThan(pos[2]);
    expect(findOverlaps(r, 4)).toEqual([]);
  });
  it('terminates for a non-finite size', () => {
    const r = reflow(lay(wd('a', NaN, NaN, 0, 0), wd('b', Infinity, 1, 0, 1)), 12, 4);
    expect(at(r, 'a').h).toBe(1);
    expect(at(r, 'a').w).toBeGreaterThanOrEqual(1);
    expect(at(r, 'a').w).toBeLessThanOrEqual(4);
    expect(at(r, 'b').w).toBeLessThanOrEqual(4);
  });
  it('4→12 (inherited from phone) scales widths', () => {
    const r = reflow(lay(wd('a', 2, 1, 0, 0), wd('b', 2, 1, 2, 0)), 4, 12);
    expect(at(r, 'a')).toMatchObject({ w: 6, x: 0, y: 0 });
    expect(at(r, 'b')).toMatchObject({ w: 6, x: 6, y: 0 });
  });
  it('12→4 (phone) snaps narrow tiles to half width and wide ones to full width, never a 1-column sliver', () => {
    const r = reflow(lay(wd('clock', 3, 2, 0, 0), wd('text', 4, 1, 3, 0), wd('wide', 8, 2, 0, 2), wd('half', 6, 2, 0, 4)), 12, 4);
    expect([at(r, 'clock').w, at(r, 'text').w, at(r, 'wide').w, at(r, 'half').w]).toEqual([2, 2, 4, 2]);
    expect(findOverlaps(r, 4)).toEqual([]);
  });
  it('respects the widget type limits when reflowing', () => {
    const limits = (type: string) => (type === 'media' ? { min: { w: 4, h: 2 } } : type === 'chip' ? { min: { w: 1, h: 1 }, max: { w: 1, h: 1 } } : undefined);
    const media = { ...wd('m', 4, 2, 0, 0), type: 'media' };
    const chip = { ...wd('c', 2, 1, 4, 0), type: 'chip' };
    const r = reflow(lay(media, chip), 12, 4, limits);
    expect(at(r, 'm').w).toBe(4);
    expect(at(r, 'c').w).toBe(1);
    const t = reflow(lay({ ...wd('m', 6, 2, 0, 0), type: 'media' }), 12, 8, limits);
    expect(at(t, 'm').w).toBe(4);
  });
  it('places widgets without position after the positioned ones', () => {
    const r = reflow(lay(wd('n', 2, 1), wd('a', 2, 1, 0, 0)), 4, 4);
    expect(ids(r)).toEqual(['a', 'n']);
    expect(findOverlaps(r, 4)).toEqual([]);
  });
});

describe('move', () => {
  it('pushes colliding tiles down', () => {
    const l = lay(wd('a', 2, 1, 0, 0), wd('b', 2, 1, 2, 0), wd('c', 2, 1, 0, 1));
    const r = move(l, 'b', 0, 0, 4);
    expect(at(r, 'b')).toMatchObject({ x: 0, y: 0 });
    expect(at(r, 'a')).toMatchObject({ x: 0, y: 1 });
    expect(at(r, 'c')).toMatchObject({ x: 0, y: 2 });
    expect(findOverlaps(r, 4)).toEqual([]);
  });
  it('clamps into the grid', () => {
    const r = move(lay(wd('a', 2, 1, 0, 0)), 'a', 9, -3, 4);
    expect(at(r, 'a')).toMatchObject({ x: 2, y: 0 });
  });
  it('ignores unknown ids', () => {
    const l = lay(wd('a', 2, 1, 0, 0));
    expect(move(l, 'zz', 1, 1, 4)).toEqual(l);
  });
});

describe('resize', () => {
  const spec: SizeLimits = { min: { w: 2, h: 1 }, max: { w: 3, h: 2 } };
  it('respects min and max', () => {
    const l = lay(wd('a', 2, 1, 0, 0));
    expect(at(resize(l, 'a', 10, 10, 4, spec), 'a')).toMatchObject({ w: 3, h: 2 });
    expect(at(resize(l, 'a', 0, 0, 4, spec), 'a')).toMatchObject({ w: 2, h: 1 });
  });
  it('caps by the grid and shifts x to fit', () => {
    const r = resize(lay(wd('a', 2, 1, 2, 0)), 'a', 3, 1, 4, spec);
    expect(at(r, 'a')).toMatchObject({ x: 1, w: 3 });
  });
  it('pushes tiles in the way down', () => {
    const l = lay(wd('a', 2, 1, 0, 0), wd('b', 2, 1, 2, 0));
    const r = resize(l, 'a', 3, 2, 4, spec);
    expect(at(r, 'b')).toMatchObject({ y: 2 });
    expect(findOverlaps(r, 4)).toEqual([]);
  });
});

describe('compact', () => {
  it('closes the gap of a removed middle tile', () => {
    const l = lay(wd('a', 2, 1, 0, 0), wd('b', 2, 1, 0, 1), wd('c', 2, 1, 0, 2), wd('d', 2, 1, 2, 1));
    const filtered = { ...l, sections: [{ ...l.sections[0], widgets: l.sections[0].widgets.filter((w) => w.id !== 'b') }] };
    const r = compact(filtered, 4);
    expect(at(r, 'c')).toMatchObject({ x: 0, y: 1 });
    expect(at(r, 'd')).toMatchObject({ x: 2, y: 0 });
    expect(findOverlaps(r, 4)).toEqual([]);
  });
  it('does not jump over a blocker into a gap above it', () => {
    // gap at y=1 (x 0-1) under a; c blocks y=2..3; b below must stay below c
    const r = compact(lay(wd('a', 2, 1, 0, 0), wd('c', 2, 2, 0, 2), wd('b', 2, 1, 0, 5)), 4);
    expect(at(r, 'c')).toMatchObject({ y: 1 });
    expect(at(r, 'b')).toMatchObject({ y: 3 });
  });
  it('stops at the first obstruction above', () => {
    const r = compact(lay(wd('s', 2, 1, 0, 0), wd('c', 4, 1, 0, 1), wd('x', 2, 1, 2, 3)), 4);
    expect(at(r, 'x')).toMatchObject({ y: 2 });
  });
  it('does not pass through tiles above', () => {
    const r = compact(lay(wd('a', 4, 2, 0, 0), wd('b', 2, 1, 0, 5)), 4);
    expect(at(r, 'b')).toMatchObject({ y: 2 });
  });
});

describe('findOverlaps', () => {
  it('none after place', () => {
    const l = lay(wd('a', 2, 2), wd('b', 3, 1), wd('c', 2, 1, 0, 0), wd('d', 4, 1));
    expect(findOverlaps(place(l, 4), 4)).toEqual([]);
  });
  it('reports real overlaps', () => {
    expect(findOverlaps(lay(wd('a', 2, 2, 0, 0), wd('b', 2, 2, 1, 1)), 4)).toEqual([['a', 'b']]);
  });
});

const sec = (id: string, w: number | undefined, ...widgets: WidgetV2[]) => ({
  id, title: '', area_id: '', collapsible: false, ...(w !== undefined ? { w } : {}), widgets
});
const two = (...sections: ReturnType<typeof sec>[]): LayoutV2 => ({ version: 2, fit: false, sections });

describe('sections side by side', () => {
  it('sectionCols: own width, at most the columns; 0, absent or wider = full', () => {
    expect(sectionCols({ w: 6 }, 12)).toBe(6);
    expect(sectionCols({}, 12)).toBe(12);
    expect(sectionCols({ w: 0 }, 12)).toBe(12);
    expect(sectionCols({ w: 6 }, 4)).toBe(4);
  });
  it('sectionRows: flow left to right, wrap when the next does not fit', () => {
    const rows = (ws: (number | undefined)[], cols: number) =>
      sectionRows(ws.map((w, i) => ({ id: String(i), w })), cols).map((r) => r.map((s) => s.id).join(''));
    expect(rows([6, 6, undefined], 12)).toEqual(['01', '2']);
    expect(rows([4, 8, 6, 4, 4], 12)).toEqual(['01', '23', '4']);
    expect(rows([undefined, 3, 3, 3, 3, 3], 12)).toEqual(['0', '1234', '5']);
    expect(rows([6, 6], 4)).toEqual(['0', '1']); // phone: each a row
    expect(rows([], 12)).toEqual([]);
  });
  it('place uses the section grid', () => {
    const p = place(two(sec('a', 4, wd('x', 2, 1), wd('y', 2, 1), wd('z', 2, 1))), 12);
    expect(p.sections[0].widgets.map((w) => [w.x, w.y])).toEqual([[0, 0], [2, 0], [0, 1]]);
  });
  it('move and resize stay inside the section grid', () => {
    const l = two(sec('a', 6, wd('x', 2, 1, 0, 0)));
    expect(move(l, 'x', 10, 0, 12).sections[0].widgets[0].x).toBe(4);
    expect(resize(l, 'x', 12, 1, 12, { min: { w: 1, h: 1 } }).sections[0].widgets[0].w).toBe(6);
  });
  it('moveToSectionAt: drop position, width clamped to the target, collisions pushed down, nothing else changed', () => {
    const l = two(sec('a', undefined, wd('big', 8, 1, 0, 0), wd('k', 2, 1, 8, 0)), sec('b', 4, wd('t', 2, 1, 0, 0)));
    const r = moveToSectionAt(l, 'big', 'b', 1, 0, 12);
    expect(r.sections[0].widgets.map((w) => w.id)).toEqual(['k']);
    const moved = r.sections[1].widgets.find((w) => w.id === 'big')!;
    expect([moved.x, moved.y, moved.w, moved.h]).toEqual([0, 0, 4, 1]); // 8 → 4 wide, x clamped
    expect(r.sections[1].widgets.find((w) => w.id === 't')!.y).toBe(1); // pushed below
    expect(findOverlaps(r, 12)).toEqual([]);
    expect(moveToSectionAt(l, 'big', 'a', 0, 0, 12)).toBe(l); // same section: unchanged
    expect(moveToSectionAt(l, 'nope', 'b', 0, 0, 12)).toBe(l);
  });
  it('setSectionWidth: narrower grid clamps wide widgets and re-places those that do not fit', () => {
    const l = two(sec('a', undefined, wd('a1', 8, 1, 0, 0), wd('a2', 2, 1, 8, 0), wd('a3', 2, 1, 0, 1)));
    const r = setSectionWidth(l, 'a', 4, 12);
    expect(r.sections[0].w).toBe(4);
    const by = (id: string) => r.sections[0].widgets.find((w) => w.id === id)!;
    expect(by('a1').w).toBe(4);
    expect([by('a3').x, by('a3').y]).toEqual([0, 1]); // fits: stays
    expect(by('a2').x! + by('a2').w).toBeLessThanOrEqual(4);
    expect(findOverlaps(r, 12)).toEqual([]);
    expect(setSectionWidth(r, 'a', 12, 12).sections[0].w).toBeUndefined(); // full width is stored as absent
  });
  it('reflow scales section widths; below 4 columns a section is full width', () => {
    const l = two(sec('a', 6, wd('x', 6, 1, 0, 0)), sec('b', 6, wd('y', 3, 1, 0, 0)), sec('c', 4));
    const tablet = reflow(l, 12, 8);
    expect(tablet.sections.map((s) => s.w)).toEqual([4, 4, undefined]); // 4 of 12 → 2.67: full
    expect(tablet.sections[0].widgets[0].w).toBe(4);
    const phone = reflow(l, 12, 4);
    expect(phone.sections.map((s) => s.w)).toEqual([undefined, undefined, undefined]);
    expect(phone.sections[1].widgets[0].w).toBe(2); // half of its 6 wide section → half of the 4 columns
  });
});

describe('fit row height', () => {
  it('takes the measured chrome, the section headings and the gaps off the viewport', () => {
    expect(fitRowHeight(0, 0, { top: 100, bottom: 10 })).toBeUndefined();
    expect(fitRowHeight(5, 2, { top: 100, bottom: 10 })).toBe('max(2.5rem, calc((100dvh - 110px - 2 * 3rem - 3 * var(--tile-gap)) / 5))');
  });
});
