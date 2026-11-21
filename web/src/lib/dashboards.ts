import { request } from './api';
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

/** internal/dashboards WidgetV2 (layout version 2; types: tile, group, health_summary, health_list, text, ...). */
export interface Widget {
  id: string;
  type: string;
  x?: number;
  y?: number;
  w: number;
  h: number;
  capability_id?: string;
  device_id?: string;
  area_id?: string;
  config?: Record<string, unknown>;
  read_only?: boolean; // only set for the viewer's level when reading
}

export interface Section {
  id: string;
  title: string;
  area_id: string; // "" = without area
  collapsible: boolean;
  widgets: Widget[];
}

export interface Layout {
  version: 2;
  fit: boolean;
  sections: Section[];
}

/** GET /dashboards/{slug}?form_factor= (404 if the user may not open it). `revision` is the one of the own layout for this form factor (0: none), `inherited_from` the form factor an inherited layout comes from. */
export async function loadDashboard(
  slug: string,
  ff: FormFactor
): Promise<{ dashboard: Dashboard; layout: Layout; revision: number; inherited_from: FormFactor | null }> {
  return request('GET', `/dashboards/${encodeURIComponent(slug)}?form_factor=${ff}`);
}
