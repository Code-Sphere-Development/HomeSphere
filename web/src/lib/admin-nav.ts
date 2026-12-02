import { ADMIN_AREAS, NETWORK_PLUGINS, type AdminPage, type TileTone } from './admin/sections';
import { t } from './i18n';
import { appIcons, namedIcon } from './icons';
import { localized, type PluginUI } from './plugins';

/**
 * The Verwaltung as drill-down pages (no navigation of its own): /admin
 * lists a few areas; an area with several pages opens its own list
 * (/admin/<slug>), "Netzwerk" lists the network plugins (and the radio
 * hardware), and a plugin with several pages lists those. The
 * exceptions are "Geräte & Dienste" and "Räume": their pages are tabs (Integrationen —
 * the other plugins —, Geräte, Gruppen) and lead back to /admin. Every page below shows a back link to its
 * parent list, found in this one tree (the same data the lists render
 * from). The main navigation stays for dashboards. The settings use the
 * same shapes (one list, its pages).
 */

/** An entry of a list: a page (`children` absent) or a list of its own at `href`. */
export interface HubNode {
  id: string;
  href: string;
  label: string;
  description: string;
  icon: string;
  children?: HubNode[];
  /** The children are tabs of one page (Geräte & Dienste, Räume): they lead back past this node. */
  tabs?: boolean;
  /** Paths that are not listed but lead back to this page (AdminPage.related). */
  related?: string[];
  /** A count shown with the entry (e.g. available updates) in words; absent: none. */
  badge?: string;
  /** The colour token of its icon tile (white symbol); absent: the plain accent tile. */
  tone?: TileTone;
  /**
   * A second entry for a node that lives elsewhere (a network plugin in the
   * Integrationen list): it links there, has no children of its own, and
   * back links and lookups ignore it.
   */
  alias?: boolean;
}

/** Gives every node below (and the node itself) `tone` unless it has its own. */
function withTone(n: HubNode, tone: TileTone): HubNode {
  const own = n.tone ?? tone;
  return { ...n, tone: own, ...(n.children ? { children: n.children.map((c) => withTone(c, own)) } : {}) };
}

/** The counters the entries can show (AdminPage.badge). */
export type AdminBadges = Partial<Record<NonNullable<AdminPage['badge']>, number>>;

/** The words of a counter (AdminPage.badge). */
const badgeText = (n: number) => (n === 1 ? t('market.update_one') : t('market.updates', { n }));

export const ADMIN_ROOT = '/admin';

/** The Integrationen tab of "Geräte & Dienste" (the page listing the other plugins). */
const INTEGRATIONS_TAB = ADMIN_AREAS.flatMap((a) => a.pages).find((pg) => pg.plugins === 'others')!.href;

/**
 * Plugin pages that only work as the target of a link (they need a query
 * parameter, e.g. zigbee/device?ieee=…) and so are not listed; their parent
 * page links to them. The manifest has no field for this yet; until it
 * does, they are named here.
 */
// zigbee/pair and matter/pair open inside the "Gerät hinzufügen" dialog.
const DETAIL_PAGES = new Set(['zigbee/device']);

/**
 * Whether a plugin page is only a link or dialog target, not listed: the
 * known detail pages and a plugin's "Gerät hinzufügen" page next to other
 * pages (pairing runs in that dialog).
 */
export const isDetailPage = (p: Pick<PluginUI, 'plugin_id' | 'pages' | 'add_device_page'>, pageId: string) =>
  DETAIL_PAGES.has(`${p.plugin_id}/${pageId}`) || (pageId === p.add_device_page && p.pages.length > 1);

/** The device list filtered to one integration (plugin): where an entry of the Integrationen tab leads. */
export const integrationDevicesHref = (pluginId: string) => `${ADMIN_ROOT}/devices?plugin=${encodeURIComponent(pluginId)}`;

