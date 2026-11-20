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
 * A unique key per problem: the same kind may occur several times (two
 * administrators without 2FA), told apart by their detail.
 */
export function problemKey(p: Problem): string {
  const d = p.detail ?? {};
  const who = typeof d.user_id === 'string' ? d.user_id : JSON.stringify(d);
  return [p.kind, p.capability_id ?? '', p.device_id ?? '', p.plugin_id ?? '', p.area_id ?? '', who].join('/');
}

/** What a problem concerns, in words (device name, plugin, user). */
export function problemSubject(p: Problem, deviceName: (id?: string) => string): string {
  const d = p.detail ?? {};
  return deviceName(p.device_id) || p.plugin_id || (typeof d.username === 'string' ? d.username : '');
}
