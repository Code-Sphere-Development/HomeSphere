import { get } from 'svelte/store';
import { formatDate, formatNumber, locale } from './i18n';
import type { EnergyCompare, EnergyData, EnergyDevice, PowerRow } from './energy';
import { displayName } from './text';
import { TILE_COLORS } from './tile-color';

/** Pure helpers of the Energie widgets (comparison, costs, rankings). */

export interface Change {
  /** Whole percent, absolute. */
  pct: number;
  dir: 'up' | 'down' | 'same';
}

/**
 * The change of the range so far against the same stretch before it.
 * Null without comparison data (nothing earlier recorded or a zero base):
 * the widgets then show no comparison at all instead of "0 %" or "∞".
 */
export function compareChange(c: EnergyCompare | undefined | null): Change | null {
  if (!c || !c.has_prev || !(c.prev_kwh > 0.0005)) return null;
  const pct = Math.round(((c.kwh - c.prev_kwh) / c.prev_kwh) * 100);
  return { pct: Math.abs(pct), dir: pct > 0 ? 'up' : pct < 0 ? 'down' : 'same' };
}

/** The price in ct/kWh when one is set (positive), else null. */
export const priceOf = (data: Pick<EnergyData, 'price_ct_per_kwh'> | null | undefined): number | null => {
  const p = data?.price_ct_per_kwh;
  return typeof p === 'number' && p > 0 ? p : null;
};

/** The cost in euro: consumption × the current price (no price history); null without a price. */
export const costOf = (kwh: number, priceCt: number | null): number | null => (priceCt === null ? null : (kwh * priceCt) / 100);

/** "0,63 €" / "12.40 €" in the user's language. */
export function formatMoney(eur: number): string {
  return new Intl.NumberFormat(get(locale), { style: 'currency', currency: 'EUR' }).format(eur);
}

/** "33 ct/kWh", "33,5 ct/kWh". */
export const formatPrice = (ct: number): string => `${formatNumber(ct, { maximumFractionDigits: 2 })} ct/kWh`;

/** Below this a device only idles. */
export const STANDBY_W = 5;

export interface NowRow extends PowerRow {
  standby: boolean;
  /** Bar length relative to the biggest device, 0..1. */
  rel: number;
}

/** The rows of "Gerade an": highest first (given), marked standby below 5 W, bars relative to the biggest. */
export function nowRows(rows: PowerRow[]): NowRow[] {
  const max = Math.max(0, ...rows.map((r) => r.watts));
  return rows.map((r) => ({ ...r, standby: r.watts < STANDBY_W, rel: max > 0 ? Math.max(0, r.watts) / max : 0 }));
}

/** Colours of the ranking: the tile tokens in order, so the bar and the list agree. */
export const rankColor = (i: number): string => TILE_COLORS[i % TILE_COLORS.length];

export interface RankRow {
  deviceId: string;
  name: string;
  kwh: number;
  share: number;
  cost: number | null;
  color: string;
}

/**
 * Every device by consumption (highest first, then name, then id) with its
 * share, cost and colour; devices without consumption are left out. The
 * first `limit` stay in view, the rest is folded away by the widget.
 */
export function rankRows(devices: EnergyDevice[], price: number | null): RankRow[] {
  const sorted = devices
    .filter((d) => d.kwh > 0)
    .sort((a, b) => b.kwh - a.kwh || a.name.localeCompare(b.name) || a.device_id.localeCompare(b.device_id));
  const sum = sorted.reduce((a, d) => a + d.kwh, 0);
  return sorted.map((d, i) => ({
    deviceId: d.device_id,
    name: displayName(d.name),
    kwh: d.kwh,
    share: sum > 0 ? d.kwh / sum : 0,
    cost: costOf(d.kwh, price),
    color: rankColor(i)
  }));
}

/** "41 %"; below one percent "< 1 %" (a share is never shown as 0 for a device that consumed). */
export function formatShare(share: number): string {
  const p = Math.round(share * 100);
  return p === 0 && share > 0 ? '< 1 %' : `${formatNumber(p)} %`;
}

/** The label of a bar of the consumption chart: the hour, the weekday, the day of the month or the month. */
export function barLabel(range: EnergyData['range'], period: EnergyData['period'], start: string): string {
  const d = new Date(start);
  if (period === 'hour') return formatDate(d, { hour: '2-digit', minute: '2-digit' });
  if (period === 'month') return formatDate(d, { month: 'short' });
  if (range === 'week') return formatDate(d, { weekday: 'short' });
  return formatDate(d, { day: 'numeric', month: 'short' });
}

/** Which bars carry an axis label: few enough that they never touch (`max` labels at most, the last one always). */
export function labelIndexes(n: number, max: number): number[] {
  if (n <= 0) return [];
  const step = Math.max(1, Math.ceil(n / Math.max(1, max)));
  const out: number[] = [];
  for (let i = n - 1; i >= 0; i -= step) out.unshift(i);
  return out;
}

/** A tidy top for the value axis (1, 2, 2.5, 5 × 10^n) at or above `v`. */
export function niceMax(v: number): number {
  if (!(v > 0)) return 1;
  const p = 10 ** Math.floor(Math.log10(v));
  for (const m of [1, 2, 2.5, 5, 10]) if (m * p >= v - 1e-12) return m * p;
  return 10 * p;
}

/** Mean of the finished buckets: the last (running) one is left out when there is more than one. */
export function averageOf(values: number[]): number {
  const v = values.length > 1 ? values.slice(0, -1) : values;
  return v.length ? v.reduce((a, b) => a + b, 0) / v.length : 0;
}

/** Month-to-date cost for the cost card: the sum of the "mtd" data. */
export const monthCost = (data: EnergyData | null, price: number | null): number | null => (data ? costOf(data.kwh, price) : null);
