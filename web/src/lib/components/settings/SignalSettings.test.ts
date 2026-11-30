// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import SignalSettings from './SignalSettings.svelte';

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

test('link a number: send code, confirm it', async () => {
  let linked = false;
  const calls: { method: string; url: string; body: unknown }[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : undefined });
      if (url.endsWith('/me/signal') && method === 'GET')
        return new Response(JSON.stringify({ configured: true, link: linked ? { number: '+491701234567', linked_at: '2026-11-27T10:00:00Z' } : null }), { status: 200 });
      if (url.endsWith('/me/signal') && method === 'POST') return new Response(JSON.stringify({ expires_at: '2026-11-27T10:10:00Z' }), { status: 202 });
      if (url.endsWith('/me/signal/confirm')) {
        linked = true;
        return new Response(JSON.stringify({ link: { number: '+491701234567', linked_at: '2026-11-27T10:00:00Z' } }), { status: 200 });
      }
      return new Response('{}', { status: 200 });
    })
  );
  render(SignalSettings);
  await fireEvent.input(await screen.findByLabelText('Deine Signal-Nummer'), { target: { value: '+49 170 1234567' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Code senden' }));
  await fireEvent.input(await screen.findByLabelText('Bestätigungscode'), { target: { value: '123456' } });
  await fireEvent.click(screen.getByRole('button', { name: 'Bestätigen' }));
  await waitFor(() => expect(screen.getByText('Verknüpft mit +491701234567')).toBeTruthy());
  expect(calls.find((c) => c.url.endsWith('/me/signal') && c.method === 'POST')!.body).toEqual({ number: '+49 170 1234567' });
  expect(calls.find((c) => c.url.endsWith('/confirm'))!.body).toEqual({ code: '123456' });
});
