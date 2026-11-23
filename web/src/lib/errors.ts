import { ApiError } from './api';
import { t } from './i18n';

/** A user-facing, translated message for a failed request. */
export function errorMessage(e: unknown): string {
  const code = e instanceof ApiError ? e.code : 'unknown';
  const key = `errors.${code}`;
  const msg = t(key);
  return msg === key ? t('errors.unknown') : msg;
}

/**
 * errorMessage for forms with username and password (sign-in, setup,
 * invitation, password change): an invalid input there means those fields.
 */
export function credentialsErrorMessage(e: unknown): string {
  return e instanceof ApiError && e.code === 'invalid_input' ? t('errors.invalid_credentials_input') : errorMessage(e);
}
