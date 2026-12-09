import { mdiBattery, mdiDownload, mdiFlash, mdiLightbulb, mdiSpeedometer, mdiTimerOutline, mdiUpload, mdiWaterPercent, mdiWeatherNight, mdiWeatherRainy } from '@mdi/js';
import { expect, test } from 'vitest';
import type { Capability } from '$lib/devices';
import { namedIcon } from '$lib/icons';
import { infoValueIcon } from './info-icon';

const cap = (o: Partial<Capability> = {}): Capability => ({ id: 'c', device_id: 'd', key: 'value', name: 'X', type: 'sensor', display_type: 'sensor', security_relevant: false, require_pin: false, confirms_state: false, attributes: {}, level: 'view', state: {} as never, commands: [], ...o });
const st = (reported: Record<string, unknown>) => ({ reported }) as never;

test('configured icon wins, then the capability own icon', () => {
  expect(infoValueIcon(cap({ attributes: { icon: 'mdi:lightbulb' } }), undefined, 'mdi:fan')).toBe(namedIcon('mdi:fan'));
  expect(infoValueIcon(cap({ attributes: { icon: 'mdi:lightbulb' } }), undefined)).toBe(mdiLightbulb);
  expect(infoValueIcon(cap({ attributes: { icon: 'mdi:unknown-x' }, display_type: 'humidity' }), undefined, 'nope')).toBe(mdiWaterPercent);
});
test('weather by condition and day/night', () => {
  const w = cap({ attributes: { weather_contract: 1 } });
  expect(infoValueIcon(w, st({ value: 'rain' }))).toBe(mdiWeatherRainy);
  expect(infoValueIcon(w, st({ value: 'clear', is_day: false }))).toBe(mdiWeatherNight);
});
test('bit/s family, ms, battery, power, humidity', () => {
  expect(infoValueIcon(cap({ key: 'download' }), st({ unit: 'Mbit/s' }))).toBe(mdiDownload);
  expect(infoValueIcon(cap({ name: 'Upload' }), st({ unit: 'Mbit/s' }))).toBe(mdiUpload);
  expect(infoValueIcon(cap(), st({ unit: 'Mbit/s' }))).toBe(mdiSpeedometer);
  expect(infoValueIcon(cap({ attributes: { unit: 'ms' } }), st({}))).toBe(mdiTimerOutline);
  expect(infoValueIcon(cap({ display_type: 'battery' }), st({ unit: '%' }))).toBe(mdiBattery);
  expect(infoValueIcon(cap(), st({ unit: 'W' }))).toBe(mdiFlash);
  expect(infoValueIcon(cap({ display_type: 'humidity' }), st({}))).toBe(mdiWaterPercent);
});

test('a plain sensor is a thermometer only for temperature units, else a gauge', async () => {
  const { mdiGauge, mdiThermometer } = await import('@mdi/js');
  expect(infoValueIcon(cap(), st({ unit: '°C' }))).toBe(mdiThermometer);
  expect(infoValueIcon(cap(), st({ unit: 'lx' }))).toBe(mdiGauge);
  expect(infoValueIcon(cap(), st({}))).toBe(mdiGauge);
});
