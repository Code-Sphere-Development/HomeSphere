import { beforeEach, expect, test } from 'vitest';
import { locale } from './i18n';
import type { PowerRow } from './energy';
import { averageOf, compareChange, costOf, formatMoney, formatShare, labelIndexes, niceMax, nowRows, priceOf, rankRows } from './energy-model';
import { flowGroups, flowLayout, NO_ROOM_ID, UNMEASURED_ID, type FlowEntry } from './energy-flow';

beforeEach(() => locale.set('de'));

test('compare: percent against the same stretch before, no comparison without data or a zero base', () => {
  expect(compareChange({ kwh: 1.5, prev_kwh: 2, has_prev: true })).toEqual({ pct: 25, dir: 'down' });
  expect(compareChange({ kwh: 2.16, prev_kwh: 2, has_prev: true })).toEqual({ pct: 8, dir: 'up' });
  expect(compareChange({ kwh: 2.001, prev_kwh: 2, has_prev: true })).toEqual({ pct: 0, dir: 'same' });
  expect(compareChange({ kwh: 3, prev_kwh: 0, has_prev: true })).toBeNull(); // no "∞"
  expect(compareChange({ kwh: 3, prev_kwh: 5, has_prev: false })).toBeNull();
  expect(compareChange(undefined)).toBeNull();
});

test('costs need a price; without one there is nothing to show (no 0,00 €)', () => {
  expect(costOf(1.91, 33)).toBeCloseTo(0.6303, 4);
  expect(costOf(2, null)).toBeNull();
  expect(priceOf({ price_ct_per_kwh: null })).toBeNull();
  expect(priceOf({ price_ct_per_kwh: 0 })).toBeNull();
  expect(priceOf({})).toBeNull();
  expect(priceOf({ price_ct_per_kwh: 33.5 })).toBe(33.5);
  expect(formatMoney(12.4).replace(/\s/g, ' ')).toBe('12,40 €');
  locale.set('en');
  expect(formatMoney(12.4)).toBe('€12.40');
});

test('Gerade an: standby below 5 W, bars relative to the biggest', () => {
  const rows: PowerRow[] = [
    { deviceId: 'a', name: 'Kaffee', watts: 1180, share: 0.9 },
    { deviceId: 'b', name: 'TV', watts: 124, share: 0.09 },
    { deviceId: 'c', name: 'Trockner', watts: 2.1, share: 0.001 }
  ];
  const r = nowRows(rows);
  expect(r.map((x) => x.standby)).toEqual([false, false, true]);
  expect(r[0].rel).toBe(1);
  expect(r[1].rel).toBeCloseTo(124 / 1180, 5);
});

test('ranking: shares, costs with and without price, colours in order, empty devices dropped', () => {
  const devs = [
    { device_id: 'b', name: 'Trockner', kwh: 3 },
    { device_id: 'a', name: '**Kaffee**', kwh: 1 },
    { device_id: 'z', name: 'Aus', kwh: 0 }
  ];
  const r = rankRows(devs, 30);
  expect(r.map((x) => x.name)).toEqual(['Trockner', 'Kaffee']);
  expect(r[0].share).toBe(0.75);
  expect(r[0].cost).toBeCloseTo(0.9, 6);
  expect(r[0].color).not.toBe(r[1].color);
  expect(rankRows(devs, null).every((x) => x.cost === null)).toBe(true);
  expect(formatShare(0.004)).toBe('< 1 %');
  expect(formatShare(0.412)).toBe('41 %');
});

test('chart helpers: nice axis top, labels that never crowd, average without the running bucket', () => {
  expect(niceMax(0.33)).toBe(0.5);
  expect(niceMax(1.9)).toBe(2);
  expect(niceMax(2.2)).toBe(2.5);
  expect(niceMax(7.5)).toBe(10);
  expect(niceMax(0)).toBe(1);
  expect(labelIndexes(7, 7)).toEqual([0, 1, 2, 3, 4, 5, 6]);
  expect(labelIndexes(30, 6)).toEqual([4, 9, 14, 19, 24, 29]);
  expect(labelIndexes(30, 6).at(-1)).toBe(29);
  expect(averageOf([2, 4, 100])).toBe(3);
  expect(averageOf([5])).toBe(5);
  expect(averageOf([])).toBe(0);
});

const entry = (id: string, value: number, roomId: string | null, roomName = ''): FlowEntry => ({ id, name: id, value, roomId, roomName });
const labels = { otherLabel: 'Sonstige', noRoomLabel: 'Ohne Raum', unmeasuredLabel: 'Nicht gemessen' };

