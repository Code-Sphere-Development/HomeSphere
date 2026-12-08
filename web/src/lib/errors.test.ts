import { beforeEach, expect, test } from 'vitest';
import { ApiError } from './api';
import { credentialsErrorMessage, errorMessage } from './errors';
import { setLocale, t } from './i18n';

beforeEach(() => setLocale('de'));

test('known codes map to their translation', () => {
  for (const code of ['account_locked', 'rate_limited', 'host_not_allowed', 'invalid_credentials']) {
    expect(errorMessage(new ApiError(code, 403))).toBe(t(`errors.${code}`));
  }
});

test('unknown codes and foreign errors give the generic message', () => {
  expect(errorMessage(new ApiError('brand_new_code', 500))).toBe(t('errors.unknown'));
  expect(errorMessage(new Error('x'))).toBe(t('errors.unknown'));
});

test('Zigbee plugin errors have their own texts in both languages', () => {
  for (const code of ['plugin_level_too_low', 'plugin_read_only', 'plugin_mqtt_error']) {
    for (const lang of ['de', 'en'] as const) {
      setLocale(lang);
      const msg = errorMessage(new ApiError(code, 502));
      expect(msg).toBe(t(`errors.${code}`));
      expect(msg).not.toBe(t('errors.unknown'));
    }
  }
});

test('messages follow the language', () => {
  setLocale('en');
  expect(errorMessage(new ApiError('rate_limited', 429))).toBe(t('errors.rate_limited'));
  expect(t('errors.rate_limited')).toMatch(/Too many/);
});

test('invalid input is generic; credential forms name username and password', () => {
  const e = new ApiError('invalid_input', 400);
  expect(errorMessage(e)).toBe('Die Eingabe ist ungültig.');
  expect(credentialsErrorMessage(e)).toMatch(/Benutzername und Passwort/);
  expect(credentialsErrorMessage(new ApiError('rate_limited', 429))).toBe(t('errors.rate_limited'));
});
