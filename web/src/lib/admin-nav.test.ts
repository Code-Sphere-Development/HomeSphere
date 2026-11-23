import { expect, test } from 'vitest';
import { mdiChip, mdiPuzzle } from '@mdi/js';
import { buildAdminNav, currentHubItem, integrationItems, isAdminPath } from './admin-nav';
import type { PluginUI } from './plugins';

const page = (id: string, title: string, icon = '') => ({ id, title: { de: title }, icon, element: `x-${id}`, script_url: '' });

const zigbee: PluginUI = {
  plugin_id: 'zigbee',
  name: { de: 'Zigbee' },
  pages: [page('overview', 'Zigbee-Geräte', 'mdi:not-bundled'), page('pair', 'Gerät koppeln', 'mdi:chip'), page('device', 'Zigbee-Gerät', 'mdi:chip')],
  actions: []
};
const hue: PluginUI = { plugin_id: 'hue', name: { de: 'Philips Hue' }, pages: [page('hue', 'Philips Hue')], actions: [] };
const sim: PluginUI = { plugin_id: 'simulator', name: { de: 'Simulator' }, pages: [page('control', 'Steuerpult')], actions: [] };

test('integrations: plugin pages without detail pages, unknown icons become the plugin symbol', () => {
  const items = integrationItems([zigbee, hue, sim], 'de');
  expect(items.map((i) => [i.href, i.label, i.parent])).toEqual([
    ['/p/zigbee/overview', 'Zigbee-Geräte', 'Zigbee'],
    ['/p/zigbee/pair', 'Gerät koppeln', 'Zigbee'],
    ['/p/hue/hue', 'Philips Hue', undefined], // one page named like its plugin: no heading
    ['/p/simulator/control', 'Steuerpult', 'Simulator']
  ]);
  expect(items[0].icon).toBe(mdiPuzzle);
  expect(items[1].icon).toBe(mdiChip);
});

test('hub groups in fixed order, the device list under "Geräte & Räume", integrations last', () => {
  const groups = buildAdminNav([sim], 'de');
  expect(groups.map((g) => g.id)).toEqual(['people', 'home', 'automation', 'extensions', 'system', 'integrations']);
  expect(groups[1].items[0].href).toBe('/devices');
  expect(buildAdminNav([], 'de').map((g) => g.id)).not.toContain('integrations');
});

test('current entry: exact or below; a detail page belongs to its plugin; the hub itself has none', () => {
  const groups = buildAdminNav([zigbee], 'de');
  expect(currentHubItem(groups, '/admin/users')?.href).toBe('/admin/users');
  expect(currentHubItem(groups, '/devices')?.href).toBe('/devices');
  expect(currentHubItem(groups, '/p/zigbee/device')?.href).toBe('/p/zigbee/overview');
  expect(currentHubItem(groups, '/admin')).toBeNull();
  expect(isAdminPath('/admin')).toBe(true);
  expect(isAdminPath('/administrator')).toBe(false);
  expect(isAdminPath('/settings')).toBe(false);
});
