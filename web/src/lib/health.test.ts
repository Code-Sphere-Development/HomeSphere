import { expect, test } from 'vitest';
import { groupProblems, type HealthProblem } from './health';

const stale = (cap: string, since: string, over: Partial<HealthProblem> = {}): HealthProblem => ({
  kind: 'stale', severity: 'warning', capability_id: cap, device_id: 'd1', plugin_id: 'systemmonitor', since, ...over
});

test('problems of one device and kind become one row with a count', () => {
  const g = groupProblems([stale('c1', '2026-12-09T18:46:00Z'), stale('c2', '2026-12-09T18:40:00Z'), stale('c3', '2026-12-09T19:00:00Z')]);
  expect(g).toHaveLength(1);
  expect(g[0].count).toBe(3);
  expect(g[0].since).toBe('2026-12-09T18:40:00Z');
});

test('different device, kind or severity stay apart; order is kept', () => {
  const g = groupProblems([
    stale('c1', '2026-12-09T18:00:00Z'),
    stale('c2', '2026-12-09T18:01:00Z', { device_id: 'd2' }),
    stale('c3', '2026-12-09T18:02:00Z', { kind: 'signal_weak' }),
    stale('c4', '2026-12-09T18:03:00Z')
  ]);
  expect(g.map((p) => [p.device_id, p.kind, p.count])).toEqual([['d1', 'stale', 2], ['d2', 'stale', 1], ['d1', 'signal_weak', 1]]);
});

test('platform problems without a capability are never combined', () => {
  const p: HealthProblem = { kind: 'disk_low', severity: 'problem', since: '2026-12-09T18:00:00Z' };
  expect(groupProblems([p, { ...p }])).toHaveLength(2);
});
