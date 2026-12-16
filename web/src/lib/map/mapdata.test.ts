import { expect, test } from 'vitest';
import type { Capability, Device } from '$lib/devices';
import { ageParts, boundsOf, inZone, mapEntries, readFix, sameFix, STALE_MS, zoneColor } from './mapdata';

let n = 0;
function cap(key: string, display_type: string, type: string, reported: unknown, over: Partial<Capability> = {}): Capability {
  return {
    id: `c${++n}`,
    device_id: 'd',
    key,
    name: '',
    type,
    display_type,
    security_relevant: false,
    require_pin: false,
    confirms_state: false,
    attributes: {},
    level: 'view',
    state: { availability: 'available', reported, reported_at: '2026-12-03T10:00:00Z', desired: null, desired_at: null, pending: false, unconfirmed: false },
    commands: [],
    ...over
  };
}
function dev(name: string, caps: Capability[]): Device {
  const id = `dev-${++n}`;
  return { id, name, area: null, manufacturer: '', model: '', category: '', is_group: false, capabilities: caps.map((c) => ({ ...c, device_id: id })) };
}
const fixOf = (lat: number, lon: number, at: string, acc: number | null = 12) => ({ latitude: lat, longitude: lon, accuracy_m: acc, timestamp: at, value: `${lat}, ${lon}` });
const phone = (name: string, at: string, zone = 'home', lat = 50.9413, lon = 6.9583) =>
  dev(name, [
    cap('presence', 'presence', 'binary_sensor', { on: zone === 'home' }),
    cap('zone', 'sensor', 'sensor', { value: zone }, { attributes: { value_labels: { home: 'Zuhause', away: 'Unterwegs', abc: 'Arbeit' } } }),
    cap('location', '', 'sensor', fixOf(lat, lon, at))
  ]);
const NOW = Date.parse('2026-12-03T12:00:00Z');
const live = () => undefined;

function withPeople(phones: Device[], names: string[]): Device[] {
  const people = dev('Anwesenheit', []);
  people.capabilities = names.map((name, i) =>
    cap(`person:${name}`, 'presence', 'binary_sensor', { on: true }, { name, device_id: people.id, attributes: { sources: [phones[i].capabilities[0].id] } })
  );
  return [people, ...phones];
}

test('readFix: coordinates, accuracy and the measured time; nothing for no report, out of range or unavailable', () => {
  const ok = cap('location', '', 'sensor', fixOf(50.94, 6.95, '2026-12-03T11:55:00Z', 30));
  expect(readFix(ok, live)).toEqual({ lat: 50.94, lon: 6.95, accuracy: 30, at: Date.parse('2026-12-03T11:55:00Z') });
  expect(readFix(cap('location', '', 'sensor', null), live)).toBeNull();
  expect(readFix(cap('location', '', 'sensor', { latitude: 91, longitude: 0 }), live)).toBeNull();
  expect(readFix(cap('location', '', 'sensor', { latitude: 'x', longitude: 0 }), live)).toBeNull();
  const gone = cap('location', '', 'sensor', fixOf(1, 1, '2026-12-03T11:55:00Z'));
  gone.state.availability = 'unavailable';
  expect(readFix(gone, live)).toBeNull();
  // The live state wins over the loaded one.
  const moved = readFix(ok, () => ({ capability_id: ok.id, device_id: 'd', availability: 'available', reported: { latitude: 1, longitude: 2 }, desired: null, pending: false, reported_at: '2026-12-03T11:59:00Z' }));
  expect(moved).toEqual({ lat: 1, lon: 2, accuracy: null, at: Date.parse('2026-12-03T11:59:00Z') });
});

