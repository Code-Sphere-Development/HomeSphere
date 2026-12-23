import { request } from '$lib/api';
import type { Floor } from '$lib/floors';

/** Views of internal/api/admin_*.go (field names as the core sends them). */
export interface AdminUser {
  id: string;
  username: string;
  display_name: string;
  email: string;
  emails?: string[];
  kind: string;
  locale: string;
  is_admin: boolean;
  role_ids: string[];
  disabled: boolean;
  created_at: string;
  locked_until: string | null;
  totp_enrolled: boolean;
}

export interface Role {
  id: string;
  name: string;
  require_2fa: boolean;
}

export interface Grant {
  id: string;
  user_id: string | null;
  role_id: string | null;
  subject_name: string;
  target_kind: 'all' | 'area' | 'device' | 'capability';
  target_id: string;
  level: 'none' | 'view' | 'control';
  valid_from: string | null;
  valid_until: string | null;
}

export interface GrantRef {
  grant_id: string;
  target_kind: string;
  target_id: string;
  subject_kind: string;
  subject_id: string;
}

export interface EffectiveEntry {
  capability_id: string;
  device_id: string;
  level: string;
  via: GrantRef | null;
}

export interface AdminArea {
  id: string;
  name: string;
  /** Kept by the core but orders nothing any more (areas: floor, then name). */
  position: number;
  floor_id: string | null;
  /** The Bereich the room belongs to (zoneView), or null. */
  zone_id?: string | null;
  /** Number of devices in the room (admin list only). */
  device_count?: number;
}

/** zoneView of internal/api/zone_handlers.go: a Bereich with an optional location. */
export interface Zone {
  id: string;
  name: string;
  icon: string;
  address: string;
  latitude: number | null;
  longitude: number | null;
  radius_m: number | null;
  is_home: boolean;
  /** The one primary Bereich (the home of the system; always is_home, has a location). */
  is_primary: boolean;
  room_count: number;
  device_count: number;
}

export interface OfflineWindow {
  days: number[];
  from: string;
  to: string;
}

export interface AdminCapability {
  id: string;
  device_id: string;
  key: string;
  name: string;
  type: string;
  display_override: string;
  display_type: string;
  security_relevant: boolean;
  confirms_state: boolean;
  require_pin: boolean;
  expected_offline: boolean;
  /** Shown only in the administration (device detail, "Deaktiviert"). */
  disabled?: boolean;
  offline_windows: OfflineWindow[];
  stale_after_seconds: number | null;
  position: number;
  /** Type-specific details from the plugin (unit, options, group, featured, device_type …). */
  attributes?: Record<string, unknown> | null;
  /** available | unavailable | unknown (groups: unknown). */
  availability: string;
}

export interface AdminDevice {
  id: string;
  name: string;
  area_id: string | null;
  manufacturer: string;
  model: string;
  category: string;
  is_group: boolean;
  area_from_import: boolean;
  /** Disabled: only shown in the administration (no health, dashboards, commands, automations). */
  disabled: boolean;
  created_at: string;
  capabilities: AdminCapability[];
  /** The plugin devices behind this device, with their identifiers. */
  sources: { plugin_id: string; external_id: string; identifiers: { kind: string; value: string }[] }[];
  /** Over the capabilities: available | unavailable | partial | unknown. */
  availability: string;
}

export interface Suggestion {
  id: string;
  device_a: string;
  device_b: string;
  reason: string;
  status: string;
  created_at: string;
}

export interface ReducedAccess {
  user_id: string;
  capability_id: string;
  before: string;
  after: string;
}

export interface Group {
  id: string;
  name: string;
  area_id: string | null;
  capability_id: string;
  display_override: string;
  member_ids: string[];
}

export const listUsers = async () => (await request<{ users: AdminUser[] }>('GET', '/admin/users')).users;
export const listRoles = async () => (await request<{ roles: Role[] }>('GET', '/admin/roles')).roles;
export const listAreas = async () => (await request<{ areas: AdminArea[] }>('GET', '/admin/areas')).areas;
/** All areas (floor, then name) with all floors (level, then name) and all zones (name). */
export const listAreasWithFloors = async () => {
  const r = await request<{ areas: AdminArea[]; floors?: Floor[]; zones?: Zone[] }>('GET', '/admin/areas');
  return { areas: r.areas, floors: r.floors ?? [], zones: r.zones ?? [] };
};
export const listDevices = async (unassignedOnly = false) =>
  (await request<{ devices: AdminDevice[] }>('GET', `/admin/devices${unassignedOnly ? '?unassigned_only=true' : ''}`)).devices;
