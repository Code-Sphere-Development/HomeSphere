import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { get } from 'svelte/store';
import { locale, t } from '../i18n';
import { encSegment, type CalendarEvent } from './api';
import { agendaGroups, byName, clockFormatter, lastDay, monthGrid, nextToday, timeText, writableCalendars } from './format';
import { createCalendarFeed, nextMidnight } from './store.svelte';

const api = vi.hoisted(() => ({ request: vi.fn() }));
vi.mock('../api', async (orig) => ({ ...(await orig<typeof import('../api')>()), request: api.request }));
const ws = vi.hoisted(() => ({ cals: new Set<(ids: string[]) => void>(), access: new Set<() => void>(), reconnect: new Set<() => void>() }));
vi.mock('../ws', () => ({
  onCalendarsChanged: (cb: (ids: string[]) => void) => {
    ws.cals.add(cb);
    return () => ws.cals.delete(cb);
  },
  onAccessChanged: (cb: () => void) => {
    ws.access.add(cb);
    return () => ws.access.delete(cb);
  },
  onReconnected: (cb: () => void) => {
    ws.reconnect.add(cb);
    return () => ws.reconnect.delete(cb);
  },
  onTasksChanged: () => () => {}
}));

const flush = () => new Promise((r) => setTimeout(r, 0));

beforeEach(() => {
  locale.set('de');
  api.request.mockReset();
});
afterEach(() => vi.useRealTimers());

function ev(over: Partial<CalendarEvent>): CalendarEvent {
  return {
    calendar_id: 'c1',
    calendar_name: 'Familie',
    color: '#1e88e5',
    uid: over.occ_key ?? 'u',
    occ_key: 'u',
    start: '2026-11-24T10:00:00+01:00',
    end: '2026-11-24T11:00:00+01:00',
    all_day: false,
    title: '',
    location: '',
    description: '',
    recurring: false,
    private: false,
    editable: true,
    ...over
  };
}

test('format: a timed event ending at midnight belongs to its day; all-day ends are inclusive', () => {
  expect(lastDay(ev({ start: '2026-11-24T22:00:00+01:00', end: '2026-11-25T00:00:00+01:00' }))).toBe('2026-11-24');
  expect(lastDay(ev({ start: '2026-11-24T22:00:00+01:00', end: '2026-11-25T02:00:00+01:00' }))).toBe('2026-11-25');
  expect(lastDay(ev({ all_day: true, start: '2026-11-29', end: '2026-12-02' }))).toBe('2026-12-02');
});

test('format: agenda places an event that began earlier once, on today, and caps at max', () => {
  const groups = agendaGroups(
    [
      ev({ occ_key: 'trip', all_day: true, start: '2026-11-20', end: '2026-11-26', title: 'Reise' }),
      ev({ occ_key: 'late', start: '2026-11-25T09:00:00+01:00', end: '2026-11-25T10:00:00+01:00', title: 'B' }),
      ev({ occ_key: 'gone', start: '2026-11-23T09:00:00+01:00', end: '2026-11-23T10:00:00+01:00', title: 'Gestern' })
    ],
    '2026-11-24',
    7,
    1
  );
  expect(groups).toEqual([{ day: '2026-11-24', items: [{ event: expect.objectContaining({ occ_key: 'trip' }), continued: true }] }]);
});

test('format: time text and clock follow the locale; month grid of February 2027 has four rows', () => {
  const de = clockFormatter('de');
  expect(timeText(ev({}), t, de)).toBe('10:00 – 11:00');
  expect(timeText(ev({ all_day: true, start: '2026-11-24', end: '2026-11-24' }), t, de)).toBe('Ganztägig');
  expect(timeText(ev({ start: '2026-11-23T22:00:00+01:00', end: '2026-11-24T02:00:00+01:00' }), t, de, '2026-11-24')).toBe('bis 02:00');
  expect(clockFormatter('en')('14:00')).toMatch(/02:00\s?PM/);
  // 1 Feb 2027 is a Monday, the 28th a Sunday.
  expect(monthGrid('2027-02-01')).toHaveLength(4);
});

