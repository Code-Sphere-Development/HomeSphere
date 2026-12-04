// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { ApiError } from '$lib/api';
import { locale, t } from '$lib/i18n';
import { addDays, WEEKDAYS, weekdayOffset } from '$lib/recur';
import { mondayOf, type Task, type TaskList as List, type WeekView } from '$lib/tasks';
import ChoreWeek from './builtin/ChoreWeek.svelte';
import TaskList from './builtin/TaskList.svelte';
import { session } from '$lib/stores/session';
import type { WidgetHost, WidgetProps } from './contract';

const api = vi.hoisted(() => ({ request: vi.fn() }));
vi.mock('$lib/api', async (orig) => ({ ...(await orig<typeof import('$lib/api')>()), request: api.request }));
const ws = vi.hoisted(() => ({ tasks: new Set<(ids: string[]) => void>() }));
vi.mock('$lib/ws', () => ({
  onTasksChanged: (cb: (ids: string[]) => void) => {
    ws.tasks.add(cb);
    return () => ws.tasks.delete(cb);
  },
  onAccessChanged: () => () => {},
  onReconnected: () => () => {}
}));

const host = { t: (k: string, p?: Record<string, string | number>) => t(k, p), locale: 'de' } as unknown as WidgetHost;
const props = (config: Record<string, unknown>, p: Partial<WidgetProps> = {}): WidgetProps => ({
  config,
  bound: [],
  size: { w: 6, h: 4 },
  formFactor: 'desktop',
  readOnly: false,
  host,
  ...p
});

// The platform's date, deliberately not the browser's: widgets must use the one the core answers.
const today = '2030-06-12'; // a Wednesday
const day = { today, next_day_at: '2099-01-01T00:00:00Z' };
const persons = [
  { id: 'p1', name: 'Anna Lisa' },
  { id: 'p2', name: 'Ben' }
];

function list(level: List['level'], over: Partial<List> = {}): List {
  return {
    id: 'l1',
    name: 'Küche',
    icon: 'mdi:format-list-checks',
    area_id: '',
    person_id: '',
    notify_due: true,
    notify_overdue_time: '18:00',
    level,
    open_count: 2,
    overdue_count: 1,
    source: 'local',
    plugin_id: '',
    has_due_dates: true,
    source_unavailable: false,
    source_error: '',
    ...over
  };
}

function task(id: string, title: string, over: Partial<Task> = {}): Task {
  return {
    id,
    list_id: 'l1',
    title,
    notes: '',
    due_date: '',
    due_time: '',
    assignee_id: '',
    assignee_name: '',
    needs_assignment: false,
    assign_name: '',
    assign_email: '',
    recurrence: null,
    rotation: [],
    done_at: null,
    done_by: '',
    overdue: false,
    recurring: false,
    external: false,
    last_done_at: null,
    last_done_by: '',
    updated_at: '2030-06-12T08:00:00.000000000Z',
    ...over
  };
}

type Call = { method: string; path: string; body: unknown };
let calls: Call[];
let routes: Record<string, (body: unknown) => unknown>;

beforeEach(() => {
  cleanup();
  locale.set('de');
  calls = [];
  routes = { 'GET /tasks/users': () => ({ users: persons }) };
  api.request.mockReset();
  api.request.mockImplementation(async (method: string, path: string, body?: unknown) => {
    calls.push({ method, path, body });
    const r = routes[`${method} ${path}`];
    if (!r) throw new ApiError('not_found', 404);
    const out = r(body);
    // List and week views carry the platform's day.
    if (method === 'GET' && /^\/tasks\/(lists\/|week|all)/.test(path) && out && typeof out === 'object' && !('today' in out)) return { ...out, ...day };
    return out;
  });
});
afterEach(() => vi.useRealTimers());

/** Waits until the hint bar (the widget's live region) says text. */
const barSays = (text: string) => waitFor(() => expect(screen.getByRole('status').textContent).toContain(text));

const posted = (path: string) => calls.filter((c) => c.method !== 'GET' && c.path === path);

