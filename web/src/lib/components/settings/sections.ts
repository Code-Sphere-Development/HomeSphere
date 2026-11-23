import { mdiAccountCircleOutline, mdiBellOutline, mdiCompassOutline, mdiMonitorCellphone, mdiShieldLockOutline } from '@mdi/js';
import { isDetailPage, type HubNode } from '$lib/admin-nav';
import type { TileTone } from '$lib/admin/sections';
import { t } from '$lib/i18n';
import { appIcons, namedIcon } from '$lib/icons';
import { localized, type PluginUI } from '$lib/plugins';

/** The pages of the settings (/settings/<id>), in this order. */
export const SETTINGS_SECTIONS: { id: string; key: string; icon: string; tone: TileTone }[] = [
  { id: 'profil', key: 'profile', icon: mdiAccountCircleOutline, tone: '--color-tile-indigo' },
  { id: 'navigation', key: 'navigation', icon: mdiCompassOutline, tone: '--color-tile-teal' },
  { id: 'mitteilungen', key: 'notify', icon: mdiBellOutline, tone: '--color-tile-red' },
  { id: 'endgeraete', key: 'clients', icon: mdiMonitorCellphone, tone: '--color-tile-amber' },
  { id: 'sicherheit', key: 'security', icon: mdiShieldLockOutline, tone: '--color-tile-green' }
];

/** The settings as a list (/settings) of their pages (/settings/<id>, each with a back link to the list). */
export function settingsRoot(): HubNode {
  return {
    id: 'settings',
    href: '/settings',
    label: t('nav.settings'),
    description: '',
    icon: '',
    children: SETTINGS_SECTIONS.map((s) => ({
      id: s.id,
      href: `/settings/${s.id}`,
      label: t(`hub.items.${s.key}`),
      description: t(`hub.desc.${s.key}`),
      icon: s.icon,
      tone: s.tone
    }))
  };
}

/**
 * The plugin pages a user who is not an administrator may open (GET
 * /plugins lists only those, e.g. pages with min view or control), for the
 * "Integrationen" section of the settings: administrators reach them in
 * the Verwaltung. Grouped by plugin – plugins by name, their pages in the
 * manifest's order; detail pages (link targets) are left out.
 */
export function settingsIntegrations(plugins: PluginUI[], lang: string): HubNode[] {
  const coll = new Intl.Collator(lang, { sensitivity: 'base', numeric: true });
  const named = plugins.map((p) => ({ p, name: localized(p.name, lang) || p.plugin_id }));
  named.sort((a, b) => coll.compare(a.name, b.name) || a.p.plugin_id.localeCompare(b.p.plugin_id));
  const out: HubNode[] = [];
  for (const { p, name } of named) {
    const pages = p.pages.filter((pg) => !isDetailPage(p.plugin_id, pg.id));
    for (const pg of pages) {
      const title = localized(pg.title, lang) || pg.id;
      out.push({
        id: `${p.plugin_id}/${pg.id}`,
        href: `/p/${encodeURIComponent(p.plugin_id)}/${encodeURIComponent(pg.id)}`,
        label: pages.length === 1 ? name : title,
        description: pages.length === 1 && title !== name ? title : t('hub.desc.plugin_page', { name }),
        icon: namedIcon(pg.icon) ?? appIcons.plugin
      });
    }
  }
  return out;
}

/** The settings with their integration pages, for the back link of those pages (non-administrators). */
export function settingsTree(plugins: PluginUI[], lang: string): HubNode {
  const root = settingsRoot();
  return { ...root, children: [...(root.children ?? []), ...settingsIntegrations(plugins, lang)] };
}

/** The section anchors of the former single settings page and the page each part lives on now. */
const LEGACY_ANCHORS: Record<string, string> = {
  's-profile': 'profil',
  's-nav': 'navigation',
  's-notify': 'mitteilungen',
  's-clients': 'endgeraete',
  's-password': 'sicherheit',
  's-pin': 'sicherheit',
  's-totp': 'sicherheit'
};

/** Old links (/settings#s-clients, from when all sections were one page): the page they meant, else null. */
export function legacySettingsPath(hash: string): string | null {
  const anchor = hash.replace(/^#/, '');
  return Object.hasOwn(LEGACY_ANCHORS, anchor) ? `/settings/${LEGACY_ANCHORS[anchor]}` : null;
}
