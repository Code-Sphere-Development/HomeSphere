import type { HubNode } from './admin-nav';

/**
 * The global search (⌘K): normalising, ranking and grouping as pure
 * functions. Where the entries come from: searchSources.ts; the dialog:
 * components/search/SearchDialog.svelte.
 */

/** The groups in their fixed display order. */
export const SEARCH_GROUPS = ['dashboards', 'devices', 'rooms', 'automations', 'pages'] as const;
export type SearchGroupId = (typeof SEARCH_GROUPS)[number];

/** At most this many hits per group. */
export const GROUP_LIMIT = 6;

export interface SearchItem {
  /** Unique within its group. */
  id: string;
  group: SearchGroupId;
  /** The name shown (and matched first). */
  label: string;
  /** The second line (and searched with the name): path, room, kind … */
  sub?: string;
  /** More searchable text that is not shown (descriptions). */
  extra?: string;
  href: string;
  /** An icon path (@mdi/js); absent: the dialog's group icon. */
  icon?: string;
}

export interface SearchGroup {
  id: SearchGroupId;
  items: SearchItem[];
}

/** Lower case without diacritics (ä = a), whitespace folded. */
export function normalize(s: string): string {
  return s
    .normalize('NFD')
    .replace(/[̀-ͯ]/g, '')
    .toLocaleLowerCase()
    .replace(/\s+/g, ' ')
    .trim();
}

/** The words of a query: all of them must occur. */
export const tokens = (query: string): string[] => normalize(query).split(' ').filter(Boolean);

/**
 * How well an item matches, or null when it does not: 0 = the name starts
 * with the first word, 1 = every word is in the name, 2 = the rest is found
 * in the second line or the extra text. Lower is better.
 */
export function rank(item: SearchItem, words: string[]): number | null {
  if (words.length === 0) return null;
  const name = normalize(item.label);
  const all = `${name} ${normalize(item.sub ?? '')} ${normalize(item.extra ?? '')}`;
  if (!words.every((w) => all.includes(w))) return null;
  if (name.startsWith(words[0])) return 0;
  return words.every((w) => name.includes(w)) ? 1 : 2;
}

/**
 * Items matching `query`, in groups of the fixed order (empty groups left
 * out). Within a group: rank, then name (localeCompare of `lang`); at most
 * `limit` per group. An empty query lists the "quick targets": the
 * dashboards and pages in the order they were given.
 */
export function search(items: SearchItem[], query: string, lang: string, limit = GROUP_LIMIT): SearchGroup[] {
  const words = tokens(query);
  const out: SearchGroup[] = [];
  for (const id of SEARCH_GROUPS) {
    const mine = items.filter((i) => i.group === id);
    let hits: SearchItem[];
    if (words.length === 0) {
      hits = id === 'dashboards' || id === 'pages' ? mine : [];
    } else {
      hits = mine
        .map((item) => ({ item, r: rank(item, words) }))
        .filter((x): x is { item: SearchItem; r: number } => x.r !== null)
        .sort((a, b) => a.r - b.r || a.item.label.localeCompare(b.item.label, lang))
        .map((x) => x.item);
    }
    if (hits.length > 0) out.push({ id, items: hits.slice(0, limit) });
  }
  return out;
}

/** The hits as one list in display order (the keyboard walks over the groups). */
export const flatHits = (groups: SearchGroup[]): SearchItem[] => groups.flatMap((g) => g.items);

/** The index after `from` moved by `step` (1 or -1), wrapping around; -1 for an empty list. */
export function moveActive(from: number, step: 1 | -1, count: number): number {
  if (count === 0) return -1;
  if (from < 0) return step === 1 ? 0 : count - 1;
  return (from + step + count) % count;
}

/**
 * The pages of a navigation tree (Verwaltung or Einstellungen) as items:
 * name and description searchable, the path ("Verwaltung › Geräte & Dienste")
 * as second line. The same page twice (an area and its first tab share an
 * address) is listed once per name.
 */
export function pageItems(root: HubNode): SearchItem[] {
  const out: SearchItem[] = [];
  const seen = new Set<string>();
  const walk = (n: HubNode, trail: string[]) => {
    const key = `${n.href}\n${n.label}`;
    if (!seen.has(key)) {
      seen.add(key);
      out.push({
        id: key,
        group: 'pages',
        label: n.label,
        sub: trail.length > 0 ? trail.join(' › ') : undefined,
        extra: n.description || undefined,
        href: n.href,
        icon: n.icon || undefined
      });
    }
    for (const c of n.children ?? []) walk(c, [...trail, n.label]);
  };
  walk(root, []);
  return out;
}

/** Whether a key event is the shortcut that opens the search (⌘K, Ctrl+K). */
export const isSearchShortcut = (e: Pick<KeyboardEvent, 'key' | 'metaKey' | 'ctrlKey' | 'altKey' | 'shiftKey'>): boolean =>
  e.key.toLowerCase() === 'k' && (e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey;

/** Whether the shortcut stays out of the way: a text field inside another dialog has the focus. */
export function insideDialogField(target: EventTarget | null): boolean {
  const el = target as HTMLElement | null;
  if (!el || typeof el.matches !== 'function') return false;
  const field = el.matches('input:not([type=checkbox],[type=radio],[type=button],[type=submit]), textarea, select') || el.isContentEditable;
  return field && el.closest('[role="dialog"]') !== null;
}
