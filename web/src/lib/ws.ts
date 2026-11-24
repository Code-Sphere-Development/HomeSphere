import { writable } from 'svelte/store';
import { API_BASE } from './api';

export interface CapState {
  capability_id: string;
  device_id: string;
  availability: string;
  availability_reason?: string;
  reported: unknown;
  reported_at?: string | null;
  desired: unknown;
  pending: boolean;
}

/**
 * A "notification" message (only the user's own): the added or updated
 * center entry, or none after a read/acknowledge change (reload).
 */
export interface NotificationMessage {
  notification?: unknown;
  unread: number;
}

const MIN_DELAY = 1000;
const MAX_DELAY = 30000;

/** Reconnect delay after `attempt` consecutive failures: 1 s doubling up to 30 s. */
export function nextDelay(attempt: number): number {
  return Math.min(MAX_DELAY, MIN_DELAY * 2 ** attempt);
}

export interface WsOptions {
  url?: string;
  WebSocketImpl?: typeof WebSocket;
  setTimer?: (fn: () => void, ms: number) => unknown;
  clearTimer?: (h: unknown) => void;
}

function defaultUrl(): string {
  const scheme = location.protocol === 'https:' ? 'wss' : 'ws';
  return `${scheme}://${location.host}${API_BASE}/ws`;
}

