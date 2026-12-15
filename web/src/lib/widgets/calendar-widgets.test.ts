// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { ApiError } from '$lib/api';
import type { Calendar, CalendarEvent } from '$lib/calendar/api';
import EventDialog from '$lib/components/calendar/EventDialog.svelte';
import { locale, t } from '$lib/i18n';
import CalendarAgenda from './builtin/CalendarAgenda.svelte';
import CalendarMonth from './builtin/CalendarMonth.svelte';
import InfoCalendar from './builtin/InfoCalendar.svelte';
import InfoCalendarSelect from './builtin/InfoCalendarSelect.svelte';
import { SELECTION_KEY, hiddenCalendars } from '$lib/calendar/selection';
import type { WidgetHost, WidgetProps } from './contract';

const api = vi.hoisted(() => ({ request: vi.fn() }));
vi.mock('$lib/api', async (orig) => ({ ...(await orig<typeof import('$lib/api')>()), request: api.request }));
vi.mock('$lib/ws', () => ({
  states: { subscribe: (run: (m: Map<string, unknown>) => void) => (run(new Map()), () => {}) },
  subscribe: () => {},
  unsubscribe: () => {},
  onDeviceChanged: () => () => {},
  onCalendarsChanged: () => () => {},
  onTasksChanged: () => () => {},
  onAccessChanged: () => () => {},
  onReconnected: () => () => {}
}));

const host = { t: (k: string, p?: Record<string, string | number>) => t(k, p), locale: 'de' } as unknown as WidgetHost;
const props = (config: Record<string, unknown>, p: Partial<WidgetProps> = {}): WidgetProps => ({
  config,
  bound: [],
  size: { w: 8, h: 6 },
  formFactor: 'desktop',
  readOnly: false,
  host,
  ...p
});

/** An RFC 3339 time of the browser's zone (the tests' stand-in for the platform zone). */
function at(day: string, hhmm: string): string {
  const [y, m, d] = day.split('-').map(Number);
  const [h, mi] = hhmm.split(':').map(Number);
  const off = -new Date(y, m - 1, d, h, mi).getTimezoneOffset();
  const sign = off >= 0 ? '+' : '-';
  const pad = (n: number) => String(Math.abs(n)).padStart(2, '0');
  return `${day}T${hhmm}:00${sign}${pad(Math.trunc(off / 60))}:${pad(off % 60)}`;
}

const familie: Calendar = { id: 'c1', name: 'Familie', color: '#1e88e5', level: 'edit', writable: true };
const arbeit: Calendar = { id: 'c2', name: 'Arbeit', color: '#e53935', level: 'view', writable: true };
const abo: Calendar = { id: 'c3', name: 'Feiertage', color: '', level: 'edit', writable: false };
const zuhause: Calendar = { id: 'c4', name: 'Zuhause', color: '#43a047', level: 'edit', writable: true };

function ev(key: string, title: string, over: Partial<CalendarEvent> = {}): CalendarEvent {
  return {
    calendar_id: 'c1',
    calendar_name: 'Familie',
    color: '#1e88e5',
    uid: key,
    occ_key: key,
    start: at('2026-11-24', '14:00'),
    end: at('2026-11-24', '15:00'),
    all_day: false,
    title,
    location: '',
    description: '',
    recurring: false,
    private: false,
    editable: true,
    ...over
  };
}

let calendars: Calendar[];
let events: CalendarEvent[];
let calls: { method: string; path: string; body: unknown }[];

beforeEach(() => {
  cleanup();
  localStorage.clear();
  hiddenCalendars.reload();
  locale.set('de');
  // Tuesday, 24 Nov 2026, 10:00 local.
  vi.useFakeTimers({ toFake: ['Date'], now: new Date(2026, 10, 24, 10, 0) });
  calendars = [arbeit, familie];
  events = [];
  calls = [];
  api.request.mockReset();
  api.request.mockImplementation(async (method: string, path: string, body?: unknown) => {
    calls.push({ method, path, body });
    if (method === 'GET' && path === '/calendars') return { calendars };
    if (method === 'GET' && path.startsWith('/calendars/events')) return { events };
    if (method === 'POST' || method === 'PATCH') return { calendar_id: 'c1', uid: 'new' };
    throw new ApiError('not_found', 404);
  });
});
afterEach(() => vi.useRealTimers());

