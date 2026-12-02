// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import { get } from 'svelte/store';
import Page from './+page.svelte';

beforeEach(() => locale.set('de'));
afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

const BASE = {
  version: '0.6.0-dev+abc',
  agent: true,
  state: 'done',
  step: '',
  started_at: '2026-11-30T10:00:00Z',
  finished_at: '2026-11-30T10:05:00Z',
  checked_at: '2026-12-01T09:00:00Z',
  message: 'HomeSphere läuft mit smarthome:abc.',
  available: true,
  commits: [
    { repo: 'HomeSphere', sha: 'aaaaaaaaaaaa', date: '2026-11-28', subject: 'ältere Änderung' },
    { repo: 'HSP-Tuya', sha: 'bbbbbbbbbbbb', date: '2026-12-01', subject: 'neueste Änderung' },
    { repo: 'HomeSphere', sha: 'cccccccccccc', date: '2026-11-30', subject: 'mittlere Änderung' }
  ]
};

type Call = { method: string; url: string };

function stub(status: () => unknown, opts: { pingOk?: () => boolean; post?: (url: string) => Response } = {}) {
  const calls: Call[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ method, url });
      if (url.endsWith('/ping')) {
        if (opts.pingOk && !opts.pingOk()) throw new TypeError('network');
        return new Response('{}', { status: 200 });
      }
      if (url.endsWith('/admin/system/update') && method === 'GET') return new Response(JSON.stringify(status()), { status: 200 });
      if (method === 'POST') return opts.post?.(url) ?? new Response('{"accepted":true}', { status: 202 });
      return new Response('{}', { status: 200 });
    })
  );
  return calls;
}

test('shows version, last check, result and the new commits, newest first', async () => {
  stub(() => BASE);
  render(Page);
  await screen.findByText('0.6.0-dev+abc');
  expect(screen.getByText('erfolgreich')).toBeTruthy();
  expect(screen.getByText('HomeSphere läuft mit smarthome:abc.')).toBeTruthy();
  expect(screen.getByText('Es gibt neue Änderungen.')).toBeTruthy();
  const rows = screen.getAllByRole('row').slice(1);
  expect(rows.map((r) => within(r).getAllByRole('cell')[2].textContent)).toEqual(['neueste Änderung', 'mittlere Änderung', 'ältere Änderung']);
});

test('without the host service: a note, the buttons are disabled', async () => {
  stub(() => ({ ...BASE, agent: false, state: '', commits: [], available: false, checked_at: null, finished_at: null, message: '' }));
  render(Page);
  expect(await screen.findByText(/homesphere install-agent/)).toBeTruthy();
  expect((screen.getByRole('button', { name: 'Jetzt prüfen' }) as HTMLButtonElement).disabled).toBe(true);
  expect((screen.getByRole('button', { name: 'Jetzt aktualisieren' }) as HTMLButtonElement).disabled).toBe(true);
});

test('check: posts the request and says so', async () => {
  const calls = stub(() => BASE);
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Jetzt prüfen' }));
  await screen.findByText(/Die Prüfung läuft/);
  expect(calls.some((c) => c.method === 'POST' && c.url.endsWith('/admin/system/update/check'))).toBe(true);
});

test('update: confirmed in a dialog first, nothing is sent before', async () => {
  const calls = stub(() => BASE);
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Jetzt aktualisieren' }));
  const dialog = screen.getByRole('dialog');
  expect(within(dialog).getByText(/einige Minuten nicht erreichbar/)).toBeTruthy();
  expect(calls.some((c) => c.method === 'POST')).toBe(false);
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Abbrechen' }));
  expect(calls.some((c) => c.method === 'POST')).toBe(false);
});

