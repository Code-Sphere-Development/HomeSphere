import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { get } from 'svelte/store';
import { ApiError } from './api';
import { locale, t } from './i18n';
import { atLeast, createFeed, dueText, isTaskNotification, mondayOf, shortName, taskDashboardPath, type FeedDeps } from './tasks';

const api = vi.hoisted(() => ({ request: vi.fn() }));
vi.mock('./api', async (orig) => ({ ...(await orig<typeof import('./api')>()), request: api.request }));

beforeEach(() => locale.set('de'));
afterEach(() => api.request.mockReset());

/** A trigger source the test fires by hand. */
function trigger(): FeedDeps & { fire: (ids: string[] | null) => void; count: () => number } {
  const subs = new Set<(ids: string[] | null) => void>();
  return {
    onChange(reload) {
      subs.add(reload);
      return () => subs.delete(reload);
    },
    fire: (ids) => subs.forEach((cb) => cb(ids)),
    count: () => subs.size
  };
}

const flush = () => new Promise((r) => setTimeout(r, 0));

test('feed: loads while subscribed, reloads for its lists, access and reconnect only', async () => {
  const deps = trigger();
  let n = 0;
  const load = vi.fn(async () => ++n);
  const feed = createFeed(load, (ids) => ids.includes('l1'), deps);
  const seen: unknown[] = [];
  const off = feed.subscribe((s) => seen.push(s));
  await flush();
  expect(seen.at(-1)).toEqual({ status: 'ready', data: 1 });
  deps.fire(['l2']); // another list
  await flush();
  expect(load).toHaveBeenCalledTimes(1);
  deps.fire(['l2', 'l1']);
  await flush();
  deps.fire(null); // access changed or reconnected
  await flush();
  expect(seen.at(-1)).toEqual({ status: 'ready', data: 3 });
  feed.reload();
  await flush();
  expect(load).toHaveBeenCalledTimes(4);
  off();
  expect(deps.count()).toBe(0);
  feed.reload(); // not subscribed: nothing
  expect(load).toHaveBeenCalledTimes(4);
});

test('feed: 404 is denied, a failed reload keeps the data', async () => {
  const deps = trigger();
  let answer: () => Promise<number> = async () => {
    throw new ApiError('not_found', 404);
  };
  const feed = createFeed(() => answer(), () => true, deps);
  const off = feed.subscribe(() => {});
  await flush();
  expect(get(feed)).toEqual({ status: 'denied', data: null });
  answer = async () => 7;
  deps.fire(null);
  await flush();
  expect(get(feed)).toEqual({ status: 'ready', data: 7 });
  answer = async () => {
    throw new ApiError('internal', 500);
  };
  deps.fire(null);
  await flush();
  expect(get(feed)).toEqual({ status: 'ready', data: 7 });
  off();
});

test('feed: a failed first load is failed', async () => {
  const feed = createFeed(async () => Promise.reject(new Error('down')), () => true, trigger());
  const off = feed.subscribe(() => {});
  await flush();
  expect(get(feed).status).toBe('failed');
  off();
});

test('due text is written out, never only colour', () => {
  const day = (d: string) => `D${d}`;
  const today = '2026-11-23';
  expect(dueText(t, '2026-11-23', '', today, false, day)).toBe('heute');
  expect(dueText(t, '2026-11-24', '18:00', today, false, day)).toBe('morgen, 18:00');
  expect(dueText(t, '2026-11-26', '', today, false, day)).toBe('in 3 Tagen');
  expect(dueText(t, '2026-12-04', '', today, false, day)).toBe('am D2026-12-04');
  expect(dueText(t, '2026-11-20', '', today, true, day)).toBe('überfällig seit 3 Tagen');
  expect(dueText(t, '2026-11-22', '', today, true, day)).toBe('überfällig seit 1 Tag');
  // The core says overdue while the browser's day is still the due day (time zones): at least 1 day.
  expect(dueText(t, '2026-11-23', '', today, true, day)).toBe('überfällig seit 1 Tag');
  expect(dueText(t, '', '', today, false, day)).toBe('');
  locale.set('en');
  expect(dueText(t, '2026-11-20', '', today, true, day)).toBe('overdue for 3 days');
});

test('levels, names, weeks and notification keys', () => {
  expect([atLeast('edit', 'complete'), atLeast('complete', 'complete'), atLeast('view', 'complete'), atLeast(undefined, 'view')]).toEqual([
    true,
    true,
    false,
    false
  ]);
  expect(shortName('Anna Lisa Müller')).toBe('Anna');
  expect(shortName('Maximiliane')).toBe('Maximilia…');
  expect(mondayOf('2026-11-29')).toBe('2026-11-23');
  expect(mondayOf('2026-11-23')).toBe('2026-11-23');
  expect(isTaskNotification('task:t1:2026-11-23')).toBe(true);
  expect(isTaskNotification('tasks-overdue:u1:2026-11-23')).toBe(true);
  expect(isTaskNotification('health:x')).toBe(false);
});

