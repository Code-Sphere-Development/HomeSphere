import { API_BASE } from './api';

const LOGO_RE = /^\/api\/v1\/plugins\/[a-z][a-z0-9_-]{0,63}\/logo$/;

/**
 * The URL of a plugin's logo if it is the core's logo route
 * (/api/v1/plugins/<id>/logo, nothing else: no query, no other host), else
 * '' (the caller shows the symbol instead). Logos are only ever shown as
 * <img src>, never inline: an SVG may carry script.
 */
export function safeLogoUrl(raw: unknown): string {
  if (typeof raw !== 'string' || !raw.startsWith(`${API_BASE}/`)) return '';
  return LOGO_RE.test(raw) ? raw : '';
}
