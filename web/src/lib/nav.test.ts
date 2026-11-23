import { expect, test, vi } from 'vitest';
import { mdiLightbulbGroup, mdiThermostat } from '@mdi/js';
import { buildNav, entryActive, flatEntries, loadNavigation, moveItem, resetNavigation, saveNavigation, splitBottomBar, startPath, type Navigation } from './nav';

const item = (id: string, over: Partial<Navigation['items'][0]> = {}) => ({
  dashboard_id: id,
  slug: id,
  title: id.toUpperCase(),
  icon: 'mdi:thermostat',
  nav_icon: '',
  visible: true,
  position: 0,
  ...over
});

test('navigation: visible dashboards with nav icon, then Verwaltung (admins only) and Einstellungen', () => {
  const nav: Navigation = {
    items: [item('a', { nav_icon: 'mdi:lightbulb-group' }), item('b', { visible: false }), item('c')],
    start_dashboard_id: null
  };
  const m = buildNav(nav, false);
  expect(m.main.map((e) => e.href)).toEqual(['/d/a', '/d/c']);
  expect(m.main[0].icon).toBe(mdiLightbulbGroup); // nav_icon wins
  expect(m.main[1].icon).toBe(mdiThermostat); // else the dashboard icon
  expect(m.tail.map((e) => e.href)).toEqual(['/settings']);
  expect(buildNav(nav, true).tail.map((e) => e.href)).toEqual(['/admin', '/settings']);
  expect(flatEntries(buildNav(nav, true)).map((e) => e.href)).toEqual(['/d/a', '/d/c', '/admin', '/settings']);
});

test('"Verwaltung" is current on its whole hub: admin pages and plugin pages, not the device list', () => {
  const admin = buildNav(null, true).tail[0];
  for (const p of ['/admin', '/admin/users', '/p/zigbee/overview']) expect(entryActive(admin, p), p).toBe(true);
  expect(entryActive(admin, '/devices')).toBe(false);
  expect(entryActive(admin, '/settings')).toBe(false);
  const settings = buildNav(null, true).tail[1];
  expect(entryActive(settings, '/settings')).toBe(true);
  expect(entryActive(settings, '/admin/settings')).toBe(false);
});

test('bottom bar shows at most 5 entries, the rest under "Mehr"', () => {
  const nav: Navigation = { items: ['a', 'b', 'c', 'd', 'e', 'f'].map((id) => item(id)), start_dashboard_id: null };
  const all = flatEntries(buildNav(nav, false));
  expect(all.length).toBe(7);
  const { bar, more } = splitBottomBar(all);
  expect(bar.length).toBe(5);
  expect(more.map((e) => e.href)).toEqual(['/d/f', '/settings']);
  expect(splitBottomBar(all.slice(0, 5)).more).toEqual([]);
});

test('start: start dashboard, else first visible, else the device list', () => {
  const items = [item('a', { visible: false }), item('b'), item('c')];
  expect(startPath({ items, start_dashboard_id: 'c' })).toBe('/d/c');
  expect(startPath({ items, start_dashboard_id: null })).toBe('/d/b');
  expect(startPath({ items, start_dashboard_id: 'gone' })).toBe('/d/b');
  expect(startPath({ items: [], start_dashboard_id: null })).toBe('/devices');
  expect(startPath(null)).toBe('/devices');
});

test('moveItem reorders without touching the input', () => {
  const l = ['a', 'b', 'c'];
  expect(moveItem(l, 0, 2)).toEqual(['b', 'c', 'a']);
  expect(moveItem(l, 2, 0)).toEqual(['c', 'a', 'b']);
  expect(moveItem(l, 0, 3)).toBe(l); // out of range: unchanged
  expect(l).toEqual(['a', 'b', 'c']);
});

test('saveNavigation sends client_id explicitly and positions in list order', async () => {
  const calls: [string, string, unknown][] = [];
  const fetchMock = vi.fn(async (url: string, init: RequestInit) => {
    calls.push([init.method!, url, init.body ? JSON.parse(init.body as string) : null]);
    return new Response(JSON.stringify({ items: [], start_dashboard_id: null }), { status: 200 });
  });
  vi.stubGlobal('fetch', fetchMock);
  await saveNavigation(null, [{ dashboard_id: 'b', visible: true }, { dashboard_id: 'a', visible: false }], 'b');
  expect(calls).toEqual([
    ['PUT', '/api/v1/me/navigation', { client_id: null, items: [
      { dashboard_id: 'b', visible: true, position: 0 },
      { dashboard_id: 'a', visible: false, position: 1 }
    ] }],
    ['PUT', '/api/v1/me/start', { client_id: null, dashboard_id: 'b' }]
  ]);
  calls.length = 0;
  await resetNavigation('cl1');
  expect(calls).toEqual([
    ['PUT', '/api/v1/me/navigation', { client_id: 'cl1', items: [] }],
    ['PUT', '/api/v1/me/start', { client_id: 'cl1', dashboard_id: null }]
  ]);
  calls.length = 0;
  await loadNavigation('cl1');
  expect(fetchMock.mock.calls.at(-1)?.[0]).toBe('/api/v1/me/navigation?client_id=cl1');
  await loadNavigation('');
  expect(fetchMock.mock.calls.at(-1)?.[0]).toBe('/api/v1/me/navigation?client_id=');
  vi.unstubAllGlobals();
});

test('apps: section only with apps, API order kept, status carried, last in the phone list', () => {
  const nav: Navigation = { items: [item('a')], start_dashboard_id: null };
  expect(buildNav(nav, false).apps).toEqual([]);
  const apps = [
    { id: '2', slug: 'z-app', name: 'Zed', icon: 'mdi:home', open_mode: 'frame' as const, status: 'up' as const },
    { id: '1', slug: 'a app', name: 'Alpha', icon: '', open_mode: 'tab' as const, status: 'down' as const }
  ];
  const m = buildNav(nav, false, apps);
  expect(m.apps.map((e) => [e.href, e.label, e.status])).toEqual([
    ['/apps/z-app', 'Zed', 'up'],
    ['/apps/a%20app', 'Alpha', 'down']
  ]);
  const flat = flatEntries(m).map((e) => e.href);
  expect(flat.slice(-2)).toEqual(['/apps/z-app', '/apps/a%20app']);
  expect(flat.indexOf('/settings')).toBeLessThan(flat.indexOf('/apps/z-app'));
});
