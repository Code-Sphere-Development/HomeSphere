import { getContext, setContext } from 'svelte';
import type { Device } from '$lib/devices';
import type { HealthReport } from '$lib/health';

/**
 * Page data the health widgets need besides the widget contract (the health
 * report is not a capability). Set by Grid; read by the health widgets only.
 */
export interface DashboardData {
  readonly devices: Device[];
  readonly health: HealthReport | null;
}

const KEY = Symbol('dashboard-data');

export function setDashboardData(d: DashboardData): void {
  setContext(KEY, d);
}

export function getDashboardData(): DashboardData | undefined {
  return getContext<DashboardData | undefined>(KEY);
}