test('agenda groups and sorts', async () => {
  events = [
    ev('b', 'Zahnarzt', { start: at('2026-11-24', '14:00'), end: at('2026-11-24', '15:00'), location: 'Praxis Weber' }),
    ev('a', 'Frühstück', { start: at('2026-11-24', '09:30'), end: at('2026-11-24', '10:30') }),
    ev('h', 'Urlaub', { all_day: true, start: '2026-11-24', end: '2026-11-24', calendar_id: 'c2', calendar_name: 'Arbeit', color: '#e53935' }),
    ev('t', 'Training', { start: at('2026-11-25', '10:00'), end: at('2026-11-25', '11:00') }),
    ev('w', 'Elternabend', { start: at('2026-11-26', '19:00'), end: at('2026-11-26', '20:00') })
  ];
  render(CalendarAgenda, props({ days: 14, detailed: true }));
  const heads = await screen.findAllByRole('heading', { level: 4 });
  expect(heads.map((h) => h.textContent)).toEqual(['Heute', 'Morgen', 'Do., 26. Nov.']);
  expect(calls.find((c) => c.path.startsWith('/calendars/events'))?.path).toBe('/calendars/events?from=2026-11-24&to=2026-12-08');
  const today = heads[0].closest('section') as HTMLElement;
  const items = within(today).getAllByRole('button');
  // All-day first, then by start; the running one says "jetzt" (as text).
  expect(items.map((b) => b.querySelector('.title')?.textContent)).toEqual(['Urlaub', 'Frühstück', 'Zahnarzt']);
  expect(within(items[0]).getByText('Ganztägig')).toBeTruthy();
  expect(within(items[1]).getByText('jetzt')).toBeTruthy();
  expect(within(items[2]).queryByText('jetzt')).toBeNull();
  expect(within(items[2]).getByText('14:00 – 15:00')).toBeTruthy();
  expect(within(items[2]).getByText('Praxis Weber')).toBeTruthy();
  // The calendar by name beside its colour dot.
  expect(within(items[0]).getByText('Arbeit')).toBeTruthy();
  expect(within(items[2]).getByText('Familie')).toBeTruthy();
  // The accessible name is the whole content: "jetzt", location and calendar are not lost.
  expect(within(today).getByRole('button', { name: /jetzt\s*Frühstück\s*Familie/ })).toBe(items[1]);
  expect(within(today).getByRole('button', { name: /14:00 – 15:00\s*Zahnarzt\s*Praxis Weber\s*Familie/ })).toBe(items[2]);
  // Familie takes edits: "+ Termin".
  expect(screen.getByRole('button', { name: 'Termin anlegen' })).toBeTruthy();
});

test('agenda shows private label', async () => {
  calendars = [arbeit];
  events = [ev('p', '', { private: true, calendar_id: 'c2', calendar_name: 'Arbeit', editable: false })];
  render(CalendarAgenda, props({}));
  expect(await screen.findByText('Privater Termin')).toBeTruthy();
  // Only view: no "+ Termin".
  expect(screen.queryByRole('button', { name: 'Termin anlegen' })).toBeNull();
  // The details show the label too, read-only.
  await fireEvent.click(screen.getByRole('button', { name: /Privater Termin/ }));
  const dlg = await screen.findByRole('dialog');
  expect(within(dlg).getByText('Privater Termin')).toBeTruthy();
  expect(within(dlg).queryByRole('textbox')).toBeNull();
});

