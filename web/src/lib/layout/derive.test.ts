import { describe, expect, it } from 'vitest';
import { columnOrder, derive, reflow } from './index';
import type { LayoutV2, SizeLimits, WidgetV2 } from './index';

const wd = (id: string, x: number, y: number, w: number, h: number, type = 'tile'): WidgetV2 => ({ id, type, x, y, w, h });
const lay = (widgets: WidgetV2[], sw?: number): LayoutV2 => ({
  version: 2,
  fit: false,
  sections: [{ id: 's', title: '', area_id: '', collapsible: false, w: sw, widgets }]
});
const ids = (l: LayoutV2) => l.sections[0].widgets.map((w) => w.id);
const get = (l: LayoutV2, id: string) => l.sections[0].widgets.find((w) => w.id === id)!;
const limits = (type: string): SizeLimits | undefined => (type === 'printer' ? { min: { w: 3, h: 3 } } : { min: { w: 1, h: 1 } });

/** The 12 column desktop layout of a real dashboard (ids replaced): [id, type, x, y, w, h]. */
const OVERVIEW: [string, string, number, number, number, number][] = [
  ['w00', 'weather', 0, 0, 4, 4],
  ['w01', 'presence', 0, 4, 4, 3],
  ['w02', 'calendar_agenda', 0, 7, 4, 5],
  ['w03', 'temperature_list', 0, 12, 4, 3],
  ['w04', 'opening_list', 0, 15, 4, 3],
  ['w05', 'tile', 4, 0, 4, 1],
  ['w06', 'tile', 4, 1, 4, 1],
  ['w07', 'lock', 4, 2, 4, 1],
  ['w08', 'tile', 4, 3, 2, 1],
  ['w09', 'tile', 6, 3, 2, 1],
  ['w10', 'tile', 4, 4, 2, 1],
  ['w11', 'light', 6, 4, 2, 1],
  ['w12', 'tile', 4, 5, 2, 1],
  ['w13', 'tile', 6, 5, 2, 1],
  ['w14', 'tile', 4, 6, 2, 1],
  ['w15', 'group', 6, 6, 2, 1],
  ['w16', 'group', 4, 7, 2, 1],
  ['w17', 'group', 6, 7, 2, 1],
  ['w18', 'light', 4, 8, 2, 1],
  ['w19', 'tile', 6, 8, 2, 1],
  ['w20', 'tile', 4, 9, 2, 1],
  ['w21', 'tile', 6, 9, 2, 1],
  ['w22', 'climate', 4, 10, 4, 1],
  ['w23', 'climate', 4, 11, 4, 1],
  ['w24', 'climate', 4, 12, 4, 1],
  ['w25', 'battery_list', 8, 0, 4, 12],
];
const widgetsOf = (rows: typeof OVERVIEW) => rows.map(([id, type, x, y, w, h]) => wd(id, x, y, w, h, type));
const overview = (): LayoutV2 => lay(widgetsOf(OVERVIEW));
const overviewShuffled = (): LayoutV2 => lay(widgetsOf([...OVERVIEW].reverse()));
const typeOf = (id: string) => OVERVIEW.find((r) => r[0] === id)![1];
const idsOfType = (type: string) => OVERVIEW.filter((r) => r[1] === type).map((r) => r[0]);

describe('columnOrder', () => {
  it('reads column by column, each top to bottom', () => {
    const o = columnOrder([wd('r', 6, 0, 6, 1), wd('l2', 0, 1, 6, 1), wd('l1', 0, 0, 6, 1), wd('r2', 6, 1, 6, 1)], 12);
    expect(o.map((w) => w.id)).toEqual(['l1', 'l2', 'r', 'r2']);
  });
  it('keeps small tiles of a middle column together in y, x order', () => {
    const o = columnOrder([wd('b', 6, 0, 2, 1), wd('a', 4, 0, 2, 1), wd('c', 4, 1, 4, 1), wd('left', 0, 0, 4, 4)], 12);
    expect(o.map((w) => w.id)).toEqual(['left', 'a', 'b', 'c']);
  });
  it('orders a layout without clear columns by y, then x', () => {
    // every widget overlaps the x range of the next: one band
    const o = columnOrder([wd('c', 2, 2, 4, 1), wd('a', 0, 0, 4, 1), wd('b', 3, 1, 4, 1), wd('d', 6, 3, 4, 1)], 12);
    expect(o.map((w) => w.id)).toEqual(['a', 'b', 'c', 'd']);
  });
  it('lets a full-width widget separate the parts above and below it', () => {
    const o = columnOrder(
      [wd('r1', 6, 0, 6, 1), wd('l1', 0, 0, 6, 3), wd('head', 0, 3, 12, 1), wd('r2', 6, 4, 6, 1), wd('l2', 0, 4, 6, 1)],
      12
    );
    expect(o.map((w) => w.id)).toEqual(['l1', 'r1', 'head', 'l2', 'r2']);
  });
  it('puts unpositioned widgets last, in list order', () => {
    const free = { id: 'u', type: 'tile', w: 2, h: 1 } as WidgetV2;
    expect(columnOrder([free, wd('a', 0, 0, 2, 1)], 12).map((w) => w.id)).toEqual(['a', 'u']);
  });
  it('is independent of the list order and does not change its input', () => {
    const l = overviewShuffled().sections[0].widgets;
    const before = JSON.stringify(l);
    expect(columnOrder(l, 12).map((w) => w.id)).toEqual(columnOrder(overview().sections[0].widgets, 12).map((w) => w.id));
    expect(JSON.stringify(l)).toBe(before);
  });
});