test('task list: due dates as text, tick off, then "Rückgängig" for 10 seconds', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  const overdue = task('t1', 'Spülen', { due_date: addDays(today, -2), overdue: true, recurring: true, assignee_id: 'p2', assignee_name: 'Ben', recurrence: { freq: 'daily', interval: 1, mode: 'fixed' } });
  const tasks = [overdue, task('t2', 'Müll', { due_date: today })];
  routes['GET /tasks/lists/l1'] = () => ({ list: list('complete'), tasks });
  routes['POST /tasks/t1/complete'] = () => overdue;
  routes['POST /tasks/t1/undo'] = () => overdue;
  render(TaskList, props({ list_id: 'l1' }));

  expect(await screen.findByText('Küche')).toBeTruthy();
  expect(screen.getByText('2 offen, davon 1 überfällig')).toBeTruthy();
  expect(screen.getByText('überfällig seit 2 Tagen')).toBeTruthy();
  expect(screen.getByText('heute')).toBeTruthy();
  expect(await screen.findByText('Ben')).toBeTruthy(); // assignee by name
  expect(screen.getByRole('img', { name: 'wiederkehrend' })).toBeTruthy();
  // complete, not edit: no new task field, titles are not buttons.
  expect(screen.queryByPlaceholderText('Neue Aufgabe')).toBeNull();
  expect(screen.queryByRole('button', { name: '„Spülen“ bearbeiten' })).toBeNull();
  // The live region is there, empty, before anything is said.
  expect(screen.getByRole('status').getAttribute('aria-live')).toBe('polite');
  expect(screen.getByRole('status').textContent?.trim()).toBe('');

  await fireEvent.click(screen.getByRole('button', { name: '„Spülen“ abhaken' }));
  await waitFor(() => expect(posted('/tasks/t1/complete')).toHaveLength(1));
  expect(posted('/tasks/t1/complete')[0].body).toEqual({ expected_due: overdue.due_date });
  await barSays('„Spülen“ erledigt.');
  const bar = screen.getByRole('status');
  // The live region was there before its text; "Rückgängig" takes the focus.
  await waitFor(() => expect(document.activeElement).toBe(within(bar).getByRole('button', { name: 'Rückgängig' })));
  await fireEvent.click(within(bar).getByRole('button', { name: 'Rückgängig' }));
  await waitFor(() => expect(posted('/tasks/t1/undo')).toHaveLength(1));

  // A new tick shows the bar again; it is gone after 10 seconds.
  const tick = screen.getByRole('button', { name: '„Spülen“ abhaken' }) as HTMLButtonElement;
  await waitFor(() => expect(tick.disabled).toBe(false));
  await fireEvent.click(tick);
  await barSays('erledigt');
  vi.advanceTimersByTime(10001);
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Rückgängig' })).toBeNull());
});

test('task list: a tick that lost the race says so', async () => {
  routes['GET /tasks/lists/l1'] = () => ({ list: list('complete'), tasks: [task('t1', 'Spülen', { due_date: today })] });
  routes['POST /tasks/t1/complete'] = () => {
    throw new ApiError('already_done', 409);
  };
  render(TaskList, props({ list_id: 'l1' }));
  await fireEvent.click(await screen.findByRole('button', { name: '„Spülen“ abhaken' }));
  await barSays('inzwischen schon erledigt');
  expect(screen.queryByRole('button', { name: 'Rückgängig' })).toBeNull();
  // The list is loaded again (it moved on meanwhile).
  await waitFor(() => expect(calls.filter((c) => c.method === 'GET' && c.path === '/tasks/lists/l1')).toHaveLength(2));
});

test('task list: without access only "Keine Berechtigung", no list name', async () => {
  render(TaskList, props({ list_id: 'secret' }));
  expect(await screen.findByText('Keine Berechtigung')).toBeTruthy();
  expect(screen.queryByText('Küche')).toBeNull();
  expect(screen.queryByRole('button')).toBeNull();
});

test('task list: view only shows tasks without tick; reloads on tasks_changed of its list', async () => {
  let tasks = [task('t1', 'Spülen')];
  routes['GET /tasks/lists/l1'] = () => ({ list: list('view'), tasks });
  render(TaskList, props({ list_id: 'l1' }));
  expect(await screen.findByText('Spülen')).toBeTruthy();
  expect(screen.queryByRole('button', { name: /abhaken/ })).toBeNull();
  tasks = [task('t1', 'Spülen'), task('t3', 'Fenster')];
  ws.tasks.forEach((cb) => cb(['other']));
  ws.tasks.forEach((cb) => cb(['l1']));
  expect(await screen.findByText('Fenster')).toBeTruthy();
  expect(calls.filter((c) => c.path === '/tasks/lists/l1')).toHaveLength(2);
});

