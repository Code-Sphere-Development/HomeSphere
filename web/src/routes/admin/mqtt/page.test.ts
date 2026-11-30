// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

test('broker settings: summary on the page, edited in a dialog', async () => {
  const calls: { method: string; url: string; body: unknown }[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : undefined });
      if (url.endsWith('/admin/mqtt/status'))
        return new Response(JSON.stringify({ enabled: true, local_url: 'mqtt://127.0.0.1:1884', lan_enabled: false, lan_port: 1883, connections: 2 }), { status: 200 });
      if (url.endsWith('/admin/mqtt/accounts')) return new Response(JSON.stringify({ accounts: [] }), { status: 200 });
      return new Response('{}', { status: 200 });
    })
  );
  render(Page);
  await screen.findByText('mqtt://127.0.0.1:1884');
  expect(screen.queryByRole('checkbox')).toBeNull(); // nothing editable on the page itself
  await fireEvent.click(screen.getAllByRole('button', { name: 'Bearbeiten' })[0]);
  const dialog = screen.getByRole('dialog');
  const boxes = within(dialog).getAllByRole('checkbox');
  await fireEvent.click(boxes[1]); // LAN on
  await fireEvent.input(within(dialog).getByRole('textbox'), { target: { value: '1885' } });
  await fireEvent.click(within(dialog).getByRole('button', { name: /Speichern/ }));
  await waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
  expect(calls.find((c) => c.method === 'PATCH')!.body).toEqual({ 'mqtt.enabled': true, 'mqtt.lan_enabled': true, 'mqtt.lan_port': 1885 });
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
});
