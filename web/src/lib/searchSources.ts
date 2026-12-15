import { listAreasWithFloors, listDevices } from './admin/types';
import { buildAdminTree } from './admin-nav';
import { listAutomations } from './automations';
import { settingsRoot, settingsTree } from './components/settings/sections';
import { t } from './i18n';
import { buildNav, type Navigation } from './nav';
import type { PluginUI } from './plugins';
import { pageItems, type SearchItem } from './search';
import { displayName } from './text';

/**
 * Where the search entries come from: only data the app has already (the
 * navigation, the page trees) or loads for its own pages (devices, rooms,
 * automations: the Verwaltung's lists). What the user may not open is not
 * offered: without admin rights there are only dashboards and settings
 * (the device list /devices is in no navigation and has no page per
 * device; the rest of the Verwaltung sends non-admins away).
 */

/** The name a device is shown with (cleaned like everywhere else). */
export const deviceLabel = (d: { name: string }): string => displayName(d.name);

/** Dashboards (visible in the navigation) and pages (Verwaltung only for admins, plus Einstellungen). */
export function staticItems(nav: Navigation | null, plugins: PluginUI[], lang: string, isAdmin: boolean): SearchItem[] {
  const dashboards: SearchItem[] = buildNav(nav, false).main.map((e) => ({
    id: e.href,
    group: 'dashboards',
    label: e.label,
    href: e.href,
    icon: e.icon
  }));
  const pages = isAdmin ? [...pageItems(buildAdminTree(plugins, lang)), ...pageItems(settingsRoot())] : pageItems(settingsTree(plugins, lang));
  return [...dashboards, ...pages];
}

/** The loaded lists; a missing key: not loaded (yet) or failed, so that group stays hidden. */
export interface Sources {
  devices?: SearchItem[];
  rooms?: SearchItem[];
  automations?: SearchItem[];
}

let cache: { user: string; parts: Sources } = { user: '', parts: {} };

/**
 * What an earlier opening loaded for this user. Only for an administrator:
 * without the right that justified loading them the lists are dropped, so
 * they never outlive it.
 */
export function cachedSources(user: string, isAdmin: boolean): Sources {
  if (!isAdmin || !user) {
    clearSourceCache();
    return {};
  }
  return cache.user === user ? { ...cache.parts } : {};
}

/** Forgets everything (sign-out, lost admin rights, another user; tests). */
export function clearSourceCache(): void {
  cache = { user: '', parts: {} };
}

/**
 * Loads devices, rooms and automations (admins only), each on its own: a
 * source that fails leaves only its group out. `onPart` gets every part as
 * soon as it is there; the cache keeps it for the next opening, which shows
 * it at once and refreshes in the background.
 */
export function refreshSources(user: string, isAdmin: boolean, onPart: (p: Sources) => void): Promise<void> {
  if (!isAdmin || !user) {
    clearSourceCache();
    return Promise.resolve();
  }
  if (cache.user !== user) cache = { user, parts: {} };
  const put = (p: Sources) => {
    if (cache.user !== user) return; // another user signed in meanwhile
    Object.assign(cache.parts, p);
    onPart(p);
  };
  const areas = listAreasWithFloors().catch(() => null);
  const rooms = areas.then((r) => {
    if (!r) return;
    const floors = new Map(r.floors.map((f) => [f.id, f.name]));
    put({
      rooms: r.areas.map((a) => ({
        id: a.id,
        group: 'rooms',
        label: a.name,
        sub: (a.floor_id && floors.get(a.floor_id)) || t('search.room'),
        href: '/admin/areas'
      }))
    });
  });
  const devices = Promise.all([listDevices(), areas]).then(([list, r]) => {
    const names = new Map((r?.areas ?? []).map((a) => [a.id, a.name]));
    put({
      devices: list.map((d) => ({
        id: d.id,
        group: 'devices',
        label: deviceLabel(d),
        sub: [d.is_group ? t('search.group_one') : '', d.area_id ? names.get(d.area_id) : '', d.manufacturer].filter(Boolean).join(' · ') || undefined,
        extra: d.model || undefined,
        href: `/admin/devices/${encodeURIComponent(d.id)}`
      }))
    });
  });
  const automations = listAutomations().then((list) =>
    put({
      automations: list.map((a) => ({
        id: a.id,
        group: 'automations',
        label: a.name,
        sub: [t(a.kind === 'state' ? 'search.rule_state' : 'search.rule_event'), t(a.enabled ? 'search.active' : 'search.paused')].join(' · '),
        extra: a.description || undefined,
        href: `/admin/automations/${encodeURIComponent(a.id)}`
      }))
    })
  );
  // every source on its own: a failure hides only that group
  return Promise.allSettled([rooms, devices, automations]).then(() => undefined);
}
