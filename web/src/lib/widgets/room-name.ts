import { getContext, setContext } from 'svelte';

/** Separators between a device name and a room ("Klimasensor – Bad", "Lampe-Bad", "Lampe Bad", "Lampe · Bad"). */
const SEP = /[\s–—\-·:]/;
const LEADING = /^[\s–—\-·:]+/;
const TRAILING = /[\s–—\-·:]+$/;
/** A rest that only hangs on the room (Küche und Essen in Küche would leave 'und Essen'): the name names more than the room and stays whole. */
const JOINS_START = /^(und|oder|and|or|mit|with|[&+/,])(\s|$)/i;
const JOINS_END = /(^|\s)(und|oder|and|or|mit|with|[&+/,])$/i;

/**
 * The name without the room it stands under: "Klimasensor Wohnzimmer" in the
 * section "Wohnzimmer" becomes "Klimasensor". The room is only taken off at
 * the end or at the start, as a whole word (case does not matter, "Badlampe"
 * stays "Badlampe" in "Bad"); separators next to it go too. Nothing left (the
 * name is the room): the full name. Display only: callers keep the full name
 * for titles and accessible names.
 */
export function stripRoom(name: string, room: string | null | undefined): string {
  const r = (room ?? '').trim();
  const n = name.trim();
  if (!r || !n) return name;
  const ln = n.toLocaleLowerCase('de');
  const lr = r.toLocaleLowerCase('de');
  // Case mapping that changes the length would shift the cut: leave such names alone.
  if (ln.length !== n.length || lr.length !== r.length) return name;
  if (ln.endsWith(lr) && (ln.length === lr.length || SEP.test(ln[ln.length - lr.length - 1]))) {
    const rest = n.slice(0, n.length - r.length).replace(TRAILING, '');
    return rest && !JOINS_END.test(rest) ? rest : name;
  }
  if (ln.startsWith(lr) && ln.length > lr.length && SEP.test(ln[lr.length])) {
    const rest = n.slice(r.length).replace(LEADING, '');
    return rest && !JOINS_START.test(rest) ? rest : name;
  }
  return name;
}

/** The room a section stands for (generated dashboards group by room): its area and the heading it shows. */
export interface SectionRoom {
  areaId: string;
  title: string;
}

const KEY = Symbol('section-room');

/** Called by a section: `get` gives the current room, or null when the section is no unambiguous room. */
export function provideSectionRoom(get: () => SectionRoom | null): void {
  setContext(KEY, get);
}

/** Call while a widget initialises: the section's room, read later (a component's context is only reachable at init). */
export function useSectionRoom(): () => SectionRoom | null {
  const get = getContext<(() => SectionRoom | null) | undefined>(KEY);
  return () => get?.() ?? null;
}

/**
 * The name of the room the widget's device is shown under, or '': only when
 * the section is tied to an area, its heading is that area's name and the
 * device sits in that area (a hand-made section with another heading says
 * more than the room does, so the name stays whole there).
 */
export function roomOf(section: SectionRoom | null, device: { area?: { id: string; name: string } | null }): string {
  const area = device.area;
  if (!section || !area || !section.areaId || section.areaId !== area.id) return '';
  return section.title.trim().toLocaleLowerCase('de') === area.name.trim().toLocaleLowerCase('de') ? area.name : '';
}
