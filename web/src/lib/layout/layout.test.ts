import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import { columns, compact, findOverlaps, move, place, reflow, resize } from './index';
import type { LayoutV2, SizeLimits, WidgetV2 } from './index';

const dir = join(__dirname, 'fixtures');
const fixtures = readdirSync(dir).filter((f) => f.endsWith('.json')).sort();

describe('place: parity with the Go fixtures', () => {
  it('finds fixtures', () => expect(fixtures.length).toBeGreaterThan(0));
  for (const f of fixtures) {
    it(f, () => {
      const c = JSON.parse(readFileSync(join(dir, f), 'utf8'));
      const before = JSON.stringify(c.input);
      expect(place(c.input, c.cols)).toEqual(c.expected);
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
    expect(at(r, 'a')).toMatchObject({ w: 1, h: 1 });
    expect(at(r, 'b').w).toBeLessThanOrEqual(4);
  });
  it('4→12 (inherited from phone) scales widths', () => {
    const r = reflow(lay(wd('a', 2, 1, 0, 0), wd('b', 2, 1, 2, 0)), 4, 12);
    expect(at(r, 'a')).toMatchObject({ w: 6, x: 0, y: 0 });
    expect(at(r, 'b')).toMatchObject({ w: 6, x: 6, y: 0 });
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
