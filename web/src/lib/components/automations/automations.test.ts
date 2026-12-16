// @vitest-environment happy-dom
import { beforeEach, describe, expect, test } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import type { CapRef, Trace } from '$lib/automations';
import AllowSecuritySwitch from './AllowSecuritySwitch.svelte';
import CapabilityPicker from './CapabilityPicker.svelte';
import Harness from './Harness.svelte';
import TraceView from './TraceView.svelte';

const cap = (id: string, label: string, type: string, extra: Partial<CapRef> = {}): CapRef => ({
  id,
  label,
  deviceName: label,
  name: label,
  type,
  display_type: type,
  commands: [],
  attributes: {},
  security_relevant: false,
  require_pin: false,
  ...extra
});
const CAPS = [
  cap('c-water', 'Wassersensor Küche', 'binary_sensor', { display_type: 'water' }),
  cap('c-lamp', 'Lampe Flur', 'light', { commands: ['turn_on', 'turn_off'] }),
  cap('c-btn', 'Taster Bad', 'event'),
  cap('c-door', 'Haustür', 'binary_sensor', { display_type: 'door' })
];
const opts = (sel: HTMLElement) => Array.from(sel.querySelectorAll('option'));
const json = () => JSON.parse(screen.getByTestId('json').textContent!);

beforeEach(() => locale.set('de'));

describe('typed editors build the definition JSON', () => {
  test('a state trigger', async () => {
    render(Harness, { kind: 'trigger', initial: { type: 'state' }, caps: CAPS });
    await fireEvent.change(screen.getByLabelText('Gerät / Fähigkeit'), { target: { value: 'c-water' } });
    // The value input follows the capability: a water sensor is wet or dry.
    const to = screen.getByLabelText('Wird (Zielwert)') as HTMLSelectElement;
    expect(opts(to).map((o) => o.textContent)).toEqual(['(beliebig)', 'nass', 'trocken']);
    await fireEvent.change(to, { target: { value: 'on' } });
    expect(json()).toEqual({ type: 'state', capability_id: 'c-water', to: 'on' });
  });

  test('a numeric comparison with key, operator and duration', async () => {
    render(Harness, { kind: 'trigger', initial: { type: 'state', capability_id: 'c-lamp' }, caps: CAPS });
    await fireEvent.change(screen.getByLabelText('Prüfen auf'), { target: { value: 'compare' } });
    await fireEvent.change(screen.getByLabelText('Vergleich'), { target: { value: 'ge' } });
    await fireEvent.input(screen.getByLabelText('Wert'), { target: { value: '50' } });
    await fireEvent.input(screen.getByLabelText('Muss anhalten für'), { target: { value: '5' } });
    await fireEvent.change(screen.getByLabelText('Muss anhalten für: Einheit'), { target: { value: 'minutes' } });
    await fireEvent.input(screen.getByLabelText(/^Schlüssel \(optional\)/), { target: { value: 'brightness' } });
    expect(json()).toEqual({ type: 'state', capability_id: 'c-lamp', op: 'ge', value: 50, for_seconds: 300, key: 'brightness' });
  });

  test('changing the type starts a fresh node', async () => {
    render(Harness, { kind: 'trigger', initial: { type: 'state', capability_id: 'c-water', to: 'on' }, caps: CAPS });
    await fireEvent.change(screen.getByLabelText('Art'), { target: { value: 'time' } });
    expect(json()).toEqual({ type: 'time', at: '07:00' });
    await fireEvent.click(screen.getByLabelText('Mo'));
    await fireEvent.click(screen.getByLabelText('Fr'));
    expect(json()).toEqual({ type: 'time', at: '07:00', weekdays: ['mon', 'fri'] });
  });

  test('a time trigger takes several times of day', async () => {
    render(Harness, { kind: 'trigger', initial: { type: 'time', at: '08:00', weekdays: ['mon'] }, caps: CAPS });
    // One time: no remove button.
    expect(screen.queryByLabelText(/Uhrzeit \d entfernen/)).toBeNull();
    await fireEvent.click(screen.getByText('Uhrzeit hinzufügen'));
    expect(json()).toEqual({ type: 'time', times: ['08:00', '09:00'], weekdays: ['mon'] });
    await fireEvent.change(screen.getByLabelText('Uhrzeit 2'), { target: { value: '20:00' } });
    expect(json()).toEqual({ type: 'time', times: ['08:00', '20:00'], weekdays: ['mon'] });
    // Sorted when changed.
    await fireEvent.change(screen.getByLabelText('Uhrzeit 1'), { target: { value: '21:00' } });
    expect(json().times).toEqual(['20:00', '21:00']);
    await fireEvent.click(screen.getByLabelText('Uhrzeit 1 entfernen'));
    // Back to one time: the plain at.
    expect(json()).toEqual({ type: 'time', at: '21:00', weekdays: ['mon'] });
  });

  test('a command action offers the capability\'s commands and parameters', async () => {
    const lamp = cap('c-dim', 'Wohnzimmerlicht', 'light', { commands: ['turn_on', 'set_brightness'] });
    render(Harness, { kind: 'action', initial: { type: 'command' }, caps: [...CAPS, lamp] });
    const picker = screen.getByLabelText('Gerät / Fähigkeit') as HTMLSelectElement;
    // Only capabilities that accept commands are offered.
    expect(opts(picker).map((o) => o.value)).toEqual(['', 'c-lamp', 'c-dim']);
    await fireEvent.change(picker, { target: { value: 'c-dim' } });
    expect(json()).toEqual({ type: 'command', capability_id: 'c-dim', name: 'turn_on' });
    await fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'set_brightness' } });
    await fireEvent.input(screen.getByLabelText('Wert'), { target: { value: '40' } });
    expect(json()).toEqual({ type: 'command', capability_id: 'c-dim', name: 'set_brightness', args: { value: 40 } });
  });
});

