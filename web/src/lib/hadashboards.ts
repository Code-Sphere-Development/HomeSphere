import { request } from './api';
import { t } from './i18n';
import type { Unavailable } from './haimport';

/*
 * Import of Home Assistant dashboards. The core reads the Lovelace
 * configuration through the bridge, translates it and creates a new
 * dashboard on request (internal/api/haimport_dashboards.go,
 * internal/dashboards/lovelace). An existing dashboard is never changed.
 */

export interface HADashboard {
  url_path: string;
  title: string;
  mode: string;
  default: boolean;
  /** Why HA delivered no configuration (no_config, unavailable, too_large, over_budget); '' if it did. */
  error: string;
  views: number;
}

export interface HADashboardList {
  available: boolean;
  reason: '' | Unavailable;
  dashboards: HADashboard[];
}

export type ReportStatus = 'adopted' | 'replaced' | 'impossible';

/** One line of the report: what happened to a card (or badge). */
export interface ReportItem {
  view: string;
  path: string;
  card: string;
  status: ReportStatus;
  code?: string;
  detail?: string;
  widget?: string;
}

export interface Counts {
  adopted: number;
  replaced: number;
  impossible: number;
}

export interface DashboardPreview {
  title: string;
  items: ReportItem[];
  counts: Counts;
  widgets: number;
  tabs: { id: string; title: string }[];
  layout: unknown;
}

export interface DashboardImportResult {
  dashboard: { id: string; slug: string; title: string };
  items: ReportItem[];
  counts: Counts;
}

const base = '/admin/ha-import/dashboards';

export const listHADashboards = () => request<HADashboardList>('GET', base);
export const previewHADashboard = (urlPath: string) => request<DashboardPreview>('POST', `${base}/preview`, { url_path: urlPath });
export const importHADashboard = (urlPath: string) => request<DashboardImportResult>('POST', base, { url_path: urlPath });

/** The notes of the core; every one has a text under haimport.dash.code. */
export const REPORT_CODES = [
  'unsupported_card',
  'unknown_entity',
  'no_entity',
  'template',
  'split',
  'shows_all',
  'action_lost',
  'pill_style',
  'best_effort',
  'visibility',
  'no_printer',
  'no_area',
  'markdown_text',
  'calendars_missing',
  'colors_nearest',
  'options_lost',
  'too_many',
  'bad_config',
  'heading_text',
  'badge_replaced',
  'dynamic_filter'
] as const;

/** The text of a report line; no code means a 1:1 adoption, an unknown code (a newer core) shows itself. */
export function reportText(i: ReportItem): string {
  if (!i.code) return t('haimport.dash.code.adopted');
  const key = `haimport.dash.code.${i.code}`;
  const text = t(key, { detail: i.detail ?? '' });
  return text === key ? [i.code, i.detail].filter(Boolean).join(': ') : text.replace(/\s*\(\)/g, '').replace(/:\s*$/, '');
}

/** What is not possible first, then replaced, then adopted. */
export const STATUS_RANK: Record<ReportStatus, number> = { impossible: 0, replaced: 1, adopted: 2 };

/** The order the core sends: what is not possible first, then replaced, then adopted; then view, card, path. */
export function sortReport(items: ReportItem[], locale: string): ReportItem[] {
  const c = new Intl.Collator(locale, { sensitivity: 'base', numeric: true });
  return [...items].sort((a, b) => STATUS_RANK[a.status] - STATUS_RANK[b.status] || c.compare(a.view, b.view) || c.compare(a.card, b.card) || (a.path < b.path ? -1 : a.path > b.path ? 1 : 0));
}

/** The default dashboard first, then by title (case-insensitive), then url_path. */
export function sortDashboards(list: HADashboard[], locale: string): HADashboard[] {
  const c = new Intl.Collator(locale, { sensitivity: 'base', numeric: true });
  return [...list].sort((a, b) => Number(b.default) - Number(a.default) || c.compare(a.title, b.title) || (a.url_path < b.url_path ? -1 : a.url_path > b.url_path ? 1 : 0));
}

/** Importable: HA delivered a configuration. */
export const canImportDashboard = (d: HADashboard) => d.error === '';