test('"+ Termin" and the dialog keep to the widget\'s calendars', async () => {
  calendars = [arbeit, familie, zuhause];
  // Only Arbeit (view) chosen: no "+ Termin", though Familie takes edits.
  render(CalendarAgenda, props({ calendar_ids: ['c2'] }));
  await screen.findByText(/Keine Termine/);
  expect(screen.queryByRole('button', { name: 'Termin anlegen' })).toBeNull();
  cleanup();
  const { container } = render(CalendarMonth, props({ calendar_ids: ['c2'] }));
  await screen.findByText('November 2026');
  await waitFor(() => expect(container.querySelector('[data-day="2026-11-24"]')).toBeTruthy());
  expect(screen.queryByRole('button', { name: 'Termin anlegen' })).toBeNull();
  cleanup();
  // Arbeit and Zuhause: the dialog offers Zuhause only, not Familie.
  render(CalendarMonth, props({ calendar_ids: ['c2', 'c4'] }));
  await fireEvent.click(await screen.findByRole('button', { name: 'Termin anlegen' }));
  const select = (await screen.findByLabelText('Kalender')) as HTMLSelectElement;
  expect([...select.options].map((o) => o.textContent)).toEqual(['Zuhause']);
  cleanup();
  render(CalendarAgenda, props({ calendar_ids: ['c2', 'c4'] }));
  await fireEvent.click(await screen.findByRole('button', { name: 'Termin anlegen' }));
  expect([...((await screen.findByLabelText('Kalender')) as HTMLSelectElement).options].map((o) => o.textContent)).toEqual(['Zuhause']);
});

test('month grid spans month borders and multi-day events', async () => {
  events = [ev('trip', 'Skiurlaub', { all_day: true, start: '2026-11-29', end: '2026-12-02' })];
  const { container } = render(CalendarMonth, props({}));
  expect(await screen.findByText('November 2026')).toBeTruthy();
  // 1 Nov 2026 is a Sunday: the grid runs from Monday 26 Oct to Sunday 6 Dec.
  const days = [...container.querySelectorAll<HTMLElement>('[data-day]')].map((c) => c.dataset.day);
  expect(days[0]).toBe('2026-10-26');
  expect(days.at(-1)).toBe('2026-12-06');
  expect(days).toHaveLength(42);
  expect(calls.find((c) => c.path.startsWith('/calendars/events'))?.path).toBe('/calendars/events?from=2026-10-26&to=2026-12-07');
  const cell = (d: string) => container.querySelector<HTMLElement>(`[data-day="${d}"]`)!;
  for (const d of ['2026-11-29', '2026-11-30', '2026-12-01', '2026-12-02']) expect(within(cell(d)).getByText('Skiurlaub')).toBeTruthy();
  expect(within(cell('2026-12-03')).queryByText('Skiurlaub')).toBeNull();
  expect(cell('2026-10-26').classList.contains('other')).toBe(true);
  // Today is marked beyond colour: aria-current and "Heute" in its label.
  const today = within(cell('2026-11-24')).getByRole('button');
  expect(today.getAttribute('aria-current')).toBe('date');
  expect(today.getAttribute('aria-label')).toContain('Heute');
  // Paging: next month, then back to today.
  await fireEvent.click(screen.getByRole('button', { name: 'Nächster Monat' }));
  expect(await screen.findByText('Dezember 2026')).toBeTruthy();
  await waitFor(() => expect(calls.some((c) => c.path === '/calendars/events?from=2026-11-30&to=2027-01-04')).toBe(true));
  await fireEvent.click(screen.getByRole('button', { name: 'Heute' }));
  expect(await screen.findByText('November 2026')).toBeTruthy();
});

test('month shows +N more', async () => {
  events = ['A', 'B', 'C', 'D', 'E'].map((x, i) =>
    ev(x, `Termin ${x}`, { start: at('2026-11-26', `0${i + 1}:00`), end: at('2026-11-26', `0${i + 1}:30`) })
  );
  const { container } = render(CalendarMonth, props({}));
  await screen.findByText('November 2026');
  const cell = container.querySelector<HTMLElement>('[data-day="2026-11-26"]')!;
  await waitFor(() => expect(within(cell).getByText('Termin A')).toBeTruthy());
  expect(cell.querySelectorAll('.line')).toHaveLength(3);
  expect(within(cell).getByText('+2 weitere')).toBeTruthy();
  // A click lists the day's events with their calendar names.
  await fireEvent.click(within(cell).getByRole('button'));
  const dlg = await screen.findByRole('dialog');
  expect(within(dlg).getAllByRole('button', { name: /Termin [A-E]/ })).toHaveLength(5);
  expect(within(dlg).getAllByText('Familie')).toHaveLength(5);
});