describe('task triggers and the task action', () => {
  const LISTS = [
    { id: 'l-bad', name: 'Bad' },
    { id: 'l-kueche', name: 'Küche' }
  ];
  const TASKS = { 'l-bad': [{ id: 't-spiegel', title: 'Spiegel' }, { id: 't-wb', title: 'Waschbecken' }] };
  // Task nodes name users (by display name), not helper persons.
  const USERS = [
    { id: 'u-ben', display_name: 'Ben', is_admin: false, disabled: false },
    { id: 'u-anna', display_name: 'Anna', is_admin: false, disabled: false },
    { id: 'u-off', display_name: 'Abwesend', is_admin: false, disabled: true }
  ];
  const props = { taskLists: LISTS, tasks: TASKS, users: USERS };

  test('a task trigger filters by list, task of the list and person on duty', async () => {
    render(Harness, { kind: 'trigger', initial: { type: 'state' }, ...props });
    await fireEvent.change(screen.getByLabelText('Art'), { target: { value: 'task_completed' } });
    expect(json()).toEqual({ type: 'task_completed' });
    expect(screen.queryByLabelText('Aufgabe')).toBeNull();
    const list = screen.getByLabelText('Liste') as HTMLSelectElement;
    expect(opts(list).map((o) => o.textContent)).toEqual(['(jede Liste)', 'Bad', 'Küche']);
    await fireEvent.change(list, { target: { value: 'l-bad' } });
    const task = screen.getByLabelText('Aufgabe') as HTMLSelectElement;
    expect(opts(task).map((o) => o.textContent)).toEqual(['(jede Aufgabe)', 'Spiegel', 'Waschbecken']);
    await fireEvent.change(task, { target: { value: 't-wb' } });
    const person = screen.getByLabelText('Zuständige Person') as HTMLSelectElement;
    // Users by name (disabled ones are not offered).
    expect(opts(person).map((o) => o.textContent)).toEqual(['(jede Person)', 'Anna', 'Ben']);
    await fireEvent.change(person, { target: { value: 'u-anna' } });
    expect(json()).toEqual({ type: 'task_completed', list_id: 'l-bad', task_id: 't-wb', person_id: 'u-anna' });
    // Another list drops the task filter; "any" removes a filter.
    await fireEvent.change(list, { target: { value: 'l-kueche' } });
    await fireEvent.change(person, { target: { value: '' } });
    expect(json()).toEqual({ type: 'task_completed', list_id: 'l-kueche' });
    expect(screen.getByText(/mindestens das Recht Ansehen/)).toBeTruthy();
  });

  test('a stored filter on a list that no longer exists is shown, not dropped', () => {
    render(Harness, { kind: 'trigger', initial: { type: 'task_due', list_id: 'l-weg' }, ...props });
    const list = screen.getByLabelText('Liste') as HTMLSelectElement;
    expect(list.value).toBe('l-weg');
    expect(opts(list).at(-1)!.textContent).toContain('l-weg');
  });

  test('the task action: list, title, notes, due date and assignee', async () => {
    render(Harness, { kind: 'action', initial: { type: 'stop' }, ...props });
    await fireEvent.change(screen.getByLabelText('Art'), { target: { value: 'task_create' } });
    expect(json()).toEqual({ type: 'task_create', list_id: '', title: '', due_in_days: 0 });
    const list = screen.getByLabelText('Liste') as HTMLSelectElement;
    expect(opts(list).map((o) => o.textContent)).toEqual(['– wählen –', 'Bad', 'Küche']);
    await fireEvent.change(list, { target: { value: 'l-kueche' } });
    await fireEvent.input(screen.getByLabelText('Titel der Aufgabe'), { target: { value: 'Müll rausbringen' } });
    await fireEvent.input(screen.getByLabelText('Notiz'), { target: { value: 'blaue Tonne' } });
    const due = screen.getByLabelText('Fällig') as HTMLSelectElement;
    expect(due.value).toBe('today');
    await fireEvent.change(due, { target: { value: 'in' } });
    await fireEvent.input(screen.getByLabelText('Tage'), { target: { value: '3' } });
    await fireEvent.change(screen.getByLabelText('Zuständig'), { target: { value: 'u-ben' } });
    expect(json()).toEqual({ type: 'task_create', list_id: 'l-kueche', title: 'Müll rausbringen', notes: 'blaue Tonne', due_in_days: 3, person_id: 'u-ben' });
    await fireEvent.change(due, { target: { value: 'none' } });
    await fireEvent.change(screen.getByLabelText('Zuständig'), { target: { value: '' } });
    await fireEvent.input(screen.getByLabelText('Notiz'), { target: { value: '' } });
    expect(json()).toEqual({ type: 'task_create', list_id: 'l-kueche', title: 'Müll rausbringen' });
    expect(screen.queryByLabelText('Tage')).toBeNull();
    expect(screen.getByText(/das Recht Bearbeiten/)).toBeTruthy();
  });

  test('clearing and retyping the day count keeps "in N days" (at least 1)', async () => {
    render(Harness, { kind: 'action', initial: { type: 'task_create', list_id: 'l-bad', title: 'x', due_in_days: 0 }, ...props });
    const due = screen.getByLabelText('Fällig') as HTMLSelectElement;
    await fireEvent.change(due, { target: { value: 'in' } });
    expect(json().due_in_days).toBe(1);
    const days = screen.getByLabelText('Tage') as HTMLInputElement;
    await fireEvent.input(days, { target: { value: '' } });
    expect(due.value).toBe('in');
    expect(screen.getByLabelText('Tage')).toBe(days);
    expect(json().due_in_days).toBe(1);
    await fireEvent.input(days, { target: { value: '12' } });
    expect(json().due_in_days).toBe(12);
    await fireEvent.input(days, { target: { value: '0' } });
    expect(json().due_in_days).toBe(1);
    expect(due.value).toBe('in');
    await fireEvent.input(days, { target: { value: '999' } });
    expect(json().due_in_days).toBe(365);
    await fireEvent.change(due, { target: { value: 'today' } });
    expect(json().due_in_days).toBe(0);
    expect(screen.queryByLabelText('Tage')).toBeNull();
  });

  test('a wait does not offer task triggers', () => {
    render(Harness, { kind: 'action', initial: { type: 'wait', until: { type: 'event', events: [] }, timeout_seconds: 60 }, ...props });
    const types = screen.getAllByLabelText('Art').map((s) => opts(s).map((o) => o.value)).flat();
    expect(types).not.toContain('task_due');
    expect(types).not.toContain('task_completed');
  });
});

