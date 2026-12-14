// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

vi.mock('$app/state', () => ({ page: { params: { id: 'matter' }, url: new URL('http://x/admin/plugins/matter') } }));

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

function stub(opts: { enabled: boolean; restart?: () => Response }) {
  const calls: { method: string; url: string }[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ method, url });
      if (url.endsWith('/config-schema')) return json({ schema: { type: 'object', properties: {} } });
      if (url.endsWith('/config')) return json({});
      if (url.endsWith('/admin/plugins')) return json({ plugins: [{ id: 'matter', name: { de: 'Matter', en: 'Matter' }, enabled: opts.enabled, status: 'ready' }] });
      if (url.endsWith('/matter/restart')) return opts.restart ? opts.restart() : json({ id: 'matter', status: 'starting' }, 202);
      return json({});
    })
  );
  return calls;
}

const restarts = (calls: { method: string; url: string }[]) => calls.filter((c) => c.method === 'POST' && c.url.endsWith('/admin/plugins/matter/restart'));

test('restart: asks in a dialog first, then POSTs and shows the status', async () => {
  const calls = stub({ enabled: true });
  render(Page);
  const button = await screen.findByRole('button', { name: 'Neu starten' });
  expect((button as HTMLButtonElement).disabled).toBe(false);
  await fireEvent.click(button);
  const dialog = screen.getByRole('dialog');
  expect(within(dialog).getByText(/Matter/)).toBeTruthy();
  expect(restarts(calls)).toHaveLength(0);

  await fireEvent.click(within(dialog).getByRole('button', { name: 'Abbrechen' }));
  expect(restarts(calls)).toHaveLength(0);

  await fireEvent.click(screen.getByRole('button', { name: 'Neu starten' }));
  await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Neu starten' }));
  expect(await screen.findByText(/Neustart ausgelöst/)).toBeTruthy();
  expect(restarts(calls)).toHaveLength(1);
  // The state is loaded again afterwards.
  await waitFor(() => expect(calls.filter((c) => c.method === 'GET' && c.url.endsWith('/admin/plugins')).length).toBeGreaterThanOrEqual(2));
});

test('restart: not possible for a disabled plugin', async () => {
  const calls = stub({ enabled: false });
  render(Page);
  const button = (await screen.findByRole('button', { name: 'Neu starten' })) as HTMLButtonElement;
  expect(button.disabled).toBe(true);
  await fireEvent.click(button);
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(restarts(calls)).toHaveLength(0);
  expect(screen.getByText(/deaktiviert und lässt sich nicht neu starten/)).toBeTruthy();
});

test('restart: a refused request is shown as an error', async () => {
  stub({ enabled: true, restart: () => json({ error: { code: 'conflict', message: 'the plugin is disabled' } }, 409) });
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Neu starten' }));
  await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Neu starten' }));
  expect((await screen.findAllByRole('alert')).length).toBeGreaterThan(0);
});
