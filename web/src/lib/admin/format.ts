import { t } from '$lib/i18n';

/** "2026-11-20T08:00:00Z" -> value of an <input type="datetime-local"> (local time). */
export function toLocalInput(iso: string | null | undefined): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const p = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
}

/** datetime-local value -> RFC 3339 (UTC), or null when empty/invalid. */
export function fromLocalInput(v: string): string | null {
  if (!v) return null;
  const d = new Date(v);
  return Number.isNaN(d.getTime()) ? null : d.toISOString();
}

/** A translated label of `${prefix}.${key}`, falling back to the key itself. */
export function label(prefix: string, key: string): string {
  const k = `${prefix}.${key}`;
  const s = t(k);
  return s === k ? key : s;
}

export function formatBytes(n: number): string {
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  let v = n;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${i === 0 ? v : v.toFixed(1)} ${units[i]}`;
}

/** First translation found under any of the prefixes, else the raw key (unknown codes stay readable). */
export function labelAny(prefixes: string[], key: string): string {
  for (const p of prefixes) {
    const k = `${p}.${key}`;
    const s = t(k);
    if (s !== k) return s;
  }
  return key;
}
