import { field, num, str, type Capability } from '$lib/devices';

/** The keys of the remote control pad, in the order of the pad (up, down, left, right, select, …). */
export const PAD_KEYS = ['up', 'down', 'left', 'right', 'select', 'back', 'home', 'menu', 'play_pause', 'volume_up', 'volume_down', 'channel_up', 'channel_down'] as const;

/** Largest data URL image shown (a cover from the plugin itself, not a way to smuggle large data). */
const MAX_DATA_URL = 512 * 1024;

/**
 * The address of a cover image a media player may show: an https URL, a
 * path on the app's own origin, or a small raster image as data URL (no
 * SVG: it could carry script). Anything else (http, javascript:, other
 * schemes, credentials in the URL) gives null and the image is not shown.
 */
export function safeImageUrl(raw: unknown, origin: string = typeof location === 'undefined' ? 'http://localhost' : location.origin): string | null {
  if (typeof raw !== 'string' || raw === '' || raw.length > MAX_DATA_URL) return null;
  if (raw.startsWith('data:')) return /^data:image\/(png|jpeg|gif|webp);base64,[A-Za-z0-9+/]+=*$/.test(raw) ? raw : null;
  if (raw.length > 2048 || /[\s\x00-\x1f\x7f\\]/.test(raw)) return null;
  const local = raw.startsWith('/');
  let u: URL;
  try {
    u = new URL(raw, local ? origin : undefined); // anything but a path needs a scheme of its own
  } catch {
    return null;
  }
  if (u.username !== '' || u.password !== '') return null;
  // "//host/x" is protocol-relative, not a path of ours.
  if (local) return !raw.startsWith('//') && u.origin === new URL(origin).origin ? u.pathname + u.search : null;
  return u.protocol === 'https:' ? u.href : null;
}

/** An entry of attributes.media_list: a playlist, channel or app. */
export interface MediaItem {
  id: string;
  name: string;
  kind: string;
}

/** The media_list attribute, cleaned: entries with an id, at most 200. */
export function mediaList(cap: Capability): MediaItem[] {
  const raw = cap.attributes.media_list;
  if (!Array.isArray(raw)) return [];
  const out: MediaItem[] = [];
  for (const e of raw.slice(0, 200)) {
    if (typeof e !== 'object' || e === null) continue;
    const r = e as Record<string, unknown>;
    if (typeof r.id !== 'string' || r.id === '') continue;
    out.push({ id: r.id, name: typeof r.name === 'string' && r.name ? r.name : r.id, kind: typeof r.kind === 'string' ? r.kind : '' });
  }
  return out;
}

/** A string list attribute (source_list, keys), without empty or non-string entries. */
export function stringAttr(cap: { attributes: Record<string, unknown> }, key: string): string[] {
  const raw = cap.attributes[key];
  return Array.isArray(raw) ? raw.filter((v): v is string => typeof v === 'string' && v !== '') : [];
}

/** "3:05" or "1:02:03" for a number of seconds; "" if not a usable number. */
export function clock(seconds: number | undefined): string {
  if (seconds === undefined || !Number.isFinite(seconds) || seconds < 0) return '';
  const s = Math.floor(seconds);
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const ss = String(s % 60).padStart(2, '0');
  return h > 0 ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`;
}

/** What a media player reports about the current media (all optional, text only). */
export function nowPlaying(reported: unknown) {
  return {
    title: str(reported, 'media_title'),
    artist: str(reported, 'media_artist'),
    album: str(reported, 'media_album'),
    image: safeImageUrl(field(reported, 'media_image_url')),
    position: num(reported, 'position'),
    duration: num(reported, 'duration')
  };
}