test('update: shows the notice, pings every 5 s and reloads once the core answers again', async () => {
  const reload = vi.fn();
  vi.stubGlobal('location', { reload });
  let up = true;
  let state: Record<string, unknown> = BASE;
  const calls = stub(() => state, { pingOk: () => up });
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Jetzt aktualisieren' }));
  vi.useFakeTimers();
  await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Jetzt aktualisieren' }));
  await vi.waitFor(() => expect(calls.some((c) => c.method === 'POST' && c.url.endsWith('/admin/system/update'))).toBe(true));
  expect(await screen.findByText('HomeSphere wird aktualisiert')).toBeTruthy();

  // The host has started: the step shows.
  state = { ...BASE, state: 'running', step: 'build', finished_at: null };
  await vi.advanceTimersByTimeAsync(5000);
  expect(screen.getByText('Schritt: Image laden')).toBeTruthy();

  // The image is not published yet: the host waits for the GitHub workflow.
  state = { ...BASE, state: 'running', step: 'wait', finished_at: null };
  await vi.advanceTimersByTimeAsync(5000);
  expect(screen.getByText('Schritt: Warte auf Image aus GitHub')).toBeTruthy();

  // The core is stopped: pings fail, no reload.
  up = false;
  await vi.advanceTimersByTimeAsync(5000);
  await vi.advanceTimersByTimeAsync(5000);
  expect(reload).not.toHaveBeenCalled();
  expect(calls.filter((c) => c.url.endsWith('/ping')).length).toBe(4);

  // The core answers again: reload.
  up = true;
  await vi.advanceTimersByTimeAsync(5000);
  expect(reload).toHaveBeenCalledTimes(1);
});

test('update: an update that ends without stopping the core shows its result', async () => {
  let state: Record<string, unknown> = BASE;
  stub(() => state);
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Jetzt aktualisieren' }));
  vi.useFakeTimers();
  await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Jetzt aktualisieren' }));
  await screen.findByText('HomeSphere wird aktualisiert');
  state = { ...BASE, state: 'failed', message: 'git pull fehlgeschlagen', finished_at: '2026-12-01T10:00:00Z', started_at: '2026-12-01T10:00:00Z' };
  await vi.advanceTimersByTimeAsync(5000);
  vi.useRealTimers();
  await waitFor(() => expect(screen.queryByText('HomeSphere wird aktualisiert')).toBeNull());
  expect(screen.getByText('git pull fehlgeschlagen')).toBeTruthy();
});

test('a running update on load is followed at once', async () => {
  stub(() => ({ ...BASE, state: 'running', step: 'snapshot', finished_at: null }));
  render(Page);
  expect(await screen.findByText('HomeSphere wird aktualisiert')).toBeTruthy();
  expect(await screen.findByText('Schritt: Snapshot anlegen')).toBeTruthy();
});

test('a refused request shows its reason', async () => {
  stub(() => BASE, {
    post: () => new Response(JSON.stringify({ error: { code: 'busy', message: 'an update is already running' } }), { status: 409 })
  });
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Jetzt aktualisieren' }));
  await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Jetzt aktualisieren' }));
  expect(await screen.findByText('Es läuft bereits ein Update.')).toBeTruthy();
});

test('a request the host never picks up is reported after the wait', async () => {
  stub(() => BASE);
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Jetzt aktualisieren' }));
  vi.useFakeTimers();
  await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Jetzt aktualisieren' }));
  await screen.findByText('HomeSphere wird aktualisiert');
  // the status stays as it was (done, same end time) for longer than the pickup wait
  for (let i = 0; i < 64; i++) await vi.advanceTimersByTimeAsync(5000);
  vi.useRealTimers();
  expect(await screen.findByText(/noch nicht abgeholt/)).toBeTruthy();
  expect(screen.getByText(/noch nicht abgeholt/).textContent).toContain('homesphere install-agent');
  expect(screen.queryByText('HomeSphere wird aktualisiert')).toBeNull();
});

const CHANNELS = {
  channel_setting: 'stable',
  channel: 'stable',
  channel_pinned: false,
  current_version: '0.7.0',
  target: 'v0.8.0',
  latest_release: { tag: 'v0.8.0', date: '2026-11-30' },
  release_url: 'https://github.com/Code-Sphere-Development/HomeSphere/releases/tag/v0.8.0'
};

test('shows the channel, the latest release with its notes link and the target', async () => {
  stub(() => ({ ...BASE, ...CHANNELS }));
  render(Page);
  expect(await screen.findByText('Update-Kanal')).toBeTruthy();
  expect(screen.getByText('Stabil')).toBeTruthy();
  const link = screen.getByRole('link', { name: 'v0.8.0' }) as HTMLAnchorElement;
  expect(link.href).toBe(CHANNELS.release_url);
  expect(link.rel).toContain('noopener');
  expect(screen.getByText('Ziel')).toBeTruthy();
});

