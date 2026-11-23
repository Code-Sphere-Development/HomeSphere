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
  mdiLightbulbGroupOutline,
  mdiMerge,
  mdiPuzzleOutline,
  mdiRobot,
  mdiShieldKeyOutline,
  mdiTextBoxSearchOutline,
  mdiTuneVariant,
  mdiTuneVertical,
  mdiUsb,
  mdiViewDashboardOutline,
  mdiWidgetsOutline
} from '@mdi/js';

export interface AdminSection {
  href: string;
  /** i18n key of the name (the page's own title) */
  label: string;
  /** i18n key of the one-line description */
  description: string;
  icon: string;
}

export interface AdminGroup {
  id: string;
  /** i18n key of the group name */
  label: string;
  sections: AdminSection[];
}

const s = (path: string, label: string, desc: string, icon: string): AdminSection => ({
  href: `/admin/${path}`,
  label: `admin.${label}.title`,
  description: `hub.desc.${desc}`,
  icon
});

/**
 * The administration areas by group, in a fixed order (the Verwaltung hub
 * and its section navigation). "Alle Geräte" is the device list (/devices),
 * which lives outside /admin but is set up here.
 */
export const ADMIN_GROUPS: AdminGroup[] = [
  {
    id: 'people',
    label: 'hub.groups.people',
    sections: [
      s('users', 'users', 'users', mdiAccountMultiple),
      s('roles', 'roles', 'roles', mdiBadgeAccountHorizontal),
      s('grants', 'grants', 'grants', mdiShieldKeyOutline),
      s('invites', 'invites', 'invites', mdiEmailPlusOutline),
      s('tokens', 'tokens', 'tokens', mdiKeyVariant)
    ]
  },
  {
    id: 'home',
    label: 'hub.groups.home',
    sections: [
      { href: '/devices', label: 'hub.items.all_devices', description: 'hub.desc.all_devices', icon: mdiDevices },
      s('areas', 'areas', 'areas', mdiFloorPlan),
      s('devices', 'devices', 'devices', mdiTuneVertical),
      s('groups', 'groups', 'groups', mdiLightbulbGroupOutline),
      s('merge', 'merge', 'merge', mdiMerge),
      s('dashboards', 'dashboards', 'dashboards', mdiViewDashboardOutline),
      s('hardware', 'hardware', 'hardware', mdiUsb)
    ]
  },
  {
    id: 'automation',
    label: 'hub.groups.automation',
    sections: [
      s('automations', 'automations', 'automations', mdiRobot),
      s('helpers', 'helpers', 'helpers', mdiTuneVariant),
      s('notifications', 'notifications', 'notifications', mdiBellOutline),
      s('ha-import', 'haimport', 'haimport', mdiHomeImportOutline)
    ]
  },
  {
    id: 'extensions',
    label: 'hub.groups.extensions',
    sections: [
      s('plugins', 'plugins', 'plugins', mdiPuzzleOutline),
      s('widgets', 'widgets', 'widgets', mdiWidgetsOutline),
      s('apps', 'apps', 'apps', mdiApps)
    ]
  },
  {
    id: 'system',
    label: 'hub.groups.system',
    sections: [
      s('settings', 'settings', 'settings', mdiCogOutline),
      s('health', 'health', 'health', mdiHeartPulse),
      s('audit', 'audit', 'audit', mdiTextBoxSearchOutline),
      s('backup', 'backup', 'backup', mdiBackupRestore),
      s('mqtt', 'mqtt', 'mqtt', mdiAccessPointNetwork)
    ]
  }
];
