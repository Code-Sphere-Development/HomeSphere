import { writable } from 'svelte/store';
import { API_BASE, ApiError, request } from './api';
import type { Area, Device } from './devices';
import { errorMessage } from './errors';
import { t } from './i18n';
import { localized, type LocalizedText } from './plugins';

/**
 * The marketplace (internal/api/market_handlers.go, all under
 * /admin/market): sources, the merged package list, installed packages
 * and install jobs; plus the slot step of marketplace dashboard templates.
 */

export type PackageType = 'plugin' | 'widget' | 'template' | 'app';
export const PACKAGE_TYPES: PackageType[] = ['plugin', 'widget', 'template', 'app'];
export type PackageSort = 'name' | 'rating' | 'updated';

/** sourceView. */
export interface MarketSource {
  id: string;
  name: string;
  url: string;
  public_key: string;
  key_id: string;
  enabled: boolean;
  prerelease: boolean;
  official: boolean;
  serial: number;
  fetched_at: string | null;
  checked_at: string | null;
  last_error: string;
  /** The index comes over plain HTTP: signed, but readable on the way. */
  insecure_http: boolean;
}

export interface PackageVersion {
  version: string;
  released: string;
  min_platform: string;
  changelog: LocalizedText | null;
  platforms: string[];
  compatible: boolean;
  /** Reason key (min_platform, no_artifact) if not compatible. */
  incompatible: string;
}

export interface PackageRating {
  average: number;
  count: number;
  url: string;
  /** Who rated: the source, not the platform. */
  source: string;
}

export interface PackageRef {
  type: PackageType;
  id: string;
}

/** packageView: a package of one source merged with the local state. */
export interface MarketPackage {
  source: string;
  source_name: string;
  source_key_id: string;
  insecure_http: boolean;
  type: PackageType;
  id: string;
  name: LocalizedText | null;
  summary: LocalizedText | null;
  description: LocalizedText | null;
  author: string;
  license: string;
  homepage: string;
  icon: string;
  screenshots: string[];
  rating: PackageRating | null;
  requires: PackageRef[];
  latest: PackageVersion;
  compatible: boolean;
  incompatible: string;
  installed: { version: string; previous_version: string; state: string; error: string } | null;
  update_available: boolean;
  update_version: string;
  /** The detail endpoint only. */
  versions?: PackageVersion[];
}

/** installedView. */
export interface InstalledPackage {
  type: PackageType;
  id: string;
  source: string;
  source_name: string;
  name: LocalizedText;
  icon: string;
  version: string;
  previous_version: string;
  state: string;
  error: string;
  update_available: boolean;
  update_version: string;
  /** A plugin keeps crashing after its update: offer the previous version. */
  crashing: boolean;
  installed_at: string;
  updated_at: string;
}

/** market.ManifestSummary: what a plugin brings, confirmed before installing. */
export interface ManifestSummary {
  version: string;
  pages: { id: string; title: LocalizedText | null }[];
  widgets: { type: string; title: LocalizedText | null }[];
  actions: { id: string; min: string }[];
  mqtt_topics: string[];
  runtime: string;
  needs: string[];
}

/** marketJobView. */
export interface MarketJob {
  id: string;
  type: PackageType;
  package_id: string;
  step: 'download' | 'verify' | 'extract' | 'activate' | 'done' | 'failed' | string;
  error: string;
  done: boolean;
  started_at: string;
}

const enc = encodeURIComponent;
const BASE = '/admin/market';

// --- Sources ---

export async function listSources(): Promise<MarketSource[]> {
  return (await request<{ sources: MarketSource[] | null }>('GET', `${BASE}/sources`)).sources ?? [];
}

/** The sources, or [] when the core runs without the marketplace (404). */
export async function listSourcesOrNone(): Promise<MarketSource[]> {
  try {
    return await listSources();
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) return [];
    throw e;
  }
}

/** POST /sources: the core fetches and verifies the index first (400 source_check_failed). */
export const addSource = (name: string, url: string, publicKey: string) =>
  request<MarketSource>('POST', `${BASE}/sources`, { name, url, public_key: publicKey });

