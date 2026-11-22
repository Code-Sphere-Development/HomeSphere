/** The administration areas, in the order of the sub-navigation. */
export const ADMIN_SECTIONS = [
  { href: '/admin/users', label: 'admin.users.title' },
  { href: '/admin/roles', label: 'admin.roles.title' },
  { href: '/admin/grants', label: 'admin.grants.title' },
  { href: '/admin/areas', label: 'admin.areas.title' },
  { href: '/admin/devices', label: 'admin.devices.title' },
  { href: '/admin/merge', label: 'admin.merge.title' },
  { href: '/admin/groups', label: 'admin.groups.title' },
  { href: '/admin/dashboards', label: 'admin.dashboards.title' },
  { href: '/admin/automations', label: 'admin.automations.title' },
  { href: '/admin/helpers', label: 'admin.helpers.title' },
  { href: '/admin/notifications', label: 'admin.notifications.title' },
  { href: '/admin/plugins', label: 'admin.plugins.title' },
  { href: '/admin/widgets', label: 'admin.widgets.title' },
  { href: '/admin/mqtt', label: 'admin.mqtt.title' },
  { href: '/admin/hardware', label: 'admin.hardware.title' },
  { href: '/admin/tokens', label: 'admin.tokens.title' },
  { href: '/admin/invites', label: 'admin.invites.title' },
  { href: '/admin/audit', label: 'admin.audit.title' },
  { href: '/admin/health', label: 'admin.health.title' },
  { href: '/admin/backup', label: 'admin.backup.title' },
  { href: '/admin/settings', label: 'admin.settings.title' }
] as const;
