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

/** internal/dashboards WidgetV2 (a grid widget of a section; types: tile, group, health_summary, health_list, text, ...). */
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
  /** Width in dashboard columns; absent or 0: the full width (layout/SectionV2). */
  w?: number;
  widgets: Widget[];
}

/** internal/dashboards SubWidget: an info chip of a tab's subheader (no position or size; the order is the position). */
export interface SubWidget {
  id: string;
  type: string;
  capability_id?: string;
  device_id?: string;
  area_id?: string;
  config?: Record<string, unknown>;
  read_only?: boolean; // only set for the viewer's level when reading
}

/** One tab of a layout: its subheader and its sections. */
export interface LayoutTab {
  id: string;
  subheader: SubWidget[];
  sections: Section[];
}

/** Layout version 3: the content of every tab of the dashboard, in the dashboard's tab order. */
export interface Layout {
  version: 3;
  fit: boolean;
  tabs: LayoutTab[];
}

/** internal/dashboards Tab: id, title and icon of a tab (the implicit tab "main" has no title). */
export interface Tab {
  id: string;
  title: string;
  icon: string;
}

/** GET /dashboards/{slug}?form_factor= (404 if the user may not open it). `tabs` in their order (at least one), `revision` is the one of the own layout for this form factor (0: none), `inherited_from` the form factor an inherited layout comes from. */
export async function loadDashboard(
  slug: string,
  ff: FormFactor
): Promise<{ dashboard: Dashboard; tabs: Tab[]; layout: Layout; revision: number; inherited_from: FormFactor | null }> {
  return request('GET', `/dashboards/${encodeURIComponent(slug)}?form_factor=${ff}`);
}

/**
 * PUT /admin/dashboards/{id}/layouts/{ff}: stores the own layout of a form
 * factor if `revision` is still current (0: there is none yet) and returns
 * the new revision. 409 layout_conflict: someone saved in between.
 */
export async function putLayout(id: string, ff: FormFactor, revision: number, layout: Layout): Promise<number> {
  const res = await request<{ revision: number }>(
    'PUT',
    `/admin/dashboards/${encodeURIComponent(id)}/layouts/${ff}`,
    { revision, layout }
  );
  return res.revision;
}

/**
 * PUT /admin/dashboards/{id}/tabs: replaces the tabs (the order is the
 * position; empty: the single implicit tab "main"). The content of a removed
 * tab is pruned from every stored layout. Returns the tabs as stored.
 */
export async function putTabs(id: string, tabs: Tab[]): Promise<Tab[]> {
  const res = await request<{ tabs: Tab[] }>('PUT', `/admin/dashboards/${encodeURIComponent(id)}/tabs`, { tabs });
  return res.tabs;
}

/** DELETE /admin/dashboards/{id}/layouts/{ff}: the form factor inherits again. */
export async function deleteLayout(id: string, ff: FormFactor): Promise<void> {
  await request('DELETE', `/admin/dashboards/${encodeURIComponent(id)}/layouts/${ff}`);
}

/** POST /admin/dashboards/{id}/convert: a standard dashboard becomes an own, editable one. */
export async function convertDashboard(id: string): Promise<Dashboard> {
  return request('POST', `/admin/dashboards/${encodeURIComponent(id)}/convert`);
}
