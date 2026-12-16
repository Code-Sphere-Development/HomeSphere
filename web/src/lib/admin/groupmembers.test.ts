import { expect, test } from 'vitest';
import { capabilityTypes, filterMemberChoices, groupChoicesByRoom, groupKinds, groupMemberChoices, kindsKey, kindsOf, memberLabels, roomSummary, type MemberDevice } from './groupmembers';
import type { AdminCapability, AdminDevice, Group } from './types';

const cap = (id: string, type: string, name = id) => ({ id, type, name }) as AdminCapability;
const dev = (id: string, name: string, area: string | null, caps: AdminCapability[], is_group = false) =>
  ({ id, name, area_id: area, is_group, capabilities: caps }) as AdminDevice;
const grp = (id: string, capability_id: string, member_ids: string[]) => ({ id, name: id, area_id: null, capability_id, display_override: '', member_ids }) as Group;
const rank = (id: string | null) => (id === 'kueche' ? 0 : id === 'bad' ? 1 : Infinity);

test('only switchable capabilities, by room then device name; a single choice carries no capability name', () => {
  const devices = [
    dev('d1', 'Stehlampe', null, [cap('c1', 'light')]),
    dev('d2', 'Spiegel', 'bad', [cap('c2', 'light'), cap('c2t', 'sensor')]),
    dev('d3', 'Leiste 10', 'kueche', [cap('c3b', 'switch', 'Dose 2'), cap('c3a', 'switch', 'Dose 1')]),
    dev('d4', 'Leiste 9', 'kueche', [cap('c4', 'switch')]),
    dev('d5', 'Thermometer', 'kueche', [cap('c5', 'sensor')])
  ];
  const out = groupMemberChoices(devices, [], null, rank, (a) => (a === 'bad' ? 'Bad' : a === 'kueche' ? 'Küche' : ''));
  expect(out.map((d) => d.area_name)).toEqual(['Küche', 'Küche', 'Bad', '']);
  expect(out.map((d) => d.is_group)).toEqual([false, false, false, false]);
  expect(out.map((d) => d.name)).toEqual(['Leiste 9', 'Leiste 10', 'Spiegel', 'Stehlampe']);
  expect(out[1].options).toEqual([
    { id: 'c3a', name: 'Dose 1', type: 'switch' },
    { id: 'c3b', name: 'Dose 2', type: 'switch' }
  ]);
  expect(out[2].options).toEqual([{ id: 'c2', name: '', type: 'light' }]);
});

test('other groups are choices, but not the edited group nor groups containing it', () => {
  const devices = [dev('d1', 'Lampe', null, [cap('c1', 'light')]), dev('g1', 'Unten', null, [cap('gc1', 'light')], true), dev('g2', 'Alle', null, [cap('gc2', 'light')], true), dev('g3', 'Flur', null, [cap('gc3', 'switch')], true)];
  const groups = [grp('g1', 'gc1', ['c1']), grp('g2', 'gc2', ['gc1']), grp('g3', 'gc3', ['c1'])];
  const ids = (editing: Group | null) => groupMemberChoices(devices, groups, editing, rank, () => '').flatMap((d) => d.options.map((o) => o.id));
  expect(ids(null)).toEqual(['gc2', 'gc3', 'c1', 'gc1']);
  expect(ids(groups[0])).toEqual(['gc3', 'c1']); // not itself, not "Alle" (contains it)
});

const md = (id: string, name: string, area: string | null, options: [string, string, string][], is_group = false): MemberDevice => ({
  id,
  name,
  area_id: area,
  area_name: area ? area.toUpperCase() : '',
  is_group,
  integration: '',
  options: options.map(([oid, oname, type]) => ({ id: oid, name: oname, type }))
});
const sample = [
  md('d1', 'Küchenlampe', 'kueche', [['c1', '', 'light']]),
  md('d2', 'Leiste', 'kueche', [['c2a', 'Dose 1', 'switch'], ['c2b', 'Dose 2', 'switch']]),
  md('d3', 'Spiegel', 'bad', [['c3', '', 'light']]),
  md('g1', 'Alles unten', null, [['gc1', '', 'light']], true)
];
const none = { query: '', kinds: [] as ('light' | 'switch' | 'contact')[], onlySelected: false, selected: new Set<string>() };
const ids = (ds: MemberDevice[]) => ds.flatMap((d) => d.options.map((o) => o.id));

