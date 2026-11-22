// @vitest-environment happy-dom
import { afterEach, expect, test, vi } from 'vitest';
import { startAppsRefresh } from './app';

afterEach(() => {
  vi.useRealTimers();
});

/** A document whose visibility the test switches. */
function fakeDoc(initial: DocumentVisibilityState = 'visible') {
  let state = initial;
  const target = new EventTarget();
  const doc = {
    get visibilityState() {
      return state;
    },
    addEventListener: target.addEventListener.bind(target),
    removeEventListener: target.removeEventListener.bind(target)
  } as unknown as Document;
  const set = (s: DocumentVisibilityState) => {
    state = s;
    target.dispatchEvent(new Event('visibilitychange'));
  };
  return { doc, set };
}

test('refreshes every minute while visible, not while hidden, once when visible again, never after stop', async () => {
  vi.useFakeTimers();
  const reload = vi.fn(async () => {});
  const { doc, set } = fakeDoc();
  const stop = startAppsRefresh(reload, 60_000, doc);
  await vi.advanceTimersByTimeAsync(60_000);
  expect(reload).toHaveBeenCalledTimes(1);
  set('hidden');
  await vi.advanceTimersByTimeAsync(180_000);
  expect(reload).toHaveBeenCalledTimes(1);
  set('visible');
  await vi.advanceTimersByTimeAsync(0);
  expect(reload).toHaveBeenCalledTimes(2);
  stop();
  set('hidden');
  set('visible');
  await vi.advanceTimersByTimeAsync(180_000);
  expect(reload).toHaveBeenCalledTimes(2);
});

test('a reload still running skips the next tick; a failure does not stop the refresh', async () => {
  vi.useFakeTimers();
  let finish: () => void = () => {};
  const reload = vi
    .fn<() => Promise<void>>()
    .mockImplementationOnce(() => new Promise<void>((r) => (finish = r)))
    .mockImplementationOnce(() => Promise.reject(new Error('offline')))
    .mockImplementation(async () => {});
  const { doc } = fakeDoc();
  const stop = startAppsRefresh(reload, 1000, doc);
  await vi.advanceTimersByTimeAsync(1000);
  await vi.advanceTimersByTimeAsync(1000); // first still pending: skipped
  expect(reload).toHaveBeenCalledTimes(1);
  finish();
  await vi.advanceTimersByTimeAsync(1000);
  expect(reload).toHaveBeenCalledTimes(2); // rejects
  await vi.advanceTimersByTimeAsync(1000);
  expect(reload).toHaveBeenCalledTimes(3);
  stop();
});
