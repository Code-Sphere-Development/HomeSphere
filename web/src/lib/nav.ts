import { request } from './api';
import { appIcons, iconPath, namedIcon } from './icons';
import type { AppItem, AppStatus } from './apps';
import { t } from './i18n';
import { isAdminPath } from './admin-nav';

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
  /** Verwaltung only: available marketplace updates (0 or absent: none). */
  updates?: number;
}

/**
 * The main navigation is for the dashboards (and the apps the user may
 * open). Everything that sets the home up — the device list, the
 * administration, the plugin pages — is under "Verwaltung" (admin-nav.ts);
 * the user's own settings under "Einstellungen".
 */
export interface NavModel {
  /** Visible dashboards in navigation order. */
  main: NavEntry[];
  /** Apps in API order, after the dashboards; empty = no section. */
  apps: NavEntry[];
  /** Administration (admins only) and settings. */
  tail: NavEntry[];
}

/** updates: available marketplace updates, counted on Verwaltung. */
export function buildNav(nav: Navigation | null, isAdmin: boolean, apps: AppItem[] = [], updates = 0): NavModel {
  const main: NavEntry[] = (nav?.items ?? [])
    .filter((it) => it.visible)
    .map((it) => ({
      href: `/d/${encodeURIComponent(it.slug)}`,
      label: it.title,
      icon: iconPath(it.nav_icon || it.icon, null) // nav icon, else the dashboard icon
    }));
  const tail: NavEntry[] = [];
  if (isAdmin) tail.push({ href: '/admin', label: t('nav.admin'), icon: appIcons.admin, ...(updates > 0 ? { updates } : {}) });
  tail.push({ href: '/settings', label: t('nav.settings'), icon: appIcons.settings });
  const appEntries: NavEntry[] = apps.map((a) => ({
    href: `/apps/${encodeURIComponent(a.slug)}`,
    label: a.name,
    icon: namedIcon(a.icon) ?? appIcons.app,
    status: a.status
  }));
  return { main, apps: appEntries, tail };
}

/**
 * All entries in one list for the phone bar. Apps come last so they never
 * push dashboards or settings out of the bar; they land under "Mehr".
 */
export function flatEntries(m: NavModel): NavEntry[] {
  return [...m.main, ...m.tail, ...m.apps];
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

/** Whether a navigation entry is current: "Verwaltung" covers its whole hub (device list and plugin pages, too). */
export function entryActive(e: NavEntry, path: string): boolean {
  return e.href === '/admin' ? isAdminPath(path) : isActive(e.href, path);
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
