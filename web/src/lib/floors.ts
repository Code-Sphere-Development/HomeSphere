import { t } from './i18n';

/** floorView of internal/api/device_handlers.go. */
export interface Floor {
  id: string;
  name: string;
  /** Basement -1, ground floor 0, first floor 1 … */
  level: number;
  icon: string;
}

/** What grouping needs of an area (admin and user views both have it). */
export interface FloorArea {
  id: string;
  name: string;
  floor_id?: string | null;
}

/** The areas of one floor; floor null: the areas without a floor. */
export interface FloorGroup<A extends FloorArea> {
  floor: Floor | null;
  areas: A[];
}

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

/** Names compare naturally and case-insensitively ("Zimmer 2" before "Zimmer 10"), as in the core. */
export const compareNames = (a: string, b: string) => collator.compare(a, b);

/** Floors by level, then name (internal/devices CompareFloors). */
export const compareFloors = (a: Floor, b: Floor) => a.level - b.level || compareNames(a.name, b.name) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);

/**
 * The areas grouped by floor, in the order of the core: floors by level and
 * name, the areas of a floor by name, areas without a floor last. Floors
 * without areas are left out unless `keepEmpty`.
 */
export function groupByFloor<A extends FloorArea>(areas: A[], floors: Floor[], keepEmpty = false): FloorGroup<A>[] {
  const known = new Map(floors.map((f) => [f.id, f]));
  const byFloor = new Map<string, A[]>();
  for (const a of areas) {
    const key = a.floor_id && known.has(a.floor_id) ? a.floor_id : '';
    byFloor.set(key, [...(byFloor.get(key) ?? []), a]);
  }
  const sortAreas = (list: A[]) => [...list].sort((a, b) => compareNames(a.name, b.name) || (a.id < b.id ? -1 : 1));
  const out: FloorGroup<A>[] = [...floors]
    .sort(compareFloors)
    .filter((f) => keepEmpty || byFloor.has(f.id))
    .map((f) => ({ floor: f, areas: sortAreas(byFloor.get(f.id) ?? []) }));
  const without = byFloor.get('');
  if (without) out.push({ floor: null, areas: sortAreas(without) });
  return out;
}

/** The areas in the order of the core (groupByFloor flattened). */
export function sortAreas<A extends FloorArea>(areas: A[], floors: Floor[]): A[] {
  return groupByFloor(areas, floors).flatMap((g) => g.areas);
}

/**
 * The position of an area in that order, for sorting devices by room:
 * devices without a room (null or unknown) come last.
 */
export function areaRanker(areas: FloorArea[], floors: Floor[]): (areaId: string | null | undefined) => number {
  const rank = new Map(sortAreas(areas, floors).map((a, i) => [a.id, i]));
  return (id) => (id ? (rank.get(id) ?? Infinity) : Infinity);
}

/** Whether any floor exists: without one every floor field, column and heading is hidden. */
export const hasFloors = (floors: Floor[] | null | undefined) => (floors?.length ?? 0) > 0;

/** The name of a floor group ("Ohne Etage" for the areas without one). */
export const floorLabel = (f: Floor | null) => f?.name ?? t('floors.none');

/** "Küche (Erdgeschoss)": an area with its floor, for lists and tables. */
export function areaWithFloor(area: FloorArea | null | undefined, floors: Floor[]): string {
  if (!area) return '';
  const f = area.floor_id ? floors.find((x) => x.id === area.floor_id) : undefined;
  return f ? `${area.name} (${f.name})` : area.name;
}
