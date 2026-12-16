import { writable } from 'svelte/store';
import { request } from './api';
import { currentState, type Capability, type CapabilityState, type Device } from './devices';
import { formatDate, formatNumber } from './i18n';
import type { StatPeriod } from './statistics';
import type { CapState as WsCapState } from './ws';
import { displayName } from '$lib/text';

/**
 * Electricity on the Energie dashboard. The core has no display type for
 * it: a sensor is power or an energy counter by its unit (mirrors
 * devices.EnergyOf in the core), and the consumption comes from the
 * long-term statistics (GET /energy/consumption), never from raw history.
 */

export type EnergyKind = 'power' | 'energy';

/** Unit (lower case) → kind and the factor to W respectively kWh. */
const UNITS: Record<string, { kind: EnergyKind; factor: number }> = {
  w: { kind: 'power', factor: 1 },
  kw: { kind: 'power', factor: 1000 },
  wh: { kind: 'energy', factor: 0.001 },
  kwh: { kind: 'energy', factor: 1 },
  mwh: { kind: 'energy', factor: 1000 }
};

type LiveState = Pick<CapabilityState, 'reported'> | undefined;

const unitOf = (cap: Capability, state?: LiveState): string => {
  if (typeof cap.attributes.unit === 'string' && cap.attributes.unit) return cap.attributes.unit;
  const r = (state ?? cap.state)?.reported;
  const u = r && typeof r === 'object' ? (r as Record<string, unknown>).unit : undefined;
  return typeof u === 'string' ? u : '';
};

/** Power or energy counter, with the factor to W / kWh; null for everything else (only sensors measure). */
export function energyOf(cap: Capability, state?: LiveState): { kind: EnergyKind; factor: number } | null {
  if (cap.type !== 'sensor') return null;
  return UNITS[unitOf(cap, state).trim().toLowerCase()] ?? null;
}

/** The numeric value of a reported state ("value", else a bare number). */
function valueOf(reported: unknown): number | null {
  if (typeof reported === 'number') return Number.isFinite(reported) ? reported : null;
  const v = reported && typeof reported === 'object' ? (reported as Record<string, unknown>).value : undefined;
  return typeof v === 'number' && Number.isFinite(v) ? v : null;
}

/** The current power of a capability in W; null while unavailable, unreported or not power. */
export function watts(cap: Capability, state: CapabilityState | undefined): number | null {
  const s = state ?? cap.state;
  const e = energyOf(cap, s);
  if (e?.kind !== 'power' || s.availability === 'unavailable') return null;
  const v = valueOf(s.reported);
  return v === null ? null : v * e.factor;
}

export interface PowerRow {
  deviceId: string;
  name: string;
  watts: number;
  /** Share of the total, 0..1 (0 when the total is not positive). */
  share: number;
}

/**
 * One row per device with a power sensor reporting a value (several sensors
 * of a device add up; groups are left out, they repeat their members),
 * highest power first, then by name, then id. `live` gives the current
 * state per capability id where the WebSocket has one.
 */
export function powerRows(devices: Device[], live: (capId: string) => WsCapState | undefined = () => undefined): PowerRow[] {
  const rows: Omit<PowerRow, 'share'>[] = [];
  for (const d of devices) {
    if (d.is_group) continue;
    let sum: number | null = null;
    for (const c of d.capabilities) {
      if (c.level === 'none') continue;
      const w = watts(c, currentState(c, live(c.id)));
      if (w !== null) sum = (sum ?? 0) + w;
    }
    if (sum !== null) rows.push({ deviceId: d.id, name: displayName(d.name), watts: sum });
  }
  const total = rows.reduce((a, r) => a + Math.max(0, r.watts), 0);
  return rows
    .map((r) => ({ ...r, share: total > 0 ? Math.max(0, r.watts) / total : 0 }))
    .sort((a, b) => b.watts - a.watts || a.name.localeCompare(b.name) || a.deviceId.localeCompare(b.deviceId));
}

/** The power capabilities the viewer may see (not of groups): what a power chip sums and subscribes. */
export function powerCapabilities(devices: Device[]): { cap: Capability; device: Device }[] {
  const out: { cap: Capability; device: Device }[] = [];
  for (const device of devices) {
    if (device.is_group) continue;
    for (const cap of device.capabilities) if (cap.level !== 'none' && energyOf(cap)?.kind === 'power') out.push({ cap, device });
  }
  return out;
}

/** Total power in W over the rows' devices; null when none reports. */
export const totalWatts = (rows: PowerRow[]): number | null => (rows.length === 0 ? null : rows.reduce((a, r) => a + r.watts, 0));

/** "850 W", below a kilowatt in whole watts, from there "1,25 kW" (de) / "1.25 kW" (en). */
export function formatPower(w: number): string {
  if (Math.abs(w) < 1000) return `${formatNumber(Math.round(w), { maximumFractionDigits: 0 })} W`;
  return `${formatNumber(w / 1000, { maximumFractionDigits: 2 })} kW`;
}

/** "0,45 kWh": two decimals below 10, one below 100, whole from there. */
export function formatEnergy(kwh: number): string {
  const a = Math.abs(kwh);
  const digits = a >= 100 ? 0 : a >= 10 ? 1 : 2;
  return `${formatNumber(kwh, { maximumFractionDigits: digits })} kWh`;
}

