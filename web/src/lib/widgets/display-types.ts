import type { BoundCapability } from './contract';

/** The display types `device_values` shows when the config does not name any. */
export const DEVICE_VALUE_TYPES = ['temperature', 'humidity', 'air_quality'];

/**
 * `display_types` of a widget config: its list of strings, else `fallback`
 * (for `device_values`: the measured values temperature, humidity and air quality).
 */
export function configuredTypes(config: unknown, fallback: readonly string[] = DEVICE_VALUE_TYPES): string[] {
  const l = config && typeof config === 'object' ? (config as Record<string, unknown>).display_types : undefined;
  const own = Array.isArray(l) ? l.filter((x): x is string => typeof x === 'string' && x.trim() !== '').map((x) => x.trim()) : [];
  return own.length > 0 ? own : [...fallback];
}

/** The capabilities of `bound` whose display type is one of `types` (the viewer's own, nothing else is added). */
export function ofTypes(bound: BoundCapability[], types: readonly string[]): BoundCapability[] {
  return bound.filter((b) => types.includes(b.cap.display_type));
}
