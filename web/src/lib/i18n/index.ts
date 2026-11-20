import { get, writable } from 'svelte/store';
import de from './de.json';
import en from './en.json';

export type Locale = 'de' | 'en';
type Messages = { [key: string]: string | Messages };

const catalogs: Record<Locale, Messages> = { de, en };

export const FALLBACK_LOCALE: Locale = 'de';

/** The active language; components re-render on change ({#key $locale}). */
export const locale = writable<Locale>(FALLBACK_LOCALE);

/** Maps a user's locale ("en", "en-GB", ...) to a supported one; unknown -> de. */
export function resolveLocale(l: string | null | undefined): Locale {
  const base = (l ?? '').toLowerCase().split(/[-_]/)[0];
  return base === 'en' || base === 'de' ? base : FALLBACK_LOCALE;
}

export function setLocale(l: string | null | undefined): void {
  locale.set(resolveLocale(l));
}

function lookup(m: Messages, key: string): string | undefined {
  let cur: string | Messages | undefined = m;
  for (const part of key.split('.')) {
    if (typeof cur !== 'object' || cur === null) return undefined;
    cur = cur[part];
  }
  return typeof cur === 'string' ? cur : undefined;
}

/** Translates key in the active language (missing -> de -> the key itself). */
export function t(key: string, params?: Record<string, string | number>): string {
  const l = get(locale);
  const msg = lookup(catalogs[l], key) ?? lookup(catalogs[FALLBACK_LOCALE], key) ?? key;
  if (!params) return msg;
  return msg.replace(/\{(\w+)\}/g, (whole, name: string) => (name in params ? String(params[name]) : whole));
}

export function formatNumber(n: number, opts?: Intl.NumberFormatOptions): string {
  return new Intl.NumberFormat(get(locale), opts).format(n);
}

export function formatDate(d: Date | number, opts?: Intl.DateTimeFormatOptions): string {
  return new Intl.DateTimeFormat(get(locale), opts ?? { dateStyle: 'medium', timeStyle: 'short' }).format(d);
}
