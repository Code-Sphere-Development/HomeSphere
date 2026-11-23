import {
  mdiAccessPointNetwork,
  mdiAccountMultiple,
  mdiApps,
  mdiBackupRestore,
  mdiBadgeAccountHorizontal,
  mdiBellOutline,
  mdiCogOutline,
  mdiDevices,
  mdiEmailPlusOutline,
  mdiFloorPlan,
  mdiHeartPulse,
  mdiHomeImportOutline,
  mdiKeyVariant,
  mdiLan,
  mdiLightbulbGroupOutline,
  mdiMerge,
  mdiPuzzleOutline,
  mdiRobot,
  mdiServerOutline,
  mdiShieldKeyOutline,
  mdiTextBoxSearchOutline,
  mdiTuneVariant,
  mdiTuneVertical,
  mdiUsb,
  mdiViewDashboardOutline,
  mdiWidgetsOutline
} from '@mdi/js';

/** A page of an administration area: an existing route; `label` (and `description`) are i18n keys. */
export interface AdminPage {
  href: string;
  label: string;
  description: string;
  icon: string;
}

/**
 * An area of the Verwaltung: an entry of its list. With one page it opens
 * that page; with more it opens its own list (/admin/<slug>) of the pages.
 * `label`/`description` are i18n keys. The pages of "Integrationen" come
 * from the plugins (admin-nav.ts).
 */
export interface AdminArea {
  id: string;
  /** The URL of the area's list (/admin/<slug>), for areas with more than one page or with plugin pages. */
  slug: string;
  label: string;
  description: string;
  icon: string;
  pages: AdminPage[];
  /**
   * Plugin pages listed before `pages` (admin-nav.ts): "network" for the
   * plugins in NETWORK_PLUGINS, "others" for all the rest.
   */
  plugins?: 'network' | 'others';
}

/**
 * Plugins of the radio and home networks: listed under "Netzwerk", not
 * under "Integrationen" — they have another standing even though they are
 * plugins. Entries without an installed plugin are not shown.
 */
export const NETWORK_PLUGINS = ['matter', 'zigbee', 'wifi', 'bluetooth'];

const page = (path: string, label: string, desc: string, icon: string): AdminPage => ({
  href: `/admin/${path}`,
  label,
  description: `hub.desc.${desc}`,
  icon
});

/**
 * The pages of "Erweiterungen" in their order. The place for further
 * extension sources: a marketplace entry is added here.
 */
export const EXTENSION_PAGES: AdminPage[] = [
  page('plugins', 'admin.plugins.title', 'plugins', mdiPuzzleOutline),
  page('widgets', 'admin.widgets.title', 'widgets', mdiWidgetsOutline),
  page('apps', 'admin.apps.title', 'apps', mdiApps)
];

/** The areas of the Verwaltung, in a fixed order (by how often an admin uses them); their pages in a fixed order, too. */
export const ADMIN_AREAS: AdminArea[] = [
  {
    id: 'devices',
    slug: 'geraete',
    label: 'hub.areas.devices',
    description: 'hub.areas_desc.devices',
    icon: mdiDevices,
    pages: [
      { href: '/devices', label: 'hub.items.all_devices', description: 'hub.desc.all_devices', icon: mdiDevices },
      page('devices', 'hub.items.manage_devices', 'devices', mdiTuneVertical),
      page('groups', 'admin.groups.title', 'groups', mdiLightbulbGroupOutline),
      page('merge', 'admin.merge.title', 'merge', mdiMerge)
    ]
  },
  { id: 'areas', slug: '', label: 'hub.areas.areas', description: 'hub.areas_desc.areas', icon: mdiFloorPlan, pages: [page('areas', 'admin.areas.title', 'areas', mdiFloorPlan)] },
  {
    id: 'dashboards',
    slug: '',
    label: 'hub.areas.dashboards',
    description: 'hub.areas_desc.dashboards',
    icon: mdiViewDashboardOutline,
    pages: [page('dashboards', 'admin.dashboards.title', 'dashboards', mdiViewDashboardOutline)]
  },
  {
    id: 'network',
    slug: 'netzwerk',
    label: 'hub.areas.network',
    description: 'hub.areas_desc.network',
    icon: mdiLan,
    plugins: 'network',
    // The radio sticks belong to the radio networks.
    pages: [page('hardware', 'admin.hardware.title', 'hardware', mdiUsb)]
  },
  {
    id: 'automation',
    slug: 'automationen',
    label: 'hub.areas.automation',
    description: 'hub.areas_desc.automation',
    icon: mdiRobot,
    pages: [page('automations', 'admin.automations.title', 'automations', mdiRobot), page('helpers', 'admin.helpers.title', 'helpers', mdiTuneVariant)]
  },
  { id: 'integrations', slug: 'integrationen', label: 'hub.areas.integrations', description: 'hub.areas_desc.integrations', icon: mdiPuzzleOutline, plugins: 'others', pages: [] },
  { id: 'extensions', slug: 'erweiterungen', label: 'hub.areas.extensions', description: 'hub.areas_desc.extensions', icon: mdiWidgetsOutline, pages: EXTENSION_PAGES },
  {
    id: 'notifications',
    slug: '',
    label: 'hub.areas.notifications',
    description: 'hub.areas_desc.notifications',
    icon: mdiBellOutline,
    pages: [page('notifications', 'admin.notifications.title', 'notifications', mdiBellOutline)]
  },
  {
    id: 'users',
    slug: 'benutzer',
    label: 'hub.areas.users',
    description: 'hub.areas_desc.users',
    icon: mdiAccountMultiple,
    pages: [
      page('users', 'admin.users.title', 'users', mdiAccountMultiple),
      page('roles', 'admin.roles.title', 'roles', mdiBadgeAccountHorizontal),
      page('grants', 'admin.grants.title', 'grants', mdiShieldKeyOutline),
      page('invites', 'admin.invites.title', 'invites', mdiEmailPlusOutline),
      page('tokens', 'admin.tokens.title', 'tokens', mdiKeyVariant)
    ]
  },
  {
    id: 'system',
    slug: 'system',
    label: 'hub.areas.system',
    description: 'hub.areas_desc.system',
    icon: mdiServerOutline,
    pages: [
      page('settings', 'admin.settings.title', 'settings', mdiCogOutline),
      page('health', 'admin.health.title', 'health', mdiHeartPulse),
      page('backup', 'admin.backup.title', 'backup', mdiBackupRestore),
      page('audit', 'admin.audit.title', 'audit', mdiTextBoxSearchOutline),
      page('mqtt', 'admin.mqtt.title', 'mqtt', mdiAccessPointNetwork),
      page('ha-import', 'admin.haimport.title', 'haimport', mdiHomeImportOutline)
    ]
  }
];
