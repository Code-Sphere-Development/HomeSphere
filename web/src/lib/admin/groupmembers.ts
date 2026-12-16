import type { AdminDevice, Group } from './types';
import { displayName } from '$lib/text';

/** A capability a group may contain, under its device. */
export interface MemberOption {
  id: string;
  /** The capability name; empty when it is the device's only choice (the device name says it all). */
  name: string;
  /** The capability type (light, switch, binary_sensor for a window/door contact or a contact group). */
  type: string;
}

export interface MemberDevice {
  id: string;
  name: string;
  area_id: string | null;
  /** Empty = no room. */
  area_name: string;
  is_group: boolean;
  options: MemberOption[];
}

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

/** Capability types the server accepts as members (internal/devices groupMemberType). */
const MEMBER_TYPES = new Set(['light', 'switch']);

/** Display types of an opening contact (internal/devices IsOpening): a binary_sensor shown as window or door. */
const OPENING_DISPLAY = new Set(['window', 'door']);
const isOpening = (c: { type: string; display_type?: string }) => c.type === 'binary_sensor' && OPENING_DISPLAY.has(c.display_type ?? '');

/**
 * A group holds either switchable members (lights, switches) or read-only
 * contacts (windows, doors), never both. A group capability of type
 * binary_sensor is a contact group.
 */
export type MemberKind = 'switch' | 'contact';
export const optionKind = (o: { type: string }): MemberKind => (o.type === 'binary_sensor' ? 'contact' : 'switch');

/** The kind the selection already has ('' while it is empty); the other kind cannot be added. */
export function selectionKind(choices: MemberDevice[], selected: string[]): MemberKind | '' {
  const ids = new Set(selected);
  for (const d of choices) for (const o of d.options) if (ids.has(o.id)) return optionKind(o);
  return '';
}

/**
 * What a group may contain (internal/devices setGroupMembersTx): light and
 * switch capabilities, window and door contacts and other groups, except the edited group itself and
 * groups that contain it (a cycle). Grouped by device, ordered by room
 * (areaRank: the position of the room in the room order, rooms without
 * one last) and then device name.
 */
export function groupMemberChoices(devices: AdminDevice[], groups: Group[], editing: Group | null, areaRank: (areaId: string | null) => number, areaName: (areaId: string | null) => string): MemberDevice[] {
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
      rank: areaRank(d.area_id),
      options: caps.map((c) => ({ id: c.id, name: caps.length === 1 ? '' : c.name, type: c.type })).sort((a, b) => collator.compare(a.name, b.name))
    });
  }
  out.sort((a, b) => a.rank - b.rank || collator.compare(a.name, b.name));
  return out.map(({ rank: _rank, ...d }) => d);
}

/**
 * The capabilities of the given type (light or switch) of the devices in a
 * room, for "take over from room". Groups and disabled devices are skipped;
 * only a convenience: the members stay an explicit, editable selection.
 */
export function roomMembers(devices: AdminDevice[], areaId: string, type: 'light' | 'switch'): string[] {
  const out: string[] = [];
  for (const d of devices) {
    if (d.area_id !== areaId || d.is_group || d.disabled) continue;
    for (const c of d.capabilities) if (c.type === type) out.push(c.id);
  }
  return out;
}

export const NO_AREA = '__none__';

export interface MemberFilter {
  query: string;
  /** '' = all rooms, NO_AREA = without a room, else a room id. */
  area: string;
  /** '' = all, 'light' | 'switch' | 'contact' (windows and doors; not groups), 'group'. */
  kind: string;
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
    if (f.area === NO_AREA ? d.area_id !== null : f.area !== '' && d.area_id !== f.area) continue;
    if (f.kind === 'group' && !d.is_group) continue;
    const hay = fold(`${d.name} ${d.area_name}`);
    const options = d.options.filter((o) => {
      if ((f.kind === 'light' || f.kind === 'switch') && (d.is_group || o.type !== f.kind)) return false;
      if (f.kind === 'contact' && (d.is_group || o.type !== 'binary_sensor')) return false;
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