export const patchSource = (id: string, patch: Partial<Pick<MarketSource, 'name' | 'enabled' | 'prerelease' | 'public_key'>>) =>
  request<MarketSource>('PATCH', `${BASE}/sources/${enc(id)}`, patch);

export const removeSource = (id: string) => request<void>('DELETE', `${BASE}/sources/${enc(id)}`);

/** Fetches one source now; a failed fetch is 502 source_error with the reason (kept with the source). */
export const refreshSource = (id: string) => request<MarketSource>('POST', `${BASE}/sources/${enc(id)}/refresh`);

export async function refreshAllSources(): Promise<MarketSource[]> {
  return (await request<{ sources: MarketSource[] | null }>('POST', `${BASE}/refresh`)).sources ?? [];
}

// --- Packages ---

export async function listPackages(filter: { type?: PackageType | ''; q?: string; sort?: PackageSort } = {}): Promise<MarketPackage[]> {
  const p = new URLSearchParams();
  if (filter.type) p.set('type', filter.type);
  if (filter.q?.trim()) p.set('q', filter.q.trim());
  if (filter.sort && filter.sort !== 'name') p.set('sort', filter.sort);
  const qs = p.toString();
  return (await request<{ packages: MarketPackage[] | null }>('GET', `${BASE}/packages${qs ? `?${qs}` : ''}`)).packages ?? [];
}

export const getPackage = (source: string, type: string, id: string) =>
  request<MarketPackage>('GET', `${BASE}/packages/${enc(source)}/${enc(type)}/${enc(id)}`);

/** The page of a package. */
export const packageHref = (p: { source: string; type: string; id: string }) => `/admin/market/${enc(p.source)}/${enc(p.type)}/${enc(p.id)}`;

export async function listInstalledPackages(): Promise<InstalledPackage[]> {
  return (await request<{ installed: InstalledPackage[] | null }>('GET', `${BASE}/installed`)).installed ?? [];
}

/** Dry run of a plugin install: downloads, checks and stages it and answers what it brings. */
export async function prepareInstall(source: string, type: PackageType, id: string, version = ''): Promise<ManifestSummary> {
  return (await request<{ summary: ManifestSummary }>('POST', `${BASE}/installed`, { source, type, id, version, dry_run: true })).summary;
}

/** Starts an install job; resolves to its id (409 busy while another one runs). */
export async function installPackage(source: string, type: PackageType, id: string, version = ''): Promise<string> {
  return (await request<{ job_id: string }>('POST', `${BASE}/installed`, { source, type, id, version })).job_id;
}

/** Update to `version`, or without one to the newest compatible version of the package's own source. */
export async function updatePackage(type: PackageType, id: string, version = ''): Promise<string> {
  const body = version ? { version } : undefined;
  return (await request<{ job_id: string }>('POST', `${BASE}/installed/${enc(type)}/${enc(id)}/update`, body)).job_id;
}

export async function rollbackPackage(type: PackageType, id: string): Promise<string> {
  return (await request<{ job_id: string }>('POST', `${BASE}/installed/${enc(type)}/${enc(id)}/rollback`)).job_id;
}

/** purge: a plugin's data and configuration go, too. */
export async function removePackage(type: PackageType, id: string, purge: boolean): Promise<string> {
  return (await request<{ job_id: string }>('DELETE', `${BASE}/installed/${enc(type)}/${enc(id)}?purge=${purge}`)).job_id;
}

export const getMarketJob = (id: string, signal?: AbortSignal) => request<MarketJob>('GET', `${BASE}/jobs/${enc(id)}`, undefined, { signal });

/**
 * Polls a market job every `intervalMs` until it is done (step done or
 * failed) and resolves to its final state; the same contract as
 * followJob in apps.ts: an aborted follow resolves to null without
 * calling onUpdate again.
 */
