import type { CapPart } from '$lib/admin/capParts';
import type { Capability, CapabilityState } from '$lib/devices';

/**
 * Runs a command. Security relevant capabilities need confirmed = true
 * (the slider was completed or the dialog confirmed); without it the
 * confirmation dialog opens first. A required PIN is asked for afterwards.
 */
export type RunCommand = (name: string, args?: Record<string, unknown>, confirmed?: boolean) => void;

/** What every type control gets from CapabilityControl. */
export interface ControlProps {
  cap: Capability;
  current: CapabilityState;
  /** No commands possible: read-only, view level, unavailable or busy. */
  disabled: boolean;
  isGroup: boolean;
  /** The commands the server accepts for this capability. */
  commands: string[];
  run: RunCommand;
  /**
   * The slim form of a row on the device page: the bare control without
   * label or value line (the name is the aria-label). Off, the control looks
   * exactly as on the dashboard.
   */
  compact?: boolean;
  /**
   * Renders only this part of the control (a row of its own on the device
   * page); the name of the row is the part's, the aria-label is "<name>: <part>".
   * The light and the media player know parts. Unset, the whole control as ever.
   */
  part?: CapPart;
}
