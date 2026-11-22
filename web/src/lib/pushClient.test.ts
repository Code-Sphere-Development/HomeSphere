import { afterEach, beforeEach, expect, test, vi } from 'vitest';

const api = vi.hoisted(() => ({ request: vi.fn() }));
vi.mock('./api', async (orig) => ({ ...(await orig<typeof import('./api')>()), request: api.request }));

import { ApiError } from './api';
import { dropBrowserSubscription, subscribePush } from './pushClient';

const key = 'BP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8';

function fakeSub(endpoint: string) {
  return { endpoint, toJSON: () => ({ endpoint, keys: { p256dh: 'p', auth: 'a' } }), unsubscribe: vi.fn(async () => true) };
}

let current: ReturnType<typeof fakeSub> | null;
let created: ReturnType<typeof fakeSub>[];

beforeEach(() => {
  api.request.mockReset();
  created = [];
  current = null;
  const pushManager = {
    getSubscription: vi.fn(async () => current),
    subscribe: vi.fn(async () => {
      current = fakeSub('https://push.example/' + created.length);
      created.push(current);
      return current;
    })
  };
  const reg = { pushManager };
  vi.stubGlobal('navigator', { serviceWorker: { ready: Promise.resolve(reg), getRegistration: async () => reg } });
  vi.stubGlobal('Notification', { requestPermission: async () => 'granted' });
});
afterEach(() => vi.unstubAllGlobals());

test('a 409 (endpoint of another user) drops the subscription and subscribes anew once', async () => {
  let posts = 0;
  api.request.mockImplementation(async (method: string, path: string) => {
    if (path === '/push/vapid-public-key') return { public_key: key, contact_configured: true };
    if (method === 'POST' && ++posts === 1) throw new ApiError('conflict', 409);
    return {};
  });
  expect(await subscribePush()).toBe(true);
  expect(created.length).toBe(2);
  expect(created[0].unsubscribe).toHaveBeenCalled();
  expect(created[1].unsubscribe).not.toHaveBeenCalled();
  expect(posts).toBe(2);
});

test('a second 409 is an error and leaves no browser subscription behind', async () => {
  api.request.mockImplementation(async (method: string, path: string) => {
    if (path === '/push/vapid-public-key') return { public_key: key, contact_configured: true };
    if (method === 'POST') throw new ApiError('conflict', 409);
    return {};
  });
  await expect(subscribePush()).rejects.toBeInstanceOf(ApiError);
  expect(created.length).toBe(2);
  expect(created.every((s) => s.unsubscribe.mock.calls.length > 0)).toBe(true);
});

test('the subscription limit (409 push_limit) is not retried', async () => {
  api.request.mockImplementation(async (method: string, path: string) => {
    if (path === '/push/vapid-public-key') return { public_key: key, contact_configured: true };
    if (method === 'POST') throw new ApiError('push_limit', 409);
    return {};
  });
  await expect(subscribePush()).rejects.toBeInstanceOf(ApiError);
  expect(created.length).toBe(1);
});

test('other errors are not retried', async () => {
  api.request.mockImplementation(async (_m: string, path: string) => {
    if (path === '/push/vapid-public-key') return { public_key: key, contact_configured: true };
    throw new ApiError('invalid_input', 400);
  });
  await expect(subscribePush()).rejects.toBeInstanceOf(ApiError);
  expect(created.length).toBe(1);
});

test('no permission: nothing is subscribed', async () => {
  vi.stubGlobal('Notification', { requestPermission: async () => 'denied' });
  expect(await subscribePush()).toBe(false);
  expect(created.length).toBe(0);
});

test('dropBrowserSubscription gives up after 3 s (a hanging service worker never blocks the sign-out)', async () => {
  vi.useFakeTimers();
  try {
    vi.stubGlobal('navigator', { serviceWorker: { getRegistration: () => new Promise(() => {}) } });
    let done = false;
    const p = dropBrowserSubscription().then(() => (done = true));
    await vi.advanceTimersByTimeAsync(2999);
    expect(done).toBe(false);
    await vi.advanceTimersByTimeAsync(1);
    await p;
    expect(done).toBe(true);
  } finally {
    vi.useRealTimers();
  }
});

test('dropBrowserSubscription unsubscribes this browser and never throws', async () => {
  current = fakeSub('https://push.example/x');
  const sub = current;
  await dropBrowserSubscription();
  expect(sub.unsubscribe).toHaveBeenCalled();
  vi.stubGlobal('navigator', { serviceWorker: { getRegistration: async () => Promise.reject(new Error('boom')) } });
  await expect(dropBrowserSubscription()).resolves.toBeUndefined();
  vi.stubGlobal('navigator', {});
  await expect(dropBrowserSubscription()).resolves.toBeUndefined();
});
