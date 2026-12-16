import type { Snippet } from 'svelte';
import type { CapPart } from '$lib/admin/capParts';
import type { Capability, CapabilityState } from '$lib/devices';

/**
 * Runs a command. Security relevant capabilities need confirmed = true
 * (the slider was completed or the dialog confirmed); without it the
 * confirmation dialog opens first. A required PIN is asked for afterwards.
 */
export type RunCommand = (name: string, args?: Record<string, unknown>, confirmed?: boolean) => void | Promise<unknown>;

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
  /**
   * The roomy form of the details dialog (large touch targets, quick choices): climate, light and media
   * player. Off, every control looks as on the device page and in the cards.
   */
  detail?: boolean;
  /** In the details dialog: a numeric sensor also shows its last 24 hours (widget option detail_history). */
  history?: boolean;
  /** The name of the device (the details dialog's media head: "<device> · <source>"). */
  deviceName?: string;
  /** No control for this viewer (read-only dashboard or only view rights): the control shows its values without operating. */
  readOnly?: boolean;
  /** The other capabilities of the device (the details dialog of a desk shows its height and stored positions next to the cover). */
  siblings?: Capability[];
  /** The options of the widget the details were opened from (the desk's picked capabilities and position names). */
  widgetConfig?: Record<string, unknown>;
  /** Renders another capability of the device as a slim row's control (the robot vacuum's list of further functions in the details dialog). */
  siblingRow?: Snippet<[Capability]>;
}
