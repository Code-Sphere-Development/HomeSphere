import { expect, test } from 'vitest';
import { affectedDevices, compareProblems, groupProblems, type HealthProblem } from './health';

const stale = (cap: string, since: string, over: Partial<HealthProblem> = {}): HealthProblem => ({
  kind: 'stale', severity: 'warning', capability_id: cap, device_id: 'd1', plugin_id: 'systemmonitor', since, ...over
});

test('problems of one device and kind become one row with a count', () => {
  const g = groupProblems([stale('c1', '2026-12-09T18:46:00Z'), stale('c2', '2026-12-09T18:40:00Z'), stale('c3', '2026-12-09T19:00:00Z')]);
  expect(g).toHaveLength(1);
  expect(g[0].count).toBe(3);
  expect(g[0].since).toBe('2026-12-09T18:40:00Z');
});

test('different device or plugin stay apart; order is kept; members are kept', () => {
  const g = groupProblems([
    stale('c1', '2026-12-09T18:00:00Z'),
    stale('c2', '2026-12-09T18:01:00Z', { device_id: 'd2' }),
    stale('c3', '2026-12-09T18:02:00Z', { plugin_id: 'other' }),
    stale('c4', '2026-12-09T18:03:00Z')
  ]);
  expect(g.map((p) => [p.device_id, p.plugin_id, p.count])).toEqual([['d1', 'systemmonitor', 2], ['d2', 'systemmonitor', 1], ['d1', 'other', 1]]);
  expect(g[0].members.map((m) => m.capability_id)).toEqual(['c1', 'c4']);
});

test('only stale warnings are grouped: problems, unavailable, faults, batteries stay single', () => {
  const same = (over: Partial<HealthProblem>) => stale('c', '2026-12-09T18:00:00Z', over);
  for (const over of [{ kind: 'unavailable', severity: 'problem' }, { kind: 'device_fault', severity: 'problem' }, { kind: 'battery_low' }, { kind: 'stale', severity: 'problem' }]) {
    expect(groupProblems([same(over), same(over)])).toHaveLength(2);
  }
});

test('affectedDevices counts distinct devices', () => {
  expect(affectedDevices([{ device_id: 'a' }, { device_id: 'a' }, { device_id: 'b' }, {}])).toBe(2);
});

test('platform problems without a capability are never combined', () => {
  const p: HealthProblem = { kind: 'disk_low', severity: 'problem', since: '2026-12-09T18:00:00Z' };
  expect(groupProblems([p, { ...p }])).toHaveLength(2);
});

test('display order: an unknown severity first, then problems, then warnings; the oldest first', () => {
  const p = (severity: string, since: string, kind = 'k') => ({ kind, severity, since });
  const list = [p('warning', '2026-01-01T00:00:00Z'), p('problem', '2026-01-02T00:00:00Z'), p('critical', '2026-01-03T00:00:00Z'), p('problem', '2026-01-01T00:00:00Z'), p('toString', '2026-01-04T00:00:00Z')];
  expect(list.sort(compareProblems).map((x) => `${x.severity}@${x.since.slice(8, 10)}`)).toEqual(['critical@03', 'toString@04', 'problem@01', 'problem@02', 'warning@01']);
});
