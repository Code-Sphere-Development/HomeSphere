import { get, type Readable } from 'svelte/store';
import { API_BASE, request } from '$lib/api';
import type { CommandOutcome } from '$lib/components/controls/command-flow.svelte';
import type { Device } from '$lib/devices';
import { locale as localeStore, t as translate } from '$lib/i18n';
import type { CapState as WsCapState } from '$lib/ws';
import type { BoundCapability, CapState, HistoryPoint, HistoryRange, StreamHandle, WidgetHost } from './contract';
import { browserEnv, openStream } from './stream';

/** What a host needs from the page (injected, so tests need no network or WebSocket). */
export interface HostDeps {
  /** The state to show (live state and local pending merged in). */
  state(capId: string): CapState | undefined;
  /** The live states of the WebSocket ($lib/ws states). */
  states: Readable<Map<string, WsCapState>>;
  /** The command path of the capability (CommandFlow.run). */
  run(capId: string, name: string, args: Record<string, unknown>): Promise<CommandOutcome>;
  openDetails(capId: string): void;
  history?: (capId: string, range: HistoryRange) => Promise<HistoryPoint[]>;
  t?: (key: string, params?: Record<string, string | number>) => string;
  locale?: string;
  /** Opens a camera stream WebSocket (default: openStream in the browser; null: none). */
  openStream?: (url: string) => StreamHandle | null;
}

/** The camera stream in this browser, or null without WebSocket. */
function defaultOpenStream(url: string): StreamHandle | null {
  const env = browserEnv();
  return env ? openStream(url, env) : null;
}

/** ws(s):// URL of the camera stream of capId on this host. */
export function streamUrl(capId: string): string {
  const scheme = location.protocol === 'https:' ? 'wss' : 'ws';
  return `${scheme}://${location.host}${API_BASE}/capabilities/${encodeURIComponent(capId)}/stream`;
}

const RANGE_MS: Record<HistoryRange, number> = { '1h': 3_600_000, '24h': 86_400_000, '7d': 7 * 86_400_000 };

/** GET /capabilities/{id}/history for the last `range`. */
export async function fetchHistory(capId: string, range: HistoryRange): Promise<HistoryPoint[]> {
  const to = new Date();
  const from = new Date(to.getTime() - (RANGE_MS[range] ?? RANGE_MS['24h']));
  const q = `from=${encodeURIComponent(from.toISOString())}&to=${encodeURIComponent(to.toISOString())}`;
  const res = await request<{ points: HistoryPoint[] }>('GET', `/capabilities/${encodeURIComponent(capId)}/history?${q}`);
  return res.points;
}

/** A widget host as the page holds it: dispose() ends what the widget left open through it. */
export interface OwnedHost extends WidgetHost {
  /** Ends the subscriptions and closes the streams opened through this host. */
  dispose(): void;
}

/**
 * The host API of one widget instance. Only the capabilities in `bound`
 * (built from what the viewer may see) are reachable: every method refuses
 * any other id with Error('not_allowed') before doing anything, so a widget
 * can neither act on nor learn about a foreign capability (Review Focus 1).
 */