test('task list: "Erledigte anzeigen" loads the done ones; reopen', async () => {
  routes['GET /tasks/lists/l1'] = () => ({ list: list('complete'), tasks: [task('t1', 'Spülen')] });
  routes['GET /tasks/lists/l1?include=done'] = () => ({
    list: list('complete'),
    tasks: [task('t1', 'Spülen'), task('t9', 'Einkaufen', { done_at: '2026-11-22T10:00:00Z' })]
  });
  routes['POST /tasks/t9/reopen'] = () => task('t9', 'Einkaufen');
  render(TaskList, props({ list_id: 'l1' }));
  await fireEvent.click(await screen.findByRole('button', { name: 'Erledigte anzeigen' }));
  await waitFor(() => expect(calls.map((c) => c.path)).toContain('/tasks/lists/l1?include=done'));
  expect(await screen.findByText('Einkaufen')).toBeTruthy();
  expect(screen.getByText('Erledigt')).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: '„Einkaufen“ wieder öffnen' }));
  await waitFor(() => expect(posted('/tasks/t9/reopen')).toHaveLength(1));
});

test('task list: edit adds tasks and saves rule and rotation from the modal', async () => {
  const due = addDays(today, 3);
  const t1 = task('t1', 'Bad putzen', { due_date: due });
  routes['GET /tasks/lists/l1'] = () => ({ list: list('edit'), tasks: [t1] });
  routes['POST /tasks/lists/l1/tasks'] = (b) => ({ ...task('n', ''), ...(b as object) });
  routes['PATCH /tasks/t1'] = (b) => ({ ...t1, ...(b as object) });
  render(TaskList, props({ list_id: 'l1' }));

  const field = await screen.findByPlaceholderText('Neue Aufgabe');
  await fireEvent.input(field, { target: { value: 'Blumen gießen' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Hinzufügen' }));
  await waitFor(() => expect(posted('/tasks/lists/l1/tasks')).toHaveLength(1));
  expect(posted('/tasks/lists/l1/tasks')[0].body).toMatchObject({ title: 'Blumen gießen', recurrence: null, rotation: [] });

  await fireEvent.click(screen.getByRole('button', { name: '„Bad putzen“ bearbeiten' }));
  const dialog = await screen.findByRole('dialog');
  const d = within(dialog);
  await fireEvent.click(d.getByRole('checkbox', { name: 'Wiederholen' }));
  // Weekly on the weekday of the due date; the preview names it and the next dates.
  const wd = WEEKDAYS[weekdayOffset(due)];
  expect(d.getByText(`Jede Woche ${t(`tasks.weekday_short.${wd}`)}`)).toBeTruthy();
  expect(d.getAllByRole('listitem').length).toBeGreaterThanOrEqual(3);
  // Rotation: Ben, then Anna; Anna moved up.
  const add = d.getByRole('combobox', { name: 'Person wählen' }) as HTMLSelectElement;
  await fireEvent.change(add, { target: { value: 'p2' } });
  await fireEvent.click(d.getByRole('button', { name: 'Person hinzufügen' }));
  await fireEvent.change(d.getByRole('combobox', { name: 'Person wählen' }), { target: { value: 'p1' } });
  await fireEvent.click(d.getByRole('button', { name: 'Person hinzufügen' }));
  await fireEvent.click(d.getByRole('button', { name: 'Anna Lisa nach oben' }));
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));

  await waitFor(() => expect(posted('/tasks/t1')).toHaveLength(1));
  // Only the changed fields, with the version the edit is based on.
  expect(posted('/tasks/t1')[0].body).toEqual({
    recurrence: { freq: 'weekly', interval: 1, weekdays: [wd], mode: 'fixed' },
    rotation: ['p1', 'p2'],
    expected_updated_at: t1.updated_at
  });
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
});

test('task dialog: a task ticked meanwhile is not rolled back; the dialog reloads it', async () => {
  const rule = { freq: 'daily' as const, interval: 1, mode: 'fixed' as const };
  const opened = task('t1', 'Bad', { due_date: today, recurring: true, recurrence: rule, rotation: ['p1', 'p2'], assignee_id: 'p1' });
  const ticked = { ...opened, due_date: addDays(today, 1), assignee_id: 'p2', updated_at: '2030-06-12T09:00:00.000000000Z' };
  let current = opened;
  routes['GET /tasks/lists/l1'] = () => ({ list: list('edit'), tasks: [current] });
  routes['GET /tasks/lists/l1?include=done'] = () => ({ list: list('edit'), tasks: [current] });
  routes['PATCH /tasks/t1'] = (b) => {
    const body = b as { expected_updated_at: string };
    if (body.expected_updated_at !== current.updated_at) throw new ApiError('conflict', 409);
    return { ...current, ...(b as object) };
  };
  render(TaskList, props({ list_id: 'l1' }));
  await fireEvent.click(await screen.findByRole('button', { name: '„Bad“ bearbeiten' }));
  const d = within(await screen.findByRole('dialog'));
  current = ticked; // someone ticks it while the dialog is open
  await fireEvent.input(d.getByLabelText('Titel'), { target: { value: 'Bad putzen' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  // Not the due date or person of the opened version: only the title.
  await waitFor(() => expect(posted('/tasks/t1')).toHaveLength(1));
  expect(posted('/tasks/t1')[0].body).toEqual({ title: 'Bad putzen', expected_updated_at: opened.updated_at });
  expect((await d.findByRole('status')).textContent).toContain('inzwischen geändert');
  // The current version is the base now; the own change is kept.
  expect((d.getByLabelText('Fällig am') as HTMLInputElement).value).toBe(ticked.due_date);
  expect((d.getByLabelText('Titel') as HTMLInputElement).value).toBe('Bad putzen');
  const save = screen.getByRole('button', { name: 'Speichern' }) as HTMLButtonElement;
  await waitFor(() => expect(save.disabled).toBe(false));
  await fireEvent.click(save);
  await waitFor(() => expect(posted('/tasks/t1')).toHaveLength(2));
  expect(posted('/tasks/t1')[1].body).toEqual({ title: 'Bad putzen', expected_updated_at: ticked.updated_at });
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
});

test('task dialog: a recurring task needs a due date and a complete rule', async () => {
  routes['GET /tasks/lists/l1'] = () => ({ list: list('edit'), tasks: [task('t1', 'Lüften')] });
  render(TaskList, props({ list_id: 'l1' }));
  await fireEvent.click(await screen.findByRole('button', { name: '„Lüften“ bearbeiten' }));
  const d = within(await screen.findByRole('dialog'));
  await fireEvent.click(d.getByRole('checkbox', { name: 'Wiederholen' }));
  // Without a due date no weekday is preset: the rule is incomplete.
  expect(d.getByText('Mindestens einen Wochentag wählen.')).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  expect(d.getByText('Die Wiederholung ist unvollständig.')).toBeTruthy();
  await fireEvent.click(d.getByRole('checkbox', { name: 'Mo' }));
  expect(d.getByText('Für Wiederholung und Vorschau eine Fälligkeit angeben.')).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: 'Speichern' }));
  expect(d.getByText('Eine wiederkehrende Aufgabe braucht eine Fälligkeit.')).toBeTruthy();
  expect(posted('/tasks/t1')).toHaveLength(0);
});

test('task dialog: a due date set later fills the rule; removed persons are marked', async () => {
  routes['GET /tasks/lists/l1'] = () => ({ list: list('edit'), tasks: [task('t1', 'Lüften', { rotation: ['p2', 'gone'] })] });
  render(TaskList, props({ list_id: 'l1' }));
  await fireEvent.click(await screen.findByRole('button', { name: '„Lüften“ bearbeiten' }));
  const d = within(await screen.findByRole('dialog'));
  expect(await d.findByText('2. (entfernt)')).toBeTruthy(); // a deleted person, never its id
  expect(d.queryByText(/gone/)).toBeNull();
  await fireEvent.click(d.getByRole('checkbox', { name: 'Wiederholen' }));
  await fireEvent.input(d.getByLabelText('Fällig am'), { target: { value: '2030-06-13' } }); // a Thursday
  expect(d.getByText('Jede Woche Do')).toBeTruthy();
  expect((d.getByRole('checkbox', { name: 'Do' }) as HTMLInputElement).checked).toBe(true);
  // Monthly takes the day of the date.
  await fireEvent.change(d.getByLabelText('Abstand'), { target: { value: 'monthly' } });
  expect(d.getByText('Jeden Monat am 13.')).toBeTruthy();
});

test('rule editor: the weekday follows a changed due date until one is chosen', async () => {
  routes['GET /tasks/lists/l1'] = () => ({ list: list('edit'), tasks: [task('t1', 'Lüften')] });
  render(TaskList, props({ list_id: 'l1' }));
  await fireEvent.click(await screen.findByRole('button', { name: '„Lüften“ bearbeiten' }));
  const d = within(await screen.findByRole('dialog'));
  await fireEvent.click(d.getByRole('checkbox', { name: 'Wiederholen' }));
  await fireEvent.input(d.getByLabelText('Fällig am'), { target: { value: '2030-06-13' } }); // Thursday
  await fireEvent.input(d.getByLabelText('Fällig am'), { target: { value: '2030-06-14' } }); // Friday
  expect(d.getByText('Jede Woche Fr')).toBeTruthy();
  expect((d.getByRole('checkbox', { name: 'Do' }) as HTMLInputElement).checked).toBe(false);
  // Chosen by hand: a later date no longer changes the weekdays.
  await fireEvent.click(d.getByRole('checkbox', { name: 'Mo' }));
  await fireEvent.input(d.getByLabelText('Fällig am'), { target: { value: '2030-06-18' } }); // Tuesday
  expect(d.getByText('Jede Woche Mo und Fr')).toBeTruthy();
});

// Putzplan.

const monday = mondayOf(today);
const other = today === monday ? addDays(today, 1) : monday;

function weekOf(start: string): WeekView {
  return {
    ...day,
    days: Array.from({ length: 7 }, (_, i) => addDays(start, i)),
    rows:
      start === monday
        ? [
            {
              task_id: 'r1',
              title: 'Bad putzen',
              list_id: 'l1',
              overdue: false,
              overdue_since: '',
              cells: [
                { date: other, person_id: 'p1', person_name: 'Anna Lisa', done: other < today, done_by: other < today ? 'u1' : '' },
                { date: today, person_id: 'p2', person_name: 'Ben', done: false, done_by: '' }
              ].sort((a, b) => a.date.localeCompare(b.date))
            }
          ]
        : []
  };
}

function choreRoutes() {
  routes['GET /tasks/lists'] = () => ({ lists: [list('complete')] });
  routes['GET /tasks/week?lists=l1'] = () => weekOf(monday); // this week on the platform
  routes[`GET /tasks/week?lists=l1&start=${monday}`] = () => weekOf(monday);
  routes[`GET /tasks/week?lists=l1&start=${addDays(monday, 7)}`] = () => weekOf(addDays(monday, 7));
  routes['POST /tasks/r1/complete'] = () => task('r1', 'Bad putzen');
}

test('chore plan: who is on duty and done per cell, ticking today, week paging', async () => {
  choreRoutes();
  render(ChoreWeek, props({ list_ids: ['l1'] }));
  const table = await screen.findByRole('table');
  const row = within(table).getByRole('row', { name: /Bad putzen/ });
  expect(within(row).getByText('Ben')).toBeTruthy(); // today
  expect(within(row).getByText('Anna')).toBeTruthy(); // short name
  expect(within(row).getAllByText(other < today ? 'erledigt' : 'offen').length).toBeGreaterThan(0);
  expect(within(table).getAllByText('heute').length).toBe(1); // the column head says so, not only colour

  await fireEvent.click(await screen.findByRole('button', { name: '„Bad putzen“ für heute abhaken' }));
  await waitFor(() => expect(posted('/tasks/r1/complete')).toHaveLength(1));
  expect(posted('/tasks/r1/complete')[0].body).toEqual({ expected_due: today });
  await barSays('„Bad putzen“ erledigt.');

  await fireEvent.click(screen.getByRole('button', { name: 'Nächste Woche' }));
  expect(await screen.findByText('Keine wiederkehrenden Aufgaben in dieser Woche.')).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: 'Diese Woche' }));
  expect(await screen.findByRole('table')).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Diese Woche' })).toBeNull();
});

