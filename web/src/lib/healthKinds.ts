/**
 * The one place that knows what each health problem kind means and where it
 * is fixed: an explanation (i18n key health.explain.<kind>), the page that
 * leads to the fix and the text of the button (health.action.<action>).
 * Kinds the core raises are the Go constants in internal/health, automations,
 * calendar, notify and devices; healthKinds.test.ts compares them with this
 * table, so a new kind cannot be added there without an entry here.
 */

/** What a problem names (the fields of a health problem the links need). */
export interface KindProblem {
  kind: string;
  device_id?: string;
  plugin_id?: string;
  detail?: Record<string, unknown> | null;
}

export interface KindContext {
  /** The signed-in user (an administrator without 2FA is sent to their own security page). */
  userId?: string;
}

export interface KindInfo {
  /** Key suffix of the button text: health.action.<action>. */
  action: string;
  /** The page that leads to the fix. */
  href: (p: KindProblem, ctx: KindContext) => string;
}

const enc = encodeURIComponent;
const str = (v: unknown): string => (typeof v === 'string' ? v : '');

const device = (p: KindProblem) => (p.device_id ? `/admin/devices/${enc(p.device_id)}` : '/admin/devices');
const plugin = (p: KindProblem) => (p.plugin_id ? `/admin/plugins/${enc(p.plugin_id)}` : '/admin/plugins');
const to = (path: string) => () => path;
const automation = (p: KindProblem) => {
  const ids = p.detail?.automation_ids;
  return Array.isArray(ids) && ids.length === 1 && typeof ids[0] === 'string' ? `/admin/automations/${enc(ids[0])}` : '/admin/automations';
};

const onDevice: KindInfo = { action: 'open_device', href: device };
const onPlugin: KindInfo = { action: 'check_plugin', href: plugin };
const onBackup: KindInfo = { action: 'check_backup', href: to('/admin/backup') };
const onLogs: KindInfo = { action: 'open_log', href: to('/admin/logs') };
const onAutomation: KindInfo = { action: 'open_automation', href: automation };
const onSettings: KindInfo = { action: 'open_settings', href: to('/admin/settings') };
const onNotifications: KindInfo = { action: 'open_notifications', href: to('/admin/notifications') };
const onApps: KindInfo = { action: 'open_apps', href: to('/admin/apps') };

export const PROBLEM_KINDS: Record<string, KindInfo> = {
  // Devices (internal/health/devices.go, internal/devices)
  unavailable: onDevice,
  unresponsive: onDevice,
  stale: onDevice,
  battery_low: onDevice,
  signal_weak: onDevice,
  device_fault: onDevice,
  command_unconfirmed: onDevice,
  // Plugins and the platform (internal/health/platform.go)
  plugin_down: onPlugin,
  plugin_restarting: onPlugin,
  launcher_gone: onPlugin,
  bridge_disconnected: onPlugin,
  mass_outage: onPlugin,
  plugin_isolation_disabled: onPlugin,
  disk_low: { action: 'open_info', href: to('/admin/info') },
  events_dropped: onLogs,
  stream_proxy_crashing: onLogs,
  secrets_unreadable: { action: 'open_info', href: to('/admin/info') },
  insecure_external_access: onSettings,
  many_failed_logins: { action: 'open_audit', href: to('/admin/audit') },
  admin_without_2fa: {
    action: 'set_up',
    href: (p, ctx) => {
      const id = str(p.detail?.user_id);
      if (id && id === ctx.userId) return '/settings/sicherheit';
      return id ? `/admin/users/${enc(id)}` : '/admin/users';
    }
  },
  mqtt_broker_down: { action: 'check_mqtt', href: to('/admin/mqtt') },
  // Backup
  backup_old: onBackup,
  backup_failed: onBackup,
  backup_target_failed: onBackup,
  backup_remote_failed: onBackup,
  // Apps
  app_unreachable: onApps,
  supervisor_unreachable: onApps,
  // Automations (internal/automations)
  automation_broken_reference: onAutomation,
  automation_owner_missing: onAutomation,
  automation_failing: onAutomation,
  automation_refused: onAutomation,
  automation_flapping: onAutomation,
  automation_sensor_uncovered: { action: 'open_automations', href: to('/admin/automations') },
  automation_events_dropped: onLogs,
  automation_override_store_failed: onLogs,
  automation_no_location: onSettings,
  // Notifications (internal/notify)
  notify_telegram_token_invalid: onNotifications,
  notify_app_push_invalid: onNotifications,
  // Calendars (internal/calendar)
  calendar_sync_failed: {
    action: 'open_calendar',
    href: (p) => {
      const id = str(p.detail?.source_id);
      return id ? `/admin/calendars/sources/${enc(id)}` : '/admin/calendars';
    }
  }
};

/** The button of a problem (page and i18n action key), or null for a kind this table does not know (raw text, no button). */
export function problemAction(p: KindProblem, ctx: KindContext = {}): { href: string; action: string } | null {
  const info = Object.hasOwn(PROBLEM_KINDS, p.kind) ? PROBLEM_KINDS[p.kind] : undefined;
  return info ? { href: info.href(p, ctx), action: info.action } : null;
}