test('people take the newest position of the phones they own, sorted by name; the zone is the core\'s', () => {
  const old = phone('iPad Anna', '2026-12-03T08:00:00Z', 'home', 1, 1);
  const fresh = phone('iPhone Anna', '2026-12-03T11:58:00Z', 'abc', 50.95, 6.97);
  const ben = phone('iPhone Ben', '2026-12-03T11:00:00Z');
  const people = dev('Anwesenheit', []);
  people.capabilities = [
    cap('person:ben', 'presence', 'binary_sensor', { on: true }, { name: 'Ben Berger', device_id: people.id, attributes: { sources: [ben.capabilities[0].id] } }),
    cap('person:anna', 'presence', 'binary_sensor', { on: false }, { name: 'Anna Berger', device_id: people.id, attributes: { sources: [old.capabilities[0].id, fresh.capabilities[0].id] } })
  ];
  const list = mapEntries([people, ben, old, fresh], live, NOW);
  expect(list.map((e) => [e.kind, e.name, e.initials])).toEqual([
    ['person', 'Anna Berger', 'AB'],
    ['person', 'Ben Berger', 'BB']
  ]);
  const anna = list[0];
  expect(anna.fix).toMatchObject({ lat: 50.95, lon: 6.97, accuracy: 12 });
  expect(anna).toMatchObject({ deviceName: 'iPhone Anna', zoneId: 'abc', zoneLabel: 'Arbeit', stale: false, key: 'p:' + people.capabilities[1].id });
  expect(anna.color).toMatch(/^var\(--color-tile-/);
  expect(mapEntries([people, ben, old, fresh], live, NOW)[0].color).toBe(anna.color); // stable
});

test('devices with a location that belong to nobody are entries of their own; a phone of a person is not', () => {
  const mine = phone('iPhone Anna', '2026-12-03T11:58:00Z');
  const tablet = phone('Tablet Flur', '2026-12-03T11:30:00Z');
  const noGps = dev('Tablet ohne GPS', [cap('presence', 'presence', 'binary_sensor', { on: true })]);
  const list = mapEntries([...withPeople([mine], ['Anna']), tablet, noGps], live, NOW);
  expect(list.map((e) => [e.kind, e.name])).toEqual([
    ['person', 'Anna'],
    ['device', 'Tablet Flur']
  ]);
});

test('rights: a phone the viewer may not see gives the person no position, the person stays in the list', () => {
  const hidden = phone('iPhone Anna', '2026-12-03T11:58:00Z');
  const people = withPeople([hidden], ['Anna']);
  // The core leaves the phone out of the viewer's device list.
  const list = mapEntries([people[0]], live, NOW);
  expect(list).toHaveLength(1);
  expect(list[0]).toMatchObject({ name: 'Anna', fix: null, stale: false, deviceName: '', zoneId: null });
  // A location capability the viewer has no level on counts as not there.
  const noLevel = phone('iPhone Ben', '2026-12-03T11:58:00Z');
  noLevel.capabilities = noLevel.capabilities.map((c) => (c.key === 'location' ? { ...c, level: 'none' } : c));
  expect(mapEntries([noLevel], live, NOW)).toEqual([]);
});

test('a position older than a day is stale', () => {
  const old = phone('iPhone Anna', new Date(NOW - STALE_MS - 60_000).toISOString());
  const fresh = phone('iPhone Ben', new Date(NOW - STALE_MS + 60_000).toISOString());
  const [a, b] = mapEntries(withPeople([old, fresh], ['Anna', 'Ben']), live, NOW);
  expect([a.stale, b.stale]).toEqual([true, false]);
});

test('inZone counts only people with a fresh position whose zone the core named', () => {
  const home = phone('a', '2026-12-03T11:58:00Z', 'home');
  const away = phone('b', '2026-12-03T11:58:00Z', 'away');
  const stale = phone('c', '2026-11-01T11:58:00Z', 'home');
  const list = mapEntries(withPeople([home, away, stale], ['Anna', 'Ben', 'Cleo']), live, NOW);
  // "home" is what the zone capability reports for the primary zone.
  expect(inZone(list, { id: 'z-wohnung', is_primary: true }).map((e) => e.name)).toEqual(['Anna']);
  expect(inZone(list, { id: 'z-wohnung', is_primary: false })).toEqual([]);
  expect(inZone(list, { id: 'abc', is_primary: false })).toEqual([]);
  const work = phone('d', '2026-12-03T11:58:00Z', 'z-arbeit');
  expect(inZone(mapEntries(withPeople([work], ['Dora']), live, NOW), { id: 'z-arbeit', is_primary: false }).map((e) => e.name)).toEqual(['Dora']);
});

test('ageParts rounds down to minutes, hours (up to two days) and days', () => {
  expect(ageParts(20_000)).toEqual(['now']);
  expect(ageParts(2 * 60_000 + 5000)).toEqual(['min', 2]);
  expect(ageParts(59 * 60_000)).toEqual(['min', 59]);
  expect(ageParts(3 * 3600_000)).toEqual(['hour', 3]);
  expect(ageParts(47 * 3600_000)).toEqual(['hour', 47]);
  expect(ageParts(72 * 3600_000)).toEqual(['day', 3]);
  expect(ageParts(-5)).toEqual(['now']);
});

test('sameFix: a marker moves only for a new report', () => {
  const a = { lat: 1, lon: 2, accuracy: 5, at: 10 };
  expect(sameFix(a, { ...a })).toBe(true);
  expect(sameFix(a, { ...a, at: 11 })).toBe(false);
  expect(sameFix(a, { ...a, accuracy: 6 })).toBe(false);
  expect(sameFix(a, null)).toBe(false);
  expect(sameFix(null, null)).toBe(true);
});

test('boundsOf: points and circles, null for nothing', () => {
  expect(boundsOf([])).toBeNull();
  const b = boundsOf([{ lat: 50, lon: 7 }, { lat: 51, lon: 8 }])!;
  expect(b).toEqual([[50, 7], [51, 8]]);
  const c = boundsOf([{ lat: 50, lon: 7, radiusM: 1000 }])!;
  expect(c[0][0]).toBeLessThan(50);
  expect(c[1][0]).toBeGreaterThan(50);
  expect(c[0][1]).toBeLessThan(7);
  expect(c[1][1]).toBeGreaterThan(7);
});

test('zone colours: the accent for the primary zone, stable per zone otherwise', () => {
  expect(zoneColor({ id: 'z-wohnung', is_primary: true })).toBe('var(--color-accent)');
  expect(zoneColor({ id: 'z1', is_primary: false })).toBe(zoneColor({ id: 'z1', is_primary: false }));
  expect(zoneColor({ id: 'z1', is_primary: false })).toMatch(/^var\(--color-tile-/);
});
