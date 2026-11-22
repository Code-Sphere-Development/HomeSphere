import { request } from './api';
import { appIcons, iconPath } from './icons';
import type { AppItem, AppStatus } from './apps';
import { t } from './i18n';
import { localized, type PluginUI } from './plugins';

/** navItemView of internal/api/dashboard_handlers.go. */
export interface NavItem {
  dashboard_id: string;
  slug: string;
  title: string;
  icon: string;
  nav_icon: string;
  visible: boolean;
  position: number;
}

/** navigationView: items in navigation order (the core sorts them). */
export interface Navigation {
  items: NavItem[];
  start_dashboard_id: string | null;
}

/**
 * GET /me/navigation for a client; clientId "" reads the user's settings
 * for all their clients. The parameter is always sent explicitly.
 */
export async function loadNavigation(clientId: string): Promise<Navigation> {
  return request<Navigation>('GET', `/me/navigation?client_id=${encodeURIComponent(clientId)}`);
}

export interface NavEntry {
  href: string;
  label: string;
  icon: string;
  /** Apps only: the health dot. */
  status?: AppStatus;
}

export interface NavModel {
  /** Visible dashboards in navigation order, then the device list. */
  main: NavEntry[];
  /** Plugin pages, under their plugin (only what the user may use). */
  plugins: { id: string; name: string; entries: NavEntry[] }[];
  /** Apps in API order, after the dashboards; empty = no section. */
  apps: NavEntry[];
  /** Administration (admins only) and settings. */
  tail: NavEntry[];
}

export function buildNav(nav: Navigation | null, plugins: PluginUI[], isAdmin: boolean, lang: string, apps: AppItem[] = []): NavModel {
  const main: NavEntry[] = (nav?.items ?? [])
    .filter((it) => it.visible)
    .map((it) => ({
      href: `/d/${encodeURIComponent(it.slug)}`,
      label: it.title,
      icon: iconPath(it.nav_icon || it.icon, null) // nav icon, else the dashboard icon
    }));
  main.push({ href: '/devices', label: t('nav.devices'), icon: appIcons.devices });
  const pluginGroups = plugins
    .filter((p) => p.pages.length > 0)
    .map((p) => ({
      id: p.plugin_id,
      name: localized(p.name, lang) || p.plugin_id,
      entries: p.pages.map((pg) => ({
        href: `/p/${encodeURIComponent(p.plugin_id)}/${encodeURIComponent(pg.id)}`,
        label: localized(pg.title, lang) || pg.id,
        icon: pg.icon ? iconPath(pg.icon, null) : appIcons.plugin
      }))
    }));
  const tail: NavEntry[] = [];
  if (isAdmin) tail.push({ href: '/admin', label: t('nav.admin'), icon: appIcons.admin });
  tail.push({ href: '/settings', label: t('nav.settings'), icon: appIcons.settings });
  const appEntries: NavEntry[] = apps.map((a) => ({
    href: `/apps/${encodeURIComponent(a.slug)}`,
    label: a.name,
    icon: a.icon ? iconPath(a.icon, null) : appIcons.app,
    status: a.status
  }));
  return { main, plugins: pluginGroups, apps: appEntries, tail };
}

/**
 * All entries in one list for the phone bar. Apps come last so they never
 * push dashboards or settings out of the bar; they land under "Mehr".
 */
export function flatEntries(m: NavModel): NavEntry[] {
  return [...m.main, ...m.plugins.flatMap((p) => p.entries), ...m.tail, ...m.apps];
}

/**
 * The phone's bottom bar: at most max entries; if there are more, the rest
 * goes behind a "Mehr" entry (shown in addition).
 */
export function splitBottomBar(entries: NavEntry[], max = 5): { bar: NavEntry[]; more: NavEntry[] } {
  return { bar: entries.slice(0, max), more: entries.slice(max) };
}

/** Where "/" leads: the start dashboard, else the first one, else the device list. */
export function startPath(nav: Navigation | null): string {
  const items = nav?.items ?? [];
  const start = items.find((it) => it.dashboard_id === nav?.start_dashboard_id);
  const target = start ?? items.find((it) => it.visible) ?? items[0];
  return target ? `/d/${encodeURIComponent(target.slug)}` : '/devices';
}

/** Whether href is the current page (or a page below it). */
export function isActive(href: string, path: string): boolean {
  return path === href || path.startsWith(href + '/');
}

/** list with the element at from moved to index to (a new array). */
export function moveItem<T>(list: T[], from: number, to: number): T[] {
  if (from < 0 || from >= list.length || to < 0 || to >= list.length || from === to) return list;
  const out = [...list];
  const [it] = out.splice(from, 1);
  out.splice(to, 0, it);
  return out;
}

/** PUT /me/navigation and /me/start; clientId null = for all the user's clients. */
export async function saveNavigation(
  clientId: string | null,
  items: { dashboard_id: string; visible: boolean }[],
  startDashboardId: string | null
): Promise<Navigation> {
  await request('PUT', '/me/navigation', {
    client_id: clientId,
    items: items.map((it, i) => ({ dashboard_id: it.dashboard_id, visible: it.visible, position: i }))
  });
  return request<Navigation>('PUT', '/me/start', { client_id: clientId, dashboard_id: startDashboardId });
}

/** Clears the navigation and start dashboard of one scope, so they inherit again. */
export async function resetNavigation(clientId: string | null): Promise<Navigation> {
  return saveNavigation(clientId, [], null);
}
