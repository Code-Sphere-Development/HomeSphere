/** healthProblemView of internal/api/health_handlers.go (as far as the admin page needs it). */
export interface Problem {
  kind: string;
  severity: string;
  capability_id?: string;
  device_id?: string;
  area_id?: string;
  plugin_id?: string;
  since: string;
  detail?: Record<string, unknown>;
}

/**
 * A unique, stable key per problem (as the core's Problem.key): kind,
 * capability, device and plugin, plus the user for the kinds that occur
 * once per user (two administrators without 2FA). Changing details (the
 * counts of a mass outage) are not part of it.
 */
export function problemKey(p: Omit<Problem, 'detail'> & { detail?: Record<string, unknown> | null }): string {
  const d = p.detail ?? {};
  const who = typeof d.user_id === 'string' ? d.user_id : '';
  return [p.kind, p.capability_id ?? '', p.device_id ?? '', p.plugin_id ?? '', who].join('/');
}

/** Name of a plugin by ID; falls back to the ID. */
export type PluginName = (id: string) => string;
const pluginIdName: PluginName = (id) => id;

/** What a problem concerns, in words (device name, plugin, user). */
export function problemSubject(p: Problem, deviceName: (id?: string) => string, pluginName: PluginName = pluginIdName): string {
  const d = p.detail ?? {};
  return deviceName(p.device_id) || (p.plugin_id ? pluginName(p.plugin_id) : '') || (typeof d.username === 'string' ? d.username : '');
}

type Translate = (key: string, params?: Record<string, string | number>) => string;

/** Availability reasons the core and plugins agree on; any other value is free text from the plugin. */
export const REASONS = ['no_response', 'left_network', 'battery_empty', 'coordinator_offline', 'bridge_offline', 'interview_failed'];

/** The translated reason of an unavailable problem; unknown (free text) reasons are shown as they are. */
export function reasonText(reason: string, tr: Translate): string {
  return REASONS.includes(reason) ? tr(`health.reasons.${reason}`) : reason;
}

/**
 * Details of a problem in words: the reason an unavailable device gives, the
 * counts of a mass outage. "" when there is nothing to add. Plain text only
 * (reasons come from plugins: never render as HTML).
 */
export function problemDetail(p: Problem, tr: Translate, pluginName: PluginName = pluginIdName): string {
  const d = p.detail ?? {};
  if (p.kind === 'mass_outage' && typeof d.unavailable === 'number' && typeof d.total === 'number') {
    return tr('health.mass_outage', { plugin: p.plugin_id ? pluginName(p.plugin_id) : '', unavailable: d.unavailable, total: d.total });
  }
  if (p.kind === 'unavailable' && typeof d.reason === 'string' && d.reason !== '') {
    return reasonText(d.reason, tr);
  }
  return '';
}
