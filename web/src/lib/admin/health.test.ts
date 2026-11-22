import { expect, test } from 'vitest';
import { PLATFORM_HEALTH_KINDS, healthKindChoices } from '$lib/automations';
import de from '$lib/i18n/de.json';
import en from '$lib/i18n/en.json';
import { problemDetail, problemKey, problemSubject, reasonText, type Problem } from './health';

const tr = (key: string, params?: Record<string, string | number>) =>
  params ? `${key}:${JSON.stringify(params)}` : key;

const base: Problem = { kind: 'unavailable', severity: 'problem', since: '2026-11-21T10:00:00Z' };

test('known reasons are translated, free text stays as it is', () => {
  expect(reasonText('no_response', tr)).toBe('health.reasons.no_response');
  expect(reasonText('battery_empty', tr)).toBe('health.reasons.battery_empty');
  expect(reasonText('Zigbee-Stick ausgesteckt', tr)).toBe('Zigbee-Stick ausgesteckt');
});

test('unavailable problem shows its reason', () => {
  expect(problemDetail({ ...base, detail: { reason: 'left_network' } }, tr)).toBe('health.reasons.left_network');
  expect(problemDetail(base, tr)).toBe('');
});

test('mass outage names plugin and counts', () => {
  const p: Problem = { ...base, kind: 'mass_outage', plugin_id: 'zigbee', detail: { unavailable: 10, total: 12 } };
  expect(problemDetail(p, tr)).toBe('health.mass_outage:{"plugin":"zigbee","unavailable":10,"total":12}');
});

test('mass outage uses the plugin name when known', () => {
  const p: Problem = { ...base, kind: 'mass_outage', plugin_id: 'zigbee', detail: { unavailable: 10, total: 12 } };
  const name = (id: string) => (id === 'zigbee' ? 'Zigbee' : id);
  expect(problemDetail(p, tr, name)).toBe('health.mass_outage:{"plugin":"Zigbee","unavailable":10,"total":12}');
  expect(problemSubject(p, () => '', name)).toBe('Zigbee');
});

test('problem key is stable while the counts change', () => {
  const a: Problem = { ...base, kind: 'mass_outage', plugin_id: 'zigbee', detail: { unavailable: 10, total: 12 } };
  const b: Problem = { ...a, detail: { unavailable: 11, total: 12 } };
  expect(problemKey(a)).toBe(problemKey(b));
  expect(problemKey(a)).not.toBe(problemKey({ ...a, plugin_id: 'hue' }));
});

test.each(['app_unreachable', 'supervisor_unreachable'])('health kind %s has texts in both languages and is an automation kind', (kind) => {
  expect((de.health.kinds as Record<string, string>)[kind]).toBeTruthy();
  expect((en.health.kinds as Record<string, string>)[kind]).toBeTruthy();
  expect(PLATFORM_HEALTH_KINDS).toContain(kind);
  expect(healthKindChoices(true)).toContain(kind);
  expect(healthKindChoices(false)).not.toContain(kind);
});
