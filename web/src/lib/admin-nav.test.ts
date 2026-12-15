import { expect, test } from 'vitest';
import { mdiChip, mdiPuzzle } from '@mdi/js';
import { buildAdminTree, findList, isAdminPath, isDetailPage, parentOf, type HubNode } from './admin-nav';
import { locale } from './i18n';
import type { PluginUI } from './plugins';

const page = (id: string, title: string, icon = '') => ({ id, title: { de: title }, icon, element: `x-${id}`, script_url: '' });

const zigbee: PluginUI = {
  plugin_id: 'zigbee',
  name: { de: 'Zigbee' },
  pages: [page('overview', 'Zigbee-Geräte', 'mdi:not-bundled'), page('pair', 'Gerät koppeln', 'mdi:chip'), page('device', 'Zigbee-Gerät', 'mdi:chip'), page('map', 'Netzkarte', 'mdi:chip')],
  actions: [],
  add_device_page: 'pair'
};
const hue: PluginUI = { plugin_id: 'hue', name: { de: 'Philips Hue' }, pages: [page('hue', 'Philips Hue')], actions: [] };
const matter: PluginUI = { plugin_id: 'matter', name: { de: 'Matter' }, pages: [page('matter', 'Matter')], actions: [] };
const hass: PluginUI = { plugin_id: 'hass', name: { de: 'Home Assistant' }, pages: [], actions: [{ id: 'list_automations', min: 'admin' }] };
const sim: PluginUI = { plugin_id: 'simulator', name: { de: 'Simulator' }, pages: [page('control', 'Steuerpult')], actions: [] };

locale.set('de');

test('twelve areas in a fixed order (by use); areas with one page open it, the others their list', () => {
  const root = buildAdminTree([zigbee, hue, sim, hass], 'de');
  expect(root.children!.map((c) => [c.label, c.href])).toEqual([
    ['Geräte & Dienste', '/admin/geraete-dienste/integrationen'],
    ['Räume', '/admin/areas'],
    ['Dashboards', '/admin/dashboards'],
    ['Netzwerk', '/admin/netzwerk'],
    ['Automatisierung', '/admin/automationen'],
    ['Aufgaben', '/admin/tasks'],
    ['Kalender', '/admin/calendars'],
    ['Marktplatz', '/admin/marktplatz/entdecken'],
    ['Apps', '/admin/apps'],
    ['Mitteilungen', '/admin/notifications'],
    ['Benutzer und Rechte', '/admin/benutzer'],
    ['System', '/admin/system']
  ]);
  // Geräte & Dienste: tabs, opened on Integrationen.
  const devices = root.children![0];
  expect(devices.tabs).toBe(true);
  expect(devices.children!.map((c) => [c.label, c.href])).toEqual([
    ['Integrationen', '/admin/geraete-dienste/integrationen'],
    ['Geräte', '/admin/devices'],
    ['Entitäten', '/admin/entities']
  ]);
  // Räume: tabs, too (Räume · Etagen · Bereiche), opened on Räume.
  const rooms = root.children![1];
  expect(rooms.tabs).toBe(true);
  expect(rooms.description).toBe('Räume, Etagen und Bereiche');
  expect(rooms.children!.map((c) => [c.label, c.href])).toEqual([
    ['Räume', '/admin/areas'],
    ['Etagen', '/admin/areas/floors'],
    ['Bereiche', '/admin/areas/zones']
  ]);
  expect(findList(root, '/admin/system')!.children!.map((c) => c.href)).toEqual([
    '/admin/settings', '/admin/health', '/admin/backup', '/admin/update', '/admin/audit', '/admin/logs', '/admin/mqtt', '/admin/ha-import', '/admin/info'
  ]);
  // Without plugin pages the Integrationen tab stays (empty).
  expect(findList(buildAdminTree([], 'de'), '/admin/geraete-dienste/integrationen')!.children).toEqual([]);
});

test('system update: a badge on the page and its area, only while an update is available', () => {
  const entry = (r: ReturnType<typeof buildAdminTree>) => findList(r, '/admin/system')!.children!.find((c) => c.href === '/admin/update')!;
  expect(entry(buildAdminTree([], 'de')).badge).toBeUndefined();
  const root = buildAdminTree([], 'de', { system_update: 1 });
  expect(entry(root).badge).toBe('1 Update');
  expect(findList(root, '/admin/system')!.badge).toBe('1 Update');
  expect(entry(buildAdminTree([], 'de', { system_update: 0 })).badge).toBeUndefined();
});

