import { isMobile, type AdminDevice } from './types';

/** At most this many suggestions are shown. */
export const MAX_LIGHT_SUGGESTIONS = 5;

/**
 * Devices that may switch a lamp without being one: they have a switchable
 * capability shown as switch or outlet, no category (or "outlet") and no
 * capability shown as light yet. Groups, disabled and mobile devices are
 * left out. Sorted by name (explicitly), at most MAX_LIGHT_SUGGESTIONS.
 */
export function lightSuggestions(devices: AdminDevice[], locale: string): AdminDevice[] {
  return devices
    .filter((d) => {
      if (d.is_group || d.disabled || isMobile(d)) return false;
      if (d.category !== '' && d.category !== 'outlet') return false;
      const caps = d.capabilities.filter((c) => !c.disabled);
      if (caps.some((c) => c.display_type === 'light')) return false;
      return caps.some((c) => c.type === 'switch' && (c.display_type === 'switch' || c.display_type === 'outlet'));
    })
    .sort((a, b) => a.name.localeCompare(b.name, locale, { numeric: true, sensitivity: 'base' }) || (a.id < b.id ? -1 : 1))
    .slice(0, MAX_LIGHT_SUGGESTIONS);
}
