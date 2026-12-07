import {
  mdiAccessPointNetwork,
  mdiAccountMultiple,
  mdiAlertCircleOutline,
  mdiApps,
  mdiBackupRestore,
  mdiBadgeAccountHorizontal,
  mdiBellOutline,
  mdiCalendarMonthOutline,
  mdiCogOutline,
  mdiDevices,
  mdiEmailPlusOutline,
  mdiFloorPlan,
  mdiFormatListChecks,
  mdiHeartPulse,
  mdiHomeImportOutline,
  mdiInformationOutline,
  mdiKeyVariant,
  mdiLan,
  mdiLightbulbGroupOutline,
  mdiMapMarkerRadiusOutline,
  mdiShapeOutline,
  mdiStairs,
  mdiPuzzleOutline,
  mdiRobot,
  mdiServerOutline,
  mdiShieldKeyOutline,
  mdiSourceBranch,
  mdiStorefrontOutline,
  mdiTextBoxSearchOutline,
  mdiTuneVariant,
  mdiTuneVertical,
  mdiUpdate,
  mdiUsb,
  mdiViewDashboardOutline,
  mdiWidgetsOutline
} from '@mdi/js';

/**
 * The colour of an icon tile in the lists (a white symbol on it): a token
 * of tokens.css, never a hex value. Design only, it carries no state.
 */
export type TileTone =
  | '--color-tile-blue'
  | '--color-tile-green'
  | '--color-tile-violet'
  | '--color-tile-cyan'
  | '--color-tile-orange'
  | '--color-tile-pink'
  | '--color-tile-red'
  | '--color-tile-indigo'
  | '--color-tile-slate'
  | '--color-tile-teal'
  | '--color-tile-amber'
  | '--color-tile-yellow';

/** A page of an administration area: an existing route; `label` (and `description`) are i18n keys. */
export interface AdminPage {
  href: string;
  label: string;
  description: string;
  icon: string;
  /** A tab whose content is the list of the other plugins (Geräte & Dienste › Integrationen). */
  plugins?: 'others';
  /** Pages that are not listed but lead back here (an action of the page links to them). */
  related?: string[];
  /** A counter shown with the entry (and summed up in its area), by name: see buildAdminTree. */
  badge?: 'market_updates' | 'system_update';
  /** Its own tile colour; without one the page takes its area's. */
  tone?: TileTone;
  /** Listed only while the plugin with this ID is available (a page that is the plugin's own surface in the core). */
  requiresPlugin?: string;
}

/** The Home Assistant bridge: the migration assistant (HA-Import) needs it. */
export const HA_IMPORT_PLUGIN = 'hass';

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
  /** The tile colour of the area; its pages (and plugins) inherit it. */
  tone: TileTone;
  pages: AdminPage[];
  /**
   * Plugin pages listed before `pages` (admin-nav.ts): "network" for the
   * plugins in NETWORK_PLUGINS (the Integrationen tab lists them too, with all others).
   */
  plugins?: 'network';
  /**
   * The exception to "no tabs" (Geräte & Dienste, Räume): the pages are tabs
   * of one page; the area opens this tab, and the tabs lead back to the Verwaltung.
   */
  defaultTab?: string;
}

/**
 * Plugins of the radio and home networks: listed under "Netzwerk", not
 * under "Integrationen" — they have another standing even though they are
 * plugins — in this order, then the radio hardware. Entries without an
 * installed plugin are not shown.
 */
export const NETWORK_PLUGINS = ['matter', 'zigbee', 'wifi', 'bluetooth'];

const page = (path: string, label: string, desc: string, icon: string): AdminPage => ({
  href: `/admin/${path}`,
  label,
  description: `hub.desc.${desc}`,
  icon
});

/**
 * The tabs of the Marktplatz (one page): what is installed (plugins, widget
 * packages, apps; with the number of available updates), the marketplace to
 * discover more, and the sources. The package pages and the plugin settings
 * (/admin/plugins/<id>) lead back to the Installiert tab.
 */
export const MARKETPLACE_TABS: AdminPage[] = [
  page('marktplatz/entdecken', 'market.tabs.discover', 'market_discover', mdiStorefrontOutline),
  { ...page('marktplatz/installiert', 'market.tabs.installed', 'market_installed', mdiPuzzleOutline), badge: 'market_updates', related: ['/admin/plugins'] },
  page('marktplatz/quellen', 'market.tabs.sources', 'market_sources', mdiSourceBranch)
];

/** The pages of "Erweiterungen" (what is neither package nor plugin): the embedded web apps. */
export const EXTENSION_PAGES: AdminPage[] = [page('apps', 'admin.apps.title', 'apps', mdiApps)];