test('chore plan: an overdue task ticks with its overdue due date', async () => {
  choreRoutes();
  const since = addDays(today, -3);
  routes['GET /tasks/week?lists=l1'] = () => {
    const w = weekOf(monday);
    w.rows[0] = { ...w.rows[0], overdue: true, overdue_since: since };
    return w;
  };
  render(ChoreWeek, props({ list_ids: ['l1'] }));
  expect(await screen.findByText('überfällig seit 3 Tagen')).toBeTruthy();
  await fireEvent.click(await screen.findByRole('button', { name: '„Bad putzen“ für heute abhaken' }));
  await waitFor(() => expect(posted('/tasks/r1/complete')[0]?.body).toEqual({ expected_due: since }));
});

test('chore plan: on phones a list per day', async () => {
  choreRoutes();
  render(ChoreWeek, props({ list_ids: ['l1'] }, { formFactor: 'phone' }));
  await screen.findByText('Ben');
  expect(screen.queryByRole('table')).toBeNull();
  const days = screen.getAllByRole('heading', { level: 4 });
  expect(days).toHaveLength(7);
  expect(days.filter((h) => h.textContent?.includes('heute'))).toHaveLength(1);
  expect(screen.getAllByText('Nichts geplant')).toHaveLength(5);
  expect(screen.getByText('Anna Lisa')).toBeTruthy(); // full names on the list
});

