import { field } from '$lib/devices';

/**
 * Data preparation of the `news_list` widget: pure functions over what a
 * sensor reports (an array of plain objects under a key of its state or
 * attributes). Everything that reaches the page is text: the widget never
 * renders HTML from this data, and a link only survives when it is https.
 */

export const NEWS_DEFAULT_KEY = 'schlagzeilen';
export const NEWS_DEFAULT_STALE_KEY = 'veraltet';

/** The names of the item fields to read: the defaults are German like the usual feed. */
export interface NewsFields {
  title: string;
  link: string;
  source: string;
  age: string;
  category: string;
  important: string;
}

export const NEWS_FIELD_DEFAULTS: NewsFields = {
  title: 'titel',
  link: 'link',
  source: 'quelle',
  age: 'alter',
  category: 'kategorie',
  important: 'wichtig'
};

export interface NewsItem {
  title: string;
  /** An https address, else undefined (no link is rendered). */
  link?: string;
  source: string;
  age: string;
  category: string;
  /** The emoji configured for the category ("" when none). */
  emoji: string;
  important: boolean;
}

const text = (v: unknown, max: number): string => {
  if (typeof v === 'string') return v.trim().slice(0, max);
  if (typeof v === 'number' && Number.isFinite(v)) return String(v);
  return '';
};

/** The key names of the config (`field_title`, …), each falling back to its default when empty or not a name. */
export function newsFields(config: Record<string, unknown>): NewsFields {
  const pick = (k: keyof NewsFields): string => {
    const v = config[`field_${k}`];
    return typeof v === 'string' && /^[\w.-]{1,64}$/.test(v.trim()) ? v.trim() : NEWS_FIELD_DEFAULTS[k];
  };
  return { title: pick('title'), link: pick('link'), source: pick('source'), age: pick('age'), category: pick('category'), important: pick('important') };
}

/** The category → emoji pairs of the config (`categories`: [{name, emoji}]), keyed by the lower-case name. */
export function categoryEmojis(config: Record<string, unknown>): Map<string, string> {
  const out = new Map<string, string>();
  const raw = config.categories;
  if (!Array.isArray(raw)) return out;
  for (const e of raw.slice(0, 50)) {
    if (!e || typeof e !== 'object') continue;
    const r = e as Record<string, unknown>;
    const name = typeof r.name === 'string' ? r.name.trim().toLowerCase() : '';
    const emoji = typeof r.emoji === 'string' ? r.emoji.trim().slice(0, 8) : '';
    if (name && emoji) out.set(name, emoji);
  }
  return out;
}

/** The address only when it is a plain https URL (no credentials, no control characters), else undefined. */
export function safeHttpsLink(raw: unknown): string | undefined {
  if (typeof raw !== 'string' || raw === '' || raw.length > 2048 || /[\s\x00-\x1f\x7f\\]/.test(raw)) return undefined;
  try {
    const u = new URL(raw);
    if (u.protocol !== 'https:' || u.username !== '' || u.password !== '') return undefined;
    return u.href;
  } catch {
    return undefined;
  }
}

/** A title cut to `max` characters with an ellipsis (0: not cut). */
export function truncateText(s: string, max: number): string {
  if (max <= 0) return s;
  const chars = [...s];
  return chars.length <= max ? s : `${chars.slice(0, Math.max(1, max - 1)).join('').trimEnd()}…`;
}

const truthy = (v: unknown): boolean => v === true || v === 1 || (typeof v === 'string' && ['true', '1', 'ja', 'yes'].includes(v.trim().toLowerCase()));

/** The array under `key`: of the reported state first, else of the capability's attributes. */
function arrayAt(reported: unknown, attributes: Record<string, unknown> | undefined, key: string): unknown[] | null {
  const a = field(reported, key) ?? attributes?.[key];
  return Array.isArray(a) ? a : null;
}

/**
 * The items of the list: objects with a title, in the order of the array,
 * at most `limit` (default 5), titles cut to `truncate` characters.
 * Entries that are not objects or have no title are skipped.
 */
export function newsItems(reported: unknown, attributes: Record<string, unknown> | undefined, config: Record<string, unknown>): NewsItem[] {
  const key = typeof config.key === 'string' && /^[\w.-]{1,64}$/.test(config.key.trim()) ? config.key.trim() : NEWS_DEFAULT_KEY;
  const list = arrayAt(reported, attributes, key);
  if (!list) return [];
  const f = newsFields(config);
  const emojis = categoryEmojis(config);
  const limit = Number.isInteger(config.max_items) && (config.max_items as number) >= 1 ? Math.min(50, config.max_items as number) : 5;
  const cut = Number.isInteger(config.truncate) && (config.truncate as number) > 0 ? Math.min(300, config.truncate as number) : 0;
  const out: NewsItem[] = [];
  for (const e of list) {
    if (out.length >= limit) break;
    if (!e || typeof e !== 'object' || Array.isArray(e)) continue;
    const r = e as Record<string, unknown>;
    const title = text(r[f.title], 500);
    if (!title) continue;
    const category = text(r[f.category], 60);
    out.push({
      title: truncateText(title, cut),
      link: safeHttpsLink(r[f.link]),
      source: text(r[f.source], 60),
      age: text(r[f.age], 40),
      category,
      emoji: emojis.get(category.toLowerCase()) ?? '',
      important: truthy(r[f.important])
    });
  }
  return out;
}

/** Whether the sensor says its list is stale (`veraltet` by default, in the state or the attributes). */
export function newsStale(reported: unknown, attributes: Record<string, unknown> | undefined, config: Record<string, unknown>): boolean {
  const key = typeof config.stale_key === 'string' && /^[\w.-]{1,64}$/.test(config.stale_key.trim()) ? config.stale_key.trim() : NEWS_DEFAULT_STALE_KEY;
  return truthy(field(reported, key) ?? attributes?.[key]);
}
