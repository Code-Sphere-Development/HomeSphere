// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

test('the Web Push contact is shown and edited in a dialog', async () => {
  const calls: { method: string; url: string; body: unknown }[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : undefined });
      if (url.endsWith('/admin/settings') && method === 'GET') return new Response(JSON.stringify({ settings: { 'notify.push_contact': 'mailto:alt@example.org' } }), { status: 200 });
      if (url.endsWith('/admin/automations')) return new Response(JSON.stringify({ automations: [] }), { status: 200 });
      if (url.endsWith('/admin/notify/groups')) return new Response(JSON.stringify({ groups: [] }), { status: 200 });
      if (url.endsWith('/admin/users')) return new Response(JSON.stringify({ users: [] }), { status: 200 });
      if (url.includes('/admin/devices')) return new Response(JSON.stringify({ devices: [] }), { status: 200 });
      return new Response(JSON.stringify({}), { status: 200 });
    })
  );
  render(Page);
  await screen.findByText('mailto:alt@example.org');
  await fireEvent.click(screen.getAllByRole('button', { name: 'Bearbeiten' })[0]);
  const dialog = screen.getByRole('dialog');
  await fireEvent.input(within(dialog).getByRole('textbox'), { target: { value: ' mailto:neu@example.org ' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
  expect(calls.find((c) => c.method === 'PATCH')!.body).toEqual({ 'notify.push_contact': 'mailto:neu@example.org' });
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
});

test('the app push (APNs) is set up in a dialog and the key is only sent, never shown', async () => {
  const calls: { method: string; url: string; body: any }[] = [];
  let state = { configured: false, key_id: '', team_id: '', topic: '', invalid: false };
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      const body = init?.body ? JSON.parse(String(init.body)) : undefined;
      calls.push({ method, url, body });
      if (url.endsWith('/admin/notify/app') && method === 'PUT') {
        state = { configured: true, key_id: body.key_id, team_id: body.team_id, topic: body.topic, invalid: false };
        return new Response(JSON.stringify(state), { status: 200 });
      }
      if (url.endsWith('/admin/notify/app')) return new Response(JSON.stringify(state), { status: 200 });
      if (url.endsWith('/admin/settings')) return new Response(JSON.stringify({ settings: {} }), { status: 200 });
      if (url.endsWith('/admin/automations')) return new Response(JSON.stringify({ automations: [] }), { status: 200 });
      if (url.endsWith('/admin/notify/groups')) return new Response(JSON.stringify({ groups: [] }), { status: 200 });
      if (url.endsWith('/admin/users')) return new Response(JSON.stringify({ users: [] }), { status: 200 });
      if (url.includes('/admin/devices')) return new Response(JSON.stringify({ devices: [] }), { status: 200 });
      return new Response(JSON.stringify({}), { status: 200 });
    })
  );
  render(Page);
  const heading = await screen.findByText('HomeSphere-App (Apple Push)');
  const card = heading.closest('.channel') as HTMLElement;
  await waitFor(() => expect(within(card).getByRole('button', { name: 'Bearbeiten' })).toHaveProperty('disabled', false));
  await fireEvent.click(within(card).getByRole('button', { name: 'Bearbeiten' }));
  const dialog = screen.getByRole('dialog');
  const save = within(dialog).getByRole('button', { name: 'Speichern' });
  expect(save).toHaveProperty('disabled', true);
  await fireEvent.input(within(dialog).getByPlaceholderText('-----BEGIN PRIVATE KEY-----'), { target: { value: ' -----BEGIN PRIVATE KEY-----\nabc\n-----END PRIVATE KEY----- ' } });
  const [keyId, teamId] = within(dialog).getAllByRole('textbox').filter((el) => el.tagName === 'INPUT');
  await fireEvent.input(keyId, { target: { value: 'ABC1234567' } });
  await fireEvent.input(teamId, { target: { value: 'bad' } });
  expect(save).toHaveProperty('disabled', true);
  await fireEvent.input(teamId, { target: { value: 'TEAM123456' } });
  expect(save).toHaveProperty('disabled', false);
  await fireEvent.click(save);
  await waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true));
  expect(calls.find((c) => c.method === 'PUT')!.body).toEqual({
    key: '-----BEGIN PRIVATE KEY-----\nabc\n-----END PRIVATE KEY-----',
    key_id: 'ABC1234567',
    team_id: 'TEAM123456',
    topic: 'de.codesphere.homesphere'
  });
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  expect(screen.queryByText(/BEGIN PRIVATE KEY/)).toBeNull();
});