test('month: a day of the next month shown in the grid is the one listed', async () => {
  events = [ev('n', 'Nikolausfeier', { start: at('2026-12-03', '17:00'), end: at('2026-12-03', '18:00') })];
  const { container } = render(CalendarMonth, props({}));
  await screen.findByText('November 2026');
  await fireEvent.click(within(container.querySelector<HTMLElement>('[data-day="2026-12-03"]')!).getByRole('button'));
  const dlg = await screen.findByRole('dialog');
  expect(within(dlg).getByRole('heading').textContent).toBe('Termine am Donnerstag, 3. Dezember');
  expect(within(dlg).getByText('Nikolausfeier')).toBeTruthy();
  // Narrow: the chosen day is marked and listed below.
  cleanup();
  const phone = render(CalendarMonth, props({}, { formFactor: 'phone', size: { w: 4, h: 7 } }));
  await screen.findByText('November 2026');
  const cell = phone.container.querySelector<HTMLElement>('[data-day="2026-12-03"]')!;
  await fireEvent.click(within(cell).getByRole('button'));
  await waitFor(() => expect(cell.classList.contains('sel')).toBe(true));
  expect(within(cell).getByRole('button').getAttribute('aria-pressed')).toBe('true');
  expect(screen.getByRole('heading', { level: 4 }).textContent).toContain('Donnerstag, 3. Dezember');
  expect(screen.getByText('Nikolausfeier')).toBeTruthy();
});

test('month on phones: dots in the grid, the chosen day listed below', async () => {
  events = [ev('z', 'Zahnarzt')];
  const { container } = render(CalendarMonth, props({}, { formFactor: 'phone', size: { w: 4, h: 7 } }));
  await screen.findByText('November 2026');
  const cell = container.querySelector<HTMLElement>('[data-day="2026-11-24"]')!;
  await waitFor(() => expect(cell.querySelectorAll('.dot')).toHaveLength(1));
  expect(cell.querySelector('.line')).toBeNull();
  // Today is chosen at first: its list below the grid.
  expect(screen.getByRole('button', { name: /Zahnarzt/ })).toBeTruthy();
  await fireEvent.click(within(container.querySelector<HTMLElement>('[data-day="2026-11-25"]')!).getByRole('button'));
  expect(await screen.findByText('Keine Termine.')).toBeTruthy();
  expect(screen.queryByRole('dialog')).toBeNull();
});

