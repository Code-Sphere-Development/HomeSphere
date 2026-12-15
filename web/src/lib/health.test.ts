import { expect, test } from 'vitest';
import { affectedDevices, compareProblems, groupProblems, problemRows, type HealthProblem } from './health';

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

test('every kind of device problem is grouped per device: two unreachable values are one row', () => {
  const same = (cap: string, over: Partial<HealthProblem>) => stale(cap, '2026-12-09T18:00:00Z', over);
  for (const over of [{ kind: 'unavailable', severity: 'problem' }, { kind: 'device_fault', severity: 'problem' }, { kind: 'battery_low' }, { kind: 'stale', severity: 'problem' }]) {
    const g = groupProblems([same('c1', over), same('c2', over)]);
    expect(g, over.kind).toHaveLength(1);
    expect(g[0].count).toBe(2);
  }
});

test('the earliest "since" of the group counts; the members keep their own times', () => {
  const un = (cap: string, since: string) => stale(cap, since, { kind: 'unavailable', severity: 'problem', plugin_id: 'tuya', device_id: 'wasser' });
  const g = groupProblems([un('c1', '2026-12-09T18:46:00Z'), un('c2', '2026-12-09T18:40:00Z')]);
  expect(g).toHaveLength(1);
  expect(g[0].since).toBe('2026-12-09T18:40:00Z');
  expect(g[0].members.map((m) => m.since)).toEqual(['2026-12-09T18:46:00Z', '2026-12-09T18:40:00Z']);
});

test('kinds and severities of one device stay apart', () => {
  const g = groupProblems([
    stale('c1', '2026-12-09T18:00:00Z', { kind: 'unavailable', severity: 'problem' }),
    stale('c2', '2026-12-09T18:00:00Z'),
    stale('c3', '2026-12-09T18:00:00Z', { kind: 'battery_low', severity: 'warning' }),
    stale('c4', '2026-12-09T18:00:00Z', { kind: 'battery_low', severity: 'problem' })
  ]);
  expect(g.map((p) => [p.kind, p.severity, p.count])).toEqual([['unavailable', 'problem', 1], ['stale', 'warning', 1], ['battery_low', 'warning', 1], ['battery_low', 'problem', 1]]);
});

test('one value reporting a kind twice (signal strength) is one member', () => {
  const g = groupProblems([stale('c1', '2026-12-09T18:00:00Z', { kind: 'signal_weak' }), stale('c1', '2026-12-09T17:00:00Z', { kind: 'signal_weak' })]);
  expect(g).toHaveLength(1);
  expect(g[0].count).toBe(1);
  expect(g[0].since).toBe('2026-12-09T17:00:00Z');
});

test('problemRows is the number of rows of the list', () => {
  const un = (cap: string, device: string) => stale(cap, '2026-12-09T18:00:00Z', { kind: 'unavailable', severity: 'problem', device_id: device });
  expect(problemRows([un('c1', 'd1'), un('c2', 'd1'), un('c3', 'd2'), { kind: 'disk_low', severity: 'problem', since: '2026-12-09T18:00:00Z' }])).toBe(3);
  expect(problemRows([])).toBe(0);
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
