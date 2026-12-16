// @vitest-environment happy-dom
import { beforeEach, expect, test } from 'vitest';
import { ApiError } from '$lib/api';
import { setLocale } from '$lib/i18n';
import { changedSettings, SETTINGS, settingError } from './settings';

beforeEach(() => setLocale('de'));

test('only changed settings are sent', () => {
  const original = { session_lifetime: '720h', backup_target_dir: '/gone', trusted_proxies: ['10.0.0.1'], backup_keep: 7 };
  const texts = { session_lifetime: '48h', backup_target_dir: '/gone', trusted_proxies: '10.0.0.1', backup_keep: '7' };
  const { body, errors } = changedSettings(SETTINGS, original, texts);
  expect(body).toEqual({ session_lifetime: '48h' });
  expect(errors).toEqual({});
});

test('lists are split by line, numbers and durations are validated before sending', () => {
  const original = { allowed_origins: [], backup_keep: 7, lockout_window: '15m' };
  const { body, errors } = changedSettings(SETTINGS, original, {
    allowed_origins: 'https://a.example\n\n https://b.example ',
    backup_keep: '7.5',
    lockout_window: 'soon'
  });
  expect(body).toEqual({ allowed_origins: ['https://a.example', 'https://b.example'] });
  expect(Object.keys(errors).sort()).toEqual(['backup_keep', 'lockout_window']);
});

test('core validation messages map to translated texts', () => {
  const e = (m: string) => new ApiError('invalid_input', 400, m);
  expect(settingError(e('invalid value: must be at least 1h'))).toContain('1h');
  expect(settingError(e('invalid value: must be a time "HH:MM" or empty'))).toContain('HH:MM');
  expect(settingError(e('invalid value: must be an absolute path or empty'))).toContain('absolut');
  expect(settingError(new ApiError('forbidden', 403))).toBe('');
});

test('location settings: decimal numbers (comma allowed) and range/zone messages', () => {
  const original = { 'location.latitude': 0, 'location.longitude': 0, 'location.timezone': '' };
  const ok = changedSettings(SETTINGS, original, { 'location.latitude': '52,52', 'location.longitude': '13.405', 'location.timezone': ' Europe/Berlin ' });
  expect(ok.body).toEqual({ 'location.latitude': 52.52, 'location.longitude': 13.405, 'location.timezone': 'Europe/Berlin' });
  const bad = changedSettings(SETTINGS, original, { 'location.latitude': 'north', 'location.longitude': '', 'location.timezone': '' });
  expect(Object.keys(bad.errors).sort()).toEqual(['location.latitude', 'location.longitude']);
  const e = (m: string) => new ApiError('invalid_input', 400, m);
  expect(settingError(e('invalid value: must be between -90 and 90'))).toContain('-90');
  expect(settingError(e('invalid value: must be an IANA time zone such as Europe/Berlin or empty'))).toContain('Zeitzone');
});

test('apps.platform_url is a trimmed text setting of its own group', () => {
  const def = SETTINGS.find((d) => d.key === 'apps.platform_url');
  expect(def).toMatchObject({ kind: 'url', group: 'apps' });
  const { body, errors } = changedSettings(SETTINGS, { 'apps.platform_url': '' }, { 'apps.platform_url': ' https://home.example.org ' });
  expect(errors).toEqual({});
  expect(body).toEqual({ 'apps.platform_url': 'https://home.example.org' });
});

test('energy.price_ct_per_kwh: decimal comma, empty = no price (0), negative refused', () => {
  const def = SETTINGS.find((d) => d.key === 'energy.price_ct_per_kwh');
  expect(def).toMatchObject({ kind: 'price', group: 'energy' });
  const key = 'energy.price_ct_per_kwh';
  expect(changedSettings(SETTINGS, { [key]: 0 }, { [key]: ' 33,5 ' }).body).toEqual({ [key]: 33.5 });
  // 0 is shown empty, and emptying the field sets 0.
  expect(changedSettings(SETTINGS, { [key]: 0 }, { [key]: '' }).body).toEqual({});
  expect(changedSettings(SETTINGS, { [key]: 33.5 }, { [key]: '' }).body).toEqual({ [key]: 0 });
  expect(Object.keys(changedSettings(SETTINGS, { [key]: 0 }, { [key]: '-1' }).errors)).toEqual([key]);
  expect(Object.keys(changedSettings(SETTINGS, { [key]: 0 }, { [key]: 'teuer' }).errors)).toEqual([key]);
});

test('security.require_admin_2fa is a boolean checkbox setting, sent as true/false', () => {
  const def = SETTINGS.find((d) => d.key === 'security.require_admin_2fa');
  expect(def).toMatchObject({ kind: 'bool', group: 'security' });
  const on = changedSettings(SETTINGS, { 'security.require_admin_2fa': false }, { 'security.require_admin_2fa': 'true' });
  expect(on.body).toEqual({ 'security.require_admin_2fa': true });
  const same = changedSettings(SETTINGS, { 'security.require_admin_2fa': true }, { 'security.require_admin_2fa': 'true' });
  expect(same.body).toEqual({});
});

test('plugin_locale is the system language in the general group, with a hint of its own', () => {
  const def = SETTINGS.find((d) => d.key === 'plugin_locale');
  expect(def).toMatchObject({ kind: 'locale', group: 'general', hint: true });
  expect(SETTINGS.filter((d) => d.group === 'plugins').map((d) => d.key)).not.toContain('plugin_locale');
  expect(changedSettings(SETTINGS, { plugin_locale: 'de' }, { plugin_locale: 'en' }).body).toEqual({ plugin_locale: 'en' });
});

test('the task settings: days as whole numbers, the reminder time as HH:MM', () => {
  const tasks = SETTINGS.filter((d) => d.group === 'tasks').map((d) => [d.key, d.kind]);
  expect(tasks).toEqual([
    ['tasks.done_visible_days', 'int'],
    ['tasks.history_days', 'int'],
    ['tasks.default_reminder_time', 'time']
  ]);
  const original = { 'tasks.done_visible_days': 7, 'tasks.history_days': 365, 'tasks.default_reminder_time': '08:00' };
  const ok = changedSettings(SETTINGS, original, { 'tasks.done_visible_days': '0', 'tasks.history_days': '365', 'tasks.default_reminder_time': ' 07:30 ' });
  expect(ok).toEqual({ body: { 'tasks.done_visible_days': 0, 'tasks.default_reminder_time': '07:30' }, errors: {} });
  const bad = changedSettings(SETTINGS, original, { 'tasks.default_reminder_time': '7:30' });
  expect(bad.errors['tasks.default_reminder_time']).toContain('HH:MM');
  expect(settingError(new ApiError('invalid_input', 400, 'invalid value: must be a time of day HH:MM'))).not.toContain('leer');
});

test('the map settings: switch, tile address and credit in a group of their own', () => {
  expect(SETTINGS.filter((d) => d.group === 'map').map((d) => [d.key, d.kind])).toEqual([
    ['map.enabled', 'bool'],
    ['map.tile_url', 'text'],
    ['map.attribution', 'text']
  ]);
  expect(settingError(new ApiError('invalid_input', 400, 'invalid value: must start with https://'))).toContain('https://');
  expect(settingError(new ApiError('invalid_input', 400, 'invalid value: must contain {y}'))).toContain('{y}');
});