describe('derive: desktop to phone (real dashboard)', () => {
  const phone = derive(overview(), 12, 4, limits);

  it('shows the left column, then the middle one, then the right one', () => {
    const order = ids(phone);
    const col = (x: number) => OVERVIEW.filter((r) => r[2] === x).sort((a, b) => a[3] - b[3] || a[2] - b[2]).map((r) => r[0]);
    // the middle column holds 4-wide rows and 2-wide tiles at x=4 and x=6
    const middle = OVERVIEW.filter((r) => r[2] === 4 || r[2] === 6).sort((a, b) => a[3] - b[3] || a[2] - b[2]).map((r) => r[0]);
    expect(order).toEqual([...col(0), ...middle, ...col(8)]);
    expect(order.slice(0, 5).map(typeOf)).toEqual(['weather', 'presence', 'calendar_agenda', 'temperature_list', 'opening_list']);
    expect(typeOf(order[order.length - 1])).toBe('battery_list');
    expect(typeOf(order[5])).toBe('tile');
  });
  it('gives the same result for any list order of the input', () => {
    expect(ids(derive(overviewShuffled(), 12, 4, limits))).toEqual(ids(phone));
  });
  it('gives lists and 4-cell rows the full width, small tiles two per row', () => {
    for (const type of ['weather', 'presence', 'calendar_agenda', 'battery_list', 'climate', 'lock']) {
      for (const id of idsOfType(type)) expect(get(phone, id).w, type).toBe(4);
    }
    for (const r of OVERVIEW.filter((r) => r[4] === 2)) expect(get(phone, r[0]).w).toBe(2);
  });
  it('caps list heights at 6 rows and keeps lower ones', () => {
    expect(get(phone, idsOfType('battery_list')[0]).h).toBe(6);
    expect(get(phone, idsOfType('weather')[0]).h).toBe(4);
    expect(get(phone, idsOfType('calendar_agenda')[0]).h).toBe(5);
    expect(get(phone, idsOfType('opening_list')[0]).h).toBe(3);
  });
  it('fits the grid, has no overlap and follows the reading order down the page', () => {
    const ws = phone.sections[0].widgets;
    for (const w of ws) {
      expect(w.x! + w.w).toBeLessThanOrEqual(4);
      expect(w.x).toBeGreaterThanOrEqual(0);
    }
    for (let i = 0; i < ws.length; i++) {
      for (let j = i + 1; j < ws.length; j++) {
        const a = ws[i];
        const b = ws[j];
        const overlap = a.x! < b.x! + b.w && b.x! < a.x! + a.w && a.y! < b.y! + b.h && b.y! < a.y! + a.h;
        expect(overlap, `${a.id} / ${b.id}`).toBe(false);
      }
    }
    for (let i = 1; i < ws.length; i++) {
      expect(ws[i].y! > ws[i - 1].y! || (ws[i].y === ws[i - 1].y && ws[i].x! > ws[i - 1].x!)).toBe(true);
    }
  });
  it('does not change the input', () => {
    const l = overview();
    const before = JSON.stringify(l);
    derive(l, 12, 4, limits);
    derive(l, 12, 8, limits);
    expect(JSON.stringify(l)).toBe(before);
  });
});