export const listSuggestions = async () =>
  (await request<{ suggestions: Suggestion[] }>('GET', '/admin/merge-suggestions')).suggestions;

/**
 * Which display types a capability of this type may be shown as
 * (internal/devices displayCompat); "" = the automatic choice.
 */
const COMPAT: Record<string, string[]> = {
  light: ['light', 'switch'],
  outlet: ['switch'],
  door: ['binary_sensor'],
  window: ['binary_sensor'],
  motion: ['binary_sensor'],
  connectivity: ['binary_sensor'],
  presence: ['binary_sensor'],
  announce: ['text'],
  time: ['text'],
  water: ['binary_sensor'],
  smoke: ['binary_sensor'],
  co: ['binary_sensor'],
  temperature: ['sensor'],
  humidity: ['sensor'],
  battery: ['sensor'],
  air_quality: ['sensor'],
  timestamp: ['sensor'],
  heating: ['climate', 'switch'],
  shade: ['cover'],
  blind: ['cover'],
  curtain: ['cover'],
  awning: ['cover'],
  garage: ['cover'],
  gate: ['cover'],
  window_cover: ['cover'],
  desk: ['cover']
};

export function displayTypesFor(capType: string): string[] {
  const out: string[] = [];
  for (const [d, types] of Object.entries(COMPAT)) if (types.includes(capType)) out.push(d);
  return [capType, ...out];
}

/**
 * Device types the administrator can choose (device.category). The first five change how the
 * device's capabilities are shown and must match the keys of categoryDisplay in the core
 * (internal/devices/captypes.go; deviceCategories.test.ts compares both); the rest are mobile ones.
 */
export const DEVICE_CATEGORIES = ['lamp', 'outlet', 'heating', 'window', 'door', 'desk', 'phone', 'watch', 'tablet'] as const;

/** Capability types that accompany a device's main function (readings, settings, keys) rather than being it. */
const SIDE_TYPES = new Set(['sensor', 'binary_sensor', 'button', 'number', 'select', 'text', 'event']);

/**
 * What a device is when its type is left on "automatic": the display type of
 * its main capability, i.e. the first enabled one that is more than a reading
 * or a setting (a plug with a battery sensor is an outlet), else the first
 * capability at all. '' for a device without capabilities.
 */
export function autoDeviceType(capabilities: { type: string; display_type: string; disabled?: boolean; attributes?: Record<string, unknown> | null }[]): string {
  return declaredDeviceType(capabilities) || (mainCapability(capabilities)?.display_type ?? '');
}

/** Device types a plugin may name itself, where no capability says what the device is. */
const DECLARED_DEVICE_TYPES = new Set(['printer']);

/**
 * The device type a plugin declares through the capability attribute
 * "device_type" (a 3D printer has a lamp, a camera and many readings, but is
 * none of them). The first known value wins; '' without one.
 */
export function declaredDeviceType(capabilities: { attributes?: Record<string, unknown> | null }[]): string {
  for (const c of capabilities) {
    const v = c.attributes?.device_type;
    if (typeof v === 'string' && DECLARED_DEVICE_TYPES.has(v)) return v;
  }
  return '';
}

/** The main capability of a device (the one autoDeviceType names); undefined without capabilities. */
export function mainCapability<T extends { type: string; disabled?: boolean }>(capabilities: T[]): T | undefined {
  const on = capabilities.filter((c) => !c.disabled);
  const list = on.length > 0 ? on : capabilities;
  return list.find((c) => !SIDE_TYPES.has(c.type)) ?? list[0];
}

/** Categories of devices that move with a person (as the core's devices.IsMobileCategory). */
const MOBILE_CATEGORIES = new Set(['phone', 'smartphone', 'watch', 'tablet', 'mobile']);

/** Whether a device is a mobile one (phone, watch, tablet): no room unless set, not "ohne Raum". */
export const isMobile = (d: { category?: string | null }) => MOBILE_CATEGORIES.has((d.category ?? '').trim().toLowerCase());
