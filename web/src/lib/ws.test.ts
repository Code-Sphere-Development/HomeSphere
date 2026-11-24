import { expect, test, vi } from 'vitest';
import { get } from 'svelte/store';
import { createWsClient, nextDelay } from './ws';

class FakeSocket {
  static instances: FakeSocket[] = [];
  readyState = 0;
  sent: string[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((e: { data: string }) => void) | null = null;
  onclose: (() => void) | null = null;
  constructor(public url: string) { FakeSocket.instances.push(this); }
  send(d: string) { this.sent.push(d); }
  close() { this.readyState = 3; this.onclose?.(); }
  open() { this.readyState = 1; this.onopen?.(); }
  recv(o: unknown) { this.onmessage?.({ data: JSON.stringify(o) }); }
}

function setup() {
  FakeSocket.instances = [];
  const timers: { fn: () => void; ms: number }[] = [];
  const c = createWsClient({
    url: 'ws://x/api/v1/ws',
    WebSocketImpl: FakeSocket as unknown as typeof WebSocket,
    setTimer: (fn, ms) => { timers.push({ fn, ms }); return timers.length; },
    clearTimer: () => {}
  });
  return { c, timers };
}

test('backoff grows from 1 s to 30 s', () => {
  expect([0, 1, 2, 3, 4, 5, 6, 10].map(nextDelay)).toEqual([1000, 2000, 4000, 8000, 16000, 30000, 30000, 30000]);
});

test('state messages fill the store; subscriptions are re-sent after reconnect', () => {
  const { c, timers } = setup();
  c.connect();
  c.subscribe(['a', 'b']);
  const s1 = FakeSocket.instances[0];
  expect(s1.sent).toEqual([]); // not open yet
  s1.open();
  expect(JSON.parse(s1.sent[0])).toMatchObject({ type: 'subscribe', capability_ids: ['a', 'b'] });
  s1.recv({ type: 'state', capability_id: 'a', device_id: 'd', availability: 'online', reported: 1, desired: null, pending: false });
  expect(get(c.states).get('a')?.reported).toBe(1);

  s1.close();
  expect(timers[0].ms).toBe(1000);
  timers[0].fn();
  const s2 = FakeSocket.instances[1];
  s2.open();
  expect(JSON.parse(s2.sent[0]).capability_ids).toEqual(['a', 'b']);
});

test('unsubscribe drops the state; access_changed notifies listeners', () => {
  const { c } = setup();
  c.connect();
  const s = FakeSocket.instances[0];
  s.open();
  c.subscribe(['a']);
  s.recv({ type: 'state', capability_id: 'a', device_id: 'd', availability: 'online', reported: 1, desired: null, pending: false });
  c.unsubscribe(['a']);
  expect(get(c.states).has('a')).toBe(false);
  expect(JSON.parse(s.sent[s.sent.length - 1])).toMatchObject({ type: 'unsubscribe', capability_ids: ['a'] });

  const cb = vi.fn();
  const off = c.onAccessChanged(cb);
  s.recv({ type: 'access_changed' });
  expect(cb).toHaveBeenCalledTimes(1);
  off();
  s.recv({ type: 'access_changed' });
  expect(cb).toHaveBeenCalledTimes(1);
});

test('disconnect stops reconnecting', () => {
  const { c, timers } = setup();
  c.connect();
  FakeSocket.instances[0].open();
  c.disconnect();
  expect(timers.length).toBe(0);
});

test('subscriptions are counted; device_changed and reconnects notify listeners', () => {
  const { c, timers } = setup();
  c.connect();
  const s = FakeSocket.instances[0];
  s.open();
  c.subscribe(['a', 'b']);
  c.subscribe(['a']); // a second view shows a
  expect(s.sent.map((m) => JSON.parse(m).capability_ids)).toEqual([['a', 'b']]);
  c.unsubscribe(['a', 'b']);
  expect(JSON.parse(s.sent[s.sent.length - 1])).toMatchObject({ type: 'unsubscribe', capability_ids: ['b'] });
  c.unsubscribe(['a']);
  expect(JSON.parse(s.sent[s.sent.length - 1])).toMatchObject({ type: 'unsubscribe', capability_ids: ['a'] });
  const before = s.sent.length;
  c.unsubscribe(['a']); // not subscribed any more: nothing to send
  expect(s.sent.length).toBe(before);

  const changed = vi.fn();
  c.onDeviceChanged(changed);
  s.recv({ type: 'device_changed', device_id: 'd1' });
  expect(changed).toHaveBeenCalledWith('d1');

  const reconnected = vi.fn();
  c.onReconnected(reconnected);
  c.subscribe(['x']);
  s.close();
  timers[0].fn();
  FakeSocket.instances[1].open();
  expect(reconnected).toHaveBeenCalledTimes(1);
  expect(JSON.parse(FakeSocket.instances[1].sent[0]).capability_ids).toEqual(['x']);
});

test('notification messages reach their listeners', () => {
  const { c } = setup();
  const got: unknown[] = [];
  const off = c.onNotification((m) => got.push(m));
  c.connect();
  const s = FakeSocket.instances[0];
  s.open();
  s.recv({ type: 'notification', notification: { id: 'n1' }, unread: 2 });
  s.recv({ type: 'notification', unread: 0 });
  expect(got).toEqual([{ type: 'notification', notification: { id: 'n1' }, unread: 2 }, { type: 'notification', unread: 0 }]);
  off();
  s.recv({ type: 'notification', unread: 5 });
  expect(got).toHaveLength(2);
});

test('apps_changed notifies its listeners only', () => {
  const { c } = setup();
  c.connect();
  const s = FakeSocket.instances[0];
  s.open();
  const apps = vi.fn();
  const access = vi.fn();
  const offApps = c.onAppsChanged(apps);
  c.onAccessChanged(access);
  s.recv({ type: 'apps_changed' });
  expect(apps).toHaveBeenCalledTimes(1);
  expect(access).not.toHaveBeenCalled();
  offApps();
  s.recv({ type: 'apps_changed' });
  expect(apps).toHaveBeenCalledTimes(1);
});

test('market_changed notifies its listeners only', () => {
  const { c } = setup();
  c.connect();
  const s = FakeSocket.instances[0];
  s.open();
  const market = vi.fn();
  const apps = vi.fn();
  const off = c.onMarketChanged(market);
  c.onAppsChanged(apps);
  s.recv({ type: 'market_changed' });
  expect(market).toHaveBeenCalledTimes(1);
  expect(apps).not.toHaveBeenCalled();
  off();
  s.recv({ type: 'market_changed' });
  expect(market).toHaveBeenCalledTimes(1);
});

test('tasks_changed hands its list ids to its listeners only', () => {
  const { c } = setup();
  c.connect();
  const s = FakeSocket.instances[0];
  s.open();
  const tasks = vi.fn();
  const access = vi.fn();
  const off = c.onTasksChanged(tasks);
  c.onAccessChanged(access);
  s.recv({ type: 'tasks_changed', list_ids: ['l1', 'l2', 3] });
  expect(tasks).toHaveBeenCalledWith(['l1', 'l2']);
  expect(access).not.toHaveBeenCalled();
  off();
  s.recv({ type: 'tasks_changed', list_ids: ['l1'] });
  expect(tasks).toHaveBeenCalledTimes(1);
});

test('calendars_changed hands its calendar ids to its listeners only', () => {
  const { c } = setup();
  c.connect();
  const s = FakeSocket.instances[0];
  s.open();
  const cals = vi.fn();
  const tasks = vi.fn();
  const off = c.onCalendarsChanged(cals);
  c.onTasksChanged(tasks);
  s.recv({ type: 'calendars_changed', calendar_ids: ['c1', 2, 'c2'] });
  expect(cals).toHaveBeenCalledWith(['c1', 'c2']);
  expect(tasks).not.toHaveBeenCalled();
  off();
  s.recv({ type: 'calendars_changed', calendar_ids: ['c1'] });
  expect(cals).toHaveBeenCalledTimes(1);
});
