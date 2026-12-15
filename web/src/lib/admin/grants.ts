import { t, formatDate } from '$lib/i18n';
import { areaWithFloor, type Floor } from '$lib/floors';
import type { AdminArea, AdminDevice, Grant } from './types';
import { displayName } from '$lib/text';

/** What naming the target of a grant needs. */
export interface GrantContext {
  areas: AdminArea[];
  floors: Floor[];
  devices: AdminDevice[];
}

/** "Küche (Erdgeschoss)", a device or "Device / capability"; all: "Alles". */
export function grantTargetName(g: Grant, c: GrantContext): string {
  switch (g.target_kind) {
    case 'all':
      return t('admin.grants.targets.all');
    case 'area': {
      const a = c.areas.find((x) => x.id === g.target_id);
      return a ? areaWithFloor(a, c.floors) : g.target_id;
    }
    case 'device':
      return displayName(c.devices.find((d) => d.id === g.target_id)?.name) || g.target_id;
    default:
      for (const d of c.devices) {
        const cap = d.capabilities.find((x) => x.id === g.target_id);
        if (cap) return `${displayName(d.name)} / ${cap.name}`;
      }
      return g.target_id;
  }
}

/** "from – until", or "immer". */
export function grantValidity(g: Grant): string {
  const f = (s: string | null) => (s ? formatDate(new Date(s)) : '…');
  return g.valid_from || g.valid_until ? `${f(g.valid_from)} – ${f(g.valid_until)}` : t('admin.grants.always');
}

/** Order of target kinds in lists of one subject's grants: broad to narrow. */
export const TARGET_ORDER: Grant['target_kind'][] = ['all', 'area', 'device', 'capability'];