/** The areas of the Verwaltung, in a fixed order (by how often an admin uses them); their pages in a fixed order, too. */
export const ADMIN_AREAS: AdminArea[] = [
  {
    id: 'devices',
    tone: '--color-tile-blue',
    slug: 'geraete-dienste',
    label: 'hub.areas.devices',
    description: 'hub.areas_desc.devices',
    icon: mdiDevices,
    defaultTab: '/admin/geraete-dienste/integrationen',
    pages: [
      { href: '/admin/geraete-dienste/integrationen', label: 'hub.areas.integrations', description: 'hub.areas_desc.integrations', icon: mdiPuzzleOutline, plugins: 'others' },
      // Merging is an action of the Geräte tab. The device list with
      // controls (/devices) is in no navigation: the Verwaltung manages.
      { ...page('devices', 'admin.devices.title', 'devices', mdiTuneVertical), related: ['/admin/merge'] },
      page('entities', 'admin.entities.title', 'entities', mdiShapeOutline)
    ]
  },
  {
    id: 'areas',
    tone: '--color-tile-green',
    slug: '',
    label: 'hub.areas.areas',
    description: 'hub.areas_desc.areas',
    icon: mdiFloorPlan,
    defaultTab: '/admin/areas',
    pages: [
      page('areas', 'admin.areas.title', 'areas', mdiFloorPlan),
      page('areas/floors', 'admin.floors.title', 'floors', mdiStairs),
      page('areas/zones', 'admin.zones.title', 'zones', mdiMapMarkerRadiusOutline)
    ]
  },
  {
    id: 'dashboards',
    tone: '--color-tile-violet',
    slug: '',
    label: 'hub.areas.dashboards',
    description: 'hub.areas_desc.dashboards',
    icon: mdiViewDashboardOutline,
    pages: [page('dashboards', 'admin.dashboards.title', 'dashboards', mdiViewDashboardOutline)]
  },
  {
    id: 'network',
    tone: '--color-tile-cyan',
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
    tone: '--color-tile-orange',
    slug: 'automationen',
    label: 'hub.areas.automation',
    description: 'hub.areas_desc.automation',
    icon: mdiRobot,
    // Groups are helpers too (like modes and persons): several devices switched as one.
    pages: [
      page('automations', 'admin.automations.title', 'automations', mdiRobot),
      page('helpers', 'admin.helpers.title', 'helpers', mdiTuneVariant),
      page('groups', 'admin.groups.title', 'groups', mdiLightbulbGroupOutline)
    ]
  },
  {
    // Lists, their reminders and rights; the tasks themselves are kept on
    // the Aufgaben dashboard (the Verwaltung manages, it does not tick).
    id: 'tasks',
    tone: '--color-tile-yellow',
    slug: '',
    label: 'hub.areas.tasks',
    description: 'hub.areas_desc.tasks',
    icon: mdiFormatListChecks,
    pages: [page('tasks', 'admin.tasks.title', 'tasks', mdiFormatListChecks)]
  },
  {
    // Sources (CalDAV, iCloud, ICS), their calendars and rights; the events
    // themselves are kept on the Kalender dashboard.
    id: 'calendars',
    tone: '--color-tile-teal',
    slug: '',
    label: 'hub.areas.calendars',
    description: 'hub.areas_desc.calendars',
    icon: mdiCalendarMonthOutline,
    pages: [page('calendars', 'admin.calendars.title', 'calendars', mdiCalendarMonthOutline)]
  },
  {
    id: 'marketplace',
    tone: '--color-tile-pink',
    slug: 'marktplatz',
    label: 'market.title',
    description: 'hub.areas_desc.marketplace',
    icon: mdiStorefrontOutline,
    defaultTab: '/admin/marktplatz/entdecken',
    pages: MARKETPLACE_TABS
  },
  {
    id: 'extensions',
    tone: '--color-tile-amber',
    slug: 'erweiterungen',
    label: 'hub.areas.extensions',
    description: 'hub.areas_desc.extensions',
    icon: mdiWidgetsOutline,
    pages: EXTENSION_PAGES
  },
  {
    id: 'notifications',
    tone: '--color-tile-red',
    slug: '',
    label: 'hub.areas.notifications',
    description: 'hub.areas_desc.notifications',
    icon: mdiBellOutline,
    pages: [page('notifications', 'admin.notifications.title', 'notifications', mdiBellOutline)]
  },
  {
    id: 'users',
    tone: '--color-tile-indigo',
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
    tone: '--color-tile-slate',
    slug: 'system',
    label: 'hub.areas.system',
    description: 'hub.areas_desc.system',
    icon: mdiServerOutline,
    pages: [
      page('settings', 'admin.settings.title', 'settings', mdiCogOutline),
      page('health', 'admin.health.title', 'health', mdiHeartPulse),
      page('backup', 'admin.backup.title', 'backup', mdiBackupRestore),
      { ...page('update', 'admin.update.title', 'update', mdiUpdate), badge: 'system_update' },
      page('audit', 'admin.audit.title', 'audit', mdiTextBoxSearchOutline),
      page('logs', 'admin.logs.title', 'logs', mdiAlertCircleOutline),
      page('mqtt', 'admin.mqtt.title', 'mqtt', mdiAccessPointNetwork),
      { ...page('ha-import', 'admin.haimport.title', 'haimport', mdiHomeImportOutline), requiresPlugin: HA_IMPORT_PLUGIN },
      page('info', 'admin.info.title', 'info', mdiInformationOutline)
    ]
  }
];
