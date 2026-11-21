import { expect, test } from 'vitest';
import { problemDetail, reasonText, type Problem } from './health';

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