export async function followMarketJob(id: string, onUpdate?: (j: MarketJob) => void, intervalMs = 1000, signal?: AbortSignal): Promise<MarketJob | null> {
  for (;;) {
    if (signal?.aborted) return null;
    let j: MarketJob;
    try {
      j = await getMarketJob(id, signal); // aborting cancels the pending request
    } catch (e) {
      if (signal?.aborted) return null;
      throw e;
    }
    if (signal?.aborted) return null;
    onUpdate?.(j);
    if (j.done) return j;
    // The pause ends early when the follow is aborted (page left).
    await new Promise<void>((resolve) => {
      const timer = setTimeout(done, intervalMs);
      function done() {
        clearTimeout(timer);
        signal?.removeEventListener('abort', done);
        resolve();
      }
      signal?.addEventListener('abort', done, { once: true });
    });
  }
}

export const jobFailed = (j: MarketJob) => j.step === 'failed' || j.error !== '';

/** Codes whose message names the reason (redacted address, HTTP status, signature, size, overlapping topics). */
const REASON_CODES = new Set(['source_check_failed', 'source_error', 'artifact_invalid', 'source_unreachable', 'topic_conflict']);

/** The translated error of a marketplace call; for fetch and package problems with the core's reason. */
export function marketError(e: unknown): string {
  const msg = errorMessage(e);
  if (e instanceof ApiError && REASON_CODES.has(e.code) && e.message && e.message !== e.code) return t('market.reason', { message: msg, reason: e.message });
  return msg;
}

// --- Ordering and display ---

export const packageName = (p: { name: LocalizedText | null; id: string }, lang: string) => localized(p.name ?? undefined, lang) || p.id;

/** A tie-break that keeps the order total, as the core does: source, type, id. */
function tieBreak(a: MarketPackage, b: MarketPackage): number {
  return a.source.localeCompare(b.source) || a.type.localeCompare(b.type) || a.id.localeCompare(b.id);
}

/**
 * The order of the core's package list (for re-sorting on the client):
 * name A–Z in the user's language (default); rating: average, then count
 * descending; updated: newest release first; both then by name.
 */
export function sortPackages(list: MarketPackage[], sort: PackageSort, lang: string): MarketPackage[] {
  const coll = new Intl.Collator(lang, { sensitivity: 'base', numeric: true });
  const byName = (a: MarketPackage, b: MarketPackage) => coll.compare(packageName(a, lang), packageName(b, lang)) || tieBreak(a, b);
  const avg = (p: MarketPackage) => p.rating?.average ?? 0;
  const cnt = (p: MarketPackage) => p.rating?.count ?? 0;
  return [...list].sort((a, b) => {
    if (sort === 'rating') {
      const d = avg(b) - avg(a) || cnt(b) - cnt(a);
      if (d !== 0) return d;
    } else if (sort === 'updated') {
      const ar = a.latest.released;
      const br = b.latest.released;
      if (ar !== br) return ar < br ? 1 : -1;
    }
    return byName(a, b);
  });
}

/**
 * Whether an installed package needs attention: an update is available or
 * a plugin keeps crashing after its update (rollback offered). These come
 * first in the list (sortInstalled and the table's default sort).
 */
export const needsAttention = (p: Pick<InstalledPackage, 'update_available' | 'crashing'>) => p.update_available || p.crashing;

/** Installed packages: those needing attention (needsAttention) first, then by name. */
export function sortInstalled(list: InstalledPackage[], lang: string): InstalledPackage[] {
  const coll = new Intl.Collator(lang, { sensitivity: 'base', numeric: true });
  return [...list].sort(
    (a, b) =>
      Number(needsAttention(b)) - Number(needsAttention(a)) ||
      coll.compare(packageName(a, lang), packageName(b, lang)) ||
      a.type.localeCompare(b.type) ||
      a.id.localeCompare(b.id)
  );
}

/** The status plaque of a package; never shown by colour alone (the badge carries the word). */
export type PackageStatus = 'update' | 'failed' | 'installed' | 'incompatible' | null;

export function packageStatus(p: Pick<MarketPackage, 'installed' | 'update_available' | 'compatible'>): PackageStatus {
  if (p.installed) {
    if (p.installed.state === 'failed') return 'failed';
    return p.update_available ? 'update' : 'installed';
  }
  return p.compatible ? null : 'incompatible';
}