/** Ranges of GET /energy/consumption, in the order of the switch. */
export const ENERGY_RANGES = ['day', 'week', 'month', 'year'] as const;
export type EnergyRange = (typeof ENERGY_RANGES)[number];

export interface EnergyTop {
  device_id: string;
  name: string;
  kwh: number;
}

export interface EnergyPeriod {
  start: string;
  kwh: number;
  /** The (up to three) biggest consumers of the period. */
  top?: EnergyTop[];
}

/** The range so far against the same stretch of the range before it (finished hours only). */
export interface EnergyCompare {
  kwh: number;
  prev_kwh: number;
  has_prev: boolean;
}

/** The ranges the core answers: the four of the switch and "mtd" (this month so far, for the cost card). */
export type StatRange = EnergyRange | 'mtd';

export interface EnergyDevice {
  device_id: string;
  name: string;
  kwh: number;
}

export interface EnergyData {
  range: StatRange;
  period: 'hour' | 'day' | 'month';
  from: string;
  to: string;
  unit: 'kWh';
  kwh: number;
  /** How many energy counters were summed. */
  meters: number;
  total: EnergyPeriod[];
  /** The periods one range earlier, aligned with `total` (absent for "mtd"). */
  prev_total?: EnergyPeriod[];
  compare?: EnergyCompare;
  devices: EnergyDevice[];
  /** Electricity price in ct/kWh; null/absent: none set. */
  price_ct_per_kwh?: number | null;
}

/** The range both consumption widgets show (one switch for the dashboard). */
export const energyRange = writable<EnergyRange>('week');

const CACHE_MS = 20_000;
const cache = new Map<StatRange, { at: number; data: Promise<EnergyData> }>();

/**
 * The consumption of a range. Widgets on one dashboard ask for the same
 * range at the same time: they share one request, and an answer is reused
 * for a few seconds. `force` asks again (after a change of devices or access).
 */
export function loadEnergy(range: StatRange, force = false, now = Date.now()): Promise<EnergyData> {
  const hit = cache.get(range);
  if (!force && hit && now - hit.at < CACHE_MS) return hit.data;
  const data = request<EnergyData>('GET', `/energy/consumption?range=${range}`);
  cache.set(range, { at: now, data });
  data.catch(() => {
    if (cache.get(range)?.data === data) cache.delete(range);
  });
  return data;
}

/** Forgets the shared answers (tests; access or devices changed). */
export function resetEnergyCache(): void {
  cache.clear();
  trendCache = null;
}

/** The periods as the rows StatChart draws (meter bars). */
export function chartRows(data: EnergyData): StatPeriod[] {
  return data.total.map((p) => ({
    start: p.start,
    min: 0,
    max: p.kwh,
    mean: null,
    increase: p.kwh,
    covered_seconds: 0,
    on_seconds: null,
    on_count: null
  }));
}

/** The label of a bar: the hour, the day or the month, in the user's language. */
export function periodLabel(period: EnergyData['period'], start: string): string {
  const d = new Date(start);
  if (period === 'hour') return formatDate(d, { hour: '2-digit', minute: '2-digit' });
  if (period === 'month') return formatDate(d, { month: 'short' });
  return formatDate(d, { day: 'numeric', month: 'short' });
}

export interface ShareRow {
  /** Device id; null for the "Sonstige" row. */
  deviceId: string | null;
  name: string;
  kwh: number;
  /** Share of the sum, 0..1. */
  share: number;
}

/**
 * The devices by consumption (highest first, then name, then id): the first
 * `limit`, the rest summed into one row named `otherName`. A single device
 * beyond the limit is shown as itself (a row "Sonstige (1)" would hide nothing).
 */
export function topDevices(devices: EnergyDevice[], limit: number, otherName: string): ShareRow[] {
  const sorted = [...devices].sort((a, b) => b.kwh - a.kwh || a.name.localeCompare(b.name) || a.device_id.localeCompare(b.device_id));
  const sum = sorted.reduce((a, d) => a + Math.max(0, d.kwh), 0);
  const share = (v: number) => (sum > 0 ? Math.max(0, v) / sum : 0);
  const keep = sorted.length - limit === 1 ? sorted.length : limit;
  const rows: ShareRow[] = sorted.slice(0, keep).map((d) => ({ deviceId: d.device_id, name: displayName(d.name), kwh: d.kwh, share: share(d.kwh) }));
  const rest = sorted.slice(keep);
  if (rest.length > 0) {
    const kwh = rest.reduce((a, d) => a + d.kwh, 0);
    rows.push({ deviceId: null, name: otherName, kwh, share: share(kwh) });
  }
  return rows;
}

export interface PowerTrend {
  points: { ts: string; watts: number }[];
  peak: number;
}

let trendCache: { at: number; data: Promise<PowerTrend> } | null = null;

/** The summed power of the last hour (one request; reused for a minute). */
export function loadPowerTrend(force = false, now = Date.now()): Promise<PowerTrend> {
  if (!force && trendCache && now - trendCache.at < 60_000) return trendCache.data;
  const data = request<PowerTrend>('GET', '/energy/power-trend');
  const entry = { at: now, data };
  trendCache = entry;
  data.catch(() => {
    if (trendCache === entry) trendCache = null;
  });
  return data;
}
