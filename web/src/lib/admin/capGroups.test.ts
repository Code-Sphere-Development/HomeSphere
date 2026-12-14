import { describe, expect, it } from 'vitest';
import { groupCapabilities, groupName } from './capGroups';

type C = { id: string; type: string; display_type?: string; attrs?: Record<string, unknown>; control?: boolean };
const run = (caps: C[]) =>
  groupCapabilities(
    caps,
    (c) => c.control ?? !['sensor', 'binary_sensor', 'event', 'generic'].includes(c.type),
    (c) => c.attrs
  );
const ids = (list: { id: string }[]) => list.map((c) => c.id);

describe('groupName', () => {
  it('accepts only a non-empty string, trimmed and cut at 40 characters', () => {
    expect(groupName({ group: '  Station ' })).toBe('Station');
    expect(groupName({ group: '   ' })).toBeUndefined();
    expect(groupName({ group: 5 })).toBeUndefined();
    expect(groupName({})).toBeUndefined();
    expect(groupName(undefined)).toBeUndefined();
    expect(groupName({ group: 'x'.repeat(60) })).toBe('x'.repeat(40));
  });
});

describe('capabilities with parts (media player)', () => {
  it('is no main bar any more but a box of its own, a plugin group takes it in with the parts first', () => {
    const r = run([
      { id: 'sw', type: 'switch' },
      { id: 'm', type: 'media_player' },
      { id: 'v', type: 'vacuum' }
    ]);
    expect(ids(r.heroes)).toEqual(['v']);
    expect(r.groups.map((g) => g.key)).toEqual(['main:m', 'builtin:switches']);
    const p = run([
      { id: 's', type: 'sensor', attrs: { group: 'TV' } },
      { id: 'm', type: 'media_player', attrs: { group: 'TV' } }
    ]);
    expect(p.heroes).toEqual([]);
    expect(ids(p.groups[0].caps)).toEqual(['m', 's']);
  });
});

describe('capabilities with parts (light)', () => {
  it('is no main bar any more but a box of its own, in front of the other groups', () => {
    const r = run([
      { id: 'sw', type: 'switch' },
      { id: 'l', type: 'light' },
      { id: 'v', type: 'vacuum' }
    ]);
    expect(ids(r.heroes)).toEqual(['v']);
    expect(r.groups.map((g) => g.key)).toEqual(['main:l', 'builtin:switches']);
    expect(r.groups[0].main?.id).toBe('l');
    expect(ids(r.groups[0].caps)).toEqual(['l']);
    expect(r.groups[0].name).toBeUndefined();
    expect(r.groups[0].builtin).toBeUndefined();
  });

  it('joins the plugin group of its name, lights first, instead of a second box', () => {
    const r = run([
      { id: 'sw', type: 'switch', attrs: { group: 'Deckenlampe' } },
      { id: 'l', type: 'light', attrs: { group: 'Deckenlampe', featured: true } },
      { id: 'sel', type: 'select', attrs: { group: 'Deckenlampe' } }
    ]);
    expect(r.groups.map((g) => g.key)).toEqual(['plugin:Deckenlampe']);
    expect(r.groups[0].main).toBeUndefined();
    expect(ids(r.groups[0].caps)).toEqual(['l', 'sel', 'sw']);
    expect(ids(r.chips)).toEqual(['l']);
    expect(r.heroes).toEqual([]);
  });

  it('gives every light its own box', () => {
    const r = run([
      { id: 'a', type: 'light' },
      { id: 'b', type: 'light' }
    ]);
    expect(r.groups.map((g) => g.key)).toEqual(['main:a', 'main:b']);
  });
});

describe('groupCapabilities', () => {
  it('puts main functions on top and the rest into built-in groups by kind', () => {
    const r = run([
      { id: 'v', type: 'vacuum' },
      { id: 'sel', type: 'select' },
      { id: 'sw', type: 'switch' },
      { id: 'lk', type: 'lock' },
      { id: 'btn', type: 'button' },
      { id: 'sn', type: 'sensor' },
      { id: 'num', type: 'number' }
    ]);
    expect(ids(r.heroes)).toEqual(['v']);
    expect(r.groups.map((g) => g.builtin)).toEqual(['settings', 'switches', 'actions', 'sensors']);
    expect(ids(r.groups[0].caps)).toEqual(['sel', 'num']);
    expect(ids(r.groups[1].caps)).toEqual(['sw', 'lk']);
    expect(ids(r.groups[2].caps)).toEqual(['btn']);
    expect(ids(r.groups[3].caps)).toEqual(['sn']);
  });

  it('puts plugin groups first, in the order of their first capability, then the built-in ones', () => {
    const r = run([
      { id: 'a', type: 'sensor' },
      { id: 'b', type: 'switch', attrs: { group: 'Station' } },
      { id: 'c', type: 'select', attrs: { group: 'Reinigung' } },
      { id: 'd', type: 'number', attrs: { group: 'Station' } }
    ]);
    expect(r.groups.map((g) => g.name ?? g.builtin)).toEqual(['Station', 'Reinigung', 'sensors']);
    // Inside a group: input, then switch.
    expect(ids(r.groups[0].caps)).toEqual(['d', 'b']);
  });

  it('ignores an empty or invalid group attribute', () => {
    const r = run([
      { id: 'a', type: 'switch', attrs: { group: '  ' } },
      { id: 'b', type: 'switch', attrs: { group: 7 } }
    ]);
    expect(r.groups.map((g) => g.builtin)).toEqual(['switches']);
  });

  it('decides control or sensor by isControl, not by the type', () => {
    const r = run([
      { id: 'a', type: 'switch', control: false },
      { id: 'b', type: 'sensor', control: true }
    ]);
    expect(ids(r.groups.find((g) => g.builtin === 'sensors')?.caps ?? [])).toEqual(['a']);
    expect(ids(r.groups.find((g) => g.builtin === 'settings')?.caps ?? [])).toEqual(['b']);
  });

  it('sorts a group by kind, then by the device order', () => {
    const r = run([
      { id: '1', type: 'sensor', attrs: { group: 'G' } },
      { id: '2', type: 'button', attrs: { group: 'G' } },
      { id: '3', type: 'switch', attrs: { group: 'G' } },
      { id: '4', type: 'text', attrs: { group: 'G' } },
      { id: '5', type: 'select', attrs: { group: 'G' } }
    ]);
    expect(ids(r.groups[0].caps)).toEqual(['4', '5', '3', '2', '1']);
  });

  it('collects batteries and featured capabilities as chips and keeps them in their group', () => {
    const r = run([
      { id: 'v', type: 'vacuum' },
      { id: 'bat', type: 'sensor', display_type: 'battery' },
      { id: 'err', type: 'sensor', attrs: { featured: true } },
      { id: 'no', type: 'sensor', attrs: { featured: 'yes' } }
    ]);
    expect(ids(r.chips)).toEqual(['bat', 'err']);
    expect(ids(r.groups[0].caps)).toEqual(['bat', 'err', 'no']);
  });

  it('returns nothing for no capabilities', () => {
    expect(run([])).toEqual({ heroes: [], groups: [], chips: [] });
  });
});