export function createHost(bound: BoundCapability[], deps: HostDeps): OwnedHost {
  const allowed = new Set(bound.map((b) => b.cap.id));
  const subscriptions = new Set<() => void>();
  const streams = new Set<StreamHandle>();
  const check = (capId: string) => {
    if (typeof capId !== 'string' || !allowed.has(capId)) throw new Error('not_allowed');
  };
  // Async methods report the refusal as a rejected promise, never by throwing.
  const checked = <T>(capId: string, fn: () => Promise<T>): Promise<T> => {
    try {
      check(capId);
    } catch (e) {
      return Promise.reject(e);
    }
    return fn();
  };

  return {
    state(capId) {
      check(capId);
      return deps.state(capId);
    },
    subscribe(capIds, cb) {
      const ids = [...new Set(capIds)];
      ids.forEach(check);
      let last: Map<string, WsCapState> | null = null;
      const off = deps.states.subscribe((m) => {
        const before = last;
        last = m;
        if (before === null) return; // the current value, not a new state
        for (const id of ids) {
          if (m.get(id) === before.get(id)) continue;
          const s = deps.state(id);
          if (s) cb(id, s);
        }
      });
      const unsubscribe = () => {
        subscriptions.delete(unsubscribe);
        off();
      };
      subscriptions.add(unsubscribe);
      return unsubscribe;
    },
    command(capId, name, args = {}) {
      return checked(capId, async () => {
        const outcome = await deps.run(capId, name, args);
        if (outcome !== 'sent') throw new Error(outcome);
      });
    },
    history(capId, range) {
      return checked(capId, () => (deps.history ?? fetchHistory)(capId, range));
    },
    snapshotUrl(capId) {
      check(capId);
      return `${API_BASE}/capabilities/${encodeURIComponent(capId)}/snapshot`;
    },
    stream(capId) {
      check(capId);
      if (bound.find((b) => b.cap.id === capId)?.cap.type !== 'camera') return null;
      const handle = (deps.openStream ?? defaultOpenStream)(streamUrl(capId));
      if (!handle) return null;
      // The host lives as long as the tile: a closed handle must not stay in the set.
      let closed = false;
      const owned: StreamHandle = {
        url: handle.url,
        get status() {
          return handle.status;
        },
        attach: (video, image) => handle.attach(video, image),
        onStatus: (cb) => handle.onStatus(cb),
        close() {
          streams.delete(owned);
          if (closed) return;
          closed = true;
          handle.close();
        }
      };
      streams.add(owned);
      return owned;
    },
    openDetails(capId) {
      check(capId);
      deps.openDetails(capId);
    },
    t: deps.t ?? translate,
    // Follows the language the user switches to while the widget is shown.
    get locale() {
      return deps.locale ?? get(localeStore);
    },
    dispose() {
      for (const off of [...subscriptions]) off();
      for (const h of [...streams]) h.close();
    }
  };
}

/** A widget reference as stored in the layout (subset of WidgetV2). */
export interface WidgetRef {
  /** The widget type: a desk and a robot vacuum are bound to one capability and also reach the other capabilities of its device. */
  type?: string;
  capability_id?: string;
  device_id?: string;
  area_id?: string;
}

/**
 * The capabilities a widget is bound to, taken only from `devices` (what
 * the viewer may see): its capability, else all of its device, else all of
 * the devices in its area. Capabilities with level "none" are left out.
 */
export function boundCapabilities(w: WidgetRef, devices: Device[]): BoundCapability[] {
  const out: BoundCapability[] = [];
  for (const device of devices) {
    for (const cap of device.capabilities) {
      if (cap.level === 'none') continue;
      const hit = w.capability_id
        ? cap.id === w.capability_id
        : w.device_id
          ? device.id === w.device_id
          : w.area_id
            ? device.area?.id === w.area_id
            : false;
      if (hit) out.push({ cap, device });
    }
  }
  return (w.type === 'desk' || w.type === 'vacuum') && w.capability_id ? withDeviceSiblings(out) : out;
}

/**
 * The bound capabilities plus the other capabilities of their device the viewer may see (after the bound ones): the desk widget
 * is bound to its cover, but shows and sets the height, the target height and the stored positions its device reports next to it;
 * the vacuum widget likewise reaches the battery, suction, "find me" and so on of its robot.
 */
export function withDeviceSiblings(bound: BoundCapability[]): BoundCapability[] {
  const out = [...bound];
  const have = new Set(out.map((b) => b.cap.id));
  for (const b of bound) {
    for (const cap of b.device.capabilities) {
      if (cap.level === 'none' || have.has(cap.id)) continue;
      have.add(cap.id);
      out.push({ cap, device: b.device });
    }
  }
  return out;
}
