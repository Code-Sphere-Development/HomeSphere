import type { Capability, CapabilityState, Device } from '$lib/devices';
import type { FormFactor } from '$lib/formfactor';

/**
 * The widget contract (Design §7): built-in widgets (Svelte components) and
 * foreign widgets (custom elements, Task 8) get exactly these inputs and
 * nothing else. A widget reaches capabilities only through its WidgetHost,
 * and the host only knows the capabilities bound to that widget instance.
 */

export type Locale = 'de' | 'en';

export interface Size {
  w: number;
  h: number;
}

/** What a widget type is bound to (see internal/dashboards Bind*). */
export type Binding = 'capability' | 'device' | 'group' | 'area' | 'none';

/** Description of a widget type. Sizes and bindings of built-ins come from builtin-specs.json. */
export interface WidgetSpec {
  type: string;
  title: Record<Locale, string>;
  /** "mdi:<name>" (see $lib/icons). */
  icon: string;
  sizes: { min: Size; max: Size; default: Record<FormFactor, Size> };
  binding: Binding;
  /** For binding "capability": the display types it suits (absent: any). */
  displayTypes?: string[];
  /** JSON Schema subset of the config (absent or {}: any object). */
  configSchema?: object;
  /** "subheader": an info chip, only allowed in a tab's subheader (absent: a grid widget). */
  zone?: 'subheader';
}

/** A capability bound to a widget instance, with its device (both as the viewer may see them). */
export interface BoundCapability {
  cap: Capability;
  device: Device;
}

/** The state of a bound capability as the widget should show it (live state merged in). */
export type CapState = CapabilityState;

export interface HistoryPoint {
  ts: string;
  availability: string;
  reported: unknown;
}

export type HistoryRange = '1h' | '24h' | '7d';

/**
 * State of a camera live stream: `connecting` until the first frame,
 * `video` (MSE into the <video>) or `image` (MJPEG frames into the <img>)
 * while frames arrive, `failed` when it could not be started or broke off
 * (show snapshots instead), `closed` after close().
 */
export type StreamStatus = 'connecting' | 'video' | 'image' | 'failed' | 'closed';

/** A live stream of a camera (see host.stream); null where there is none. */
export interface StreamHandle {
  /** WebSocket URL of the stream. */
  readonly url: string;
  readonly status: StreamStatus;
  /** Where to play it: MSE video into `video`, MJPEG frames into `image`. */
  attach(video: HTMLVideoElement, image: HTMLImageElement): void;
  /** Calls cb on every status change; returns the unsubscribe function. */
  onStatus(cb: (status: StreamStatus) => void): () => void;
  /** Ends the stream (the server removes it 30 s after its last viewer). */
  close(): void;
}

/**
 * Per widget instance, never global. Every method refuses a capability id
 * that is not bound to the instance with Error('not_allowed'): it is not
 * executed and nothing about it is revealed.
 * The host is replaced when the bound capabilities (or their levels)
 * change: subscriptions and streams of the old host end then, so a widget
 * that receives a new `host` must subscribe (and open its stream) again.
 */
export interface WidgetHost {
  state(capId: string): CapState | undefined;
  /** Calls cb on every new state of one of capIds; returns the unsubscribe function. */
  subscribe(capIds: string[], cb: (capId: string, state: CapState) => void): () => void;
  /** Goes through the normal command path (confirmation, PIN, pending). Rejects when not sent. */
  command(capId: string, name: string, args?: Record<string, unknown>): Promise<void>;
  history(capId: string, range: HistoryRange): Promise<HistoryPoint[]>;
  snapshotUrl(capId: string): string;
  /** Opens the live stream of a bound camera; null where the browser cannot play one. */
  stream(capId: string): StreamHandle | null;
  /** Opens the details overlay of the capability (no page navigation). */
  openDetails(capId: string): void;
  t(key: string, params?: Record<string, string | number>): string;
  /** The current language of the user (follows changes). */
  readonly locale: string;
}

/** The inputs of a widget instance. */
export interface WidgetProps {
  config: Record<string, unknown>;
  bound: BoundCapability[];
  size: Size;
  formFactor: FormFactor;
  readOnly: boolean;
  host: WidgetHost;
}