describe('calendar trigger and condition', () => {
  const calendars = [
    { id: 'c-arbeit', name: 'Arbeit' },
    { id: 'c-familie', name: 'Familie' }
  ];

  test('trigger editor preview', async () => {
    render(Harness, { kind: 'trigger', initial: { type: 'stop' }, calendars });
    await fireEvent.change(screen.getByLabelText('Art'), { target: { value: 'calendar_event' } });
    expect(json()).toEqual({ type: 'calendar_event', edge: 'start', offset_min: 0 });
    expect(screen.getByTestId('calendar-preview').textContent).toBe('Beginn von Terminen in allen Kalendern');
    await fireEvent.click(screen.getByRole('checkbox', { name: 'Familie' }));
    await fireEvent.input(screen.getByLabelText(/^Titel enthält/), { target: { value: 'Urlaub' } });
    await fireEvent.input(screen.getByLabelText(/^Versatz/), { target: { value: '-30' } });
    expect(json()).toEqual({ type: 'calendar_event', edge: 'start', offset_min: -30, calendar_ids: ['c-familie'], match: 'Urlaub' });
    expect(screen.getByTestId('calendar-preview').textContent).toBe('Beginn von Terminen mit ‚Urlaub‘ in Familie, 30 Minuten vorher');
    await fireEvent.change(screen.getByLabelText('Zeitpunkt'), { target: { value: 'end' } });
    await fireEvent.input(screen.getByLabelText(/^Versatz/), { target: { value: '60' } });
    expect(screen.getByTestId('calendar-preview').textContent).toBe('Ende von Terminen mit ‚Urlaub‘ in Familie, 1 Stunde nachher');
    // Unchecking the last calendar and clearing the text removes both filters.
    await fireEvent.click(screen.getByRole('checkbox', { name: 'Familie' }));
    await fireEvent.input(screen.getByLabelText(/^Titel enthält/), { target: { value: '' } });
    expect(json()).toEqual({ type: 'calendar_event', edge: 'end', offset_min: 60 });
  });

  test('calendars are listed by name; a stored calendar that no longer exists is shown', () => {
    render(Harness, { kind: 'trigger', initial: { type: 'calendar_event', edge: 'start', offset_min: 0, calendar_ids: ['c-weg'] }, calendars: [...calendars].reverse() });
    const boxes = screen.getAllByRole('checkbox').map((b) => b.closest('label')!.textContent!.trim());
    expect(boxes).toEqual(['Arbeit', 'Familie', 'unbekannt (c-weg)']);
  });

  test('the condition has the same filters', async () => {
    render(Harness, { kind: 'condition', initial: { type: 'state' }, calendars });
    await fireEvent.change(screen.getByLabelText('Art'), { target: { value: 'calendar_active' } });
    expect(json()).toEqual({ type: 'calendar_active' });
    await fireEvent.click(screen.getByRole('checkbox', { name: 'Arbeit' }));
    await fireEvent.input(screen.getByLabelText(/^Titel enthält/), { target: { value: 'Schicht' } });
    expect(json()).toEqual({ type: 'calendar_active', calendar_ids: ['c-arbeit'], match: 'Schicht' });
  });

  test('a wait does not offer the calendar trigger', () => {
    render(Harness, { kind: 'action', initial: { type: 'wait', until: { type: 'event', events: [] }, timeout_seconds: 60 }, calendars });
    const types = screen.getAllByLabelText('Art').map((s) => opts(s).map((o) => o.value)).flat();
    expect(types).not.toContain('calendar_event');
  });
});

