import { request } from '$lib/api';
import { localized, type LocalizedText } from '$lib/plugins';
import { NETWORK_PLUGINS } from './sections';

/** The state of an entry: its plugin runs, is enabled but not running, or is not enabled. */
export type AddDeviceStatus = 'ready' | 'not_ready' | 'disabled';

/** A way to add a device (GET /admin/add-device-options): a plugin's add page or a core page. */
export interface AddDeviceOption {
  id: string;
  plugin_id: string;
  title: LocalizedText;
  description: LocalizedText;
  icon: string;
  /** The add page (opened from the dialog: ?from=add); for a disabled plugin the plugin list. */
  href: string;
  /** The plugin's logo (absent = none). */
  logo_url?: string;
  status: AddDeviceStatus;
  plugin_status: string;
  /** Why a not_ready entry does not run (the plugin's last error); may be empty. */
  reason: string;
}

/** The groups of the dialog in their order: radio and home networks, the other integrations, the ones not enabled. */
export type AddDeviceGroup = 'network' | 'integrations' | 'inactive';
export const ADD_DEVICE_GROUPS: AddDeviceGroup[] = ['network', 'integrations', 'inactive'];

export async function loadAddDeviceOptions(): Promise<AddDeviceOption[]> {
  return (await request<{ options: AddDeviceOption[] }>('GET', '/admin/add-device-options')).options;
}

/**
 * The entries matching `query` (title, description or plugin id, any case)
 * by group, each group by title in `lang` (A–Z); groups without entries
 * are left out. A disabled plugin's entry stands among the inactive ones.
 */
export function groupAddDeviceOptions(options: AddDeviceOption[], query: string, lang: string): { group: AddDeviceGroup; options: AddDeviceOption[] }[] {
  const q = query.trim().toLocaleLowerCase(lang);
  const matches = (o: AddDeviceOption) =>
    !q || [localized(o.title, lang), localized(o.description, lang), o.plugin_id].some((s) => s.toLocaleLowerCase(lang).includes(q));
  const groupOf = (o: AddDeviceOption): AddDeviceGroup =>
    o.status === 'disabled' ? 'inactive' : NETWORK_PLUGINS.includes(o.plugin_id) ? 'network' : 'integrations';
  const byTitle = (a: AddDeviceOption, b: AddDeviceOption) =>
    localized(a.title, lang).localeCompare(localized(b.title, lang), lang, { sensitivity: 'base' }) || a.id.localeCompare(b.id);
  const shown = options.filter(matches);
  return ADD_DEVICE_GROUPS.map((group) => ({ group, options: shown.filter((o) => groupOf(o) === group).sort(byTitle) })).filter((g) => g.options.length > 0);
}
