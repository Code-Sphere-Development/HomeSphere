import { writable } from 'svelte/store';
import { request } from './api';
import { followMarketJob, jobFailed, listInstalledPackages, marketUpdates, packageName, updatePackage, type PackageType } from './market';
import { localized, type LocalizedText } from './plugins';
import { t } from './i18n';

/**
 * Updates of plugins, widgets and packages for the banner on the Verwaltung.
 * Three sources: market packages (an update is a job), plugins and widgets
 * installed from GitHub (an update is one synchronous request).
 */
export type UpdateKind = 'market' | 'plugin-github' | 'widget-github';

export interface UpdateItem {
  kind: UpdateKind;
  /** Type of a market package (plugin, widget, app); 'plugin'/'widget' for the GitHub kinds. */
  type: PackageType;
  id: string;
  name: string;
  installed: string;
  available: string;
}

/** The pending updates (core update excluded); read by the banner. */
export const pendingUpdates = writable<UpdateItem[]>([]);

interface GitHubInfo {
  update_available: boolean;
  latest_version?: string;
  latest_tag?: string;
}

const ghVersion = (g: GitHubInfo) => g.latest_version || g.latest_tag || '';

/** By name (case-insensitive, numeric), then kind and ID: an explicit order. */
export function sortUpdates(items: UpdateItem[], lang: string): UpdateItem[] {
  const c = new Intl.Collator(lang, { sensitivity: 'base', numeric: true });
  return [...items].sort((a, b) => c.compare(a.name, b.name) || a.kind.localeCompare(b.kind) || a.id.localeCompare(b.id));
}

/** A source that fails (no marketplace, no GitHub list) just adds nothing. */
async function orNone<T>(p: Promise<T[]>): Promise<T[]> {
  try {
    return await p;
  } catch {
    return [];
  }
}

export async function loadUpdates(lang: string): Promise<UpdateItem[]> {
  const [market, plugins, widgets] = await Promise.all([
    orNone(listInstalledPackages()),
    orNone(request<{ plugins: { id: string; name: LocalizedText; version: string; github?: GitHubInfo }[] }>('GET', '/admin/plugins').then((r) => r.plugins ?? [])),
    orNone(request<{ widgets: { id: string; title: LocalizedText; version: string; github?: GitHubInfo }[] }>('GET', '/admin/widgets').then((r) => r.widgets ?? []))
  ]);
  const items: UpdateItem[] = [];
  for (const p of market) {
    if (p.update_available) items.push({ kind: 'market', type: p.type, id: p.id, name: packageName(p, lang), installed: p.version, available: p.update_version });
  }
  for (const p of plugins) {
    if (p.github?.update_available) items.push({ kind: 'plugin-github', type: 'plugin', id: p.id, name: localized(p.name, lang) || p.id, installed: p.version, available: ghVersion(p.github) });
  }
  for (const w of widgets) {
    if (w.github?.update_available) items.push({ kind: 'widget-github', type: 'widget', id: w.id, name: localized(w.title, lang) || w.id, installed: w.version, available: ghVersion(w.github) });
  }
  return sortUpdates(items, lang);
}

/** Reloads the list and the counter of the Verwaltung entry. */
export async function reloadUpdates(lang: string): Promise<void> {
  const items = await loadUpdates(lang);
  pendingUpdates.set(items);
  marketUpdates.set(items.length);
}

/** An install job that ended failed: the message is meant for display. */
export class UpdateFailed extends Error {}

/** Installs one update; throws UpdateFailed (job failed) or the request's error. */
export async function applyUpdate(item: UpdateItem, signal?: AbortSignal): Promise<void> {
  if (item.kind === 'plugin-github') {
    await request('POST', `/admin/plugins/${encodeURIComponent(item.id)}/github/update`);
    return;
  }
  if (item.kind === 'widget-github') {
    await request('POST', `/admin/widgets/${encodeURIComponent(item.id)}/github/update`);
    return;
  }
  const id = await updatePackage(item.type, item.id, item.available);
  const j = await followMarketJob(id, undefined, 1000, signal);
  if (j && jobFailed(j)) throw new UpdateFailed(t('market.job.failed', { error: j.error || '' }));
}
