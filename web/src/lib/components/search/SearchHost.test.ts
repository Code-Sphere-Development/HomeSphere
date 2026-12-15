// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import { app, type Me } from '$lib/stores/app';
import { searchOpen } from '$lib/stores/search';
import { clearSourceCache } from '$lib/searchSources';
import SearchHost from './SearchHost.svelte';
import SearchButton from './SearchButton.svelte';

const goto = vi.hoisted(() => vi.fn());
vi.mock('$app/navigation', () => ({ goto }));

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const me = (isAdmin: boolean) => ({ id: 'u1', username: 'u', display_name: 'U', is_admin: isAdmin }) as unknown as Me;
const nav = {
  items: [
    { dashboard_id: 'd1', slug: 'licht', title: 'Licht', icon: '', nav_icon: '', visible: true, position: 0 },
    { dashboard_id: 'd2', slug: 'versteckt', title: 'Versteckt', icon: '', nav_icon: '', visible: false, position: 1 }
  ],
  start_dashboard_id: null
};
let failAutomations = false;

beforeEach(() => {
  locale.set('de');
  clearSourceCache();
  searchOpen.set(false);
  goto.mockReset();
  failAutomations = false;
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      if (url.endsWith('/admin/areas')) return json({ areas: [{ id: 'a1', name: 'Wohnzimmer', position: 0, floor_id: null }], floors: [] });
      if (url.includes('/admin/devices')) {
        return json({ devices: [{ id: 'dev1', name: 'Stehlampe', area_id: 'a1', manufacturer: 'IKEA', model: 'X', category: '', is_group: false, capabilities: [], sources: [] }] });
      }
      if (url.endsWith('/admin/automations')) return failAutomations ? json({ error: 'x' }, 500) : json({ automations: [{ id: 'r1', name: 'Stehlampe abends', kind: 'event', enabled: true, description: '' }] });
      return json({}, 404);
    })
  );
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function setup(isAdmin: boolean) {
  app.set({ me: me(isAdmin), navigation: nav, plugins: [], apps: [] });
  return render(SearchHost);
}
const key = (o: KeyboardEventInit) => fireEvent.keyDown(window, { key: 'k', ...o });

test('Cmd+K and Ctrl+K open the search (default prevented), a second press keeps it open', async () => {
  setup(true);
  const ev = new KeyboardEvent('keydown', { key: 'k', metaKey: true, cancelable: true, bubbles: true });
  window.dispatchEvent(ev);
  expect(ev.defaultPrevented).toBe(true);
  expect(await screen.findByRole('combobox')).toBeTruthy();
  await key({ ctrlKey: true });
  expect(screen.getAllByRole('combobox')).toHaveLength(1);
});

test('the shortcut leaves a text field of another dialog alone', async () => {
  setup(true);
  const dlg = document.createElement('div');
  dlg.setAttribute('role', 'dialog');
  const field = document.createElement('input');
  dlg.append(field);
  document.body.append(dlg);
  const ev = new KeyboardEvent('keydown', { key: 'k', ctrlKey: true, cancelable: true, bubbles: true });
  field.dispatchEvent(ev);
  expect(ev.defaultPrevented).toBe(false);
  expect(screen.queryByRole('combobox')).toBeNull();
  dlg.remove();
});

test('the trigger button opens it; the empty query shows dashboards and pages, hidden dashboards not', async () => {
  app.set({ me: me(true), navigation: nav, plugins: [], apps: [] });
  render(SearchHost);
  render(SearchButton);
  await fireEvent.click(screen.getByRole('button', { name: 'Suche öffnen' }));
  const list = await screen.findByRole('listbox', { name: 'Suchergebnisse' });
  expect(screen.getByRole('group', { name: 'Dashboards' })).toBeTruthy();
  expect(screen.getByRole('group', { name: 'Seiten' })).toBeTruthy();
  expect(list.textContent).toContain('Licht');
  expect(list.textContent).not.toContain('Versteckt');
});

