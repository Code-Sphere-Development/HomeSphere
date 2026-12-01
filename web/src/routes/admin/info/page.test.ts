// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

const INFO = {
  core: {
    version: '0.6.0-dev',
    commit: 'abc123def456',
    go_version: 'go1.27.4',
    started_at: '2026-12-01T08:00:00Z',
    uptime_seconds: 93784,
    data_dir: '/data',
    plugin_isolation: true,
    dev: false
  },
  environment: {
    os: 'Debian GNU/Linux 12',
    kernel: 'Linux 6.1.0',
    arch: 'amd64',
    hostname: 'hs-box',
    container: { detected: true, runtime: 'docker' },
    virtualization: { kind: 'vm', technology: 'Proxmox (KVM/QEMU)' },
    cpu: { model: 'Test CPU', cores: 4 },
    memory_bytes: 4 * 1024 ** 3
  },
  installation: {
    method: 'container',
    env: [
      { name: 'SMARTHOME_LISTEN', value: ':8080' },
      { name: 'SMARTHOME_APP_PORTS', value: '8100-8199' }
    ],
    update_agent: { present: false, checked_at: null },
    plugins: 5,
    plugins_enabled: 3,
    devices: 12,
    capabilities: 40,
    db_bytes: 2 * 1024 ** 2
  }
};

function stub(body: unknown = INFO) {
  const calls: string[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      calls.push(url);
      return new Response(JSON.stringify(body), { status: 200 });
    })
  );
  return calls;
}

test('shows the three cards with the detected values', async () => {
  const calls = stub();
  render(Page);
  await screen.findByText('0.6.0-dev (abc123def456)');
  expect(calls.some((u) => u.endsWith('/admin/system/info'))).toBe(true);
  expect(screen.getByRole('heading', { name: 'HomeSphere' })).toBeTruthy();
  expect(screen.getByRole('heading', { name: 'Umgebung' })).toBeTruthy();
  expect(screen.getByRole('heading', { name: 'Installation' })).toBeTruthy();
  expect(screen.getByText('1 d 2 h 3 min')).toBeTruthy();
  expect(screen.getByText('ja (Docker)')).toBeTruthy();
  expect(screen.getByText('virtuelle Maschine (Proxmox (KVM/QEMU))')).toBeTruthy();
  expect(screen.getByText('3 aktiv', { exact: false })).toBeTruthy();
  expect(screen.getByText('nicht installiert')).toBeTruthy();
  expect(screen.getByText('noch keine')).toBeTruthy();
});

test('copy: puts all info as plain text on the clipboard', async () => {
  stub();
  const writeText = vi.fn(async (_: string) => {});
  vi.stubGlobal('navigator', { clipboard: { writeText } });
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Kopieren' }));
  await screen.findByText(/in die Zwischenablage kopiert/);
  const text = writeText.mock.calls[0][0];
  expect(text).toContain('Version des Kerns: 0.6.0-dev (abc123def456)');
  expect(text).toContain('Hostname: hs-box');
  expect(text).toContain('SMARTHOME_APP_PORTS: 8100-8199');
  expect(text.indexOf('SMARTHOME_APP_PORTS')).toBeLessThan(text.indexOf('SMARTHOME_LISTEN'));
});

test('copy failure is reported', async () => {
  stub();
  vi.stubGlobal('navigator', { clipboard: { writeText: vi.fn(async () => Promise.reject(new Error('denied'))) } });
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Kopieren' }));
  expect(await screen.findByText(/Kopieren fehlgeschlagen/)).toBeTruthy();
});