/** The plugin entries of an area (list at `base`): a plugin with one page opens it, one with several its own list below `base`. */
function pluginNodes(plugins: PluginUI[], lang: string, base: string): HubNode[] {
  const out: HubNode[] = [];
  for (const p of plugins) {
    const name = localized(p.name, lang) || p.plugin_id;
    const pages: HubNode[] = p.pages
      .filter((pg) => !isDetailPage(p, pg.id))
      .map((pg) => ({
        id: `${p.plugin_id}/${pg.id}`,
        href: `/p/${encodeURIComponent(p.plugin_id)}/${encodeURIComponent(pg.id)}`,
        label: localized(pg.title, lang) || pg.id,
        description: t('hub.desc.plugin_page', { name }),
        // an icon the app does not bundle: the neutral plugin symbol, not a question mark
        icon: namedIcon(pg.icon) ?? appIcons.plugin
      }));
    if (pages.length === 0) {
      // A plugin without pages of its own (e.g. Tuya: only settings and actions) is still an
      // integration: it links to its settings. An alias, so that page keeps its own back link.
      out.push({
        id: p.plugin_id,
        href: `${ADMIN_ROOT}/plugins/${encodeURIComponent(p.plugin_id)}`,
        label: name,
        description: t('hub.desc.plugin_settings'),
        icon: appIcons.plugin,
        alias: true
      });
      continue;
    }
    if (pages.length === 1) out.push({ ...pages[0], id: p.plugin_id, label: name, description: pages[0].label === name ? t('hub.desc.plugin') : pages[0].label });
    else
      out.push({
        id: p.plugin_id,
        href: `${base}/${encodeURIComponent(p.plugin_id)}`,
        label: name,
        description: pages.map((x) => x.label).join(', '),
        icon: pages[0].icon,
        children: pages
      });
  }
  return out;
}

const isNetwork = (p: PluginUI) => NETWORK_PLUGINS.includes(p.plugin_id);
/** The list of the network plugins (the area with plugins: 'network'). */
const NETWORK_BASE = `${ADMIN_ROOT}/${ADMIN_AREAS.find((a) => a.plugins === 'network')!.slug}`;
/** The network plugins in the order of NETWORK_PLUGINS (not in the order they were loaded). */
const networkPlugins = (plugins: PluginUI[]) =>
  plugins.filter(isNetwork).sort((a, b) => NETWORK_PLUGINS.indexOf(a.plugin_id) - NETWORK_PLUGINS.indexOf(b.plugin_id));

/** The tree of the Verwaltung for the plugins the user may use; an area shows the sum of its pages' counters. */
export function buildAdminTree(plugins: PluginUI[], lang: string, badges: AdminBadges = {}): HubNode {
  const count = (pg: AdminPage) => (pg.badge ? (badges[pg.badge] ?? 0) : 0);
  const withBadge = (n: number) => (n > 0 ? { badge: badgeText(n) } : {});
  const children: HubNode[] = [];
  const pageNode = (pg: AdminPage): HubNode => ({
    id: pg.href,
    href: pg.href,
    label: t(pg.label),
    description: t(pg.description),
    icon: pg.icon,
    ...(pg.tone ? { tone: pg.tone } : {}),
    // Integrationen lists every plugin: the network plugins (Matter, Zigbee …) as links to their place under Netzwerk, then the others.
    ...(pg.plugins
      ? {
          children: [
            ...pluginNodes(networkPlugins(plugins), lang, NETWORK_BASE).map(({ children: _, ...n }) => ({ ...n, alias: true })),
            ...pluginNodes(plugins.filter((p) => !isNetwork(p)), lang, pg.href)
          ]
        }
      : {}),
    ...(pg.related ? { related: pg.related } : {}),
    ...withBadge(count(pg))
  });
  for (const a of ADMIN_AREAS) {
    // A page that needs a plugin (HA-Import) is listed only with it.
    const listed = a.pages.filter((pg) => !pg.requiresPlugin || plugins.some((p) => p.plugin_id === pg.requiresPlugin));
    const pages: HubNode[] = [...(a.plugins ? pluginNodes(networkPlugins(plugins), lang, `${ADMIN_ROOT}/${a.slug}`) : []), ...listed.map(pageNode)];
    if (pages.length === 0) continue;
    const label = t(a.label);
    const description = t(a.description);
    const badge = withBadge(listed.reduce((n, pg) => n + count(pg), 0));
    let node: HubNode;
    if (a.defaultTab) {
      node = { id: a.id, href: a.defaultTab, label, description, icon: a.icon, children: pages, tabs: true, ...badge };
    } else if (a.slug && (pages.length > 1 || a.plugins)) {
      node = { id: a.id, href: `${ADMIN_ROOT}/${a.slug}`, label, description, icon: a.icon, children: pages, ...badge };
    } else node = { ...pages[0], id: a.id, label, description, icon: a.icon, ...badge };
    children.push(withTone({ ...node, tone: a.tone }, a.tone));
  }
  return { id: 'admin', href: ADMIN_ROOT, label: t('nav.admin'), description: '', icon: appIcons.admin, children };
}

