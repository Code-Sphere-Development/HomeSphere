import { request } from './api';
import type { Capability, Device } from './devices';
import type { FormFactor } from './formfactor';

/** dashboardView of internal/api/dashboard_handlers.go. */
export interface Dashboard {
  id: string;
  slug: string;
  title: string;
  icon: string;
  nav_icon: string | null;
  show_in_sidebar: boolean;
  position: number;
  template: string | null;
  created_at: string;
}

/** internal/dashboards Widget (kinds: capability, group, health_summary, health_list, placeholder). */
export interface Widget {
  kind: string;
  capability_id?: string;
  device_id?: string;
  read_only: boolean;
}

export interface Section {
  title: string;
  area_id: string; // "" = without area
  compact: boolean;
  widgets: Widget[];
}

export interface Layout {
  sections: Section[];
}

/** GET /dashboards/{slug}?form_factor= (404 if the user may not open it). */
export async function loadDashboard(slug: string, ff: FormFactor): Promise<{ dashboard: Dashboard; layout: Layout }> {
  return request('GET', `/dashboards/${encodeURIComponent(slug)}?form_factor=${ff}`);
}

/** The capabilities a layout shows (what the WebSocket subscribes to). */
export function layoutCapabilityIds(layout: Layout | null): string[] {
  const ids = new Set<string>();
  for (const s of layout?.sections ?? []) for (const w of s.widgets) if (w.capability_id) ids.add(w.capability_id);
  return [...ids];
}

export interface CapRef {
  cap: Capability;
  device: Device;
}

export function capabilityIndex(devices: Device[]): Map<string, CapRef> {
  const m = new Map<string, CapRef>();
  for (const device of devices) for (const cap of device.capabilities) m.set(cap.id, { cap, device });
  return m;
}