test('integrations: a plugin with one page opens it, one with several its list; detail pages not listed', () => {
  const multi: PluginUI = { plugin_id: 'multi', name: { de: 'Multi' }, pages: [page('a', 'A'), page('b', 'B')], actions: [] };
  const root = buildAdminTree([zigbee, hue, sim, matter, multi], 'de');
  const integ = findList(root, '/admin/geraete-dienste/integrationen')!;
  // The network plugins are listed first, as links to their place under Netzwerk.
  expect(integ.children!.map((c) => [c.label, c.href])).toEqual([
    ['Matter', '/p/matter/matter'],
    ['Zigbee', '/admin/netzwerk/zigbee'],
    ['Philips Hue', '/p/hue/hue'],
    ['Simulator', '/p/simulator/control'],
    ['Multi', '/admin/geraete-dienste/integrationen/multi']
  ]);
  expect(findList(root, '/admin/geraete-dienste/integrationen/multi')!.children!.map((c) => c.href)).toEqual(['/p/multi/a', '/p/multi/b']);
  expect(parentOf(root, '/p/multi/a')!.href).toBe('/admin/geraete-dienste/integrationen/multi');
  expect(parentOf(root, '/admin/geraete-dienste/integrationen/multi')!.href).toBe('/admin/geraete-dienste/integrationen');
  const z = findList(root, '/admin/netzwerk/zigbee')!;
  // pair opens inside the "Gerät hinzufügen" dialog and is not listed.
  expect(z.children!.map((c) => c.href)).toEqual(['/p/zigbee/overview', '/p/zigbee/map']);
  expect(z.children![0].icon).toBe(mdiPuzzle); // unknown icon: the plugin symbol
  expect(z.children![1].icon).toBe(mdiChip);
  // The Integrationen entries of network plugins are aliases: back links still lead to Netzwerk.
  expect(integ.children!.filter((c) => c.alias).map((c) => c.id)).toEqual(['matter', 'zigbee']);
  expect(integ.children!.find((c) => c.id === 'zigbee')!.children).toBeUndefined();
  expect(parentOf(root, '/p/zigbee/overview')!.href).toBe('/admin/netzwerk/zigbee');
  expect(parentOf(root, '/p/matter/matter')!.href).toBe('/admin/netzwerk');
});

test('integrations: a plugin without pages (settings and actions only) links to its settings', () => {
  const tuya: PluginUI = { plugin_id: 'tuya', name: { de: 'Tuya' }, pages: [], actions: [{ id: 'status', min: 'admin' }] };
  const root = buildAdminTree([hue, tuya], 'de');
  const integ = findList(root, '/admin/geraete-dienste/integrationen')!;
  expect(integ.children!.map((c) => [c.label, c.href])).toEqual([
    ['Philips Hue', '/p/hue/hue'],
    ['Tuya', '/admin/plugins/tuya']
  ]);
  // The settings page keeps its own back link (the plugin list), not Integrationen.
  expect(parentOf(root, '/admin/plugins/tuya')!.href).toBe('/admin/marktplatz/installiert');
});

test('network: the plugins in the order of NETWORK_PLUGINS (Matter, Zigbee; not WLAN/Bluetooth without a plugin), then the radio hardware', () => {
  const root = buildAdminTree([zigbee, hue, sim, matter], 'de'); // loaded Zigbee first
  expect(findList(root, '/admin/netzwerk')!.children!.map((c) => [c.label, c.href])).toEqual([
    ['Matter', '/p/matter/matter'],
    ['Zigbee', '/admin/netzwerk/zigbee'],
    ['Hardware', '/admin/hardware']
  ]);
  // Without network plugins the hardware stays in its own list.
  expect(findList(buildAdminTree([hue], 'de'), '/admin/netzwerk')!.children!.map((c) => c.href)).toEqual(['/admin/hardware']);
});

