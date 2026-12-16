import { ApiError } from '$lib/api';
import { t } from '$lib/i18n';
import { isGoDuration } from './duration';

export type SettingKind = 'duration' | 'int' | 'lines' | 'text' | 'locale' | 'json' | 'number' | 'price' | 'timezone' | 'url' | 'bool' | 'time';

export interface SettingDef {
  key: string;
  kind: SettingKind;
  group: 'general' | 'access' | 'security' | 'retention' | 'plugins' | 'backup' | 'location' | 'tasks' | 'apps' | 'energy' | 'map';
  /** It has a hint of its own (admin.settings.key_hints.<key>), shown with that of its kind. */
  hint?: boolean;
}

/** The core's settings (the Register calls in internal/), grouped for the page. */
export const SETTINGS: SettingDef[] = [
  { key: 'trusted_proxies', kind: 'lines', group: 'access' },
  { key: 'allowed_origins', kind: 'lines', group: 'access' },
  { key: 'login_rate_per_minute', kind: 'int', group: 'access' },
  { key: 'notify.push_contact', kind: 'text', group: 'access' },
  { key: 'security.require_admin_2fa', kind: 'bool', group: 'security' },
  { key: 'session_lifetime', kind: 'duration', group: 'security' },
  { key: 'password_min_length', kind: 'int', group: 'security' },
  { key: 'lockout_threshold', kind: 'int', group: 'security' },
  { key: 'lockout_window', kind: 'duration', group: 'security' },
  { key: 'lockout_duration', kind: 'duration', group: 'security' },
  { key: 'command_confirm_timeout', kind: 'duration', group: 'security' },
  { key: 'audit_retention_security_days', kind: 'int', group: 'retention' },
  { key: 'audit_retention_days', kind: 'int', group: 'retention' },
  { key: 'history_retention_days', kind: 'int', group: 'retention' },
  { key: 'history_retention_overrides', kind: 'json', group: 'retention' },
  { key: 'plugin_command_timeout', kind: 'duration', group: 'plugins' },
  { key: 'plugin_start_timeout', kind: 'duration', group: 'plugins' },
  { key: 'plugin_locale', kind: 'locale', group: 'general', hint: true },
  { key: 'backup_schedule', kind: 'text', group: 'backup' },
  { key: 'backup_keep', kind: 'int', group: 'backup' },
  { key: 'backup_target_dir', kind: 'text', group: 'backup' },
  { key: 'location.address', kind: 'text', group: 'location' },
  { key: 'location.latitude', kind: 'number', group: 'location' },
  { key: 'location.longitude', kind: 'number', group: 'location' },
  { key: 'location.timezone', kind: 'timezone', group: 'location' },
  { key: 'location.radius_m', kind: 'int', group: 'location' },
  { key: 'tasks.done_visible_days', kind: 'int', group: 'tasks', hint: true },
  { key: 'tasks.history_days', kind: 'int', group: 'tasks', hint: true },
  { key: 'tasks.default_reminder_time', kind: 'time', group: 'tasks', hint: true },
  { key: 'apps.platform_url', kind: 'url', group: 'apps' },
  { key: 'energy.price_ct_per_kwh', kind: 'price', group: 'energy', hint: true },
  { key: 'map.enabled', kind: 'bool', group: 'map' },
  { key: 'map.tile_url', kind: 'text', group: 'map', hint: true },
  { key: 'map.attribution', kind: 'text', group: 'map', hint: true }
];

/** Editable text of a setting's JSON value. */
export function toText(def: SettingDef, v: unknown): string {
  if (def.kind === 'lines') return Array.isArray(v) ? v.join('\n') : '';
  if (def.kind === 'json') return JSON.stringify(v ?? {}, null, 2);
  if (def.kind === 'price') return typeof v === 'number' && v > 0 ? String(v) : ''; // 0 = no price
  return v === null || v === undefined ? '' : String(v);
}

