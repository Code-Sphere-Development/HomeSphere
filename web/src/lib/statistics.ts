import { request } from './api';

/** One period of GET /capabilities/{id}/statistics. */
export interface StatPeriod {
  start: string;
  min: number | null;
  max: number | null;
  mean: number | null;
  /** Sum of the rises (a drop counts as a counter reset); absent for older hours. */
  increase?: number | null;
  covered_seconds: number;
  on_seconds: number | null;
  on_count: number | null;
}

export type StatRange = 'day' | 'week' | 'month' | 'year';

/** What each range shows: how far back and in which periods. */
export const STAT_RANGES: Record<StatRange, { days: number; period: 'hour' | 'day' | 'month' }> = {
  day: { days: 1, period: 'hour' },
  week: { days: 7, period: 'day' },
  month: { days: 30, period: 'day' },
  year: { days: 365, period: 'month' }
};

/** The statistics of a capability for a range ending now. */
export async function loadStatistics(capId: string, range: StatRange, now = new Date()): Promise<StatPeriod[]> {
  const r = STAT_RANGES[range];
  const from = new Date(now.getTime() - r.days * 86400_000);
  const q = new URLSearchParams({ period: r.period, from: from.toISOString(), to: now.toISOString() });
  return (await request<{ statistics: StatPeriod[] }>('GET', `/capabilities/${encodeURIComponent(capId)}/statistics?${q}`)).statistics;
}

/** Capability types with statistics: numeric values and on/off states. */
export const STAT_TYPES = new Set(['sensor', 'number', 'switch', 'light', 'fan', 'binary_sensor']);

/** Units of counters that only grow (energy, gas, water): their use in a period is max − min. */
export const METER_UNITS = new Set(['kWh', 'Wh', 'MWh', 'm³', 'm3', 'l', 'L']);

/**
 * The use of a counter in a period: the increase (correct across resets),
 * else max − min (hours compiled before the increase existed); null without values.
 */
export const consumption = (r: StatPeriod): number | null =>
  typeof r.increase === 'number' ? r.increase : r.min === null || r.max === null ? null : Math.max(0, r.max - r.min);
