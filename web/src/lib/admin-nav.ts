import { ADMIN_GROUPS } from './admin/sections';
import { t } from './i18n';
import { appIcons, namedIcon } from './icons';
import { localized, type PluginUI } from './plugins';

/**
 * The Verwaltung hub (admins only): the administration areas by group, the
 * device list, and the plugin pages ("Integrationen"). The main navigation
 * stays for dashboards; everything that sets the home up is found here.
 */

export interface HubItem {
  href: string;
  label: string;
  description: string;
  icon: string;
  /** Integrations: the plugin, when it has several pages (shown as a sub-heading). */
  parent?: string;
}

export interface HubGroup {
  id: string;
  /** '' = no heading (a hub with a single group) */
  label: string;
  items: HubItem[];
}

/**
 * Plugin pages that only work as the target of a link (they need a query
 * parameter, e.g. zigbee/device?ieee=…) and so are not listed; their parent
 * page links to them. The manifest has no field for this yet; until it
 * does, they are named here.
 */
const DETAIL_PAGES = new Set(['zigbee/device']);

/** The plugin pages the user may open (GET /plugins lists only those), in API order. */
export function integrationItems(plugins: PluginUI[], lang: string): HubItem[] {
  return plugins.flatMap((p) => {
    const name = localized(p.name, lang) || p.plugin_id;
    const pages = p.pages.filter((pg) => !DETAIL_PAGES.has(`${p.plugin_id}/${pg.id}`));
    return pages.map((pg) => {
      const label = localized(pg.title, lang) || pg.id;
      return {
        href: `/p/${encodeURIComponent(p.plugin_id)}/${encodeURIComponent(pg.id)}`,
        label,
        description: t('hub.desc.plugin_page', { name }),
        // an icon the app does not bundle: the neutral plugin symbol, not a question mark
        icon: namedIcon(pg.icon) ?? appIcons.plugin,
        // a single page named like its plugin needs no heading
        parent: pages.length === 1 && label === name ? undefined : name
      };
    });
  });
}

export function buildAdminNav(plugins: PluginUI[], lang: string): HubGroup[] {
  const groups: HubGroup[] = ADMIN_GROUPS.map((g) => ({
    id: g.id,
    label: t(g.label),
    items: g.sections.map((s) => ({ href: s.href, label: t(s.label), description: t(s.description), icon: s.icon }))
  }));
  const integrations = integrationItems(plugins, lang);
  if (integrations.length > 0) groups.push({ id: 'integrations', label: t('hub.groups.integrations'), items: integrations });
  return groups;
}

/** Whether a path belongs to the Verwaltung hub (for admins it shows the hub's section navigation). */
export function isAdminPath(path: string): boolean {
  return path === '/admin' || path.startsWith('/admin/') || path.startsWith('/p/') || path === '/devices';
}

/**
 * The entry of the current page (Verwaltung or Einstellungen), or null on
 * the hub page itself. A plugin page that is not listed (a detail page)
 * belongs to its plugin's first page.
 */
export function currentHubItem(groups: HubGroup[], path: string): HubItem | null {
  const items = groups.flatMap((g) => g.items);
  const exact = items.find((i) => path === i.href || path.startsWith(i.href + '/'));
  if (exact) return exact;
  const plugin = /^\/p\/[^/]+\//.exec(path)?.[0];
  return plugin ? (items.find((i) => i.href.startsWith(plugin)) ?? null) : null;
}
