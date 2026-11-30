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