/**
 * Whether a path belongs to the Verwaltung (for admins: its back link).
 * /devices (the device list with controls) does not: it is in no
 * navigation, reachable by direct link only.
 */
export function isAdminPath(path: string): boolean {
  return path === ADMIN_ROOT || path.startsWith(ADMIN_ROOT + '/') || path.startsWith('/p/');
}

/**
 * The list at `path` (the root or a list below it), or null. An area with
 * tabs shares its address with its default tab: the tab is meant.
 */
export function findList(root: HubNode, path: string): HubNode | null {
  if (root.href === path && !root.tabs) return root;
  for (const c of root.children ?? []) {
    if (!c.children) continue;
    const found = findList(c, path);
    if (found) return found;
  }
  return null;
}

/**
 * The `from` query of a page opened from the "Gerät hinzufügen" dialog of
 * the Integrationen tab (?from=add): its back link leads to that tab.
 */
export const ADD_DEVICE_FROM = 'add';

/** The node at `href` anywhere in the tree (for an area with tabs: its tab), or null. */
function findNode(n: HubNode, href: string): HubNode | null {
  if (n.href === href && !n.tabs && !n.alias) return n;
  for (const c of n.children ?? []) {
    const found = findNode(c, href);
    if (found) return found;
  }
  return null;
}

/**
 * The target of a page's back link: for a listed page (or a list) the list
 * it stands in; for a route below a page (/admin/automations/42) that
 * page; a tab leads past its tab row (to /admin); a related page
 * (/admin/merge) to the page that links to it; a plugin page that is not
 * listed (a detail page) belongs to its plugin's list. A page opened from
 * the "Gerät hinzufügen" dialog (`from` = ADD_DEVICE_FROM) leads back to
 * the Integrationen tab. null for the root and unknown paths.
 */
export function parentOf(root: HubNode, path: string, from?: string | null): HubNode | null {
  if (from === ADD_DEVICE_FROM && path !== INTEGRATIONS_TAB) {
    const tab = findNode(root, INTEGRATIONS_TAB);
    if (tab) return tab;
  }
  const under = (base: string) => path === base || path.startsWith(base + '/');
  const exact = (n: HubNode, up: HubNode | null): HubNode | null => {
    // An exact address wins over the "below a page" rule of an earlier sibling
    // (the tab /admin/areas lies above its sibling tabs /admin/areas/floors).
    // A tab's back target is the page above its tab row.
    const hit = (n.children ?? []).find((c) => !c.alias && c.href === path);
    if (hit) return n.tabs ? up : n;
    for (const c of n.children ?? []) {
      if (c.alias) continue;
      if (c.related?.some(under)) return c;
      if (!c.children && path.startsWith(c.href + '/')) return c;
      if (c.children) {
        const deeper = exact(c, n);
        if (deeper) return deeper;
      }
    }
    return null;
  };
  const found = exact(root, null);
  if (found) return found;
  const plugin = /^\/p\/[^/]+\//.exec(path)?.[0];
  if (!plugin) return null;
  const owner = (n: HubNode): HubNode | null => {
    for (const c of n.children ?? []) {
      if (c.alias) continue;
      if (!c.children && c.href.startsWith(plugin)) return n;
      if (c.children) {
        const deeper = owner(c);
        if (deeper) return deeper;
      }
    }
    return null;
  };
  return owner(root);
}
