import {
  mdiBattery,
  mdiBattery10,
  mdiBattery20,
  mdiBattery30,
  mdiBattery40,
  mdiBattery50,
  mdiBattery60,
  mdiBattery70,
  mdiBattery80,
  mdiBattery90,
  mdiBatteryAlert,
  mdiBatteryCharging,
  mdiBatteryCharging10,
  mdiBatteryCharging20,
  mdiBatteryCharging30,
  mdiBatteryCharging40,
  mdiBatteryCharging50,
  mdiBatteryCharging60,
  mdiBatteryCharging70,
  mdiBatteryCharging80,
  mdiBatteryCharging90,
  mdiBatteryUnknown
} from '@mdi/js';
import type { Device } from '$lib/devices';
import { displayName } from '$lib/text';

/** Same limits as the core's health check (internal/health/devices.go). */
export const BATTERY_WARNING = 20;
export const BATTERY_PROBLEM = 10;

export interface BatteryRow {
  /** Unique per row: a device can have more than one battery. */
  capabilityId: string;
  deviceId: string;
  name: string;
  /** Percent, null while the device has not reported one. */
  percent: number | null;
  reportedAt: string | null;
  /** The device says the battery needs replacing. */
  replace: boolean;
  level: 'ok' | 'warning' | 'problem' | 'unknown';
  /** From a battery_state sensor of the same device (HomeSphere App): charging or full; null if none or unplugged. */
  charging: 'charging' | 'full' | null;
  /** Name of the device's room, null without one. */
  area: string | null;
}

const LEVEL_ICONS = [mdiBattery10, mdiBattery10, mdiBattery20, mdiBattery30, mdiBattery40, mdiBattery50, mdiBattery60, mdiBattery70, mdiBattery80, mdiBattery90, mdiBattery];
const CHARGING_ICONS = [mdiBatteryCharging10, mdiBatteryCharging10, mdiBatteryCharging20, mdiBatteryCharging30, mdiBatteryCharging40, mdiBatteryCharging50, mdiBatteryCharging60, mdiBatteryCharging70, mdiBatteryCharging80, mdiBatteryCharging90, mdiBatteryCharging];

/**
 * The icon for a battery row: unknown without a value, "charging" variants
 * while charging, an alert icon when critical, else the 10 % step nearest to
 * the percentage (full battery from 95 %).
 */
export function batteryIcon(row: Pick<BatteryRow, 'percent' | 'level' | 'charging'>): string {
  if (row.percent === null) return mdiBatteryUnknown;
  const step = Math.min(10, Math.max(0, Math.round(row.percent / 10)));
  if (row.charging === 'full') return mdiBattery;
  if (row.charging === 'charging') return CHARGING_ICONS[step];
  if (row.level === 'problem') return mdiBatteryAlert;
  return LEVEL_ICONS[step];
}

/** Limits below which a battery is a warning or a problem (default: those of the core). */
export interface BatteryLimits {
  warning?: number;
  problem?: number;
}

type LiveState = { reported: unknown; reported_at?: string | null } | undefined;

const percentOf = (reported: unknown): number | null => {
  const v = reported && typeof reported === 'object' ? (reported as Record<string, unknown>).value : undefined;
  return typeof v === 'number' && Number.isFinite(v) ? v : null;
};

/**
 * One row per battery capability (display type "battery"), lowest level
 * first, devices without a value last, then by name. `live` gives the
 * current state per capability ID where the WebSocket has one.
 */
export function batteryRows(devices: Device[], live: (capId: string) => LiveState = () => undefined, limits: BatteryLimits = {}): BatteryRow[] {
  const warn = limits.warning ?? BATTERY_WARNING;
  const prob = Math.min(limits.problem ?? BATTERY_PROBLEM, warn);
  const rows: BatteryRow[] = [];
  for (const d of devices) {
    for (const c of d.capabilities) {
      if (c.display_type !== 'battery') continue;
      const l = live(c.id);
      const reported = l ? l.reported : c.state.reported;
      const percent = percentOf(reported);
      const replace = !!reported && typeof reported === 'object' && (reported as Record<string, unknown>).replace === true;
      const byPercent = percent === null ? 'unknown' : percent < prob ? 'problem' : percent < warn ? 'warning' : 'ok';
      const level = replace && (byPercent === 'ok' || byPercent === 'unknown') ? 'warning' : byPercent;
      const bs = d.capabilities.find((x) => x.key === 'battery_state');
      const bv = bs ? ((live(bs.id) ? live(bs.id)!.reported : bs.state.reported) as Record<string, unknown> | null)?.value : undefined;
      const charging = bv === 'charging' || bv === 'full' ? bv : null;
      rows.push({ capabilityId: c.id, deviceId: d.id, name: displayName(d.name), percent, reportedAt: (l?.reported_at ?? c.state.reported_at) || null, replace, level, charging, area: d.area?.name ?? null });
    }
  }
  return rows.sort((a, b) => {
    if (a.percent === null || b.percent === null) {
      if (a.percent !== b.percent) return a.percent === null ? 1 : -1;
    } else if (a.percent !== b.percent) return a.percent - b.percent;
    return a.name.localeCompare(b.name);
  });
}
