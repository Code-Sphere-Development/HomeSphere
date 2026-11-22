import { describe, expect, test } from 'vitest';
import {
  CENTER_URL,
  isOpenCenterMessage,
  keyToBytes,
  notificationFor,
  parsePush,
  planClick,
  pushSupport,
  safeTarget,
  targetIsCenter,
  wantsCenter
} from './push';

const origin = 'https://home.example';

describe('parsePush', () => {
  test('reads the payload of the core', () => {
    expect(parsePush({ id: 'n1', level: 'critical', title: 'Wasser', body: 'Keller', tag: 'leak', url: '/?notifications=1', count: 3, repeat: 1 })).toEqual({
      id: 'n1', level: 'critical', title: 'Wasser', body: 'Keller', tag: 'leak', url: '/?notifications=1', count: 3, repeat: 1
    });
  });
  test('tolerates junk: no title is no message, bad fields get defaults', () => {
    for (const bad of [null, undefined, 'x', 42, [], {}, { title: '  ' }, { title: 5 }]) expect(parsePush(bad)).toBeNull();
    expect(parsePush({ title: 'T', level: 'nope', count: -1, repeat: 'x', id: 'i' })).toMatchObject({ level: 'info', count: 0, repeat: 0, tag: 'i', body: '', url: '' });
  });
});

describe('notificationFor', () => {
  const base = parsePush({ id: 'n', level: 'info', title: 'T', body: 'B', tag: 'k' })!;
  test('shows tag, body and a same-origin target', () => {
    const n = notificationFor({ ...base, url: 'https://evil.example/x' }, origin);
    expect(n.title).toBe('T');
    expect(n.options).toMatchObject({ body: 'B', tag: 'k', renotify: true, requireInteraction: false, data: { url: CENTER_URL, id: 'n' } });
  });
  test('critical stays on screen, a summary shows its count', () => {
    const n = notificationFor({ ...base, level: 'critical', count: 3 }, origin);
    expect(n.options.requireInteraction).toBe(true);
    expect(n.title).toBe('T (3×)');
  });
  test('without a tag nothing is collapsed or renotified', () => {
    const n = notificationFor({ ...base, tag: '' }, origin);
    expect(n.options.tag).toBeUndefined();
    expect(n.options.renotify).toBe(false);
  });
});

describe('safeTarget', () => {
  test('keeps the app\'s own paths', () => {
    expect(safeTarget('/d/wohnzimmer?x=1#a', origin)).toBe('/d/wohnzimmer?x=1#a');
    expect(safeTarget(origin + '/devices', origin)).toBe('/devices');
    expect(safeTarget('d/kueche', origin)).toBe('/d/kueche');
  });
  test('everything foreign is the notification center', () => {
    for (const bad of ['', 'https://evil.example/', '//evil.example/x', 'javascript:alert(1)', 'data:text/html,x', 'http://home.example/x', 'https://home.example.evil.example/']) {
      expect(safeTarget(bad, origin), bad).toBe(CENTER_URL);
    }
  });
});

describe('planClick', () => {
  const data = { url: '/?notifications=1' };
  test('opens a window if the app has none', () => {
    expect(planClick([], data, origin)).toEqual({ kind: 'open', url: CENTER_URL });
    expect(planClick([{ url: 'https://other.example/' }], data, origin)).toEqual({ kind: 'open', url: CENTER_URL });
  });
  test('focuses an open window, the visible one first', () => {
    const ws = [{ url: origin + '/a', visible: false }, { url: 'https://other.example/', visible: true }, { url: origin + '/b', visible: true }];
    expect(planClick(ws, data, origin)).toEqual({ kind: 'focus', index: 2, url: CENTER_URL, center: true });
    expect(planClick([ws[0]], data, origin)).toMatchObject({ kind: 'focus', index: 0 });
  });
  test('a foreign or missing target falls back to the center, a dashboard target navigates', () => {
    expect(planClick([], { url: 'https://evil.example/' }, origin)).toEqual({ kind: 'open', url: CENTER_URL });
    expect(planClick([], undefined, origin)).toEqual({ kind: 'open', url: CENTER_URL });
    expect(planClick([{ url: origin + '/' }], { url: '/d/flur' }, origin)).toEqual({ kind: 'focus', index: 0, url: '/d/flur', center: false });
  });
});

test('center detection', () => {
  expect(targetIsCenter('/?notifications=1')).toBe(true);
  expect(targetIsCenter('/?a=1&notifications=1')).toBe(true);
  expect(targetIsCenter('/d/x?notifications=1')).toBe(false);
  expect(targetIsCenter('/')).toBe(false);
  expect(wantsCenter('?notifications=1')).toBe(true);
  expect(wantsCenter('?notifications=0')).toBe(false);
  expect(wantsCenter('')).toBe(false);
  expect(isOpenCenterMessage({ type: 'open-notifications' })).toBe(true);
  expect(isOpenCenterMessage({ type: 'x' })).toBe(false);
  expect(isOpenCenterMessage(null)).toBe(false);
});

test('keyToBytes decodes the VAPID key (65 bytes, urlsafe, unpadded)', () => {
  const key = 'BP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8';
  const b = keyToBytes(key);
  expect(b.length).toBe(65);
  expect(b[0]).toBe(4);
});

test('pushSupport', () => {
  expect(pushSupport({})).toBe('unsupported');
  expect(pushSupport({ serviceWorker: {}, PushManager: {} })).toBe('unsupported');
  expect(pushSupport({ serviceWorker: {}, PushManager: {}, Notification: { permission: 'denied' } })).toBe('denied');
  expect(pushSupport({ serviceWorker: {}, PushManager: {}, Notification: { permission: 'default' } })).toBe('supported');
});