test('without a release the page says so and has no link', async () => {
  stub(() => ({ ...BASE, ...CHANNELS, latest_release: null, release_url: '', target: '', available: false, commits: [] }));
  render(Page);
  expect(await screen.findByText('Noch kein Release veröffentlicht.')).toBeTruthy();
  expect(screen.queryByRole('link')).toBeNull();
});

test('texts exist in English too', async () => {
  locale.set('en');
  stub(() => ({ ...BASE, ...CHANNELS, channel_setting: 'beta', channel: 'beta' }));
  render(Page);
  expect(await screen.findByText('Update channel')).toBeTruthy();
  expect(screen.getByText('Beta')).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Change channel' })).toBeTruthy();
  expect(screen.getByText('Latest release')).toBeTruthy();
});

test('change channel: a modal explains both, saving puts the choice', async () => {
  const bodies: unknown[] = [];
  const calls = stub(() => ({ ...BASE, ...CHANNELS }));
  const inner = globalThis.fetch;
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    if (init?.method === 'PUT') bodies.push(JSON.parse(String(init.body)));
    return inner(url, init);
  });
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Kanal ändern' }));
  const dialog = screen.getByRole('dialog');
  expect(within(dialog).getByText(/kann aber instabil sein/)).toBeTruthy();
  expect(within(dialog).getByText(/Folgt den veröffentlichten Releases/)).toBeTruthy();
  expect((within(dialog).getByRole('radio', { name: /Stabil/ }) as HTMLInputElement).checked).toBe(true);
  await fireEvent.click(within(dialog).getByRole('radio', { name: /Beta/ }));
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Speichern' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  expect(bodies).toEqual([{ channel: 'beta' }]);
  expect(calls.length).toBeGreaterThan(0);
});

test('change channel: cancel sends nothing', async () => {
  const calls = stub(() => ({ ...BASE, ...CHANNELS }));
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Kanal ändern' }));
  await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Abbrechen' }));
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(calls.some((c) => c.method === 'PUT')).toBe(false);
});

test('a channel pinned by the host: hint, the button is disabled and the host channel shows', async () => {
  stub(() => ({ ...BASE, ...CHANNELS, channel_setting: 'stable', channel: 'beta', channel_pinned: true }));
  render(Page);
  expect(await screen.findByText(/auf dem Server festgelegt/)).toBeTruthy();
  expect((screen.getByRole('button', { name: 'Kanal ändern' }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.getByText('Beta')).toBeTruthy();
});

test('a chosen channel the host has not applied yet is announced', async () => {
  stub(() => ({ ...BASE, ...CHANNELS, channel_setting: 'beta', channel: 'stable' }));
  render(Page);
  expect(await screen.findByText(/Gilt ab der nächsten Prüfung/)).toBeTruthy();
});

test('a note of the host and a blocked release are shown', async () => {
  stub(() => ({ ...BASE, ...CHANNELS, available: false, target: '', needs_attention: 'Release v0.9.0 liegt nicht auf dem laufenden Stand (älterer Commit) – nicht installiert', blocked_release: 'v0.9.0' }));
  render(Page);
  const note = await screen.findByText(/nicht installiert/);
  expect(note.closest('[role="alert"]')).toBeTruthy();
  expect(screen.getByText('Bitte prüfen:')).toBeTruthy();
  expect(screen.getByText('Nicht installiertes Release')).toBeTruthy();
  expect(screen.getByText('v0.9.0')).toBeTruthy();
});

test('the note labels exist in English', async () => {
  locale.set('en');
  stub(() => ({ ...BASE, ...CHANNELS, needs_attention: 'Release-Tag v1.0.0 wurde auf GitHub verschoben', blocked_release: 'v1.0.0' }));
  render(Page);
  expect(await screen.findByText('Please check:')).toBeTruthy();
  expect(screen.getByText('Release not installed')).toBeTruthy();
});

test('the page keeps the badge store in step with the status', async () => {
  const { systemUpdateAvailable } = await import('$lib/systemUpdate');
  stub(() => BASE);
  render(Page);
  await screen.findByText('0.6.0-dev+abc');
  expect(get(systemUpdateAvailable)).toBe(1);
});