test('an admin finds devices, rooms and automations; Enter on the selected hit closes and navigates', async () => {
  setup(true);
  await key({ metaKey: true });
  const input = await screen.findByRole('combobox');
  await fireEvent.input(input, { target: { value: 'stehlampe' } });
  await waitFor(() => expect(screen.getByRole('group', { name: 'Geräte' })).toBeTruthy());
  await waitFor(() => expect(screen.getByRole('group', { name: 'Automationen' })).toBeTruthy());
  const opts = screen.getAllByRole('option');
  expect(opts.map((o) => o.textContent)).toEqual([expect.stringContaining('Stehlampe'), expect.stringContaining('Stehlampe abends')]);
  expect(opts[0].textContent).toContain('Wohnzimmer');
  // arrow down walks over the group border to the automation, Enter opens it
  await fireEvent.keyDown(input, { key: 'ArrowDown' });
  expect(input.getAttribute('aria-activedescendant')).toBe(opts[1].id);
  expect(opts[1].getAttribute('aria-selected')).toBe('true');
  await fireEvent.keyDown(input, { key: 'Enter' });
  expect(goto).toHaveBeenCalledWith('/admin/automations/r1');
  expect(screen.queryByRole('combobox')).toBeNull();
});

test('a room and a device lead to their pages; ArrowUp wraps to the last hit', async () => {
  setup(true);
  await key({ metaKey: true });
  const input = await screen.findByRole('combobox');
  await fireEvent.input(input, { target: { value: 'wohnzimmer' } });
  const room = await screen.findByRole("option", { name: /^Wohnzimmer/ });
  await fireEvent.click(room);
  expect(goto).toHaveBeenCalledWith('/admin/areas');
  await key({ metaKey: true });
  const again = await screen.findByRole('combobox');
  await fireEvent.input(again, { target: { value: 'ikea' } });
  await waitFor(() => expect(screen.getAllByRole('option')).toHaveLength(1));
  await fireEvent.keyDown(again, { key: 'ArrowUp' });
  await fireEvent.keyDown(again, { key: 'Enter' });
  expect(goto).toHaveBeenLastCalledWith('/admin/devices/dev1');
});

test('a source that fails hides only its group', async () => {
  failAutomations = true;
  setup(true);
  await key({ metaKey: true });
  const input = await screen.findByRole('combobox');
  await fireEvent.input(input, { target: { value: 'stehlampe' } });
  await waitFor(() => expect(screen.getByRole('group', { name: 'Geräte' })).toBeTruthy());
  await new Promise((r) => setTimeout(r, 20));
  expect(screen.queryByRole('group', { name: 'Automationen' })).toBeNull();
});

test('a non-admin sees no Verwaltung page, no devices, no automations and loads nothing', async () => {
  setup(false);
  await key({ ctrlKey: true });
  const input = await screen.findByRole('combobox');
  await fireEvent.input(input, { target: { value: 'verwaltung' } });
  expect(screen.queryByRole('group', { name: 'Seiten' })).toBeNull();
  expect(screen.getByText(/Nichts gefunden/)).toBeTruthy();
  await fireEvent.input(input, { target: { value: 'stehlampe' } });
  expect(screen.queryAllByRole('option')).toHaveLength(0);
  // Einstellungen and dashboards are there
  await fireEvent.input(input, { target: { value: 'profil' } });
  expect(screen.getAllByRole('option').length).toBeGreaterThan(0);
  await fireEvent.input(input, { target: { value: 'licht' } });
  expect(screen.getByRole('option', { name: /Licht/ })).toBeTruthy();
  expect((fetch as unknown as ReturnType<typeof vi.fn>).mock.calls.length).toBe(0);
});

test('Escape closes the search and focus returns to the opener', async () => {
  setup(true);
  render(SearchButton);
  const opener = screen.getByRole('button', { name: 'Suche öffnen' });
  opener.focus();
  await fireEvent.click(opener);
  const input = await screen.findByRole('combobox');
  expect(document.activeElement).toBe(input);
  await fireEvent.keyDown(input, { key: 'Escape' });
  await waitFor(() => expect(screen.queryByRole('combobox')).toBeNull());
  expect(document.activeElement).toBe(opener);
});

test('the loaded lists do not outlive the admin right: without it the cache is empty', async () => {
  const { cachedSources, refreshSources } = await import('$lib/searchSources');
  await refreshSources('u1', true, () => {});
  expect(Object.keys(cachedSources('u1', true)).length).toBeGreaterThan(0);
  expect(cachedSources('u1', false)).toEqual({});
  expect(cachedSources('u1', true)).toEqual({});
});
