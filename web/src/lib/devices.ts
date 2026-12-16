import { request } from './api';
import { formatDate } from './i18n';
import type { CapState as WsCapState } from './ws';

/** stateView of internal/api/device_handlers.go. */
export interface CapabilityState {
  availability: string; // available | unavailable | unknown
  availability_reason?: string; // no_response | left_network | … or free text
  reported: unknown;
  reported_at: string | null;
  desired: unknown;
  desired_at: string | null;
  pending: boolean;
  unconfirmed: boolean;
}

/** capabilityView of internal/api/device_handlers.go. */
export interface Capability {
  id: string;
  device_id: string;
  key: string;
  name: string;
  type: string;
  display_type: string;
  security_relevant: boolean;
  require_pin: boolean;
  confirms_state: boolean;
  attributes: Record<string, unknown>;
  /** Groups only: the leaf capabilities (nested groups resolved) the user may see. */
  members?: string[];
  level: string; // none | view | control
  state: CapabilityState;
  /** The commands the core accepts (for groups: over the members the user sees). */
  commands: string[];
}

export interface Area {
  id: string;
  name: string;
  /** Kept by the core but orders nothing any more (areas: floor, then name). */
  position: number;
  floor_id?: string | null;
}

/** deviceView of internal/api/device_handlers.go. */
export interface Device {
  id: string;
  name: string;
  area: Area | null;
  manufacturer: string;
  model: string;
  category: string;
  is_group: boolean;
  capabilities: Capability[];
}

/** GET /devices: sorted by area (floor, then name), device name, capability order. */
export async function loadDevices(): Promise<Device[]> {
  return (await request<{ devices: Device[] }>('GET', '/devices')).devices;
}

/** GET /devices/{id}: one visible device with states and commands. */
export async function loadDevice(id: string): Promise<Device> {
  return request<Device>('GET', `/devices/${encodeURIComponent(id)}`);
}

export interface CommandOptions {
  confirm?: boolean;
  pin?: string;
}

export interface CommandResult {
  pending: boolean;
  skipped: string[];
}

/** POST /capabilities/{id}/command. */
export async function sendCommand(
  capabilityId: string,
  name: string,
  args: Record<string, unknown> = {},
  opts: CommandOptions = {}
): Promise<CommandResult> {
  const body: Record<string, unknown> = { name, args, confirm: opts.confirm === true };
  if (opts.pin) body.pin = opts.pin;
  return request<CommandResult>('POST', `/capabilities/${encodeURIComponent(capabilityId)}/command`, body);
}

/** The state to show: the live state from the WebSocket if there is one. */
export function currentState(cap: Capability, live?: WsCapState): CapabilityState {
  if (!live) return cap.state;
  return {
    ...cap.state,
    availability: live.availability,
    availability_reason: live.availability_reason,
    reported: live.reported,
    reported_at: live.reported_at ?? cap.state.reported_at,
    desired: live.desired,
    pending: live.pending
  };
}

/** A field of a reported/desired JSON object, if it is one. */
export function field(value: unknown, key: string): unknown {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)[key]
    : undefined;
}

export function num(value: unknown, key: string): number | undefined {
  const v = field(value, key);
  return typeof v === 'number' && Number.isFinite(v) ? v : undefined;
}

export function str(value: unknown, key: string): string | undefined {
  const v = field(value, key);
  return typeof v === 'string' ? v : undefined;
}

export function bool(value: unknown, key: string): boolean | undefined {
  const v = field(value, key);
  return typeof v === 'boolean' ? v : undefined;
}

/** Whether a capability needs attention in the device list ("nur Probleme"). */
export function hasProblem(state: CapabilityState): boolean {
  return state.availability !== 'available' || state.unconfirmed;
}

/**
 * The last occurrence of an event capability, e.g. "Zuletzt: Doppelt
 * gedrückt, 10:31"; empty if none was reported. Unknown (vendor) event names
 * are shown as they are.
 */
export function formatEvent(
  state: { reported: unknown; reported_at: string | null | undefined },
  t: (key: string, params?: Record<string, string | number>) => string
): string {
  const name = str(state.reported, 'event');
  if (!name) return '';
  const key = `events.names.${name}`;
  const label = t(key);
  const at = state.reported_at ? new Date(state.reported_at) : null;
  const time = at && !Number.isNaN(at.getTime()) ? formatDate(at, { timeStyle: 'short' }) : '';
  // Lock events say how the lock was operated ("Aufgesperrt · Tastenfeld").
  const source = str(state.reported, 'source');
  const sourceKey = `events.sources.${source}`;
  const via = source && source !== 'unspecified' ? ` · ${t(sourceKey) === sourceKey ? source : t(sourceKey)}` : '';
  // Wheel events count their detents ("Rechts gedreht · 3 Schritte").
  const steps = num(state.reported, 'steps') ?? 0;
  const counted = steps > 1 ? ` · ${t('events.steps', { n: steps })}` : '';
  return t(time ? 'events.last' : 'events.last_no_time', { event: (label === key ? name : label) + via + counted, time });
}

/** The commands only lights take (a group offers them when a member it reaches does). */
const LIGHT_COMMANDS = ['set_brightness', 'set_color_temp', 'set_color'];

/**
 * Whether a group capability is operated like a light: its type is light, or
 * it offers brightness or colour because members take them. A group whose
 * members are not all shown as lights is typed switch by the core, yet it
 * still dims and colours the lights in it.
 */
export function lightLikeGroup(cap: { type: string; commands?: string[] | null }): boolean {
  return cap.type === 'light' || (cap.type === 'switch' && (cap.commands ?? []).some((c) => LIGHT_COMMANDS.includes(c)));
}