test('chore plan: on phones an overdue task with a cell today says it is overdue', async () => {
  choreRoutes();
  const since = addDays(today, -3);
  routes['GET /tasks/week?lists=l1'] = () => {
    const w = weekOf(monday);
    w.rows[0] = { ...w.rows[0], overdue: true, overdue_since: since };
    return w;
  };
  render(ChoreWeek, props({ list_ids: ['l1'] }, { formFactor: 'phone' }));
  await screen.findByText('Ben');
  const todayItem = screen.getAllByRole('heading', { level: 4 }).find((h) => h.textContent?.includes('heute'))?.parentElement as HTMLElement;
  expect(within(todayItem).getByText('überfällig seit 3 Tagen')).toBeTruthy();
});

test('chore plan: no tick below complete', async () => {
  choreRoutes();
  routes['GET /tasks/lists'] = () => ({ lists: [list('view')] });
  render(ChoreWeek, props({ list_ids: ['l1'] }));
  await screen.findByRole('table');
  await screen.findByText('Ben');
  // Once the viewer's levels are loaded (the shared list source may still hold an earlier answer).
  await waitFor(() => expect(calls.some((c) => c.path === '/tasks/lists')).toBe(true));
  await waitFor(() => expect(screen.queryByRole('button', { name: /abhaken/ })).toBeNull());
});

