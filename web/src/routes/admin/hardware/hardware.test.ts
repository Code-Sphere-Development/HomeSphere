// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

const matter = { ipv6: false, multicast: true, thread_route: false, border_routers: [], notes: ['hardware.matter.no_ipv6'] };
const report = (coordinators: unknown[]) => ({ coordinators, matter, checked_at: '2026-11-21T10:00:00Z' });

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

test('without a coordinator it shows the hint and the Matter note in plain text', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(report([])), { status: 200 })));
  render(Page);
  await waitFor(() => expect(screen.getByText('Kein Zigbee-Koordinator gefunden.')).toBeTruthy());
  expect(screen.getByText(/devices:/)).toBeTruthy();
  expect(screen.getByText(/keine IPv6-Adresse/)).toBeTruthy();
});

test('a found stick is activated with its path and adapter', async () => {
  const calls: { url: string; body: string }[] = [];
  const stick = { path: '/dev/serial/by-id/usb-x', adapter: 'zstack', name: 'Sonoff', kind: 'serial' };
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      if (init?.method === 'POST') {
        calls.push({ url, body: String(init.body) });
        return new Response(null, { status: 204 });
      }
      return new Response(JSON.stringify(report([stick])), { status: 200 });
    })
  );
  render(Page);
  await fireEvent.click(await screen.findByRole('button', { name: 'Zigbee aktivieren' }));
  await waitFor(() => expect(calls).toHaveLength(1));
  expect(calls[0].url).toBe('/api/v1/admin/hardware/activate-zigbee');
  expect(JSON.parse(calls[0].body)).toEqual({ path: stick.path, adapter: 'zstack' });
});

test('duplicate coordinators render (unique row keys) and an unknown adapter shows a dash', async () => {
  const net = { path: 'tcp://192.168.1.20:6638', adapter: '', name: 'SLZB-06', kind: 'network' };
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(report([net, { ...net }])), { status: 200 })));
  render(Page);
  await waitFor(() => expect(screen.getAllByText('SLZB-06')).toHaveLength(2));
  expect(screen.getAllByText('–')).toHaveLength(2);
});
