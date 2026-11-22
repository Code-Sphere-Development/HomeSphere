/**
 * Web Push, pure parts: what the service worker does with a push message and
 * a click, and what the page needs to subscribe. No DOM or worker globals
 * here, so Vitest can test it (the worker is src/service-worker.ts).
 */

export type PushLevel = 'info' | 'warning' | 'critical';

/** The JSON of a push message (internal/notify/webpush payload). */
export interface PushMessage {
  id: string;
  level: PushLevel;
  title: string;
  body: string;
  /** Collapses messages of one key: a repetition replaces the shown one. */
  tag: string;
  /** Where a click leads (a path of the app). */
  url: string;
  count: number;
  repeat: number;
}

/** Where a click goes when the message names nothing usable: the app, which opens its notification center. */
export const CENTER_URL = '/?notifications=1';

/** Message the worker sends to an open window to open the notification center. */
export const OPEN_CENTER = 'open-notifications';

const icon = '/icons/icon-192.png';
const levels: readonly string[] = ['info', 'warning', 'critical'];

/** Reads push data; anything that is not a message with a title is null. */
export function parsePush(raw: unknown): PushMessage | null {
  if (typeof raw !== 'object' || raw === null) return null;
  const r = raw as Record<string, unknown>;
  const str = (v: unknown) => (typeof v === 'string' ? v : '');
  const num = (v: unknown) => (typeof v === 'number' && Number.isFinite(v) && v > 0 ? Math.floor(v) : 0);
  const title = str(r.title).trim();
  if (!title) return null;
  return {
    id: str(r.id),
    level: levels.includes(str(r.level)) ? (r.level as PushLevel) : 'info',
    title,
    body: str(r.body),
    tag: str(r.tag) || str(r.id),
    url: str(r.url),
    count: num(r.count),
    repeat: num(r.repeat)
  };
}

/** The notification to show: title and options for showNotification. */
export function notificationFor(m: PushMessage, origin: string): { title: string; options: NotificationOptions & { renotify?: boolean } } {
  return {
    title: m.count > 1 ? `${m.title} (${m.count}×)` : m.title,
    options: {
      body: m.body,
      icon,
      badge: icon,
      // One shown notification per key; a repetition or a new occurrence
      // alerts again instead of changing silently.
      tag: m.tag || undefined,
      renotify: Boolean(m.tag),
      // A critical message stays until the person reacts.
      requireInteraction: m.level === 'critical',
      data: { url: safeTarget(m.url, origin), id: m.id }
    }
  };
}

/**
 * A click target inside the app: a path (or an absolute URL of the app's own
 * origin), reduced to path, query and fragment. Anything else (another
 * origin, a scheme such as javascript:, junk) is the notification center.
 */
export function safeTarget(url: string, origin: string): string {
  if (!url) return CENTER_URL;
  try {
    const base = new URL(origin);
    const u = new URL(url, base);
    if (u.origin !== base.origin || (u.protocol !== 'https:' && u.protocol !== 'http:')) return CENTER_URL;
    return u.pathname + u.search + u.hash;
  } catch {
    return CENTER_URL;
  }
}

export type ClickPlan =
  | { kind: 'focus'; index: number; url: string; center: boolean }
  | { kind: 'open'; url: string };

/**
 * What a click does: focus an already open window of the app (the first
 * visible one is preferred, so the caller passes them in the order matchAll
 * returned them) and tell it where to go, or open a new window at the target.
 * windows are the URLs of the app's windows.
 */
export function planClick(windows: { url: string; visible?: boolean }[], data: unknown, origin: string): ClickPlan {
  const raw = typeof data === 'object' && data !== null ? (data as { url?: unknown }).url : undefined;
  const url = safeTarget(typeof raw === 'string' ? raw : '', origin);
  const own = windows.map((w, index) => ({ w, index })).filter(({ w }) => {
    try {
      return new URL(w.url).origin === new URL(origin).origin;
    } catch {
      return false;
    }
  });
  const pick = own.find(({ w }) => w.visible) ?? own[0];
  return pick ? { kind: 'focus', index: pick.index, url, center: targetIsCenter(url) } : { kind: 'open', url };
}

/** Whether a target of the app is the notification center (an open window then opens its panel instead of reloading). */
export function targetIsCenter(url: string): boolean {
  return new URL(url, 'https://app.invalid').pathname === '/' && wantsCenter(new URL(url, 'https://app.invalid').search);
}

/** True for the message of a worker that wants the center opened. */
export function isOpenCenterMessage(data: unknown): data is { type: typeof OPEN_CENTER } {
  return typeof data === 'object' && data !== null && (data as { type?: unknown }).type === OPEN_CENTER;
}

/** True when a page's query asks for the center (a click opened a new window). */
export function wantsCenter(search: string): boolean {
  return new URLSearchParams(search).get('notifications') === '1';
}

/** The applicationServerKey of pushManager.subscribe: base64url to bytes. */
export function keyToBytes(b64url: string): Uint8Array<ArrayBuffer> {
  const pad = '='.repeat((4 - (b64url.length % 4)) % 4);
  const bin = atob((b64url + pad).replace(/-/g, '+').replace(/_/g, '/'));
  const out = new Uint8Array(new ArrayBuffer(bin.length));
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

export type PushSupport = 'supported' | 'unsupported' | 'denied';

/** Whether this browser can do Web Push and whether the permission is denied. */
export function pushSupport(env: { serviceWorker?: unknown; PushManager?: unknown; Notification?: { permission: string } }): PushSupport {
  if (!env.serviceWorker || !env.PushManager || !env.Notification) return 'unsupported';
  return env.Notification.permission === 'denied' ? 'denied' : 'supported';
}