test('the Marktplatz is one entry with three tabs and counts its updates; old addresses are no entries', () => {
  const plain = buildAdminTree([], 'de');
  const market = findList(plain, '/admin/marktplatz/installiert') ?? plain.children!.find((c) => c.id === 'marketplace')!;
  expect(market.tabs).toBe(true);
  expect(market.children!.map((c) => [c.label, c.href])).toEqual([
    ['Entdecken', '/admin/marktplatz/entdecken'],
    ['Installiert', '/admin/marktplatz/installiert'],
    ['Quellen', '/admin/marktplatz/quellen']
  ]);
  // One entry for plugins, widget packages and the marketplace: the old pages are not listed any more.
  const all = (n: HubNode): string[] => [n.href, ...(n.children ?? []).flatMap(all)];
  for (const old of ['/admin/market', '/admin/plugins', '/admin/widgets']) expect(all(plain)).not.toContain(old);
  expect(plain.children!.filter((c) => c.label === 'Marktplatz')).toHaveLength(1);
  expect(market.badge).toBeUndefined();
  const counted = buildAdminTree([], 'de', { market_updates: 3 }).children!.find((c) => c.id === 'marketplace')!;
  expect(counted.badge).toBe('3 Updates');
  expect(counted.children![0].badge).toBeUndefined();
  expect(counted.children![1].badge).toBe('3 Updates');
  expect(buildAdminTree([], 'de', { market_updates: 1 }).children!.find((c) => c.id === 'marketplace')!.badge).toBe('1 Update');
  // The tabs lead back to the Verwaltung; package pages to Entdecken, the plugin settings to Installiert.
  const root = buildAdminTree([], 'de', { market_updates: 3 });
  expect(parentOf(root, '/admin/marktplatz/installiert')!.href).toBe('/admin');
  expect(parentOf(root, '/admin/marktplatz/entdecken/src/widget/clock')!.href).toBe('/admin/marktplatz/entdecken');
  expect(parentOf(root, '/admin/plugins/tuya')!.href).toBe('/admin/marktplatz/installiert');
  // Apps stay a page of their own.
  expect(root.children!.find((c) => c.id === 'extensions')!.href).toBe('/admin/apps');
});

test('back link target: the list a page or list belongs to, from the same tree', () => {
  const root = buildAdminTree([zigbee, hue, sim, matter], 'de');
  const parent = (p: string) => parentOf(root, p)?.href ?? null;
  expect(parent('/admin/users')).toBe('/admin/benutzer');
  expect(parent('/admin/benutzer')).toBe('/admin');
  // The tabs lead back to the Verwaltung; merging to the Geräte tab; the
  // device list with controls (/devices) is outside the Verwaltung.
  expect(parent('/admin/devices')).toBe('/admin');
  expect(parent('/admin/groups')).toBe(parent('/admin/helpers'));
  expect(parent('/admin/geraete-dienste/integrationen')).toBe('/admin');
  expect(parent('/admin/merge')).toBe('/admin/devices');
  expect(parentOf(root, '/devices')).toBeNull();
  // Räume · Etagen · Bereiche are tabs: they lead back to the Verwaltung.
  expect(parent('/admin/areas/floors')).toBe('/admin');
  expect(parent('/admin/areas/zones')).toBe('/admin');
  expect(parent('/admin/areas')).toBe('/admin');
  expect(parent('/p/simulator/control')).toBe('/admin/geraete-dienste/integrationen');
  expect(parent('/p/zigbee/pair')).toBe('/admin/netzwerk/zigbee');
  expect(parent('/p/zigbee/device')).toBe('/admin/netzwerk/zigbee'); // detail page: its plugin's list
  expect(parent('/admin/netzwerk/zigbee')).toBe('/admin/netzwerk');
  expect(parent('/p/matter/matter')).toBe('/admin/netzwerk');
  expect(parent('/admin/hardware')).toBe('/admin/netzwerk');
  // A route below a page leads back to that page, the page itself to its list.
  expect(parent('/admin/automations/42')).toBe('/admin/automations');
  expect(parentOf(root, '/admin/automations/42')!.label).toBe('Automationen'); // the page, not its area
  expect(parent('/admin/automations')).toBe('/admin/automationen');
  expect(parent('/admin/devices/dev-1')).toBe('/admin/devices');
  expect(parent('/admin/plugins/zigbee')).toBe('/admin/marktplatz/installiert');
  expect(parent('/admin/users/u1/effective')).toBe('/admin/users');
  // The page of a role leads back to the roles.
  expect(parent('/admin/roles/r1')).toBe('/admin/roles');
  expect(parentOf(root, '/admin/roles/r1')!.label).toBe('Rollen');
  expect(parent('/admin')).toBeNull();
  expect(isAdminPath('/admin')).toBe(true);
  expect(isAdminPath('/administrator')).toBe(false);
  expect(isAdminPath('/settings')).toBe(false);
});

test('a page opened from "Gerät hinzufügen" (?from=add) leads back to the Integrationen tab', () => {
  const root = buildAdminTree([zigbee, hue, sim, matter, hass], 'de');
  const tab = parentOf(root, '/p/zigbee/pair', 'add')!;
  expect([tab.href, tab.label]).toEqual(['/admin/geraete-dienste/integrationen', 'Integrationen']);
  expect(parentOf(root, '/p/matter/matter', 'add')!.href).toBe('/admin/geraete-dienste/integrationen');
  expect(parentOf(root, '/admin/ha-import', 'add')!.href).toBe('/admin/geraete-dienste/integrationen');
  // Without it (or with another origin) the tree decides; the tab itself still leads to the Verwaltung.
  expect(parentOf(root, '/p/zigbee/pair', null)!.href).toBe('/admin/netzwerk/zigbee');
  expect(parentOf(root, '/p/zigbee/pair', 'other')!.href).toBe('/admin/netzwerk/zigbee');
  expect(parentOf(root, '/admin/ha-import')!.href).toBe('/admin/system');
  expect(parentOf(root, '/admin/geraete-dienste/integrationen', 'add')!.href).toBe('/admin');
});

