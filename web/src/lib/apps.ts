import { ApiError, request } from './api';
import type { AccessEntry } from './admin/access';

export type { AccessEntry };

export type AppStatus = 'up' | 'down' | 'unknown';

/** The user-side app view of GET /apps (internal/api apps handlers). */
export interface AppItem {
  id: string;
  slug: string;
  name: string;
  icon: string;
  open_mode: 'frame' | 'tab';
  status: AppStatus;
}

/** GET /apps: the apps the user may open, in display order (the core sorts them). */
export async function listApps(): Promise<AppItem[]> {
  const res = await request<{ apps: AppItem[] | null }>('GET', '/apps');
  return res.apps ?? [];
}

/** POST /apps/{id}/launch: a fresh single-use launch URL; never reuse it. */
export async function launchApp(id: string, next?: string): Promise<string> {
  const body = next === undefined ? {} : { next };
  const res = await request<{ url: string }>('POST', `/apps/${encodeURIComponent(id)}/launch`, body);
  return res.url;
}

/**
 * The same rule as the backend: a local absolute path only. Anything that
 * does not start with "/", starts with "//" or "/\", or contains a control
 * character (< 0x20, 0x7f) becomes "/".
 */
export function safeNext(s: string): string {
  if (!s.startsWith('/') || s.startsWith('//') || s.startsWith('/\\')) return '/';
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i);
    if (c < 0x20 || c === 0x7f) return '/';
  }
  return s;
}

// --- Administration (internal/api app_handlers.go, supervisor_handlers.go) ---

/** An item of GET /admin/apps, in the API's display order. */
export interface AdminApp {
  id: string;
  slug: string;
  name: string;
  icon: string;
  kind: 'external' | 'installed';
  upstream_url: string;
  tls_skip_verify: boolean;
  open_mode: 'frame' | 'tab';
  port: number;
  hostname: string;
  catalog_id: string;
  position: number;
  origin: string;
  port_busy: boolean;
  status: AppStatus;
  access: AccessEntry[];
}

/** Fields of POST/PATCH /admin/apps. */
export interface AppInput {
  name: string;
  icon: string;
  upstream_url: string;
  tls_skip_verify: boolean;
  open_mode: 'frame' | 'tab';
  port: number;
  hostname: string;
}

export async function adminListApps(): Promise<AdminApp[]> {
  const res = await request<{ apps: AdminApp[] | null }>('GET', '/admin/apps');
  return res.apps ?? [];
}

export const createApp = (body: AppInput) => request('POST', '/admin/apps', body);
export const updateApp = (id: string, body: Partial<AppInput>) => request('PATCH', `/admin/apps/${encodeURIComponent(id)}`, body);
export const deleteApp = (id: string) => request('DELETE', `/admin/apps/${encodeURIComponent(id)}`);
/** PUT /admin/apps/order with the full id list. */
export const setAppOrder = (ids: string[]) => request('PUT', '/admin/apps/order', { ids });
export const setAppAccess = (id: string, entries: AccessEntry[]) => request('PUT', `/admin/apps/${encodeURIComponent(id)}/access`, entries);

/** The request fields a validation error ("invalid: upstream_url") can name. */
export const APP_FIELDS = ['name', 'icon', 'upstream_url', 'open_mode', 'port', 'hostname'] as const;
export type AppField = (typeof APP_FIELDS)[number];

/** The field a 400 invalid_input of the app endpoints names, or null (other error). */
export function appInvalidField(e: unknown): AppField | null {
  if (!(e instanceof ApiError) || e.code !== 'invalid_input') return null;
  const m = /^invalid: (\w+)$/.exec(e.message ?? '');
  return m && (APP_FIELDS as readonly string[]).includes(m[1]) ? (m[1] as AppField) : null;
}

export interface CatalogEntry {
  id: string;
  name: string;
  description: { de: string; en: string };
  icon: string;
  image: string;
  web_port: number;
  memory_mb: number;
}

export interface InstalledApp {
  catalog_id: string;
  name: string;
  state: string;
  image: string;
  host_port: number;
  update_available: boolean;
  updating?: boolean;
}

export interface SupervisorInfo {
  available: boolean;
  status: { docker: boolean; docker_version?: string; reason?: string };
  catalog: CatalogEntry[];
}

/** GET /admin/supervisor; null when there is no supervisor (503 supervisor_unavailable). */
export async function getSupervisor(): Promise<SupervisorInfo | null> {
  try {
    const s = await request<SupervisorInfo>('GET', '/admin/supervisor');
    return { ...s, catalog: s.catalog ?? [] };
  } catch (e) {
    if (e instanceof ApiError && e.status === 503 && e.code === 'supervisor_unavailable') return null;
    throw e;
  }
}

export async function listInstalled(): Promise<InstalledApp[]> {
  const res = await request<{ apps: InstalledApp[] | null }>('GET', '/admin/supervisor/apps');
  return res.apps ?? [];
}

export type AppAction = 'start' | 'stop' | 'restart' | 'update';

/** Starts an install job; resolves to its id. */
export async function installApp(catalogId: string): Promise<string> {
  return (await request<{ job_id: string }>('POST', '/admin/supervisor/apps', { catalog_id: catalogId })).job_id;
}

export async function appAction(catalogId: string, action: AppAction): Promise<string> {
  return (await request<{ job_id: string }>('POST', `/admin/supervisor/apps/${encodeURIComponent(catalogId)}/${action}`)).job_id;
}

/** Removes an installed app: a job id, or null when only an orphaned record was left (200 {removed:true}). */
export async function removeInstalled(catalogId: string, deleteData: boolean): Promise<string | null> {
  const res = await request<{ job_id?: string; removed?: boolean }>(
    'DELETE',
    `/admin/supervisor/apps/${encodeURIComponent(catalogId)}?delete_data=${deleteData}`
  );
  return res.job_id ?? null;
}

/** The last lines of the app's log; plain text, never HTML. */
export async function appLogs(catalogId: string, tail = 200): Promise<string[]> {
  const res = await request<{ lines: string[] | null }>('GET', `/admin/supervisor/apps/${encodeURIComponent(catalogId)}/logs?tail=${tail}`);
  return res.lines ?? [];
}

export interface Job {
  id: string;
  state: 'running' | 'done' | 'failed';
  step?: string;
  result?: string;
  error?: string;
}

export const getJob = (id: string) => request<Job>('GET', `/admin/supervisor/jobs/${encodeURIComponent(id)}`);

/**
 * Polls a job every `intervalMs` (1 s) until it is done or failed and
 * resolves to its final state. onUpdate sees every answer (the step). The
 * signal is checked before each poll and before every callback; an aborted
 * follow resolves to null without calling onUpdate again.
 */
export async function followJob(id: string, onUpdate?: (j: Job) => void, intervalMs = 1000, signal?: AbortSignal): Promise<Job | null> {
  for (;;) {
    if (signal?.aborted) return null;
    const j = await getJob(id);
    if (signal?.aborted) return null;
    onUpdate?.(j);
    if (j.state !== 'running') return j;
    await new Promise((r) => setTimeout(r, intervalMs));
  }
}
