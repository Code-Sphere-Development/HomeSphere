import { expect, test } from 'vitest';
import { GROUP_LIMIT, flatHits, insideDialogField, isSearchShortcut, moveActive, normalize, pageItems, search, type SearchItem } from './search';
import type { HubNode } from './admin-nav';

const item = (group: SearchItem['group'], label: string, extra: Partial<SearchItem> = {}): SearchItem => ({
  id: `${group}:${label}`,
  group,
  label,
  href: `/x/${label}`,
  ...extra
});
const labels = (g: ReturnType<typeof search>, id: string) => g.find((x) => x.id === id)?.items.map((i) => i.label) ?? [];

test('normalize: case, diacritics and whitespace do not matter', () => {
  expect(normalize('  Wohnzimmer  ÄÖÜ  Café ')).toBe('wohnzimmer aou cafe');
});

test('a query matches without case or diacritics (ä = a)', () => {
  const g = search([item('devices', 'Stehlampe'), item('rooms', 'Küche')], 'KUCHE', 'de');
  expect(labels(g, 'rooms')).toEqual(['Küche']);
  expect(g.some((x) => x.id === 'devices')).toBe(false);
});

test('several words: all of them must occur, in any order, also across name and second line', () => {
  const items = [item('devices', 'Stehlampe', { sub: 'Wohnzimmer · Zigbee' }), item('devices', 'Stehlampe Flur', { sub: 'Flur' })];
  expect(labels(search(items, 'wohnzimmer steh', 'de'), 'devices')).toEqual(['Stehlampe']);
  expect(labels(search(items, 'lampe flur', 'de'), 'devices')).toEqual(['Stehlampe Flur']);
  expect(search(items, 'lampe keller', 'de')).toEqual([]);
});

test('ranking: name start, then inside the name, then the second line; each alphabetical', () => {
  const items = [
    item('devices', 'Zeta Lampe'),
    item('devices', 'Lampe Zwei'),
    item('devices', 'Alpha Lampe'),
    item('devices', 'Lampe Eins'),
    item('devices', 'Sensor', { sub: 'Lampe im Flur' })
  ];
  expect(labels(search(items, 'lampe', 'de'), 'devices')).toEqual(['Lampe Eins', 'Lampe Zwei', 'Alpha Lampe', 'Zeta Lampe', 'Sensor']);
});

test('alphabetical order follows the language (localeCompare)', () => {
  const items = [item('rooms', 'Zimmer'), item('rooms', 'Ärmel-Raum'), item('rooms', 'Arbeit')];
  expect(labels(search(items, 'r', 'de'), 'rooms')).toEqual(['Arbeit', 'Ärmel-Raum', 'Zimmer']);
});

test('groups come in the fixed order, at most 6 each, empty groups are left out', () => {
  const items = [
    item('pages', 'Seite'),
    item('automations', 'Seite Regel'),
    item('rooms', 'Seite Raum'),
    item('devices', 'Seite Gerät'),
    item('dashboards', 'Seite Dashboard'),
    ...Array.from({ length: 10 }, (_, i) => item('devices', `Seite Gerät ${String(i).padStart(2, '0')}`))
  ];
  const g = search(items, 'seite', 'de');
  expect(g.map((x) => x.id)).toEqual(['dashboards', 'devices', 'rooms', 'automations', 'pages']);
  expect(g.find((x) => x.id === 'devices')!.items).toHaveLength(GROUP_LIMIT);
  expect(flatHits(g)).toHaveLength(1 + GROUP_LIMIT + 1 + 1 + 1);
});

test('an empty query lists the quick targets: dashboards first, then pages, in the given order', () => {
  const items = [item('pages', 'Verwaltung'), item('devices', 'Lampe'), item('dashboards', 'Licht'), item('pages', 'Einstellungen')];
  const g = search(items, '  ', 'de');
  expect(g.map((x) => x.id)).toEqual(['dashboards', 'pages']);
  expect(labels(g, 'pages')).toEqual(['Verwaltung', 'Einstellungen']);
});

test('moveActive wraps around over the whole list', () => {
  expect(moveActive(0, -1, 3)).toBe(2);
  expect(moveActive(2, 1, 3)).toBe(0);
  expect(moveActive(-1, 1, 3)).toBe(0);
  expect(moveActive(-1, -1, 3)).toBe(2);
  expect(moveActive(0, 1, 0)).toBe(-1);
});

test('pageItems: path as second line, description searchable, same address+name once', () => {
  const root: HubNode = {
    id: 'admin',
    href: '/admin',
    label: 'Verwaltung',
    description: '',
    icon: '',
    children: [
      {
        id: 'dev',
        href: '/admin/geraete',
        label: 'Geräte & Dienste',
        description: 'Geräte verwalten',
        icon: 'M0 0',
        tabs: true,
        children: [{ id: 'groups', href: '/admin/gruppen', label: 'Gruppen', description: 'Geräte bündeln', icon: 'M0 0' }, { id: 'dup', href: '/admin/geraete', label: 'Geräte & Dienste', description: '', icon: '' }]
      }
    ]
  };
  const items = pageItems(root);
  expect(items.map((i) => [i.label, i.sub])).toEqual([
    ['Verwaltung', undefined],
    ['Geräte & Dienste', 'Verwaltung'],
    ['Gruppen', 'Verwaltung › Geräte & Dienste']
  ]);
  expect(labels(search(items, 'bundeln', 'de'), 'pages')).toEqual(['Gruppen']);
});

test('shortcut: Cmd/Ctrl+K only', () => {
  const e = (o: Partial<KeyboardEvent>) => ({ key: 'k', metaKey: false, ctrlKey: false, altKey: false, shiftKey: false, ...o });
  expect(isSearchShortcut(e({ metaKey: true }))).toBe(true);
  expect(isSearchShortcut(e({ ctrlKey: true, key: 'K' }))).toBe(true);
  expect(isSearchShortcut(e({}))).toBe(false);
  expect(isSearchShortcut(e({ ctrlKey: true, shiftKey: true }))).toBe(false);
});

test('insideDialogField is false without a DOM element', () => {
  expect(insideDialogField(null)).toBe(false);
});
