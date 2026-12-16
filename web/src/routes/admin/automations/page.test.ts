// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import { app } from '$lib/stores/app';
import Page from './+page.svelte';

vi.mock('$app/navigation', () => ({ goto: vi.fn(), beforeNavigate: vi.fn() }));
vi.mock('$app/state', () => ({ page: { url: new URL('http://x/admin/automations'), params: {} } }));

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const rule = (id: string, extra: Record<string, unknown> = {}) => ({
  id,
  name: `Regel ${id}`,
  description: '',
  kind: 'event',
  enabled: true,
  run_mode: 'single',
  queue_limit: 0,
  allow_security: false,
  override: {},
  definition: {},
  origin: '',
  origin_ref: '',
  created_at: '',
  updated_at: '',
  revision: 1,
  paused_reason: '',
  paused_capability_id: '',
  default_id: '',
  last_run_at: null,
  last_result: '',
  locked: false,
  ...extra
});
let automations: unknown[] = [];

beforeEach(() => {
  locale.set('de');
  app.set({ me: null, navigation: null, plugins: [], apps: [] });
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      if (url.endsWith('/automations')) return json({ automations });
      if (url.endsWith('/health')) return json({ status: 'ok', checked_at: null, problems: [] });
      return json({}, 404);
    })
  );
});
afterEach(() => {
  automations = [];
  vi.unstubAllGlobals();
});

test('without any rule there is an empty state that points to the templates and the "Neu" buttons, not an empty table head', async () => {
  automations = [rule('t1', { default_id: 'water_leak', enabled: false })];
  render(Page);
  expect(await screen.findByText('Noch keine Automationen')).toBeTruthy();
  expect(screen.getByText(/Übernimm unten eine Vorlage/)).toBeTruthy();
  expect(screen.getByRole('link', { name: '+ Neue Ereignisregel' })).toBeTruthy();
  // The templates section below has its own table; the rules list has none.
  expect(screen.queryByRole('table', { name: 'Automationen' })).toBeNull();
  expect(screen.getByRole('table', { name: 'Vorlagen' })).toBeTruthy();
});

test('with rules the list is a table', async () => {
  automations = [rule('r1')];
  render(Page);
  expect(await screen.findByRole('table', { name: 'Automationen' })).toBeTruthy();
  expect(screen.queryByText('Noch keine Automationen')).toBeNull();
});

test('the list has no owner column (rules have no owner)', async () => {
  automations = [rule('r1', { owner_user_id: 'u1' })]; // an old core may still send it
  render(Page);
  const table = await screen.findByRole('table', { name: 'Automationen' });
  const heads = within(table).getAllByRole('columnheader').map((h) => h.textContent!.trim());
  expect(heads.join('|')).not.toMatch(/Besitzer/);
  expect(heads.some((h) => h.startsWith('Name'))).toBe(true);
  expect(heads).toEqual(expect.arrayContaining(['Art', 'Status']));
});

test('a template row has "Übernehmen" as its only button; edit and delete sit in the "⋯" menu and delete still asks first', async () => {
  automations = [rule('t1', { default_id: 'water_leak', enabled: false, name: 'Wasseralarm' })];
  render(Page);
  const table = await screen.findByRole('table', { name: 'Vorlagen' });
  const row = within(table).getAllByRole('row')[1];
  const labels = within(row).getAllByRole('button').map((b) => b.getAttribute('aria-label') ?? b.textContent!.trim());
  expect(labels).toEqual(['Übernehmen: Wasseralarm', 'Weitere Aktionen: Wasseralarm']);
  expect(within(row).queryByRole('button', { name: 'Löschen' })).toBeNull();
  await fireEvent.click(within(row).getByRole('button', { name: 'Weitere Aktionen: Wasseralarm' }));
  expect(screen.getByRole('menuitem', { name: 'Bearbeiten' }).getAttribute('href')).toBe('/admin/automations/t1');
  await fireEvent.click(screen.getByRole('menuitem', { name: 'Löschen' }));
  // the deletion asks in a dialog; nothing was deleted yet
  expect(await screen.findByText(/Wasseralarm/, { selector: 'p, div, span' })).toBeTruthy();
  expect(screen.getByRole('dialog')).toBeTruthy();
});

test('a rule row keeps its switch as main action; edit and delete are in the menu', async () => {
  automations = [rule('r1', { name: 'Flurlicht' })];
  render(Page);
  const table = await screen.findByRole('table', { name: 'Automationen' });
  const row = within(table).getAllByRole('row')[1];
  expect(within(row).getByRole('button', { name: 'Ausschalten' })).toBeTruthy();
  expect(within(row).queryByRole('button', { name: 'Löschen' })).toBeNull();
  await fireEvent.click(within(row).getByRole('button', { name: 'Weitere Aktionen: Flurlicht' }));
  expect(screen.getAllByRole('menuitem').map((m) => m.textContent!.trim())).toEqual(['Bearbeiten', 'Löschen']);
});

test('the list bar holds the search ("Automationen suchen") and the filters of the page; the search narrows the rows', async () => {
  automations = [rule('r1', { name: 'Flurlicht' }), rule('r2', { name: 'Heizung' })];
  render(Page);
  const table = await screen.findByRole('table', { name: 'Automationen' });
  const search = screen.getByRole('searchbox', { name: 'Suche' }) as HTMLInputElement;
  expect(search.placeholder).toBe('Automationen suchen');
  expect(screen.getByRole('combobox', { name: 'Status' })).toBeTruthy();
  await fireEvent.input(search, { target: { value: 'heiz' } });
  expect(within(table).getAllByRole('row')).toHaveLength(2);
  expect(within(table).getByText('Heizung')).toBeTruthy();
});