/** What the confirmation before a plugin install lists, in the manifest's order. */
export interface Confirmation {
  pages: string[];
  widgets: string[];
  actions: { id: string; level: string }[];
  mqtt: string[];
  runtime: string;
  needs: string[];
}

export function confirmationItems(s: ManifestSummary, lang: string): Confirmation {
  return {
    pages: (s.pages ?? []).map((p) => localized(p.title ?? undefined, lang) || p.id),
    widgets: (s.widgets ?? []).map((w) => localized(w.title ?? undefined, lang) || w.type),
    // A missing level is the manifest's default (admin).
    actions: (s.actions ?? []).map((a) => ({ id: a.id, level: a.min || 'admin' })),
    mqtt: s.mqtt_topics ?? [],
    runtime: s.runtime ?? '',
    needs: s.needs ?? []
  };
}

/**
 * Where a plugin or widget package came from, for the admin lists:
 * "Marktplatz (<source>)", bundled, placed by hand or uploaded.
 */
export function originLabel(origin: string, sourceId: string, sources: Pick<MarketSource, 'id' | 'name'>[]): string {
  if (origin === 'market') return t('market.origin.market', { source: sources.find((s) => s.id === sourceId)?.name || sourceId });
  const key = `market.origin.${origin}`;
  const s = t(key);
  return s === key ? origin : s;
}

/**
 * A publisher's link (homepage, rating page) only if it is an absolute
 * http(s) URL; anything else (javascript:, data:, relative) is not shown.
 * The core filters these already; this is the second line.
 */
export function safeHttpUrl(u: string | null | undefined): string | undefined {
  if (!u) return undefined;
  try {
    const url = new URL(u);
    return url.protocol === 'http:' || url.protocol === 'https:' ? url.href : undefined;
  } catch {
    return undefined; // relative or malformed
  }
}

const MEDIA_PREFIX = `${API_BASE}/admin/market/media/`;

