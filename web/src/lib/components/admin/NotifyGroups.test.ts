// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import NotifyGroups from './NotifyGroups.svelte';

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

test('a group is created in a dialog with people and devices', async () => {
  let groups: unknown[] = [];
  const calls: { method: string; url: string; body: unknown }[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      const body = init?.body ? JSON.parse(String(init.body)) : undefined;
      calls.push({ method, url, body });
      if (url.endsWith('/admin/notify/groups') && method === 'POST') {
        groups = [{ id: 'g1', ...body }];
        return new Response(JSON.stringify(groups[0]), { status: 201 });
      }
      if (url.endsWith('/admin/notify/groups')) return new Response(JSON.stringify({ groups }), { status: 200 });
      if (url.endsWith('/admin/users')) return new Response(JSON.stringify({ users: [{ id: 'u2', display_name: 'Bert', kind: 'person' }, { id: 'u1', display_name: 'Anna', kind: 'person' }, { id: 's', display_name: 'Dienst', kind: 'service' }] }), { status: 200 });
      if (url.includes('/admin/devices')) return new Response(JSON.stringify({ devices: [{ id: 'd1', name: 'Küchenlautsprecher', is_group: false }, { id: 'g', name: 'Alle Lichter', is_group: true }] }), { status: 200 });
      return new Response('{}', { status: 200 });
    })
  );
  render(NotifyGroups);
  await fireEvent.click(await screen.findByRole('button', { name: 'Gruppe anlegen' }));
  const dialog = screen.getByRole('dialog');
  // People by name, no service accounts; no device groups.
  expect(within(dialog).getAllByRole('checkbox').map((c) => c.parentElement?.textContent?.trim())).toEqual(['Anna', 'Bert', 'Küchenlautsprecher']);
  await fireEvent.input(within(dialog).getByRole('textbox', { name: 'Name' }), { target: { value: ' Familie ' } });
  await fireEvent.click(within(dialog).getByRole('checkbox', { name: 'Anna' }));
  await fireEvent.click(within(dialog).getByRole('checkbox', { name: 'Küchenlautsprecher' }));
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  expect(calls.find((c) => c.method === 'POST')!.body).toEqual({ name: 'Familie', members: [{ kind: 'user', id: 'u1' }, { kind: 'device', id: 'd1' }] });
  expect(await screen.findByText('Anna, Küchenlautsprecher')).toBeTruthy();
});
