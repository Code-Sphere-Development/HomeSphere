// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import { app, type Me } from '$lib/stores/app';
import Page from './+page.svelte';

vi.mock('$app/state', () => ({ page: { params: { slug: 'mein' } } }));
vi.mock('$app/navigation', () => ({ beforeNavigate: vi.fn(), goto: vi.fn() }));

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

let template: string | null = null;
const dashboard = {
  id: 'dash1',
  slug: 'mein',
  title: 'Mein Dashboard',
  icon: '',
  nav_icon: null,
  show_in_sidebar: true,
  position: 1,
  template: null,
  created_at: ''
};

function me(isAdmin: boolean): Me {
  return {
    id: 'u1',
    username: 'u',
    display_name: 'U',
    kind: 'human',
    locale: 'de',
    is_admin: isAdmin,
    role_ids: [],
    theme: 'auto',
    user_theme: null
  };
}

beforeEach(() => {
  locale.set('de');
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      if (url.includes('/dashboards/mein')) {
        return json({ dashboard: { ...dashboard, template }, layout: { version: 2, fit: false, sections: [] }, revision: 1, inherited_from: null });
      }
      if (url.endsWith('/devices')) return json({ devices: [] });
      if (url.endsWith('/admin/areas')) return json({ areas: [] });
      return json({ error: { code: 'not_found' } }, 404);
    })
  );
});

afterEach(() => {
  template = null;
  vi.unstubAllGlobals();
  app.set({ me: null, navigation: null, plugins: [], apps: [] });
});

test('a user who is not an admin sees no edit button', async () => {
  app.set({ me: me(false), navigation: null, plugins: [], apps: [] });
  render(Page);
  await screen.findByRole('heading', { name: 'Mein Dashboard' });
  expect(screen.queryByRole('button', { name: 'Bearbeiten' })).toBeNull();
});

test('an admin can switch the dashboard into edit mode', async () => {
  app.set({ me: me(true), navigation: null, plugins: [], apps: [] });
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Bearbeiten' }));
  expect(await screen.findByRole('toolbar', { name: 'Dashboard bearbeiten' })).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Bearbeiten' })).toBeNull();
  await fireEvent.click(screen.getByRole('button', { name: 'Fertig' }));
  expect(await screen.findByRole('button', { name: 'Bearbeiten' })).toBeTruthy();
});

test('a standard dashboard has no edit button, not even for an admin (converted under Verwaltung only)', async () => {
  template = 'lighting';
  app.set({ me: me(true), navigation: null, plugins: [], apps: [] });
  render(Page);
  await screen.findByRole('heading', { name: 'Mein Dashboard' });
  expect(screen.queryByRole('button', { name: 'Bearbeiten' })).toBeNull();
});

test('an empty Aufgaben dashboard says that no lists exist yet (admins get a link to create one), not that nothing may be seen', async () => {
  template = 'todo';
  app.set({ me: me(true), navigation: null, plugins: [], apps: [] });
  render(Page);
  expect(await screen.findByText('Es gibt noch keine Aufgabenlisten.')).toBeTruthy();
  expect(screen.getByRole('link', { name: 'Liste anlegen' }).getAttribute('href')).toBe('/admin/tasks');
  expect(screen.queryByText('Hier gibt es (noch) nichts, was du sehen darfst.')).toBeNull();
});

test('for a user who is not an admin an empty Aufgaben dashboard says there are no tasks yet', async () => {
  template = 'todo';
  app.set({ me: me(false), navigation: null, plugins: [], apps: [] });
  render(Page);
  expect(await screen.findByText('Es gibt noch keine Aufgaben für dich.')).toBeTruthy();
  expect(screen.queryByRole('link', { name: 'Liste anlegen' })).toBeNull();
});
