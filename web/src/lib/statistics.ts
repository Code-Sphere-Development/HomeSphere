import { request } from './api';

/** One period of GET /capabilities/{id}/statistics. */
export interface StatPeriod {
  start: string;
  min: number | null;
  max: number | null;
  mean: number | null;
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
