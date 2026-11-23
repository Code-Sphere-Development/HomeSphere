import { expect, test } from 'vitest';
import { parentOf } from '$lib/admin-nav';
import { legacySettingsPath, settingsIntegrations, settingsRoot, settingsTree } from './sections';

test('one page per section, in a fixed order; old fragment links lead to their page', () => {
  expect(settingsRoot().children!.map((i) => i.href)).toEqual([
    '/settings/profil',
    '/settings/navigation',
    '/settings/mitteilungen',
    '/settings/endgeraete',
    '/settings/sicherheit'
  ]);
  expect(legacySettingsPath('#s-clients')).toBe('/settings/endgeraete');
  expect(legacySettingsPath('#s-profile')).toBe('/settings/profil');
  expect(legacySettingsPath('#s-nav')).toBe('/settings/navigation');
  expect(legacySettingsPath('#s-notify')).toBe('/settings/mitteilungen');
  for (const a of ['#s-password', '#s-pin', '#s-totp']) expect(legacySettingsPath(a)).toBe('/settings/sicherheit');
  expect(legacySettingsPath('')).toBeNull();
  expect(legacySettingsPath('#endgeraete')).toBeNull(); // never an anchor of the old page
  expect(legacySettingsPath('#hasOwnProperty')).toBeNull();
});

const pg = (id: string, title: string) => ({ id, title: { de: title }, element: `x-${id}`, script: `${id}.js` }) as never;

test('non-admins find their plugin pages in the settings, by plugin name, pages in manifest order', () => {
  // GET /plugins lists only what the user may open (here pages with min: view).
  const plugins = [
    { plugin_id: 'zigbee', name: { de: 'Zigbee' }, pages: [pg('devices', 'Geräte'), pg('device', 'Gerät'), pg('map', 'Karte')], actions: [] },
    { plugin_id: 'weather', name: { de: 'Wetter' }, pages: [pg('radar', 'Radar')], actions: [] },
    { plugin_id: 'alarm', name: { de: 'alarmanlage' }, pages: [pg('panel', 'alarmanlage')], actions: [] }
  ] as never;
  const items = settingsIntegrations(plugins, 'de');
  expect(items.map((i) => [i.href, i.label])).toEqual([
    ['/p/alarm/panel', 'alarmanlage'],
    ['/p/weather/radar', 'Wetter'],
    ['/p/zigbee/devices', 'Geräte'],
    ['/p/zigbee/map', 'Karte'] // zigbee/device is a detail page
  ]);
  expect(items[1].description).toBe('Radar');
  // The pages lead back to the settings.
  const tree = settingsTree(plugins, 'de');
  expect(parentOf(tree, '/p/weather/radar')?.href).toBe('/settings');
  expect(parentOf(tree, '/p/zigbee/device')?.href).toBe('/settings');
  expect(settingsIntegrations([], 'de')).toEqual([]);
});
