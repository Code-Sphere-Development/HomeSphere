import { orderByKind } from './capOrder';

// Grouping of a device's capabilities on its page: the main functions on top
// (heroes), everything else as rows in boxes. A plugin names a group with the
// attribute "group"; capabilities without one fall into a built-in group by
// kind. Pure and independent of the UI so it can be tested.

/** Types that get a full bar above the groups. */
export const HERO_TYPES = new Set(['vacuum', 'climate', 'cover', 'fan', 'alarm', 'camera', 'water_heater']);

/**
 * Types that are no bar but a box of their own, with one row per part (see
 * capParts.ts). fan, cover and climate can move here later.
 */
export const PART_TYPES = new Set(['light', 'media_player']);

export type BuiltinGroup = 'settings' | 'switches' | 'actions' | 'sensors';
const BUILTIN_ORDER: BuiltinGroup[] = ['settings', 'switches', 'actions', 'sensors'];

const MAX_GROUP_NAME = 40;

export interface CapGroup<T> {
  /** Unique per page: "plugin:<name>" or "builtin:<key>". */
  key: string;
  /** The plugin's text (system language); undefined for a built-in group, then builtin is set. */
  name?: string;
  builtin?: BuiltinGroup;
  /** Set for the box of a capability with parts: the box holds only this one. */
  main?: T;
  caps: T[];
}

export interface Grouped<T> {
  heroes: T[];
  groups: CapGroup<T>[];
  /** Capabilities shown as a chip next to the main function (battery, featured), in device order. */
  chips: T[];
}

/** The plugin's group name: a trimmed, non-empty string of at most 40 characters, else undefined. */
export function groupName(attributes: Record<string, unknown> | undefined): string | undefined {
  const g = attributes?.group;
  if (typeof g !== 'string') return undefined;
  const name = Array.from(g.trim()).slice(0, MAX_GROUP_NAME).join('').trim();
  return name === '' ? undefined : name;
}

function builtinOf(type: string, control: boolean): BuiltinGroup {
  if (!control) return 'sensors';
  if (type === 'switch' || type === 'lock') return 'switches';
  if (type === 'button') return 'actions';
  return 'settings';
}

/** A plugin group's capabilities: those with parts (a light, a media player) first and together, then the rest by kind. */
function partsFirst<T extends { type: string }>(list: T[], isControl: (cap: T) => boolean): T[] {
  return [...list.filter((c) => PART_TYPES.has(c.type)), ...orderByKind(list.filter((c) => !PART_TYPES.has(c.type)), isControl)];
}

/** Whether a capability is shown as a chip: a battery sensor or one the plugin marked "featured". */
export function isChip(type: string, displayType: string | undefined, attributes: Record<string, unknown> | undefined): boolean {
  return (type === 'sensor' && displayType === 'battery') || attributes?.featured === true;
}

/**
 * Splits the capabilities (in the device's order) into main functions, groups
 * and chips. isControl is the page's own distinction (commands, else type);
 * attrs gives the attributes of the viewer's form (undefined while it is not loaded).
 */
export function groupCapabilities<T extends { id: string; type: string; display_type?: string }>(
  caps: readonly T[],
  isControl: (cap: T) => boolean,
  attrs: (cap: T) => Record<string, unknown> | undefined
): Grouped<T> {
  const heroes: T[] = [];
  const own: CapGroup<T>[] = [];
  const chips: T[] = [];
  const plugin = new Map<string, T[]>();
  const builtin = new Map<BuiltinGroup, T[]>();
  for (const cap of caps) {
    const a = attrs(cap);
    if (isChip(cap.type, cap.display_type, a)) chips.push(cap);
    if (HERO_TYPES.has(cap.type)) {
      heroes.push(cap);
      continue;
    }
    const name = groupName(a);
    if (PART_TYPES.has(cap.type) && name === undefined) {
      // Without a plugin group: a box of its own, titled by the capability's name (the page).
      own.push({ key: `main:${cap.id}`, main: cap, caps: [cap] });
      continue;
    }
    if (name !== undefined) {
      plugin.set(name, [...(plugin.get(name) ?? []), cap]);
    } else {
      const key = builtinOf(cap.type, isControl(cap));
      builtin.set(key, [...(builtin.get(key) ?? []), cap]);
    }
  }
  const groups: CapGroup<T>[] = [
    ...own,
    // A Map keeps the insertion order: the order of each group's first capability.
    ...[...plugin].map(([name, list]) => ({ key: `plugin:${name}`, name, caps: partsFirst(list, isControl) })),
    ...BUILTIN_ORDER.filter((b) => builtin.has(b)).map((b) => ({
      key: `builtin:${b}`,
      builtin: b,
      caps: orderByKind(builtin.get(b) ?? [], isControl)
    }))
  ];
  return { heroes, groups, chips };
}
