import { ApiError } from './api';
import { t } from './i18n';

/** A user-facing, translated message for a failed request. */
export function errorMessage(e: unknown): string {
  const code = e instanceof ApiError ? e.code : 'unknown';
  const key = `errors.${code}`;
  const msg = t(key);
  return msg === key ? t('errors.unknown') : msg;
}