test('dialog validates end after start', async () => {
  const onsaved = vi.fn();
  render(EventDialog, { event: null, calendars: [familie], day: '2026-11-26', onclose: () => {}, onsaved });
  await fireEvent.input(screen.getByLabelText('Titel'), { target: { value: 'Zahnarzt' } });
  await fireEvent.input(screen.getByLabelText('Beginn'), { target: { value: '2026-11-26T15:00' } });
  await fireEvent.input(screen.getByLabelText('Ende'), { target: { value: '2026-11-26T15:00' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  expect((await screen.findByRole('alert')).textContent).toContain('Das Ende muss nach dem Beginn liegen.');
  expect(calls.filter((c) => c.method === 'POST')).toHaveLength(0);
  // All-day: ending on the first day is fine (the end is inclusive).
  await fireEvent.click(screen.getByLabelText('Ganztägig'));
  expect((screen.getByLabelText('Beginn') as HTMLInputElement).value).toBe('2026-11-26');
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(onsaved).toHaveBeenCalled());
  expect(calls.find((c) => c.method === 'POST')).toEqual({
    method: 'POST',
    path: '/calendars/c1/events',
    body: { title: 'Zahnarzt', location: '', description: '', all_day: true, start: '2026-11-26', end: '2026-11-26' }
  });
});

test('dialog sends only the edited fields, as local times, and shows conflict and ambiguity', async () => {
  const onsaved = vi.fn();
  const e = ev('x', 'Zahnarzt', { location: 'Praxis', description: '<b>Bitte</b> Karte mitbringen' });
  render(EventDialog, { event: e, calendars: [familie], onclose: () => {}, onsaved });
  expect((screen.getByLabelText('Beginn') as HTMLInputElement).value).toBe('2026-11-24T14:00');
  // The calendar is not chosen when editing (no moving between calendars).
  expect(screen.queryByLabelText('Kalender')).toBeNull();
  await fireEvent.input(screen.getByLabelText('Titel'), { target: { value: 'Zahnarzt Kontrolle' } });
  api.request.mockImplementationOnce(async () => {
    throw new ApiError('calendar_conflict', 409);
  });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  expect((await screen.findByRole('alert')).textContent).toContain('inzwischen in der Kalender-App geändert');
  api.request.mockImplementationOnce(async () => {
    throw new ApiError('calendar_ambiguous', 409);
  });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('Mehrere Termine tragen dieselbe Kennung'));
  // The retry still sends only the title: newer server values of the other fields stay.
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(onsaved).toHaveBeenCalled());
  expect(calls.at(-1)).toEqual({ method: 'PATCH', path: '/calendars/c1/events/x', body: { title: 'Zahnarzt Kontrolle' } });

  // A new end goes alone, as local time; switching to all-day sends all_day with start and end.
  cleanup();
  render(EventDialog, { event: e, calendars: [familie], onclose: () => {}, onsaved });
  await fireEvent.input(screen.getByLabelText('Ende'), { target: { value: '2026-11-24T16:00' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.at(-1)?.body).toEqual({ end: '2026-11-24T16:00:00' }));
  cleanup();
  render(EventDialog, { event: e, calendars: [familie], onclose: () => {}, onsaved });
  await fireEvent.click(screen.getByLabelText('Ganztägig'));
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.at(-1)?.body).toEqual({ all_day: true, start: '2026-11-24', end: '2026-11-24' }));
});

test('dialog names the calendar server failure by its class', async () => {
  const e = ev('x', 'Zahnarzt');
  render(EventDialog, { event: e, calendars: [familie], onclose: () => {}, onsaved: () => {} });
  await fireEvent.input(screen.getByLabelText('Titel'), { target: { value: 'Zahnarzt neu' } });
  for (const [cls, text] of [
    ['auth', 'Die Anmeldung beim Kalenderserver ist fehlgeschlagen'],
    ['secret_missing', 'Die Anmeldung beim Kalenderserver ist fehlgeschlagen'],
    ['timeout', 'gerade nicht erreichbar'],
    ['unreachable', 'gerade nicht erreichbar'],
    ['bad_response', 'hat einen Fehler gemeldet'],
    ['', 'hat einen Fehler gemeldet']
  ]) {
    api.request.mockImplementationOnce(async () => {
      throw new ApiError('calendar_remote', 502, 'the calendar server failed', cls);
    });
    await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
    await waitFor(() => expect(screen.getByRole('alert').textContent).toContain(text));
  }
});

test('dialog offers only writable calendars', async () => {
  render(EventDialog, { event: null, calendars: [zuhause, arbeit, abo, familie], onclose: () => {}, onsaved: () => {} });
  const select = screen.getByLabelText('Kalender') as HTMLSelectElement;
  // Writable with edit, by name: not Arbeit (view) nor Feiertage (subscription).
  expect([...select.options].map((o) => o.textContent)).toEqual(['Familie', 'Zuhause']);
  expect(select.value).toBe('c1');
});