export function createWsClient(opts: WsOptions = {}) {
  const states = writable(new Map<string, CapState>());
  const accessListeners = new Set<() => void>();
  const deviceListeners = new Set<(deviceId: string) => void>();
  const reconnectListeners = new Set<() => void>();
  const notificationListeners = new Set<(m: NotificationMessage) => void>();
  const appsListeners = new Set<() => void>();
  const marketListeners = new Set<() => void>();
  const tasksListeners = new Set<(listIds: string[]) => void>();
  const calendarsListeners = new Set<(calendarIds: string[]) => void>();
  // Subscriptions are counted: two views showing the same capability
  // (e.g. while one page replaces another) unsubscribe independently.
  const wanted = new Map<string, number>();
  let connectedBefore = false;
  const setTimer = opts.setTimer ?? ((fn, ms) => setTimeout(fn, ms));
  const clearTimer = opts.clearTimer ?? ((h) => clearTimeout(h as ReturnType<typeof setTimeout>));
  let socket: WebSocket | null = null;
  let timer: unknown = null;
  let attempt = 0;
  let running = false;
  let nextId = 1;

  function send(msg: Record<string, unknown>) {
    if (socket && socket.readyState === 1) socket.send(JSON.stringify({ id: nextId++, ...msg }));
  }

  function onMessage(raw: string) {
    let m: { type?: string; device_id?: unknown; list_ids?: unknown; calendar_ids?: unknown } & Partial<CapState>;
    try {
      m = JSON.parse(raw);
    } catch {
      return;
    }
    if (m.type === 'state' && typeof m.capability_id === 'string') {
      const cap = m as CapState;
      states.update((s) => new Map(s).set(cap.capability_id, cap));
    } else if (m.type === 'access_changed') {
      // The user's rights changed: what was visible may not be any more.
      states.set(new Map());
      accessListeners.forEach((cb) => cb());
    } else if (m.type === 'apps_changed') {
      // An app was added, changed, removed or its access changed.
      appsListeners.forEach((cb) => cb());
    } else if (m.type === 'market_changed') {
      // A source, the catalog or an installed package changed.
      marketListeners.forEach((cb) => cb());
    } else if (m.type === 'notification') {
      const n = m as unknown as NotificationMessage;
      notificationListeners.forEach((cb) => cb(n));
    } else if (m.type === 'tasks_changed') {
      // Lists or their tasks changed (only lists this session may see):
      // views reload with their own rights.
      const ids = Array.isArray(m.list_ids) ? m.list_ids.filter((x): x is string => typeof x === 'string') : [];
      tasksListeners.forEach((cb) => cb(ids));
    } else if (m.type === 'calendars_changed') {
      // Calendars, their events or their access changed (only calendars
      // this session may see): views reload with their own rights.
      const ids = Array.isArray(m.calendar_ids) ? m.calendar_ids.filter((x): x is string => typeof x === 'string') : [];
      calendarsListeners.forEach((cb) => cb(ids));
    } else if (m.type === 'device_changed' && typeof m.device_id === 'string') {
      const id = m.device_id;
      deviceListeners.forEach((cb) => cb(id));
    }
  }

  function open() {
    const Impl = opts.WebSocketImpl ?? WebSocket;
    const s = new Impl(opts.url ?? defaultUrl());
    socket = s;
    s.onopen = () => {
      attempt = 0;
      if (wanted.size > 0) send({ type: 'subscribe', capability_ids: [...wanted.keys()] });
      // Changes while disconnected were missed: views reload their data.
      if (connectedBefore) reconnectListeners.forEach((cb) => cb());
      connectedBefore = true;
    };
    s.onmessage = (e) => onMessage(String(e.data));
    s.onclose = () => {
      if (socket !== s) return;
      socket = null;
      if (!running) return;
      timer = setTimer(() => {
        timer = null;
        if (running) open();
      }, nextDelay(attempt++));
    };
  }

  return {
    states: { subscribe: states.subscribe },
    connect() {
      if (running) return;
      running = true;
      open();
    },
    disconnect() {
      running = false;
      if (timer !== null) clearTimer(timer);
      timer = null;
      const s = socket;
      socket = null;
      s?.close();
    },
    subscribe(ids: string[]) {
      const added: string[] = [];
      for (const id of new Set(ids)) {
        const n = wanted.get(id) ?? 0;
        wanted.set(id, n + 1);
        if (n === 0) added.push(id);
      }
      if (added.length > 0) send({ type: 'subscribe', capability_ids: added });
    },
    unsubscribe(ids: string[]) {
      const removed: string[] = [];
      for (const id of new Set(ids)) {
        const n = wanted.get(id) ?? 0;
        if (n <= 1) {
          if (n === 1) removed.push(id);
          wanted.delete(id);
        } else wanted.set(id, n - 1);
      }
      if (removed.length === 0) return;
      states.update((s) => {
        const n = new Map(s);
        removed.forEach((id) => n.delete(id));
        return n;
      });
      send({ type: 'unsubscribe', capability_ids: removed });
    },
    onAccessChanged(cb: () => void): () => void {
      accessListeners.add(cb);
      return () => accessListeners.delete(cb);
    },
    onDeviceChanged(cb: (deviceId: string) => void): () => void {
      deviceListeners.add(cb);
      return () => deviceListeners.delete(cb);
    },
    onNotification(cb: (m: NotificationMessage) => void): () => void {
      notificationListeners.add(cb);
      return () => notificationListeners.delete(cb);
    },
    onReconnected(cb: () => void): () => void {
      reconnectListeners.add(cb);
      return () => reconnectListeners.delete(cb);
    },
    onAppsChanged(cb: () => void): () => void {
      appsListeners.add(cb);
      return () => appsListeners.delete(cb);
    },
    onMarketChanged(cb: () => void): () => void {
      marketListeners.add(cb);
      return () => marketListeners.delete(cb);
    },
    onTasksChanged(cb: (listIds: string[]) => void): () => void {
      tasksListeners.add(cb);
      return () => tasksListeners.delete(cb);
    },
    onCalendarsChanged(cb: (calendarIds: string[]) => void): () => void {
      calendarsListeners.add(cb);
      return () => calendarsListeners.delete(cb);
    }
  };
}

/** The shared client of the app. */
const client = createWsClient();
export const states = client.states;
export const connect = client.connect;
export const disconnect = client.disconnect;
export const subscribe = client.subscribe;
export const unsubscribe = client.unsubscribe;
export const onAccessChanged = client.onAccessChanged;
export const onDeviceChanged = client.onDeviceChanged;
export const onNotification = client.onNotification;
export const onReconnected = client.onReconnected;
export const onAppsChanged = client.onAppsChanged;
export const onMarketChanged = client.onMarketChanged;
export const onTasksChanged = client.onTasksChanged;
export const onCalendarsChanged = client.onCalendarsChanged;
