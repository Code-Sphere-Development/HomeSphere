import type { Device } from '$lib/devices';
import { boundCapabilities, type WidgetRef } from './host';

/**
 * Whether the details dialog of a numeric sensor shows the last 24 hours:
 * the widget option `detail_history` (default on; also for widgets saved
 * before the option existed and for generated dashboards).
 */
export function detailHistory(config: unknown): boolean {
  return !(config && typeof config === 'object' && (config as Record<string, unknown>).detail_history === false);
}

/** Context key under which a dashboard page offers a `DetailHistoryLookup` to the details overlay below it. */
export const DETAIL_HISTORY_CONTEXT = Symbol('detail-history');

/** Answers for a capability id whether the details dialog shows its history. */
export type DetailHistoryLookup = (capId: string) => boolean;

/**
 * The capabilities whose history is switched off: those bound to a widget
 * (its capability, device or area) with `detail_history: false`. An explicit
 * "off" of any widget showing the capability wins.
 */
export function historyOffIds(widgets: Iterable<WidgetRef & { config?: unknown }>, devices: Device[]): Set<string> {
  const off = new Set<string>();
  for (const w of widgets) {
    if (detailHistory(w.config)) continue;
    for (const b of boundCapabilities(w, devices)) off.add(b.cap.id);
  }
  return off;
}
