// Pure helpers of the Zigbee plugin pages (plugins/zigbee/ui/shared.js).
import { describe, expect, test } from 'vitest';
import { dedupeLinks, forceLayout, parseLastSeen, signalClass, sortDevices } from '../../../plugins/zigbee/ui/shared.js';

const dev = (name: string, extra: Record<string, unknown> = {}) => ({ ieee: name.toLowerCase(), name, ...extra });
const names = (l: { name: string }[]) => l.map((d) => d.name);

describe('sortDevices', () => {
  const list = [
    dev('b', { linkquality: 100, battery: 50, last_seen: '2026-01-02T00:00:00Z' }),
    dev('A', { linkquality: 20, battery: 90, last_seen: '2026-01-03T00:00:00Z' }),
    dev('c', {}),
    dev('d', { linkquality: 200, battery: 10, last_seen: 1767312000000 })
  ];
  test('name is the default, case-insensitive', () => {
    expect(names(sortDevices(list))).toEqual(['A', 'b', 'c', 'd']);
    expect(names(sortDevices(list, 'name', 'desc'))).toEqual(['d', 'c', 'b', 'A']);
  });
  test('signal: weakest first, unknown last, ties by name', () => {
    expect(names(sortDevices(list, 'signal'))).toEqual(['A', 'b', 'd', 'c']);
    expect(names(sortDevices(list, 'signal', 'desc'))).toEqual(['d', 'b', 'A', 'c']);
  });
  test('battery: lowest first, unknown last', () => {
    expect(names(sortDevices(list, 'battery'))).toEqual(['d', 'b', 'A', 'c']);
  });
  test('last seen: most recent first, unknown last, accepts ISO and epoch', () => {
    expect(names(sortDevices(list, 'last_seen'))).toEqual(['A', 'b', 'd', 'c']);
  });
  test('firmware: failed, available, updating, unknown, up to date, not supported', () => {
    const ota = {
      a: { state: 'up_to_date' },
      b: { state: 'failed' },
      c: { state: 'available' },
      d: { state: 'not_supported' }
    };
    expect(names(sortDevices(list, 'firmware', 'asc', ota))).toEqual(['b', 'c', 'A', 'd']);
  });
  test('does not change the input', () => {
    const copy = [...list];
    sortDevices(list, 'signal');
    expect(list).toEqual(copy);
  });
});

test('parseLastSeen', () => {
  expect(parseLastSeen(null)).toBeNull();
  expect(parseLastSeen('garbage')).toBeNull();
  expect(parseLastSeen(5)).toBe(5);
  expect(parseLastSeen('1970-01-01T00:00:01Z')).toBe(1000);
});

test('signalClass names the level, not just a colour', () => {
  expect(['good', 'fair', 'weak', 'unknown']).toEqual([signalClass(150), signalClass(50), signalClass(10), signalClass(undefined)]);
});

describe('network map', () => {
  const nodes = [
    { ieee: 'c', name: 'Coordinator', type: 'Coordinator' },
    { ieee: 'r', name: 'Router', type: 'Router' },
    { ieee: 'e', name: 'End', type: 'EndDevice' }
  ];
  test('dedupeLinks: one edge per pair, stronger quality wins, unknown nodes dropped', () => {
    const links = dedupeLinks(
      [
        { source: 'r', target: 'c', linkquality: 40 },
        { source: 'c', target: 'r', linkquality: 90 },
        { source: 'e', target: 'r' },
        { source: 'x', target: 'r', linkquality: 255 }
      ],
      nodes
    );
    expect(links).toEqual([
      { source: 'e', target: 'r', linkquality: null },
      { source: 'r', target: 'c', linkquality: 90 }
    ]);
  });
  test('forceLayout is deterministic, keeps the coordinator centred and stays in bounds', () => {
    const links = dedupeLinks([{ source: 'r', target: 'c', linkquality: 90 }, { source: 'e', target: 'r', linkquality: 50 }], nodes);
    const a = forceLayout(nodes, links, 900, 640);
    const b = forceLayout(nodes, links, 900, 640);
    expect([...a]).toEqual([...b]);
    expect(a.get('c')).toEqual({ x: 450, y: 320 });
    for (const { x, y } of a.values()) {
      expect(x).toBeGreaterThanOrEqual(40);
      expect(x).toBeLessThanOrEqual(860);
      expect(y).toBeGreaterThanOrEqual(40);
      expect(y).toBeLessThanOrEqual(600);
    }
    expect(Number.isFinite(a.get('e')!.x)).toBe(true);
  });
});