/** A package image only from the core's own media route (same origin, no traversal). */
export function safeMediaUrl(u: string | null | undefined): string | undefined {
  if (!u || !u.startsWith(MEDIA_PREFIX) || u.includes('..') || u.includes('\\') || /[\s?#]/.test(u)) return undefined;
  return u;
}

/** Whether an address would be fetched over plain HTTP (the form's hint). */
export function insecureURL(url: string): boolean {
  return /^http:\/\//i.test(url.trim());
}

/** Rollback exists for everything but templates, and only with a previous version. */
export const canRollback = (p: { type: PackageType; previous_version: string }) => p.type !== 'template' && p.previous_version !== '';

/** SemVer order (major.minor.patch, a pre-release before its release); unparsable parts compare as text. */
export function compareSemver(a: string, b: string): number {
  const parse = (v: string) => {
    const [core, pre = ''] = v.replace(/^v/, '').split('+')[0].split(/-(.*)/s);
    return { nums: core.split('.').map((n) => Number.parseInt(n, 10) || 0), pre };
  };
  const x = parse(a);
  const y = parse(b);
  for (let i = 0; i < Math.max(x.nums.length, y.nums.length, 3); i++) {
    const d = (x.nums[i] ?? 0) - (y.nums[i] ?? 0);
    if (d !== 0) return Math.sign(d);
  }
  if (x.pre === y.pre) return 0;
  if (!x.pre) return 1;
  if (!y.pre) return -1;
  const xs = x.pre.split('.');
  const ys = y.pre.split('.');
  for (let i = 0; i < Math.max(xs.length, ys.length); i++) {
    if (xs[i] === undefined) return -1;
    if (ys[i] === undefined) return 1;
    const xn = /^\d+$/.test(xs[i]);
    const yn = /^\d+$/.test(ys[i]);
    const d = xn && yn ? Number(xs[i]) - Number(ys[i]) : xn ? -1 : yn ? 1 : xs[i].localeCompare(ys[i]);
    if (d !== 0) return Math.sign(d);
  }
  return 0;
}

/**
 * The label of the rollback button. After a rollback the core swaps the
 * versions, so the "previous" one can be the newer: then it reads
 * "Wieder auf <version>" instead of "Zurück auf <version>".
 */
export function rollbackLabel(p: { version: string; previous_version: string }): string {
  const key = compareSemver(p.previous_version, p.version) > 0 ? 'market.actions.roll_forward' : 'market.actions.rollback';
  return t(key, { version: p.previous_version });
}

/** Removing may also delete data for plugins (data, configuration) and apps (volumes). */
export const hasData = (type: PackageType) => type === 'plugin' || type === 'app';

// --- The update counter (Verwaltung › Erweiterungen › Marktplatz) ---

/** Available updates of installed packages; 0 without the marketplace. */
export const marketUpdates = writable(0);

export async function reloadMarketUpdates(): Promise<void> {
  try {
    marketUpdates.set((await listInstalledPackages()).filter((p) => p.update_available).length);
  } catch {
    marketUpdates.set(0); // no marketplace (404) or not reachable: no counter
  }
}

// --- Template slots (POST /admin/dashboards with template + slots) ---

/** dashboards.Slot of a marketplace template. */
export interface TemplateSlot {
  id: string;
  kind: 'capability' | 'device' | 'area';
  capability_type?: string;
  label: LocalizedText;
  optional: boolean;
}

/** templateView of GET /dashboards/templates. */
export interface DashboardTemplate {
  id: string;
  title: string;
  titles?: LocalizedText;
  icon: string;
  available: boolean;
  exists: boolean;
  source: 'builtin' | 'market';
  slots?: TemplateSlot[];
}

export interface SlotOption {
  id: string;
  label: string;
}

/**
 * What can fill a slot: areas by name; devices by area name, then device
 * name; capabilities (of the slot's type, if it names one) by area,
 * device and capability name. Groups are devices, too.
 */
export function slotOptions(slot: TemplateSlot, devices: Device[], areas: Area[], lang: string): SlotOption[] {
  const coll = new Intl.Collator(lang, { sensitivity: 'base', numeric: true });
  const cmp = (a: string[], b: string[]) => {
    for (let i = 0; i < a.length; i++) {
      const c = coll.compare(a[i] ?? '', b[i] ?? '');
      if (c !== 0) return c;
    }
    return 0;
  };
  const sortBy = <T>(list: T[], key: (x: T) => string[], label: (x: T) => string, id: (x: T) => string): SlotOption[] =>
    list
      .map((x) => ({ k: key(x), o: { id: id(x), label: label(x) } }))
      .sort((a, b) => cmp(a.k, b.k) || a.o.id.localeCompare(b.o.id))
      .map((x) => x.o);
  const join = (parts: string[]) => parts.filter(Boolean).join(' · ');
  if (slot.kind === 'area') return sortBy(areas, (a) => [a.name], (a) => a.name, (a) => a.id);
  if (slot.kind === 'device')
    return sortBy(devices, (d) => [d.area?.name ?? '', d.name], (d) => join([d.area?.name ?? '', d.name]), (d) => d.id);
  const caps = devices.flatMap((d) =>
    d.capabilities.filter((c) => !slot.capability_type || c.type === slot.capability_type).map((c) => ({ d, c }))
  );
  const capName = (x: { c: Device['capabilities'][number] }) => x.c.name || x.c.key;
  return sortBy(
    caps,
    (x) => [x.d.area?.name ?? '', x.d.name, capName(x)],
    (x) => join([x.d.area?.name ?? '', x.d.name, capName(x)]),
    (x) => x.c.id
  );
}

/** The required slots that have no assignment yet (the slot step may not finish before). */
export function missingSlots(slots: TemplateSlot[], assigned: Record<string, string>): TemplateSlot[] {
  return slots.filter((s) => !s.optional && !assigned[s.id]);
}

/** The assignment to send: empty (skipped optional) slots left out. */
export function slotAssignment(slots: TemplateSlot[], assigned: Record<string, string>): Record<string, string> {
  const out: Record<string, string> = {};
  for (const s of slots) if (assigned[s.id]) out[s.id] = assigned[s.id];
  return out;
}

/** The address of the template export of a dashboard (a file download). */
export const templateExportHref = (dashboardId: string) => `${API_BASE}/dashboards/${enc(dashboardId)}/template`;
