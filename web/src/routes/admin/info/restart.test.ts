// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

beforeEach(() => locale.set('de'));
afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

const INFO = {
  core: {
    version: '0.6.0-dev',
    go_version: 'go1.27.4',
    started_at: '2026-12-01T08:00:00Z',
    uptime_seconds: 100,
    data_dir: '/data',
    plugin_isolation: true,
    dev: false
  },
  environment: {
    arch: 'amd64',
    container: { detected: true, runtime: 'docker' },
    virtualization: { kind: 'none' },
    cpu: { cores: 4 },
    memory_bytes: 0
  },
  installation: {
    method: 'container',
    env: [],
    update_agent: { present: false, checked_at: null },
    plugins: 1,
    plugins_enabled: 1,
    devices: 1,
    capabilities: 1
  }
};

const BUTTON = 'HomeSphere neu starten';

function stub(opts: { restarting?: boolean; core?: unknown; up?: () => boolean } = {}) {
  const calls: { method: string; url: string }[] = [];
  const up = opts.up ?? (() => true);
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      calls.push({ method: init?.method ?? 'GET', url });
      if (url.endsWith('/admin/system/info')) return new Response(JSON.stringify(opts.core ?? INFO), { status: 200 });
      if (url.endsWith('/admin/system/restart')) return new Response(JSON.stringify({ restarting: opts.restarting ?? true }), { status: 202 });
      if (url.endsWith('/auth/state')) {
        if (!up()) throw new TypeError('network down');
        return new Response('{}', { status: 200 });
      }
      return new Response('{}', { status: 200 });
    })
  );
  return calls;
}

const restartPosts = (calls: { method: string; url: string }[]) => calls.filter((c) => c.method === 'POST' && c.url.endsWith('/admin/system/restart'));

async function confirmRestart() {
  await fireEvent.click(screen.getByRole('button', { name: BUTTON }));
  await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: BUTTON }));
}

test('restart: only after the confirmation dialog, which names the downtime', async () => {
  const calls = stub();
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: BUTTON }));
  const dialog = screen.getByRole('dialog');
  expect(within(dialog).getByText(/einige Sekunden nicht erreichbar/)).toBeTruthy();
  expect(within(dialog).getByText(/Automationen laufen in dieser Zeit nicht/)).toBeTruthy();
  expect(restartPosts(calls)).toHaveLength(0);
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Abbrechen' }));
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(restartPosts(calls)).toHaveLength(0);
});

test('restart: POSTs, waits until the core answers again, then reloads', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'Date'] });
  let polls = 0;
  const reload = vi.fn();
  vi.stubGlobal('location', { reload });
  const calls = stub({ up: () => ++polls > 3 }); // down for the first three probes
  render(Page);
  await vi.advanceTimersByTimeAsync(0);
  await confirmRestart();
  await vi.advanceTimersByTimeAsync(0);
  expect(restartPosts(calls)).toHaveLength(1);
  expect(screen.getByText('Startet neu …')).toBeTruthy();
  expect(reload).not.toHaveBeenCalled();
  await vi.advanceTimersByTimeAsync(2000 * 4 + 100);
  expect(reload).toHaveBeenCalledTimes(1);
});

test('restart: a core that stays away for two minutes ends in an error naming the server', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'Date'] });
  const reload = vi.fn();
  vi.stubGlobal('location', { reload });
  stub({ up: () => false });
  render(Page);
  await vi.advanceTimersByTimeAsync(0);
  await confirmRestart();
  await vi.advanceTimersByTimeAsync(117000);
  expect(screen.getByText('Startet neu …')).toBeTruthy();
  await vi.advanceTimersByTimeAsync(6000);
  expect(screen.getByText(/nicht erreichbar\. Bitte prüfe den Server/)).toBeTruthy();
  expect(reload).not.toHaveBeenCalled();
});

test('restart: without an automatic restart the page says so and does not wait', async () => {
  const calls = stub({ restarting: false });
  render(Page);
  await screen.findByRole('button', { name: BUTTON });
  await confirmRestart();
  expect(await screen.findByText(/Starte HomeSphere von Hand neu/)).toBeTruthy();
  expect(calls.some((c) => c.url.endsWith('/auth/state'))).toBe(false);
});

test('restart: the dialog warns in development mode', async () => {
  stub({ core: { ...INFO, core: { ...INFO.core, dev: true } } });
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: BUTTON }));
  expect(within(screen.getByRole('dialog')).getByText(/Entwicklungsmodus/)).toBeTruthy();
});