test('search: several words must all match, ignoring case and accents, also the room name', () => {
  expect(ids(filterMemberChoices(sample, { ...none, query: 'KUCHENLAMPE' }))).toEqual(['c1']);
  expect(ids(filterMemberChoices(sample, { ...none, query: 'leiste dose 2' }))).toEqual(['c2b']);
  expect(ids(filterMemberChoices(sample, { ...none, query: 'leiste spiegel' }))).toEqual([]);
  expect(ids(filterMemberChoices(sample, { ...none, query: 'bad licht' }))).toEqual([]);
  expect(ids(filterMemberChoices(sample, { ...none, query: 'bad' }))).toEqual(['c3']); // room name
  expect(ids(filterMemberChoices(sample, { ...none, query: 'kueche' }))).toEqual(['c1', 'c2a', 'c2b']);
});

test('a device with several options keeps only the matching ones', () => {
  const out = filterMemberChoices(sample, { ...none, query: 'dose 1' });
  expect(out).toHaveLength(1);
  expect(out[0].options.map((o) => o.id)).toEqual(['c2a']);
});

test('kinds: light, switch and contact narrow by type, groups by their derived type', () => {
  expect(ids(filterMemberChoices(sample, { ...none, kinds: ['light'] }))).toEqual(['c1', 'c3', 'gc1']);
  expect(ids(filterMemberChoices(sample, { ...none, kinds: ['switch'] }))).toEqual(['c2a', 'c2b']);
  expect(ids(filterMemberChoices(sample, { ...none, kinds: ['light', 'switch'] }))).toEqual(['c1', 'c2a', 'c2b', 'c3', 'gc1']);
  expect(ids(filterMemberChoices(sample, { ...none, kinds: ['contact'] }))).toEqual([]);
});

test('only selected', () => {
  expect(ids(filterMemberChoices(sample, { ...none, onlySelected: true, selected: new Set(['c2b', 'gc1']) }))).toEqual(['c2b', 'gc1']);
  expect(filterMemberChoices(sample, { ...none, onlySelected: true })).toEqual([]);
});

test('groupChoicesByRoom keeps the input order', () => {
  const rooms = groupChoicesByRoom(sample);
  expect(rooms.map((r) => [r.area_id, r.area_name, r.devices.map((d) => d.id)])).toEqual([
    ['kueche', 'KUECHE', ['d1', 'd2']],
    ['bad', 'BAD', ['d3']],
    [null, '', ['g1']]
  ]);
});

test('memberLabels: device or "device · function", sorted, unknown ids stay', () => {
  const out = memberLabels(sample, ['gc1', 'zzz', 'c2b', 'c1']);
  expect(out).toEqual([
    { id: 'gc1', label: 'Alles unten', known: true },
    { id: 'c1', label: 'Küchenlampe', known: true },
    { id: 'c2b', label: 'Leiste · Dose 2', known: true },
    { id: 'zzz', label: 'zzz', known: false }
  ]);
});

test('a device in a room that no longer exists counts as without room', () => {
  const devices = [dev('d1', 'Lampe', 'weg', [cap('c1', 'light')]), dev('d2', 'Spiegel', 'bad', [cap('c2', 'light')])];
  const out = groupMemberChoices(devices, [], null, rank, (a) => (a === 'bad' ? 'Bad' : ''));
  expect(out.map((d) => [d.id, d.area_id])).toEqual([['d2', 'bad'], ['d1', null]]);
  expect(groupChoicesByRoom(out).map((r) => r.area_id)).toEqual(['bad', null]);
});