test('format: pickers sort by name naturally, writable means writable and edit', () => {
  const cals = [
    { id: 'a', name: 'Kalender 10', color: '', level: 'edit' as const, writable: true },
    { id: 'b', name: 'kalender 2', color: '', level: 'edit' as const, writable: true },
    { id: 'c', name: 'Abo', color: '', level: 'edit' as const, writable: false },
    { id: 'd', name: 'Arbeit', color: '', level: 'view' as const, writable: true }
  ];
  expect(byName(cals).map((c) => c.id)).toEqual(['c', 'd', 'b', 'a']);
  expect(writableCalendars(cals).map((c) => c.id)).toEqual(['b', 'a']);
});

test('format: the next event of today is a running or later timed one, then an all-day one', () => {
  const now = Date.parse('2026-11-24T10:30:00+01:00');
  const past = ev({ occ_key: 'p', start: '2026-11-24T08:00:00+01:00', end: '2026-11-24T09:00:00+01:00' });
  const running = ev({ occ_key: 'r', start: '2026-11-24T10:00:00+01:00', end: '2026-11-24T11:00:00+01:00' });
  const allDay = ev({ occ_key: 'a', all_day: true, start: '2026-11-24', end: '2026-11-24' });
  expect(nextToday([past, allDay, running], '2026-11-24', now)?.occ_key).toBe('r');
  expect(nextToday([past, allDay], '2026-11-24', now)?.occ_key).toBe('a');
  expect(nextToday([past], '2026-11-24', now)).toBeNull();
});

test('api: UIDs are escaped like the core expects ("@" stays, spaces and "?" are escaped)', () => {
  expect(encSegment('01HX@homesphere')).toBe('01HX@homesphere');
  expect(encSegment('a b?c#d%e')).toBe('a%20b%3Fc%23d%25e');
  expect(encSegment('x+y:z;=,&$')).toBe('x+y:z;=,&$');
  // As Go escapes them: the raw path then equals the decoded one.
  expect(encSegment("a!b'c(d)e*f")).toBe('a%21b%27c%28d%29e%2Af');
});

test('store reloads on calendars_changed', async () => {
  vi.useFakeTimers({ toFake: ['Date'], now: new Date(2026, 10, 24, 10, 0) });
  let n = 0;
  api.request.mockImplementation(async (_m: string, path: string) => {
    if (path === '/calendars') return { calendars: [{ id: 'c1', name: 'Familie', color: '', level: 'edit', writable: true }] };
    n++;
    return { events: [] };
  });
  const feed = createCalendarFeed((today) => ({ from: today, to: '2026-12-01' }), ['c1']);
  const off = feed.subscribe(() => {});
  await flush();
  expect(n).toBe(1);
  expect(api.request).toHaveBeenCalledWith('GET', '/calendars/events?from=2026-11-24&to=2026-12-01&calendars=c1');
  const data = get(feed).data!;
  expect(data.today).toBe('2026-11-24');
  // The day change reloads (createFeed waits for next_day_at): local midnight.
  expect(data.next_day_at).toBe(new Date(2026, 10, 25).toISOString());
  ws.cals.forEach((cb) => cb(['c2'])); // another calendar
  await flush();
  expect(n).toBe(1);
  ws.cals.forEach((cb) => cb(['c2', 'c1']));
  await flush();
  expect(n).toBe(2);
  ws.access.forEach((cb) => cb()); // rights changed
  ws.reconnect.forEach((cb) => cb());
  await flush();
  expect(n).toBe(4);
  off();
  expect(ws.cals.size).toBe(0);
  expect(nextMidnight(new Date(2026, 11, 31, 23, 59))).toBe(new Date(2027, 0, 1).toISOString());
});