test('chore plan: an overdue task without a cell today ticks at its row (grid and day list)', async () => {
  for (const formFactor of ['desktop', 'phone'] as const) {
    cleanup();
    calls = [];
    choreRoutes();
    const since = addDays(today, -3);
    routes['GET /tasks/week?lists=l1'] = () => {
      const w = weekOf(monday);
      w.rows[0] = { ...w.rows[0], overdue: true, overdue_since: since, cells: w.rows[0].cells.filter((c) => c.date !== today) };
      return w;
    };
    render(ChoreWeek, props({ list_ids: ['l1'] }, { formFactor }));
    expect(await screen.findByText('überfällig seit 3 Tagen')).toBeTruthy();
    await fireEvent.click(await screen.findByRole('button', { name: '„Bad putzen“ abhaken' }));
    await waitFor(() => expect(posted('/tasks/r1/complete')[0]?.body).toEqual({ expected_due: since }));
  }
});

test('plugin list: edit dialog has no rule and no rotation, hints at the source, hides due date on a checklist', async () => {
  const t1 = task('t1', 'Müll', { due_date: addDays(today, 1), external: true, recurring: true });
  routes['GET /tasks/lists/l1'] = () => ({ list: list('edit', { source: 'plugin', plugin_id: 'tasks' }), tasks: [t1] });
  routes['PATCH /tasks/t1'] = (b) => ({ ...t1, ...(b as object) });
  render(TaskList, props({ list_id: 'l1' }));
  await fireEvent.click(await screen.findByRole('button', { name: '„Müll“ bearbeiten' }));
  const dialog = await screen.findByRole('dialog');
  expect(within(dialog).getByText(/wiederholt sich in der Quelle/)).toBeTruthy();
  expect(within(dialog).queryByText('Wiederholung')).toBeNull();
  expect(within(dialog).queryByText('Reihenfolge der Zuständigen')).toBeNull();
  expect(within(dialog).queryByRole('group')).toBeNull(); // no rotation fieldset
  expect(within(dialog).getByLabelText('Fällig am')).toBeTruthy();
  await fireEvent.input(within(dialog).getByLabelText('Titel'), { target: { value: 'Müll raus' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(posted('/tasks/t1')).toHaveLength(1));
  expect(posted('/tasks/t1')[0].body).toEqual({ title: 'Müll raus', expected_updated_at: t1.updated_at }); // the rule is not sent
});

test('plugin checklist: no due date field', async () => {
  routes['GET /tasks/lists/l1'] = () => ({ list: list('edit', { source: 'plugin', plugin_id: 'tasks', has_due_dates: false }), tasks: [task('c1', 'Milch', { external: true })] });
  render(TaskList, props({ list_id: 'l1' }));
  await fireEvent.click(await screen.findByRole('button', { name: '„Milch“ bearbeiten' }));
  const dialog = await screen.findByRole('dialog');
  expect(within(dialog).queryByLabelText('Fällig am')).toBeNull();
  expect(within(dialog).getByText(/kommt aus einem Plugin/)).toBeTruthy();
});

test('plugin list whose source is unreachable: read-only with a notice', async () => {
  routes['GET /tasks/lists/l1'] = () => ({
    list: list('edit', { source: 'plugin', plugin_id: 'tasks', source_unavailable: true }),
    tasks: [task('t1', 'Müll', { external: true, due_date: today })]
  });
  render(TaskList, props({ list_id: 'l1' }));
  expect(await screen.findByText('Müll')).toBeTruthy();
  expect(screen.getByText(/Quelle nicht erreichbar/)).toBeTruthy();
  expect(screen.queryByPlaceholderText('Neue Aufgabe')).toBeNull();
  expect(screen.queryByRole('button', { name: /abhaken/ })).toBeNull();
  expect(screen.queryByRole('button', { name: /bearbeiten/ })).toBeNull();
});

test('plugin list: a source that refuses or is unreachable is told apart', async () => {
  routes['GET /tasks/lists/l1'] = () => ({ list: list('complete', { source: 'plugin', plugin_id: 'tasks' }), tasks: [task('t1', 'Müll', { external: true, due_date: today })] });
  let code = 'source_error';
  routes['POST /tasks/t1/complete'] = () => {
    throw new ApiError(code, 502);
  };
  render(TaskList, props({ list_id: 'l1' }));
  await fireEvent.click(await screen.findByRole('button', { name: '„Müll“ abhaken' }));
  await barSays('Die Quelle hat die Änderung nicht angenommen');
  code = 'source_unavailable';
  const tick = screen.getByRole('button', { name: '„Müll“ abhaken' }) as HTMLButtonElement;
  await waitFor(() => expect(tick.disabled).toBe(false));
  await fireEvent.click(tick);
  await barSays('Die Quelle ist nicht erreichbar');
});

// Combined view "Alle Aufgaben".

const kitchen = list('edit', { id: 'k', name: 'Küche' });
const bath = list('complete', { id: 'b', name: 'Bad' });
const readOnly = list('view', { id: 'r', name: 'Archiv' });
function allAnswer() {
  return {
    lists: [bath, kitchen, readOnly],
    tasks: [
      task('t1', 'Fenster', { list_id: 'b', due_date: addDays(today, -2), overdue: true }),
      task('t2', 'Müll', { list_id: 'k', due_date: today }),
      task('t3', 'Regal', { list_id: 'r' })
    ]
  };
}

test('combined view: tasks of all lists with their list, grouped by list or due date, filter chips', async () => {
  routes['GET /tasks/all'] = allAnswer;
  render(TaskList, props({ all_lists: true }));
  expect(await screen.findByText('Alle Aufgaben')).toBeTruthy();
  expect(screen.getByText('3 offen, davon 1 überfällig')).toBeTruthy();
  // By list: a heading per list in name order.
  expect(screen.getAllByRole('heading', { level: 4 }).map((h) => h.textContent?.replace(/\d+$/, '').trim())).toEqual(['Bad', 'Küche', 'Archiv']);
  // Rights per task: bath may be ticked, the archive may not.
  expect(screen.getByRole('button', { name: '„Fenster“ abhaken' })).toBeTruthy();
  expect(screen.queryByRole('button', { name: '„Regal“ abhaken' })).toBeNull();
  expect(screen.queryByRole('button', { name: '„Fenster“ bearbeiten' })).toBeNull(); // complete only
  expect(screen.getByRole('button', { name: '„Müll“ bearbeiten' })).toBeTruthy();

  // By due date: overdue first, each task names its list.
  await fireEvent.click(screen.getByRole('button', { name: 'Nach Fälligkeit' }));
  expect(screen.getAllByRole('heading', { level: 4 }).map((h) => h.textContent?.replace(/\d+$/, '').trim())).toEqual(['Überfällig', 'Heute', 'Ohne Datum']);
  const row = screen.getByText('Fenster').closest('li') as HTMLElement;
  expect(within(row).getByText('Bad')).toBeTruthy();

  // A chip narrows to one list.
  await fireEvent.click(screen.getByRole('button', { name: 'Küche' }));
  expect(screen.queryByText('Fenster')).toBeNull();
  expect(screen.getByText('Müll')).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Küche' }).getAttribute('aria-pressed')).toBe('true');
});

test('combined view: a new task asks for the list (last used, else default) and completes in place with undo', async () => {
  localStorage.setItem('tasks.lastList', 'gone');
  routes['GET /tasks/all'] = () => ({ ...allAnswer(), lists: [list('edit', { id: 'b', name: 'Bad' }), kitchen, readOnly] });
  routes['POST /tasks/lists/k/tasks'] = (b) => ({ ...task('n', ''), ...(b as object) });
  routes['POST /tasks/t2/complete'] = () => task('t2', 'Müll');
  routes['POST /tasks/t2/undo'] = () => task('t2', 'Müll');
  render(TaskList, props({ all_lists: true, default_list_id: 'k' }));
  const target = (await screen.findByRole('combobox', { name: 'Liste für die neue Aufgabe' })) as HTMLSelectElement;
  // Only lists the viewer may add to; the configured default is preselected.
  expect([...target.options].map((o) => o.textContent)).toEqual(['Bad', 'Küche']);
  expect(target.value).toBe('k');
  await fireEvent.input(screen.getByPlaceholderText('Neue Aufgabe'), { target: { value: 'Blumen' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Hinzufügen' }));
  await waitFor(() => expect(posted('/tasks/lists/k/tasks')).toHaveLength(1));
  expect(localStorage.getItem('tasks.lastList')).toBe('k');

  const tick = screen.getByRole('button', { name: '„Müll“ abhaken' }) as HTMLButtonElement;
  await waitFor(() => expect(tick.disabled).toBe(false));
  await fireEvent.click(tick);
  await waitFor(() => expect(posted('/tasks/t2/complete')).toHaveLength(1));
  await barSays('„Müll“ erledigt.');
  await fireEvent.click(within(screen.getByRole('status')).getByRole('button', { name: 'Rückgängig' }));
  await waitFor(() => expect(posted('/tasks/t2/undo')).toHaveLength(1));
});

test('combined view: list_ids restricts the request; admins get the link to the list management', async () => {
  routes['GET /tasks/all?lists=k%2Cb'] = allAnswer;
  session.set({ loaded: true, state: { authenticated: true, user: { is_admin: true } } as never });
  render(TaskList, props({ list_ids: ['k', 'b'] }));
  expect(await screen.findByText('Alle Aufgaben')).toBeTruthy();
  expect(calls.map((c) => c.path)).toContain('/tasks/all?lists=k%2Cb');
  expect(screen.getByRole('link', { name: 'Listen verwalten' }).getAttribute('href')).toBe('/admin/tasks');
  session.set({ loaded: true, state: { authenticated: true, user: { is_admin: false } } as never });
  await waitFor(() => expect(screen.queryByRole('link', { name: 'Listen verwalten' })).toBeNull());
});

test('combined view: without access only "Keine Berechtigung"; without lists a hint', async () => {
  render(TaskList, props({ all_lists: true }));
  expect(await screen.findByText('Keine Berechtigung')).toBeTruthy();
  cleanup();
  routes['GET /tasks/all'] = () => ({ lists: [], tasks: [] });
  render(TaskList, props({ all_lists: true }));
  expect(await screen.findByText('Es gibt keine Aufgabenliste, die du sehen darfst.')).toBeTruthy();
  expect(screen.queryByPlaceholderText('Neue Aufgabe')).toBeNull();
});

test('task list: a task needing an assignment shows the badge with what the source sent', async () => {
  const tasks = [
    task('t1', 'Fenster', { needs_assignment: true, assign_name: 'Dora', assign_email: 'dora@example.org', external: true }),
    task('t2', 'Müll', { assignee_id: 'p2', assignee_name: 'Ben' })
  ];
  routes['GET /tasks/lists/l1'] = () => ({ list: list('complete'), tasks });
  render(TaskList, props({ list_id: 'l1' }));
  expect(await screen.findByText('Zuweisung nötig (gesendet: Dora <dora@example.org>)')).toBeTruthy();
  expect(screen.getAllByText(/Zuweisung nötig/)).toHaveLength(1);
});
