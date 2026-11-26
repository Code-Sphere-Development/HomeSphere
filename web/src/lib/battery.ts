import type { Device } from '$lib/devices';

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
export function batteryRows(devices: Device[], live: (capId: string) => LiveState = () => undefined): BatteryRow[] {
  const rows: BatteryRow[] = [];
  for (const d of devices) {
    for (const c of d.capabilities) {
      if (c.display_type !== 'battery') continue;
      const l = live(c.id);
      const reported = l ? l.reported : c.state.reported;
      const percent = percentOf(reported);
      const replace = !!reported && typeof reported === 'object' && (reported as Record<string, unknown>).replace === true;
      const byPercent = percent === null ? 'unknown' : percent < BATTERY_PROBLEM ? 'problem' : percent < BATTERY_WARNING ? 'warning' : 'ok';
      const level = replace && (byPercent === 'ok' || byPercent === 'unknown') ? 'warning' : byPercent;
      rows.push({ capabilityId: c.id, deviceId: d.id, name: d.name, percent, reportedAt: (l?.reported_at ?? c.state.reported_at) || null, replace, level });
    }
  }
  return rows.sort((a, b) => {
    if (a.percent === null || b.percent === null) {
      if (a.percent !== b.percent) return a.percent === null ? 1 : -1;
    } else if (a.percent !== b.percent) return a.percent - b.percent;
    return a.name.localeCompare(b.name);
  });
}