describe('round trip through the editors (CARRY 1)', () => {
  const notify = {
    type: 'notify',
    level: 'critical',
    key: 'default:water_leak',
    title: 'Wasserleck',
    body: 'nass',
    trigger_capability: true,
    recipients: { admins: true, all_users: false, future: { x: [1] } },
    future_field: 7
  };

  test('editing a notify action keeps recipients, trigger_capability and unknown fields', async () => {
    render(Harness, { kind: 'action', initial: notify, caps: CAPS });
    await fireEvent.input(screen.getByLabelText('Titel'), { target: { value: 'Wasser im Keller' } });
    await fireEvent.change(screen.getByLabelText('Stufe'), { target: { value: 'warning' } });
    expect(json()).toEqual({ ...notify, title: 'Wasser im Keller', level: 'warning' });
  });

  test('toggling one recipient flag leaves the others', async () => {
    render(Harness, { kind: 'action', initial: notify, caps: CAPS });
    await fireEvent.click(screen.getByLabelText('Alle Benutzer'));
    expect(json().recipients).toEqual({ admins: true, all_users: true, future: { x: [1] } });
    await fireEvent.click(screen.getByLabelText('Administratoren'));
    expect(json().recipients).toEqual({ all_users: true, future: { x: [1] } });
    expect(json().trigger_capability).toBe(true);
  });

  test('editing a state trigger keeps fields the form does not show', async () => {
    render(Harness, { kind: 'trigger', initial: { type: 'state', capability_id: 'c-water', to: 'on', future: [1, 2] }, caps: CAPS });
    await fireEvent.change(screen.getByLabelText('Wird (Zielwert)'), { target: { value: 'off' } });
    expect(json()).toEqual({ type: 'state', capability_id: 'c-water', to: 'off', future: [1, 2] });
  });
});

