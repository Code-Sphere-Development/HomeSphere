import type { AdminDevice, Group } from './types';
import { displayName } from '$lib/text';

/** A capability a group may contain, under its device. */
export interface MemberOption {
  id: string;
  /** The capability name; empty when it is the device's only choice (the device name says it all). */
  name: string;
  /** The capability type (light, switch, binary_sensor for a window/door contact or a contact group). */
  type: string;
  /** Groups only: how many members it has. */
  members?: number;
}

export interface MemberDevice {
  id: string;
  name: string;
  area_id: string | null;
  /** Empty = no room. */
  area_name: string;
  is_group: boolean;
  /** The integration(s) behind the device ('' for a group). */
  integration: string;
  options: MemberOption[];
}

/** The fields of the group dialog (what is sent when saving). */
export interface GroupValues {
  id: string;
  name: string;
  area_id: string;
  display_type: string;
  member_ids: string[];
}

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

/** Capability types the server accepts as members (internal/devices groupMemberType). */
const MEMBER_TYPES = new Set(['light', 'switch']);

/** Display types of an opening contact (internal/devices IsOpening): a binary_sensor shown as window or door. */
const OPENING_DISPLAY = new Set(['window', 'door']);
const isOpening = (c: { type: string; display_type?: string }) => c.type === 'binary_sensor' && OPENING_DISPLAY.has(c.display_type ?? '');

/**
 * What a group is made of. A group holds switchable members (lights,
 * switches; the core lets both mix) or read-only contacts (windows, doors),
 * never both. A group capability takes the type of its members.
 */
export type MemberKind = 'light' | 'switch' | 'contact';
export const KIND_ORDER: MemberKind[] = ['light', 'switch', 'contact'];
export const optionKind = (o: { type: string }): MemberKind => (o.type === 'binary_sensor' ? 'contact' : o.type === 'light' ? 'light' : 'switch');

/** The kinds of the given capability ids among the choices, in KIND_ORDER (unknown ids count for nothing). */
export function kindsOf(choices: MemberDevice[], ids: string[]): MemberKind[] {
  const wanted = new Set(ids);
  const found = new Set<MemberKind>();
  for (const d of choices) for (const o of d.options) if (wanted.has(o.id)) found.add(optionKind(o));
  return KIND_ORDER.filter((k) => found.has(k));
}

/** The label key of a set of kinds: light, switch, light_switch (an existing mixed group) or contact. */
export const kindsKey = (kinds: MemberKind[]): string => (kinds.includes('contact') ? 'contact' : kinds.includes('light') && kinds.includes('switch') ? 'light_switch' : (kinds[0] ?? 'light'));

/** capability id -> type, over all devices (also groups and disabled ones). */
export const capabilityTypes = (devices: AdminDevice[]): Map<string, string> => new Map(devices.flatMap((d) => d.capabilities.map((c) => [c.id, c.type] as const)));

/** The kinds of the members of a group, for the table. */
export function groupKinds(g: Group, typeOf: Map<string, string>): MemberKind[] {
  const found = new Set(g.member_ids.map((id) => optionKind({ type: typeOf.get(id) ?? 'switch' })));
  return KIND_ORDER.filter((k) => found.has(k));
}

/**
 * What a group may contain (internal/devices setGroupMembersTx): light and
 * switch capabilities, window and door contacts and other groups, except the edited group itself and
 * groups that contain it (a cycle). Grouped by device, ordered by room
 * (areaRank: the position of the room in the room order, rooms without
 * one last) and then device name.
 */
