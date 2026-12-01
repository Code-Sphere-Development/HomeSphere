import { beforeEach, expect, test } from 'vitest';
import { areaRanker, areaWithFloor, groupByFloor, hasFloors, sortAreas, type Floor } from './floors';
import { setLocale } from './i18n';

beforeEach(() => setLocale('de'));

const floors: Floor[] = [
  { id: 'og', name: 'Obergeschoss', level: 1, icon: '' },
  { id: 'kg', name: 'Keller', level: -1, icon: '' },
  { id: 'eg', name: 'Erdgeschoss', level: 0, icon: '' },
  { id: 'dg', name: 'Dach', level: 2, icon: '' }
];
const area = (id: string, name: string, floor_id: string | null = null) => ({ id, name, floor_id });
const areas = [area('z10', 'zimmer 10', 'og'), area('z2', 'Zimmer 2', 'og'), area('bad', 'Bad', 'og'), area('w', 'Werkstatt', 'kg'), area('k', 'Küche', 'eg'), area('g', 'Garten'), area('a', 'Abstellraum'), area('x', 'Lost', 'gone')];

test('groups by floor level, rooms by natural name, rooms without (known) floor last', () => {
  const groups = groupByFloor(areas, floors);
  expect(groups.map((g) => g.floor?.name ?? null)).toEqual(['Keller', 'Erdgeschoss', 'Obergeschoss', null]);
  expect(groups[2].areas.map((a) => a.name)).toEqual(['Bad', 'Zimmer 2', 'zimmer 10']);
  expect(groups[3].areas.map((a) => a.name)).toEqual(['Abstellraum', 'Garten', 'Lost']);
  expect(groupByFloor(areas, floors, true).map((g) => g.floor?.id ?? null)).toEqual(['kg', 'eg', 'og', 'dg', null]);
});

test('ranks and labels', () => {
  expect(sortAreas(areas, floors).map((a) => a.id)).toEqual(['w', 'k', 'bad', 'z2', 'z10', 'a', 'g', 'x']);
  const rank = areaRanker(areas, floors);
  expect(rank('k')).toBeLessThan(rank('bad'));
  expect(rank(null)).toBe(Infinity);
  expect(areaWithFloor(areas[4], floors)).toBe('Küche (Erdgeschoss)');
  expect(areaWithFloor(areas[5], floors)).toBe('Garten');
});

test('hasFloors is the single signal for hiding floor UI', () => {
  expect(hasFloors([])).toBe(false);
  expect(hasFloors(undefined)).toBe(false);
  expect(hasFloors(floors)).toBe(true);
});