test('dialog read-only for recurring', async () => {
  const e = ev('r/20261124T130000Z', 'Yoga', { recurring: true, editable: false, description: '<script>x</script> Matte' });
  render(EventDialog, { event: e, calendars: [familie], onclose: () => {}, onsaved: () => {} });
  const dlg = screen.getByRole('dialog');
  expect(within(dlg).getByText('Termin')).toBeTruthy();
  expect(within(dlg).queryByRole('textbox')).toBeNull();
  expect(within(dlg).queryByRole('button', { name: 'Speichern' })).toBeNull();
  expect(within(dlg).queryByRole('button', { name: 'Löschen' })).toBeNull();
  expect(within(dlg).getByText('In der Kalender-App bearbeiten')).toBeTruthy();
  // The note as text, never HTML.
  expect(within(dlg).getByText('<script>x</script> Matte')).toBeTruthy();
  expect(dlg.querySelector('script')).toBeNull();
  // A viewer without edit is not sent to the calendar app.
  cleanup();
  render(EventDialog, { event: { ...e, calendar_id: 'c2' }, calendars: [arbeit], onclose: () => {}, onsaved: () => {} });
  expect(screen.queryByText('In der Kalender-App bearbeiten')).toBeNull();
});

test('chip shows next event or Heute frei', async () => {
  events = [
    ev('past', 'Frühstück', { start: at('2026-11-24', '08:00'), end: at('2026-11-24', '09:00') }),
    ev('z', 'Zahnarzt', { start: at('2026-11-24', '14:00'), end: at('2026-11-24', '15:00') }),
    ev('p', '', { private: true, start: at('2026-11-24', '16:00'), end: at('2026-11-24', '17:00') })
  ];
  render(InfoCalendar, props({ calendar_ids: ['c1'] }));
  expect(await screen.findByText('Zahnarzt')).toBeTruthy();
  expect(screen.getByText('14:00')).toBeTruthy();
  expect(calls.find((c) => c.path.startsWith('/calendars/events'))?.path).toBe('/calendars/events?from=2026-11-24&to=2026-11-25&calendars=c1');
  // A private one shows as "Privater Termin".
  cleanup();
  events = [events[0], events[2]];
  render(InfoCalendar, props({}));
  expect(await screen.findByText('Privater Termin')).toBeTruthy();
  expect(screen.getByText('16:00')).toBeTruthy();
  // Nothing left today.
  cleanup();
  events = [events[0]];
  render(InfoCalendar, props({}));
  expect(await screen.findByText('Heute frei')).toBeTruthy();
});

const mixed = () => [
  ev('f', 'Zahnarzt', { start: at('2026-11-24', '14:00'), end: at('2026-11-24', '15:00') }),
  ev('a', 'Teamrunde', { calendar_id: 'c2', calendar_name: 'Arbeit', color: '#e53935', start: at('2026-11-24', '16:00'), end: at('2026-11-24', '17:00') })
];

test('agenda and month follow the selection only with follow_selection', async () => {
  events = mixed();
  hiddenCalendars.set(['c2']);
  render(CalendarAgenda, props({ days: 14, follow_selection: true }));
  expect(await screen.findByText('Zahnarzt')).toBeTruthy();
  expect(screen.queryByText('Teamrunde')).toBeNull();
  cleanup();
  const { container } = render(CalendarMonth, props({ follow_selection: true }));
  await screen.findByText(/November 2026/);
  const lines = () => [...container.querySelectorAll('[data-day="2026-11-24"] .line')].map((l) => l.textContent?.replace(/\s+/g, ' ').trim());
  await waitFor(() => expect(lines()).toEqual(['14:00 Zahnarzt']));
  // Choosing the other calendar switches the lines live.
  hiddenCalendars.set(['c1']);
  await waitFor(() => expect(lines()).toEqual(['16:00 Teamrunde']));
  cleanup();
  // A widget without the flag (custom widget on another dashboard) ignores the selection.
  render(CalendarAgenda, props({ days: 14 }));
  expect(await screen.findByText('Teamrunde')).toBeTruthy();
  expect(screen.getByText('Zahnarzt')).toBeTruthy();
});