export function groupMemberChoices(devices: AdminDevice[], groups: Group[], editing: Group | null, areaRank: (areaId: string | null) => number, areaName: (areaId: string | null) => string, sourceName: (pluginId: string) => string = (id) => id): MemberDevice[] {
  const membersOf = new Map(groups.map((g) => [g.capability_id, g.member_ids]));
  // Does group capability `from` contain `target`, directly or through other groups?
  const reaches = (from: string, target: string, seen = new Set<string>()): boolean => {
    if (from === target) return true;
    if (seen.has(from)) return false;
    seen.add(from);
    return (membersOf.get(from) ?? []).some((m) => reaches(m, target, seen));
  };
  const out: (MemberDevice & { rank: number })[] = [];
  for (const d of devices) {
    const caps = d.capabilities.filter((c) => {
      if (d.is_group) return !editing || !reaches(c.id, editing.capability_id);
      return MEMBER_TYPES.has(c.type) || isOpening(c);
    });
    if (caps.length === 0) continue;
    out.push({
      id: d.id,
      name: displayName(d.name),
      // A room that does not exist (anymore) counts as no room.
      area_id: d.area_id && areaName(d.area_id) ? d.area_id : null,
      area_name: d.area_id ? areaName(d.area_id) : '',
      is_group: d.is_group,
      integration: [...new Set((d.sources ?? []).map((x) => sourceName(x.plugin_id)))].join(', '),
      rank: areaRank(d.area_id),
      options: caps.map((c) => ({ id: c.id, name: caps.length === 1 ? '' : c.name, type: c.type, ...(d.is_group ? { members: membersOf.get(c.id)?.length ?? 0 } : {}) })).sort((a, b) => collator.compare(a.name, b.name))
    });
  }
  out.sort((a, b) => a.rank - b.rank || collator.compare(a.name, b.name));
  return out.map(({ rank: _rank, ...d }) => d);
}

export interface MemberFilter {
  query: string;
  /** Only options of these kinds; empty = all. */
  kinds: MemberKind[];
  onlySelected: boolean;
  selected: Set<string>;
}

/** Lower case without accents, for a forgiving search. */
export function fold(s: string): string {
  return s.normalize('NFD').replace(/\p{Diacritic}/gu, '').toLowerCase();
}

/**
 * Narrows the choices: a device stays when at least one of its options
 * matches, and only the matching options stay. Every word of the query must
 * occur in device name, option name or room name.
 */
export function filterMemberChoices(choices: MemberDevice[], f: MemberFilter): MemberDevice[] {
  const words = fold(f.query).split(/\s+/).filter(Boolean);
  const out: MemberDevice[] = [];
  for (const d of choices) {
    const hay = fold(`${d.name} ${d.area_name}`);
    const options = d.options.filter((o) => {
      if (f.kinds.length > 0 && !f.kinds.includes(optionKind(o))) return false;
      if (f.onlySelected && !f.selected.has(o.id)) return false;
      if (words.length === 0) return true;
      const h = `${hay} ${fold(o.name)}`;
      return words.every((w) => h.includes(w));
    });
    if (options.length > 0) out.push({ ...d, options });
  }
  return out;
}

export interface RoomChoices {
  area_id: string | null;
  area_name: string;
  devices: MemberDevice[];
}

/** Groups devices by room in order of first appearance; devices without a room come last. */
export function groupChoicesByRoom(choices: MemberDevice[]): RoomChoices[] {
  const out: RoomChoices[] = [];
  const byKey = new Map<string, RoomChoices>();
  for (const d of choices) {
    const key = d.area_id ?? '';
    let room = byKey.get(key);
    if (!room) {
      room = { area_id: d.area_id, area_name: d.area_name, devices: [] };
      byKey.set(key, room);
      out.push(room);
    }
    room.devices.push(d);
  }
  const i = out.findIndex((r) => r.area_id === null);
  if (i >= 0 && i < out.length - 1) out.push(...out.splice(i, 1));
  return out;
}

export interface MemberLabel {
  id: string;
  label: string;
  /** False when the id is not among the choices (anymore). */
  known: boolean;
}

/** Chip labels of the selected ids: "Device" or "Device · Function", by label. */
export function memberLabels(choices: MemberDevice[], ids: string[]): MemberLabel[] {
  const known = new Map<string, string>();
  for (const d of choices) for (const o of d.options) known.set(o.id, o.name ? `${d.name} · ${o.name}` : d.name);
  const out = ids.map((id) => ({ id, label: known.get(id) ?? id, known: known.has(id) }));
  return out.sort((a, b) => collator.compare(a.label, b.label));
}

export interface RoomCount {
  area_id: string | null;
  /** '' = without a room. */
  area_name: string;
  count: number;
}

/** How many of the selected ids sit in which room (rooms in list order, without a room last; rooms without a pick are left out). */
export function roomSummary(choices: MemberDevice[], ids: string[]): RoomCount[] {
  const wanted = new Set(ids);
  return groupChoicesByRoom(choices)
    .map((r) => ({ area_id: r.area_id, area_name: r.area_name, count: r.devices.reduce((n, d) => n + d.options.filter((o) => wanted.has(o.id)).length, 0) }))
    .filter((r) => r.count > 0);
}
