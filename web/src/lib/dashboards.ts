import { request, requestRaw } from './api';
import type { FormFactor } from './formfactor';
import type { VisibleIf } from './visibility';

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
  /** Absent in answers of older cores: no background. */
  background?: DashboardBackground;
  /** Display moves widgets up into free space above them. Absent in answers of older cores: true. */
  fill_gaps?: boolean;
}

/** The fixed background presets (CSS tokens --dash-bg-<id>, light and dark). */
export const BACKGROUND_PRESETS = ['sand', 'mist', 'sage', 'dusk', 'ocean', 'ember', 'forest', 'night', 'aurora'] as const;
export type BackgroundPreset = (typeof BACKGROUND_PRESETS)[number];

/**
 * The background of a dashboard (internal/dashboards Background): none, a
 * preset or the own image darkened by dim percent (0..80 in steps of 10).
 * The answers for a single dashboard add `has_image` and `url` (with
 * ?v=<hash>) whenever an image is stored, also one kept behind a preset or
 * none; lists leave both out.
 */
export type DashboardBackground = (
  | { kind: 'none' }
  | { kind: 'preset'; preset: BackgroundPreset }
  | { kind: 'image'; dim: number }
) & { has_image?: boolean; url?: string };

export const DEFAULT_BACKGROUND_DIM = 40;
/** Largest background image the core accepts (5 MiB). */
export const MAX_BACKGROUND_BYTES = 5 * 1024 * 1024;
const BACKGROUND_TYPES = ['image/jpeg', 'image/png', 'image/webp'];

/**
 * Checks a file before uploading it as a background: the i18n key of the
 * reason it is refused, or null. The core checks the content again.
 */
export function backgroundFileProblem(file: File): string | null {
  if (!BACKGROUND_TYPES.includes(file.type)) return 'editor.settings.bad_type';
  if (file.size > MAX_BACKGROUND_BYTES) return 'editor.settings.too_large';
  return null;
}

/** The fields the dashboard settings change (PATCH sends only the given ones). */
export interface DashboardPatch {
  title?: string;
  icon?: string;
  nav_icon?: string;
  show_in_sidebar?: boolean;
  fill_gaps?: boolean;
  background?: { kind: 'none' } | { kind: 'preset'; preset: BackgroundPreset } | { kind: 'image'; dim: number };
}

/** PATCH /admin/dashboards/{id}. */
export async function patchDashboard(id: string, fields: DashboardPatch): Promise<void> {
  await request('PATCH', `/admin/dashboards/${encodeURIComponent(id)}`, fields);
}

/**
 * PUT /admin/dashboards/{id}/background-image: stores the file as the
 * background image (the core shows it at once). 413 too_large, 415
 * unsupported_media_type. Returns the dashboard with the new image url.
 */
export async function uploadBackground(id: string, file: File): Promise<Dashboard> {
  return requestRaw('PUT', `/admin/dashboards/${encodeURIComponent(id)}/background-image`, file, file.type || 'application/octet-stream');
}

/** DELETE /admin/dashboards/{id}/background-image: the image is gone, an image background becomes none. */
export async function deleteBackground(id: string): Promise<void> {
  await request('DELETE', `/admin/dashboards/${encodeURIComponent(id)}/background-image`);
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
  visible_if?: VisibleIf;
}

export interface Section {
  id: string;
  title: string;
  area_id: string; // "" = without area
  collapsible: boolean;
  /** A button in the heading acting on the section's widgets ("lights_off"). */
  action?: string;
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
  visible_if?: VisibleIf;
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
