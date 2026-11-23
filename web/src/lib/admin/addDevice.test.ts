import { expect, test } from 'vitest';
import { groupAddDeviceOptions, type AddDeviceOption } from './addDevice';

const opt = (id: string, title: string, status: AddDeviceOption['status'] = 'ready', plugin_id = id): AddDeviceOption => ({
  id,
  plugin_id,
  title: { de: title, en: `${title} (en)` },
  description: { de: `Beschreibung ${id}`, en: `Description ${id}` },
  icon: '',
  href: `/p/${id}/x?from=add`,
  status,
  plugin_status: status === 'disabled' ? 'disabled' : 'ready',
  reason: ''
});

const all = [
  opt('zigbee', 'Zigbee-Gerät koppeln'),
  opt('simulator', 'simulator-Gerät'),
  opt('core:ha-import', 'Aus Home Assistant übernehmen', 'ready', 'hass'),
  opt('hue', 'Philips Hue Bridge verbinden', 'disabled'),
  opt('matter', 'Matter-Gerät hinzufügen', 'not_ready'),
  opt('bluetooth', 'Bluetooth-Gerät', 'disabled')
];
const shape = (q: string, lang = 'de') => groupAddDeviceOptions(all, q, lang).map((g) => [g.group, g.options.map((o) => o.id)]);

test('network plugins first, then the other integrations, the disabled ones last; each group by title', () => {
  expect(shape('')).toEqual([
    ['network', ['matter', 'zigbee']],
    ['integrations', ['core:ha-import', 'simulator']],
    // a disabled network plugin stands among the inactive ones
    ['inactive', ['bluetooth', 'hue']]
  ]);
});

test('search over title, description and plugin id in the language; empty groups are left out', () => {
  expect(shape('  GERÄT ')).toEqual([
    ['network', ['matter', 'zigbee']],
    ['integrations', ['simulator']],
    ['inactive', ['bluetooth']]
  ]);
  expect(shape('beschreibung hue')).toEqual([['inactive', ['hue']]]);
  expect(shape('hass')).toEqual([['integrations', ['core:ha-import']]]);
  expect(shape('(en)', 'en').flatMap(([, ids]) => ids)).toHaveLength(all.length);
  expect(shape('nichts')).toEqual([]);
});