describe('derive: desktop to tablet', () => {
  const tablet = derive(overview(), 12, 8, limits);
  const side = (x: number) => tablet.sections[0].widgets.filter((w) => w.x! >= x && w.x! < x + 4);
  it('makes two equal columns: left block left, middle block and the list below it right', () => {
    const left = side(0).map((w) => w.id);
    const right = side(4).map((w) => w.id);
    expect(left).toEqual(['w00', 'w01', 'w02', 'w03', 'w04']);
    expect(right.slice(0, 3)).toEqual(['w05', 'w06', 'w07']);
    expect(right[right.length - 1]).toBe('w25');
    expect(right).toHaveLength(OVERVIEW.length - 5);
    // the list sits below the last thermostat, in the shorter column
    expect(get(tablet, 'w25').y).toBeGreaterThanOrEqual(get(tablet, 'w24').y! + 1);
    expect(get(tablet, 'w25').x).toBe(4);
  });
  it('gives lists and 4-cell rows the column width, small tiles two per column row', () => {
    for (const type of ['weather', 'presence', 'calendar_agenda', 'battery_list', 'climate', 'lock']) {
      for (const id of idsOfType(type)) expect(get(tablet, id).w, type).toBe(4);
    }
    expect(get(tablet, 'w08')).toMatchObject({ x: 4, w: 2 });
    expect(get(tablet, 'w09')).toMatchObject({ x: 6, w: 2 });
  });
  it('stacks each column without gaps or overlap', () => {
    const ws = tablet.sections[0].widgets;
    for (let i = 0; i < ws.length; i++) {
      for (let j = i + 1; j < ws.length; j++) {
        const a = ws[i];
        const b = ws[j];
        expect(a.x! < b.x! + b.w && b.x! < a.x! + a.w && a.y! < b.y! + b.h && b.y! < a.y! + a.h, `${a.id}/${b.id}`).toBe(false);
      }
    }
    expect(get(tablet, 'w00').y).toBe(0);
    expect(get(tablet, 'w01').y).toBe(4);
  });
  it('keeps a full-width widget full width and splits the blocks around it', () => {
    const t = derive(lay([wd('l1', 0, 0, 6, 3, 'x'), wd('r1', 6, 0, 6, 3, 'x'), wd('head', 0, 3, 12, 1), wd('l2', 0, 4, 6, 3, 'x'), wd('r2', 6, 4, 6, 5, 'x')]), 12, 8, limits);
    expect(['l1', 'r1', 'head', 'l2', 'r2'].map((id) => [get(t, id).x, get(t, id).y, get(t, id).w])).toEqual([
      [0, 0, 4], [4, 0, 4], [0, 3, 8], [0, 4, 4], [4, 4, 4]
    ]);
  });
  it('flows a layout without clear columns in one block', () => {
    const t = derive(lay([wd('a', 0, 0, 4, 1), wd('b', 3, 1, 4, 1), wd('c', 2, 2, 4, 1)]), 12, 8, limits);
    expect(ids(t).map((id) => [get(t, id).x, get(t, id).y])).toEqual([[0, 0], [0, 1], [0, 2]]);
  });
  it('caps list heights at 8 rows', () => {
    expect(get(tablet, idsOfType('battery_list')[0]).h).toBe(8);
  });
});

describe('derive: sizes', () => {
  it('uses the type limits: a big type is full width, never below its minimum', () => {
    const p = derive(lay([wd('p', 0, 0, 3, 1, 'printer'), wd('t', 3, 0, 2, 1)]), 12, 4, limits);
    expect(get(p, 'p').w).toBe(4);
    expect(get(p, 'p').h).toBe(1);
    expect(get(p, 't').w).toBe(2);
  });
  it('treats anything at least 3 rows high as a list', () => {
    const p = derive(lay([wd('a', 0, 0, 3, 3, 'unknown_list'), wd('b', 3, 0, 3, 1)]), 12, 4);
    expect(get(p, 'a').w).toBe(4);
    expect(get(p, 'b').w).toBe(2);
  });
  it('never makes a tile lower than the type minimum when capping', () => {
    const l = (t: string): SizeLimits | undefined => (t === 'tall' ? { min: { w: 1, h: 8 } } : undefined);
    expect(get(derive(lay([wd('a', 0, 0, 4, 10, 'tall')]), 12, 4, l), 'a').h).toBe(8);
  });
  it('keeps one-cell widgets one cell wide', () => {
    expect(get(derive(lay([wd('a', 0, 0, 1, 1)]), 12, 4), 'a').w).toBe(1);
  });
  it('survives NaN sizes like reflow', () => {
    const r = derive(lay([wd('a', 0, 0, NaN, NaN)]), 12, 4);
    expect(get(r, 'a').w).toBeGreaterThanOrEqual(1);
    expect(get(r, 'a').h).toBe(1);
  });
});

describe('derive: sections', () => {
  it('derives every section on its own and scales section widths like reflow', () => {
    const l: LayoutV2 = {
      version: 2,
      fit: false,
      sections: [
        { id: 'a', title: 'A', area_id: '', collapsible: false, w: 6, widgets: [wd('a1', 0, 0, 3, 1), wd('a2', 3, 0, 3, 1)] },
        { id: 'b', title: 'B', area_id: '', collapsible: false, widgets: [wd('b2', 6, 0, 6, 3, 'x'), wd('b1', 0, 0, 6, 3, 'x')] }
      ]
    };
    const r = derive(l, 12, 4);
    expect(r.sections.map((s) => s.w)).toEqual(reflow(l, 12, 4).sections.map((s) => s.w));
    expect(r.sections[1].widgets.map((w) => w.id)).toEqual(['b1', 'b2']);
    expect(r.sections[0].widgets.every((w) => w.w <= 4)).toBe(true);
  });
  it('places widgets without a position (like place) and keeps other fields', () => {
    const l = lay([{ id: 'n', type: 'tile', w: 2, h: 1, config: { name: 'x' } }, wd('a', 0, 0, 2, 1)]);
    const r = derive(l, 12, 4);
    expect(get(r, 'n').config).toEqual({ name: 'x' });
    expect(ids(r)).toEqual(['a', 'n']);
  });
});

describe('derive: other grids', () => {
  it('is a plain reflow when the target grid is not narrower', () => {
    const l = lay([wd('a', 0, 0, 2, 1), wd('b', 2, 0, 2, 1)]);
    expect(derive(l, 4, 12)).toEqual(reflow(l, 4, 12));
    expect(derive(l, 4, 4)).toEqual(reflow(l, 4, 4));
  });
});
