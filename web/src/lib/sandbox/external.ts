import { MAX_EXTERNAL_URL } from './protocol';

/**
 * Opening an external page for a plugin page (window.smarthome.openExternal).
 * The frame cannot open windows itself (its sandbox has no allow-popups);
 * the platform does it, after checking the URL, the user gesture and the
 * rate, and only after the user confirmed the host name in a dialog.
 *
 * Shared by both sides: no imports of the app.
 */

/**
 * The URL a page may open: https only, no credentials, no control
 * characters or whitespace, at most MAX_EXTERNAL_URL long, with a host name.
 * Returns the parsed URL (its host is punycode for international names, so
 * lookalike letters show up as what they are) or null.
 */
export function externalTarget(raw: unknown): URL | null {
  if (typeof raw !== 'string' || raw.length === 0 || raw.length > MAX_EXTERNAL_URL) return null;
  if (/[\s\x00-\x1f\x7f\\]/.test(raw)) return null;
  let u: URL;
  try {
    u = new URL(raw);
  } catch {
    return null;
  }
  if (u.protocol !== 'https:' || u.hostname === '' || u.username !== '' || u.password !== '') return null;
  return u;
}

/** At most this many pages are opened per RATE_WINDOW_MS (confirmed or not). */
export const RATE_MAX = 3;
export const RATE_WINDOW_MS = 60_000;

export interface ExternalOpenerDeps {
  /** Asks the user; true when confirmed. Only one question is open at a time. */
  confirm(host: string, url: string): Promise<boolean>;
  /** Opens the page. */
  open(url: string): void;
  /** Whether the user acted just now (the platform's own user activation); defaults to "yes" if unknown. */
  userActive?: () => boolean;
  now?: () => number;
}

/** The platform's side: validates, rate limits, asks, opens. Rejects with the error code the frame gets. */
export function createExternalOpener(deps: ExternalOpenerDeps) {
  const now = deps.now ?? Date.now;
  const stamps: number[] = [];
  let asking = false;
  return async (args: { url: unknown; gesture: unknown }): Promise<{ opened: boolean }> => {
    const target = externalTarget(args.url);
    if (!target) throw new Error('invalid_url');
    // The frame's flag alone is not trusted: the platform's own user activation counts, too.
    if (args.gesture !== true || deps.userActive?.() === false) throw new Error('gesture_required');
    if (asking) throw new Error('busy');
    const t = now();
    while (stamps.length > 0 && t - stamps[0] >= RATE_WINDOW_MS) stamps.shift();
    if (stamps.length >= RATE_MAX) throw new Error('rate_limited');
    stamps.push(t);
    asking = true;
    let ok = false;
    try {
      ok = await deps.confirm(target.hostname, target.href);
    } finally {
      asking = false;
    }
    if (!ok) return { opened: false };
    deps.open(target.href);
    return { opened: true };
  };
}

/** How the platform opens the page: a new tab with no access to the app and no referrer. */
export function openInNewTab(url: string): void {
  window.open(url, '_blank', 'noopener,noreferrer');
}

/** The platform's own user activation (false only when the browser says there is none). */
export function platformUserActive(): boolean {
  return typeof navigator === 'undefined' || !navigator.userActivation || navigator.userActivation.isActive;
}