describe('platform health kinds are for administrators (CARRY 3)', () => {
  const kinds = () => [];

  test('a rule of an administrator may pick platform problems', () => {
    render(Harness, { kind: 'trigger', initial: { type: 'health', kind: 'battery_low' }, ownerIsAdmin: true });
    const labels = screen.getAllByRole('combobox').flatMap((s) => opts(s).map((o) => (o as HTMLOptionElement).value));
    expect(labels).toContain('plugin_down');
    expect(labels).toContain('mass_outage');
  });

  test('a rule of someone else offers device problems only and says why', () => {
    render(Harness, { kind: 'trigger', initial: { type: 'health', kind: 'battery_low' }, ownerIsAdmin: false });
    const values = screen.getAllByRole('combobox').flatMap((s) => opts(s).map((o) => (o as HTMLOptionElement).value));
    expect(values).toContain('battery_low');
    expect(values).not.toContain('plugin_down');
    expect(values).not.toContain('mass_outage');
    expect(screen.getByText(/nur Regeln von Administratoren/)).toBeTruthy();
    expect(screen.queryByLabelText('Plugin (optional)')).toBeNull();
    void kinds;
  });

  test('an existing platform kind stays visible so it can be corrected', () => {
    render(Harness, { kind: 'trigger', initial: { type: 'health', kind: 'plugin_down' }, ownerIsAdmin: false });
    const values = screen.getAllByRole('combobox').flatMap((s) => opts(s).map((o) => (o as HTMLOptionElement).value));
    expect(values).toContain('plugin_down');
    expect(values).not.toContain('disk_low');
  });
});

describe('CapabilityPicker', () => {
  const options = () => opts(screen.getByRole('combobox'));

  test('sorted by name and filtered by type', () => {
    render(CapabilityPicker, { label: 'Gerät', caps: CAPS, types: ['binary_sensor'], value: '' });
    expect(options().map((o) => o.value)).toEqual(['', 'c-door', 'c-water']);
  });

  test('without a filter every capability, still by name', () => {
    render(CapabilityPicker, { label: 'Gerät', caps: CAPS, value: 'c-btn' });
    expect(options().map((o) => o.value)).toEqual(['c-door', 'c-lamp', 'c-btn', 'c-water']);
  });

  test('a reference to something gone is shown, not hidden', () => {
    render(CapabilityPicker, { label: 'Gerät', caps: CAPS, value: 'ghost' });
    expect(options().map((o) => o.textContent).join('|')).toContain('Unbekannt (ghost)');
  });

  test('long lists get a search box', async () => {
    const many = Array.from({ length: 12 }, (_, i) => cap(`x${i}`, `Gerät ${String(i).padStart(2, '0')}`, 'light'));
    render(CapabilityPicker, { label: 'Gerät', caps: many, value: '' });
    await fireEvent.input(screen.getByRole('searchbox'), { target: { value: '07' } });
    expect(options().map((o) => o.value)).toEqual(['', 'x7']);
  });
});

