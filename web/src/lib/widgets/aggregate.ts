import { bool, num, type CapabilityState, type Device } from '$lib/devices';
import { coverMotion } from '$lib/coverKinds';
import { powerCapabilities } from '$lib/energy';
import type { BoundCapability } from './contract';

/**
 * Aggregation for the info chips of the subheader (count and average),
 * done in the browser over the devices the viewer may see: a chip never
 * shows more than its viewer may see, not even as a number.
 */

/** Whether a state is "active" for its display type (the fixed table of the spec). */
const ACTIVE: Record<string, (s: CapabilityState) => boolean> = {
  light: (s) => bool(s.reported, 'on') === true,
  switch: (s) => bool(s.reported, 'on') === true,
  door: (s) => bool(s.reported, 'on') === true,
  window: (s) => bool(s.reported, 'on') === true,
  motion: (s) => bool(s.reported, 'on') === true,
  presence: (s) => bool(s.reported, 'on') === true,
  water: (s) => bool(s.reported, 'on') === true,
  lock: (s) => bool(s.reported, 'locked') === false,
  // Open: any opening (position above 0, or on the way). The chip of the Rollläden dashboard counts every window covering.
  cover: (s) => (num(s.reported, 'position') ?? 0) > 0 || coverMotion(s.reported) !== undefined,
  // As its tile shows it (describe.ts): "playing" only while the player is on; a stale playing flag of a switched-off player does not count.
  media_player: (s) => bool(s.reported, 'on') === true && bool(s.reported, 'playing') === true
};

/**
 * Whether a capability of `displayType` in `state` is active: light/switch
 * on, door/window open, motion detected, presence at home, water wet, lock unlocked,
 * cover open or moving, media_player playing. An unavailable capability and any other display
 * type are never active.
 */
export function isActive(displayType: string, state: CapabilityState): boolean {
  if (state.availability === 'unavailable') return false;
  return Object.hasOwn(ACTIVE, displayType) ? ACTIVE[displayType](state) : false;
}

/** The mean of the finite numbers in values; null when there are none. */
export function average(values: number[]): number | null {
  const ok = values.filter((v) => Number.isFinite(v));
  return ok.length === 0 ? null : ok.reduce((a, b) => a + b, 0) / ok.length;
}

/** The measured value of a sensor state; undefined while unavailable or not reported. */
export function measurement(state: CapabilityState): number | undefined {
  return state.availability === 'unavailable' ? undefined : num(state.reported, 'value');
}

/** A subheader widget as far as aggregation needs it (SubWidget). */
export interface InfoRef {
  type: string;
  capability_id?: string;
  area_id?: string;
  config?: unknown;
}

/** The display type a count or average chip is configured for ("" if none). */
export function infoDisplayType(w: Pick<InfoRef, 'config'>): string {
  const c = w.config;
  const dt = c !== null && typeof c === 'object' && !Array.isArray(c) ? (c as Record<string, unknown>).display_type : undefined;
  return typeof dt === 'string' ? dt : '';
}

/** The display types the "cover" chip stands for: everything that covers a window (garage doors and gates belong to security, desks to nothing). */
const COVER_LIKE = new Set(['cover', 'shade', 'blind', 'curtain', 'awning', 'window_cover']);

/**
 * The capabilities a count, average or power chip aggregates: those of `devices`
 * (only what the viewer gets) with the configured display type, in the
 * chip's area if it names one. Groups are left out (a group and its members
 * would count twice), as are capabilities the viewer may not see.
 */
export function aggregated(w: InfoRef, devices: Device[]): BoundCapability[] {
  // The power chip sums the power sensors (no display type: they are told by their unit).
  if (w.type === 'info_power') return powerCapabilities(devices).filter((p) => !w.area_id || p.device.area?.id === w.area_id);
  // "All off" acts on the lights, whatever its (empty) config says.
  const dt = w.type === 'lights_off' ? 'light' : infoDisplayType(w);
  if (!dt) return [];
  const out: BoundCapability[] = [];
  const hasPersons = dt === 'presence' && devices.some((d) => d.capabilities.some((c) => c.level !== 'none' && c.display_type === 'presence' && c.key.startsWith('person:')));
  for (const device of devices) {
    if (device.is_group) continue;
    if (w.area_id && device.area?.id !== w.area_id) continue;
    for (const cap of device.capabilities) {
      // "Jemand zu Hause" (anyone) is no person: it would count everybody twice.
      if (dt === 'presence' && cap.key === 'anyone') continue;
      // Persons count, not their phones: devices only while there is no person.
      if (dt === 'presence' && hasPersons && !cap.key.startsWith('person:')) continue;
      if (cap.level !== 'none' && (cap.display_type === dt || (dt === 'cover' && COVER_LIKE.has(cap.display_type)))) out.push({ cap, device });
    }
  }
  return out;
}