const dcap = (id: string, type: string, display_type: string) => ({ id, type, name: id, display_type }) as AdminCapability;
const contacts = [
  dev('d1', 'Fenster Bad', 'bad', [dcap('w1', 'binary_sensor', 'window')]),
  dev('d2', 'Haustür', 'bad', [dcap('t1', 'binary_sensor', 'door')]),
  dev('d3', 'Bewegung', 'bad', [dcap('m1', 'binary_sensor', 'motion')]),
  dev('d4', 'Lampe', 'bad', [dcap('l1', 'light', 'light')]),
  dev('g1', 'Alle Fenster', null, [dcap('gc1', 'binary_sensor', 'window')], true)
];

test('windows and doors are choices, other binary sensors are not; contact groups count as contacts', () => {
  const out = groupMemberChoices(contacts, [], null, rank, () => '');
  expect(out.flatMap((d) => d.options.map((o) => o.id)).sort()).toEqual(['gc1', 'l1', 't1', 'w1']);
  expect(kindsOf(out, [])).toEqual([]);
  expect(kindsOf(out, ['l1'])).toEqual(['light']);
  expect(kindsOf(out, ['gc1'])).toEqual(['contact']);
  expect(kindsOf(out, ['w1', 't1'])).toEqual(['contact']);
  expect(kindsOf(out, ['l1', 'unknown'])).toEqual(['light']);
  const f = { ...none, kinds: ['contact' as const] };
  expect(filterMemberChoices(out, f).flatMap((d) => d.options.map((o) => o.id)).sort()).toEqual(['gc1', 't1', 'w1']);
});

test('kindsKey names a set of kinds; a mixed light and switch group keeps both', () => {
  expect(kindsKey([])).toBe('light');
  expect(kindsKey(['light'])).toBe('light');
  expect(kindsKey(['switch'])).toBe('switch');
  expect(kindsKey(['light', 'switch'])).toBe('light_switch');
  expect(kindsKey(['contact'])).toBe('contact');
});

test('groupKinds: the kinds of the members of a group, for the table', () => {
  const types = capabilityTypes([dev('a', 'A', null, [cap('l1', 'light'), cap('s1', 'switch'), cap('w1', 'binary_sensor')])]);
  const g = (member_ids: string[]) => ({ id: 'g', name: 'g', area_id: null, capability_id: 'gc', display_override: '', member_ids }) as Group;
  expect(groupKinds(g(['l1']), types)).toEqual(['light']);
  expect(groupKinds(g(['s1', 'l1']), types)).toEqual(['light', 'switch']);
  expect(groupKinds(g(['w1']), types)).toEqual(['contact']);
});

test('groups: integration of a device, member count of a nested group', () => {
  const devices = [
    { ...dev('d1', 'Lampe', null, [cap('c1', 'light')]), sources: [{ plugin_id: 'zigbee' }, { plugin_id: 'zigbee' }] } as unknown as AdminDevice,
    dev('g1', 'Unten', null, [cap('gc1', 'light')], true)
  ];
  const out = groupMemberChoices(devices, [grp('g1', 'gc1', ['c1', 'c1'])], null, rank, () => '', (id) => id.toUpperCase());
  expect(out.map((d) => d.integration)).toEqual(['ZIGBEE', '']);
  expect(out[1].options[0].members).toBe(2);
});

test('roomSummary counts the selection per room in list order, without a room last', () => {
  expect(roomSummary(sample, ['c1', 'c2a', 'c3', 'gc1', 'zzz'])).toEqual([
    { area_id: 'kueche', area_name: 'KUECHE', count: 2 },
    { area_id: 'bad', area_name: 'BAD', count: 1 },
    { area_id: null, area_name: '', count: 1 }
  ]);
  expect(roomSummary(sample, [])).toEqual([]);
});