test('selection popover: count label, groups by account, sorted, toggle, "Alle", Escape', async () => {
  const gm = { ...zuhause, name: 'Geburtstage', source_id: 's2', source_name: 'someone@gmail.com' };
  const priv = { ...familie, name: 'Privat', source_id: 's1', source_name: 'iCloud' };
  const job = { ...arbeit, name: 'Arbeit', source_id: 's1', source_name: 'iCloud' };
  const loose = { ...abo, name: 'Ohne Konto' };
  calendars = [loose, gm, priv, job];
  render(InfoCalendarSelect, props({}));
  const btn = await screen.findByRole('button', { name: /Kalender/ });
  expect(btn.textContent).toContain('Kalender: Alle');
  expect(btn.getAttribute('aria-haspopup')).toBe('true');
  expect(btn.getAttribute('aria-expanded')).toBe('false');
  expect(screen.queryByRole('group', { name: 'Kalender anzeigen' })).toBeNull();
  await fireEvent.click(btn);
  expect(btn.getAttribute('aria-expanded')).toBe('true');
  const pop = screen.getByRole('group', { name: 'Kalender anzeigen' });
  expect(within(pop).getAllByRole('checkbox').map((c) => c.closest('label')?.textContent?.trim())).toEqual([
    'Alle',
    'Arbeit',
    'Privat',
    'Geburtstage',
    'Ohne Konto'
  ]);
  expect([...pop.querySelectorAll('.heading')].map((h) => h.textContent)).toEqual(['iCloud', 'someone@gmail.com']);
  const on = () => within(pop).getAllByRole('checkbox').map((c) => (c as HTMLInputElement).checked);
  expect(on()).toEqual([true, true, true, true, true]);
  // Unchecking from "all" hides just that calendar.
  await fireEvent.click(within(pop).getByRole('checkbox', { name: 'Arbeit' }));
  expect(on()).toEqual([false, false, true, true, true]);
  expect(btn.textContent).toContain('Kalender 3/4');
  expect(JSON.parse(localStorage.getItem(SELECTION_KEY)!).hidden).toEqual(['c2']);
  // Unchecking the last shown ones returns to all.
  for (const n of ['Privat', 'Geburtstage', 'Ohne Konto']) await fireEvent.click(within(pop).getByRole('checkbox', { name: n }));
  expect(on()).toEqual([true, true, true, true, true]);
  expect(localStorage.getItem(SELECTION_KEY)).toBeNull();
  await fireEvent.click(within(pop).getByRole('checkbox', { name: 'Arbeit' }));
  expect(btn.textContent).toContain('Kalender 3/4');
  await fireEvent.click(within(pop).getByRole('checkbox', { name: 'Alle' }));
  expect(on()).toEqual([true, true, true, true, true]);
  expect(localStorage.getItem(SELECTION_KEY)).toBeNull();
  await fireEvent.keyDown(window, { key: 'Escape' });
  expect(screen.queryByRole('group', { name: 'Kalender anzeigen' })).toBeNull();
  expect(btn.getAttribute('aria-expanded')).toBe('false');
  expect(document.activeElement).toBe(btn);
});

test('selection popover closes on a click outside', async () => {
  calendars = [familie, arbeit];
  render(InfoCalendarSelect, props({}));
  await fireEvent.click(await screen.findByRole('button', { name: /Kalender/ }));
  expect(screen.getByRole('group', { name: 'Kalender anzeigen' })).toBeTruthy();
  await fireEvent.pointerDown(document.body);
  expect(screen.queryByRole('group', { name: 'Kalender anzeigen' })).toBeNull();
});

test('selection popover drops vanished calendars from the stored choice and show nothing for one calendar', async () => {
  calendars = [familie, arbeit];
  localStorage.setItem(SELECTION_KEY, JSON.stringify({ hidden: ['c2', 'gone'] }));
  hiddenCalendars.reload();
  render(InfoCalendarSelect, props({}));
  await screen.findByRole('button', { name: /Kalender/ });
  await waitFor(() => expect(JSON.parse(localStorage.getItem(SELECTION_KEY)!).hidden).toEqual(['c2']));
  await fireEvent.click(screen.getByRole('button', { name: /Kalender/ }));
  expect((screen.getByRole('checkbox', { name: 'Arbeit' }) as HTMLInputElement).checked).toBe(false);
  cleanup();
  calendars = [familie];
  render(InfoCalendarSelect, props({}));
  await waitFor(() => expect(api.request).toHaveBeenCalled());
  expect(screen.queryByRole('group')).toBeNull();
});
