import { request } from './api';
import type { CapState as WsCapState } from './ws';

/** stateView of internal/api/device_handlers.go. */
export interface CapabilityState {
  availability: string; // available | unavailable | unknown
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
  level: string; // none | view | control
  state: CapabilityState;
}

export interface Area {
  id: string;
  name: string;
  position: number;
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

/** GET /devices: sorted by area position, device name, capability order. */
export async function loadDevices(): Promise<Device[]> {
  return (await request<{ devices: Device[] }>('GET', '/devices')).devices;
}

/**
 * The commands a capability offers. The API does not list them per
 * capability; this mirrors internal/devices commandTable. Groups offer the
 * common switch commands only (members that support more are reached one
 * by one), so the UI never offers what the core would refuse.
 */
const commandTable: Record<string, string[]> = {
  switch: ['turn_on', 'turn_off', 'toggle'],
  light: ['turn_on', 'turn_off', 'toggle', 'set_brightness', 'set_color_temp', 'set_color'],
  lock: ['lock', 'unlock'],
  cover: ['open', 'close', 'stop', 'set_position'],
  climate: ['set_mode', 'set_target_temperature'],
  fan: ['turn_on', 'turn_off', 'set_percentage'],
  vacuum: ['start', 'stop', 'pause', 'return_home'],
  alarm: ['arm_home', 'arm_away', 'arm_night', 'disarm'],
  number: ['set_value'],
  select: ['select_option'],
  media_player: ['turn_on', 'turn_off', 'play', 'pause', 'next', 'previous', 'set_volume'],
  button: ['press']
};

export function offeredCommands(type: string, isGroup = false): string[] {
  if (isGroup) return ['turn_on', 'turn_off', 'toggle'];
  return commandTable[type] ?? [];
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
    reported: live.reported,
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
