import type { AdminDevice, Group } from './types';

/** A capability a group may contain, under its device. */
export interface MemberOption {
  id: string;
  /** The capability name; empty when it is the device's only choice (the device name says it all). */
  name: string;
}

export interface MemberDevice {
  id: string;
  name: string;
  options: MemberOption[];
}

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

/** Capability types the server accepts as members (internal/devices groupMemberType). */
const MEMBER_TYPES = new Set(['light', 'switch']);

/**
 * What a group may contain (internal/devices setGroupMembersTx): light and
 * switch capabilities and other groups, except the edited group itself and
 * groups that contain it (a cycle). Grouped by device, ordered by room
 * (areaRank: the position of the room in the room order, rooms without
 * one last) and then device name.
 */
export function groupMemberChoices(devices: AdminDevice[], groups: Group[], editing: Group | null, areaRank: (areaId: string | null) => number): MemberDevice[] {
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
      return MEMBER_TYPES.has(c.type);
    });
    if (caps.length === 0) continue;
    out.push({
      id: d.id,
      name: d.name,
      rank: areaRank(d.area_id),
      options: caps.map((c) => ({ id: c.id, name: caps.length === 1 ? '' : c.name })).sort((a, b) => collator.compare(a.name, b.name))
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
