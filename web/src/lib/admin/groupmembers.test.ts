import { expect, test } from 'vitest';
import { groupMemberChoices, roomMembers } from './groupmembers';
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
  const out = groupMemberChoices(devices, [], null, rank);
  expect(out.map((d) => d.name)).toEqual(['Leiste 9', 'Leiste 10', 'Spiegel', 'Stehlampe']);
  expect(out[1].options).toEqual([
    { id: 'c3a', name: 'Dose 1' },
    { id: 'c3b', name: 'Dose 2' }
  ]);
  expect(out[2].options).toEqual([{ id: 'c2', name: '' }]);
});

test('other groups are choices, but not the edited group nor groups containing it', () => {
  const devices = [dev('d1', 'Lampe', null, [cap('c1', 'light')]), dev('g1', 'Unten', null, [cap('gc1', 'light')], true), dev('g2', 'Alle', null, [cap('gc2', 'light')], true), dev('g3', 'Flur', null, [cap('gc3', 'switch')], true)];
  const groups = [grp('g1', 'gc1', ['c1']), grp('g2', 'gc2', ['gc1']), grp('g3', 'gc3', ['c1'])];
  const ids = (editing: Group | null) => groupMemberChoices(devices, groups, editing, rank).flatMap((d) => d.options.map((o) => o.id));
  expect(ids(null)).toEqual(['gc2', 'gc3', 'c1', 'gc1']);
  expect(ids(groups[0])).toEqual(['gc3', 'c1']); // not itself, not "Alle" (contains it)
});

test('roomMembers takes the lights of one room, no groups, no other types', () => {
  const devices = [
    dev('d1', 'Stehlampe', 'wz', [cap('c1', 'light')]),
    dev('d2', 'Deckenlampe', 'wz', [cap('c2', 'light'), cap('c2t', 'sensor')]),
    dev('d3', 'Dose', 'wz', [cap('c3', 'switch')]),
    dev('d4', 'Bad-Licht', 'bad', [cap('c4', 'light')]),
    dev('gx', 'Gruppe', 'wz', [cap('gc1', 'light')], true)
  ];
  expect(roomMembers(devices, 'wz', 'light')).toEqual(['c1', 'c2']);
  expect(roomMembers(devices, 'wz', 'switch')).toEqual(['c3']);
});