test('flow groups: rooms by value, small devices folded per room, no room last', () => {
  const g = flowGroups(
    [
      entry('tv', 50, 'wz', 'Wohnzimmer'),
      entry('lamp1', 0.5, 'wz', 'Wohnzimmer'),
      entry('lamp2', 0.4, 'wz', 'Wohnzimmer'),
      entry('wash', 30, 'ku', 'Küche'),
      entry('tiny', 0.3, 'ku', 'Küche'), // a lone small device stays itself
      entry('srv', 19, null, ''),
      entry('off', 0, 'ku', 'Küche')
    ],
    labels
  );
  expect(g.map((x) => x.name)).toEqual(['Wohnzimmer', 'Küche', 'Ohne Raum']);
  expect(g[2].id).toBe(NO_ROOM_ID);
  expect(g[0].items.map((i) => i.name)).toEqual(['tv', 'Sonstige']);
  expect(g[0].items[1]).toMatchObject({ value: 0.9, other: true, count: 2 });
  expect(g[1].items.map((i) => i.name)).toEqual(['wash', 'tiny']);
  expect(g[0].value).toBeCloseTo(50.9);
  // Colours are stable per room: Küche < Wohnzimmer in the alphabet.
  expect(g[1].color).not.toBe(g[0].color);
  const again = flowGroups([entry('wash', 1, 'ku', 'Küche'), entry('tv', 1, 'wz', 'Wohnzimmer')], labels);
  expect(again.find((x) => x.name === 'Küche')?.color).toBe(g[1].color);
});

test('flow groups with a main meter: the rest is "Nicht gemessen", never negative', () => {
  const e = [entry('a', 6, 'r', 'Raum'), entry('b', 2, 'r', 'Raum')];
  const g = flowGroups(e, { ...labels, mainTotal: 10 });
  expect(g.at(-1)).toMatchObject({ id: UNMEASURED_ID, name: 'Nicht gemessen', unmeasured: true, value: 2 });
  expect(flowGroups(e, { ...labels, mainTotal: 7 }).some((x) => x.unmeasured)).toBe(false); // below the measured sum: nothing to show
  expect(flowGroups(e, { ...labels, mainTotal: null }).some((x) => x.unmeasured)).toBe(false);
});

test('flow layout: band width is the share, rows never touch, everything inside the box', () => {
  const entries = [
    entry('a', 40, 'r1', 'A'),
    entry('b', 30, 'r1', 'A'),
    entry('c', 20, 'r2', 'B'),
    entry('d', 5, 'r2', 'B'),
    entry('e', 3, 'r2', 'B'),
    entry('f', 2, null, '')
  ];
  const groups = flowGroups(entries, { ...labels, minShare: 0 });
  const l = flowLayout(groups, { width: 700, sourceName: 'Gemessen' });
  const src = l.nodes.find((n) => n.kind === 'source')!;
  const rooms = l.nodes.filter((n) => n.kind === 'room');
  const items = l.nodes.filter((n) => n.kind === 'item');
  expect(rooms).toHaveLength(3);
  expect(items).toHaveLength(6);
  const k = src.h / 100;
  for (const n of [...rooms, ...items]) expect(n.h).toBeCloseTo(n.value * k, 5);
  expect(rooms.reduce((a, r) => a + r.h, 0)).toBeCloseTo(src.h, 5);
  // Device rows are at least a label high and do not overlap.
  const sorted = [...items].sort((a, b) => a.slotY - b.slotY);
  for (let i = 1; i < sorted.length; i++) expect(sorted[i].slotY).toBeGreaterThanOrEqual(sorted[i - 1].slotY + sorted[i - 1].slotH);
  for (const n of items) expect(n.slotH).toBeGreaterThanOrEqual(18);
  for (const n of l.nodes) {
    expect(n.y).toBeGreaterThanOrEqual(0);
    expect(n.y + n.h).toBeLessThanOrEqual(l.height);
    expect(n.x + n.w).toBeLessThanOrEqual(l.width);
  }
  // One ribbon per room and per device.
  expect(l.links).toHaveLength(3 + 6);
  expect(l.links.every((x) => x.d.startsWith('M') && x.d.endsWith('Z'))).toBe(true);
});

test('flow layout with a main meter: the unmeasured part is a band straight from the sum to its row', () => {
  const groups = flowGroups([entry('a', 6, 'r', 'Raum')], { ...labels, mainTotal: 10 });
  const l = flowLayout(groups, { width: 600, sourceName: 'Hauptzähler' });
  const un = l.nodes.find((n) => n.id.includes(UNMEASURED_ID) && n.kind === 'item')!;
  expect(un.name).toBe('Nicht gemessen');
  expect(un.h).toBeCloseTo(l.nodes.find((n) => n.kind === 'source')!.h * 0.4, 5);
  expect(l.nodes.filter((n) => n.kind === 'room')).toHaveLength(1); // no room node for it
  expect(l.links.find((x) => x.groupId === UNMEASURED_ID)).toBeTruthy();
});

test('flow layout copes with a single tiny device and with nothing', () => {
  const one = flowLayout(flowGroups([entry('a', 0.001, 'r', 'R')], labels), { width: 500, sourceName: 'S' });
  expect(one.nodes.filter((n) => n.kind === 'item')).toHaveLength(1);
  const none = flowLayout([], { width: 500, sourceName: 'S' });
  expect(none.links).toHaveLength(0);
  expect(Number.isFinite(none.height)).toBe(true);
});