/** The JSON value of an edited text, or an error message (translated). */
export function fromText(def: SettingDef, text: string): { ok: true; value: unknown } | { ok: false; error: string } {
  switch (def.kind) {
    case 'duration':
      return isGoDuration(text) ? { ok: true, value: text.trim() } : { ok: false, error: t('admin.settings.err_duration') };
    case 'int': {
      const n = Number(text.trim());
      return text.trim() !== '' && Number.isInteger(n) ? { ok: true, value: n } : { ok: false, error: t('admin.settings.err_int') };
    }
    case 'number': {
      const s = text.trim().replace(',', '.');
      const n = Number(s);
      return s !== '' && Number.isFinite(n) ? { ok: true, value: n } : { ok: false, error: t('admin.settings.err_number') };
    }
    case 'price': {
      // Empty = no price (the core stores 0); a decimal comma is fine.
      const s = text.trim().replace(',', '.');
      if (s === '') return { ok: true, value: 0 };
      const n = Number(s);
      return Number.isFinite(n) && n >= 0 ? { ok: true, value: n } : { ok: false, error: t('admin.settings.err_number') };
    }
    case 'bool':
      return { ok: true, value: text === 'true' };
    case 'time': {
      const v = text.trim();
      return /^([01]\d|2[0-3]):[0-5]\d$/.test(v) ? { ok: true, value: v } : { ok: false, error: t('admin.settings.err_time') };
    }
    case 'lines':
      return { ok: true, value: text.split('\n').map((l) => l.trim()).filter(Boolean) };
    case 'json':
      try {
        const v = JSON.parse(text);
        return typeof v === 'object' && v !== null && !Array.isArray(v) ? { ok: true, value: v } : { ok: false, error: t('admin.settings.err_json') };
      } catch {
        return { ok: false, error: t('admin.settings.err_json') };
      }
    default:
      return { ok: true, value: text.trim() };
  }
}

/** Only the settings whose text changed, as the PATCH body (avoids re-validating untouched ones). */
export function changedSettings(
  defs: SettingDef[],
  original: Record<string, unknown>,
  texts: Record<string, string>
): { body: Record<string, unknown>; errors: Record<string, string> } {
  const body: Record<string, unknown> = {};
  const errors: Record<string, string> = {};
  for (const def of defs) {
    if (!(def.key in texts) || texts[def.key] === toText(def, original[def.key])) continue;
    const r = fromText(def, texts[def.key]);
    if (r.ok) body[def.key] = r.value;
    else errors[def.key] = r.error;
  }
  return { body, errors };
}

/**
 * Maps the core's English validation message of a setting
 * ("invalid value: must be at least 1h") to a translated one.
 */
export function settingError(e: unknown): string {
  if (!(e instanceof ApiError) || e.code !== 'invalid_input') return '';
  const m = e.message;
  let r: RegExpMatchArray | null;
  if ((r = m.match(/must be at least (\S+)/))) return t('admin.settings.err_min', { min: r[1] });
  if ((r = m.match(/must be between (\S+) and (\S+)/))) return t('admin.settings.err_range', { min: r[1], max: r[2] });
  if (/time zone/.test(m)) return t('admin.settings.err_timezone');
  if (/time of day HH:MM/.test(m)) return t('admin.settings.err_time');
  if (/HH:MM/.test(m)) return t('admin.settings.err_schedule');
  if (/must start with https/.test(m)) return t('admin.settings.err_tile_https');
  if (/must contain \{[zxy]\}|placeholders|valid address/.test(m)) return t('admin.settings.err_tile_template');
  if (/absolute path/.test(m)) return t('admin.settings.err_abs_path');
  if (/directory|writable|permission/i.test(m)) return t('admin.settings.err_dir');
  if (/de or en/.test(m)) return t('admin.settings.err_locale');
  if ((r = m.match(/unknown setting (\S+)/))) return t('admin.settings.err_unknown', { key: r[1] });
  return t('admin.settings.err_invalid', { detail: m.replace(/^invalid value:\s*/, '') });
}