describe('TraceView', () => {
  const base = { automation_id: 'a1', finished_at: '2026-11-22T08:00:01Z', error: '' };
  const traces: Trace[] = [
    {
      ...base,
      id: 'old',
      started_at: '2026-11-22T07:00:00Z',
      trigger: { type: 'event', index: 0, capability_id: 'c-btn', event: 'press' },
      steps: [],
      result: 'condition_false'
    },
    {
      ...base,
      id: 'new',
      started_at: '2026-11-22T08:00:00Z',
      trigger: { type: 'state', index: 0, capability_id: 'c-water', from: 'off', to: 'on' },
      steps: [
        { path: 'conditions[0]', type: 'presence', result: 'true', at: '2026-11-22T08:00:00Z' },
        { path: 'actions[0]', type: 'command', result: 'refused', reason: 'security_not_allowed', capability_id: 'c-lamp', command: 'turn_on', at: '2026-11-22T08:00:00Z' },
        { path: 'actions[1]', type: 'notify', result: 'skipped', reason: 'manual_override', at: '2026-11-22T08:00:00Z' }
      ],
      result: 'error',
      error: 'security_not_allowed'
    },
    { ...base, id: 'odd', started_at: '2026-11-22T06:00:00Z', trigger: null, steps: null, result: 'from_the_future' }
  ];

  test('runs are listed newest first', () => {
    render(TraceView, { traces });
    const rows = screen.getAllByTestId('trace').map((r) => r.querySelector('[data-result]')!.getAttribute('data-result'));
    expect(rows).toEqual(['error', 'condition_false', 'from_the_future']);
  });

  test('steps are hidden until a run is expanded', async () => {
    render(TraceView, { traces, refs: { cap: (id) => CAPS.find((c) => c.id === id), mode: () => undefined, person: () => undefined, user: () => undefined, role: () => undefined } });
    expect(screen.queryAllByTestId('step')).toHaveLength(0);
    const head = within(screen.getAllByTestId('trace')[0]).getByRole('button');
    expect(head.getAttribute('aria-expanded')).toBe('false');
    await fireEvent.click(head);
    expect(head.getAttribute('aria-expanded')).toBe('true');
    const steps = screen.getAllByTestId('step');
    expect(steps).toHaveLength(3);
    expect(steps[1].textContent).toContain('Lampe Flur');
    expect(steps[1].textContent).toContain('abgelehnt');
    expect(steps[1].textContent).toContain('sicherheitsrelevant, Regel nicht freigegeben');
    // The skipped step and the manual override reason have labels (CARRY 2).
    expect(steps[2].textContent).toContain('übersprungen');
    expect(steps[2].textContent).toContain('von Hand übersteuert');
    await fireEvent.click(head);
    expect(screen.queryAllByTestId('step')).toHaveLength(0);
  });

  test('an unknown result shows a fallback label, not the raw key', () => {
    render(TraceView, { traces });
    const odd = screen.getAllByTestId('trace')[2];
    expect(odd.textContent).toContain('Unbekanntes Ergebnis (from_the_future)');
    expect(odd.textContent).not.toContain('automations.trace');
  });

  test('a dry run renders what would happen', () => {
    const dry: Trace = {
      ...base,
      id: '',
      started_at: '2026-11-22T09:00:00Z',
      trigger: { type: 'state', index: 0, capability_id: 'c-water', to: 'on', simulated: true },
      steps: [
        { path: 'actions[0]', type: 'command', result: 'would_run', capability_id: 'c-lamp', command: 'turn_on', at: '2026-11-22T09:00:00Z' },
        { path: 'actions[1]', type: 'delay', result: 'skipped', at: '2026-11-22T09:00:00Z' },
        { path: 'actions[2]', type: 'wait', result: 'would_wait', at: '2026-11-22T09:00:00Z' }
      ],
      result: 'ok'
    };
    render(TraceView, { traces: [dry], sorted: false, expandFirst: true, refs: { cap: (id) => CAPS.find((c) => c.id === id), mode: () => undefined, person: () => undefined, user: () => undefined, role: () => undefined } });
    const text = screen.getByTestId('trace').textContent!;
    expect(text).toContain('Wassersensor Küche');
    expect(text).toContain('Probelauf');
    expect(screen.getAllByTestId('step').map((s) => s.textContent)).toEqual([
      expect.stringContaining('würde ausgeführt'),
      expect.stringContaining('übersprungen'),
      expect.stringContaining('würde warten')
    ]);
  });

  test('empty list says so', () => {
    render(TraceView, { traces: [] });
    expect(screen.getByText('Noch keine Läufe.')).toBeTruthy();
  });
});

describe('allow_security switch', () => {
  test('switching it on needs a confirmation, off does not', async () => {
    const calls: boolean[] = [];
    render(AllowSecuritySwitch, { checked: false, onchange: (on: boolean) => calls.push(on) });
    const box = screen.getByLabelText('Darf sicherheitsrelevante Geräte steuern') as HTMLInputElement;
    await fireEvent.click(box);
    expect(calls).toEqual([]); // nothing until confirmed
    expect(screen.getByText(/ohne dass jemand bestätigt/)).toBeTruthy();
    // Cancel keeps it off.
    await fireEvent.click(screen.getByRole('button', { name: 'Abbrechen' }));
    expect(calls).toEqual([]);
    expect(box.checked).toBe(false);
    // Confirm switches it on.
    await fireEvent.click(box);
    await fireEvent.click(screen.getByRole('button', { name: 'Freigeben' }));
    expect(calls).toEqual([true]);
  });

  test('switching it off is immediate', async () => {
    const calls: boolean[] = [];
    render(AllowSecuritySwitch, { checked: true, onchange: (on: boolean) => calls.push(on) });
    await fireEvent.click(screen.getByLabelText('Darf sicherheitsrelevante Geräte steuern'));
    expect(calls).toEqual([false]);
    expect(screen.queryByRole('button', { name: 'Freigeben' })).toBeNull();
  });
});