test('every area has its own tile colour; its pages and plugins inherit it', () => {
  locale.set('de');
  const root = buildAdminTree([zigbee, hue], 'de');
  const tones = root.children!.map((c) => c.tone);
  expect(tones.every(Boolean)).toBe(true);
  expect(new Set(tones).size).toBe(tones.length);
  const network = root.children!.find((c) => c.id === 'network')!;
  expect(network.children!.every((c) => c.tone === network.tone)).toBe(true);
  const users = root.children!.find((c) => c.id === 'users')!;
  expect(users.children!.map((c) => c.tone)).toEqual(users.children!.map(() => '--color-tile-indigo'));
});

test('Aufgaben: one page after Automationen in yellow; a list leads back to it, it to the Verwaltung', () => {
  locale.set('de');
  const root = buildAdminTree([], 'de');
  const tasks = root.children!.find((c) => c.id === 'tasks')!;
  expect(tasks).toMatchObject({ href: '/admin/tasks', label: 'Aufgaben', tone: '--color-tile-yellow' });
  expect(tasks.children).toBeUndefined();
  expect(parentOf(root, '/admin/tasks')!.href).toBe('/admin');
  const back = parentOf(root, '/admin/tasks/01HLIST')!;
  expect([back.href, back.label]).toEqual(['/admin/tasks', 'Aufgaben']);
});

test('Kalender: a page of its own; its sources and calendars lead back to it', () => {
  const root = buildAdminTree([], 'de');
  expect(findList(root, '/admin/calendars')).toBeNull();
  expect(parentOf(root, '/admin/calendars')!.href).toBe('/admin');
  expect(parentOf(root, '/admin/calendars/sources/s1')!.href).toBe('/admin/calendars');
  expect(parentOf(root, '/admin/calendars/c1')!.href).toBe('/admin/calendars');
});

test("a plugin's add-device page is not listed next to other pages, but is when it is the only one", () => {
  const two: PluginUI = { plugin_id: 'hue', name: { de: 'Hue' }, pages: [page('hue', 'Hue'), page('pair', 'Koppeln')], actions: [], add_device_page: 'pair' };
  expect(isDetailPage(two, 'pair')).toBe(true);
  expect(isDetailPage(two, 'hue')).toBe(false);
  const one: PluginUI = { ...two, pages: [page('pair', 'Koppeln')] };
  expect(isDetailPage(one, 'pair')).toBe(false);
});

test('HA-Import is listed under System only with the Home Assistant plugin', () => {
  const hrefs = (r: ReturnType<typeof buildAdminTree>) => findList(r, '/admin/system')!.children!.map((c) => c.href);
  expect(hrefs(buildAdminTree([hass], 'de'))).toContain('/admin/ha-import');
  expect(hrefs(buildAdminTree([zigbee, hue], 'de'))).not.toContain('/admin/ha-import');
  expect(hrefs(buildAdminTree([], 'de'))).toEqual(['/admin/settings', '/admin/health', '/admin/backup', '/admin/update', '/admin/audit', '/admin/logs', '/admin/mqtt', '/admin/info']);
});

/** Every page of the tree: the node and the list it stands in (tabs and aliases do not count). */
function pagesWithList(n: HubNode, out: { page: HubNode; list: HubNode }[] = []) {
  if (n.alias) return out;
  for (const c of n.children ?? []) {
    if (!c.alias && !n.tabs) out.push({ page: c, list: n });
    pagesWithList(c, out);
  }
  return out;
}

test('the back link names the parent level, never the page itself (every list, de and en)', () => {
  const dup: PluginUI = { plugin_id: 'dup', name: { de: 'Doppelt', en: 'Dup' }, pages: [page('a', 'A'), page('b', 'B')], actions: [] };
  for (const lang of ['de', 'en'] as const) {
    locale.set(lang);
    const root = buildAdminTree([zigbee, hue, sim, matter, hass, dup], lang);
    const pairs = pagesWithList(root);
    expect(pairs.length).toBeGreaterThan(20);
    for (const { page: pg, list } of pairs) {
      // the page's own address leads back to its list, and the list is not called like the page
      expect(parentOf(root, pg.href)?.href, pg.href).toBe(list.href);
      expect(list.label, `${pg.href} under ${list.href}`).not.toBe(pg.label);
    }
  }
  locale.set('de');
});