test('the Aufgaben dashboard path, else the start page', async () => {
  api.request.mockResolvedValueOnce({ dashboards: [{ slug: 'aufgaben-2', template: 'todo' }] });
  expect(await taskDashboardPath()).toBe('/d/aufgaben-2');
  api.request.mockResolvedValueOnce({ dashboards: [{ slug: 'licht', template: 'lighting' }] });
  expect(await taskDashboardPath()).toBe('/');
  api.request.mockRejectedValueOnce(new Error('down'));
  expect(await taskDashboardPath()).toBe('/');
});

test('feed: reloads when the platform day ends (next_day_at)', async () => {
  vi.useFakeTimers();
  try {
    let n = 0;
    const load = vi.fn(async () => ({ n: ++n, next_day_at: new Date(Date.now() + 60000).toISOString() }));
    const feed = createFeed(load, () => false, trigger());
    const off = feed.subscribe(() => {});
    await vi.advanceTimersByTimeAsync(0);
    expect(load).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(59000);
    expect(load).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(3000); // past midnight on the platform
    expect(load).toHaveBeenCalledTimes(2);
    expect(get(feed).data).toMatchObject({ n: 2 });
    off();
    await vi.advanceTimersByTimeAsync(120000); // unsubscribed: no more reloads
    expect(load).toHaveBeenCalledTimes(2);
  } finally {
    vi.useRealTimers();
  }
});

test('feed: schedules the day change by the core clock when the browser clock is ahead', async () => {
  vi.useFakeTimers();
  try {
    const core = Date.now();
    vi.setSystemTime(core + 3600000); // the browser runs an hour ahead
    let n = 0;
    // The core's day ends in 60 s; by the browser's clock that instant has passed.
    const load = vi.fn(async () => ({ n: ++n, next_day_at: new Date(core + 60000 * n).toISOString(), next_day_in_ms: 60000 }));
    const feed = createFeed(load, () => false, trigger());
    const off = feed.subscribe(() => {});
    await vi.advanceTimersByTimeAsync(0);
    await vi.advanceTimersByTimeAsync(59000);
    expect(load).toHaveBeenCalledTimes(1); // no reload loop
    await vi.advanceTimersByTimeAsync(3000);
    expect(load).toHaveBeenCalledTimes(2);
    off();
  } finally {
    vi.useRealTimers();
  }
});

test('feed: backs off when a reload at the day change brings the same day', async () => {
  vi.useFakeTimers();
  try {
    const core = Date.now();
    vi.setSystemTime(core + 3600000);
    // An older core without next_day_in_ms: next_day_at has passed for the browser.
    const load = vi.fn(async () => ({ next_day_at: new Date(core + 60000).toISOString() }));
    const feed = createFeed(load, () => false, trigger());
    const off = feed.subscribe(() => {});
    await vi.advanceTimersByTimeAsync(0);
    await vi.advanceTimersByTimeAsync(1000);
    expect(load).toHaveBeenCalledTimes(2); // the first retry after 1 s
    await vi.advanceTimersByTimeAsync(29000);
    expect(load).toHaveBeenCalledTimes(2); // then 30 s
    await vi.advanceTimersByTimeAsync(1000);
    expect(load).toHaveBeenCalledTimes(3);
    // 60 s, 120 s, 240 s, then at most every 5 minutes.
    await vi.advanceTimersByTimeAsync(600000);
    expect(load.mock.calls.length).toBeLessThanOrEqual(7);
    off();
  } finally {
    vi.useRealTimers();
  }
});

test('feed: drops its data when the last subscriber leaves and when another user signs in', async () => {
  let reset = () => {};
  const deps: FeedDeps = {
    ...trigger(),
    onSessionChange(cb) {
      reset = cb;
      return () => (reset = () => {});
    }
  };
  let answer = 'anna';
  const feed = createFeed(async () => answer, () => false, deps);
  const seen: unknown[] = [];
  const off = feed.subscribe((s) => seen.push(s));
  await flush();
  expect(get(feed)).toEqual({ status: 'ready', data: 'anna' });
  answer = 'bob';
  reset();
  expect(seen.at(-1)).toEqual({ status: 'loading', data: null }); // nothing of anna meanwhile
  await flush();
  expect(get(feed)).toEqual({ status: 'ready', data: 'bob' });
  off();
  const first: unknown[] = [];
  const off2 = feed.subscribe((s) => first.push(s));
  expect(first[0]).toEqual({ status: 'loading', data: null });
  off2();
});
