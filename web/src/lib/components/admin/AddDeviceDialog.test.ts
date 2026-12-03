// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import AddDeviceDialog from './AddDeviceDialog.svelte';

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const opt = (id: string, title: string, status: string, href: string, extra: Record<string, string> = {}) => ({
  id,
  plugin_id: id,
  title: { de: title, en: title },
  description: { de: `Über ${title}`, en: `Via ${title}` },
  icon: 'mdi:zigbee',
  href,
  status,
  plugin_status: status === 'disabled' ? 'disabled' : 'ready',
  reason: '',
  ...extra
});
let options: unknown[];
let urls: string[];

beforeEach(() => {
  locale.set('de');
  urls = [];
  options = [
    opt('zigbee', 'Zigbee-Gerät koppeln', 'ready', '/p/zigbee/pair?from=add'),
    opt('matter', 'Matter-Gerät hinzufügen', 'not_ready', '/p/matter/matter?from=add', { plugin_status: 'backoff', reason: 'kein Border Router' }),
    opt('simulator', 'Simulator-Gerät', 'ready', '/p/simulator/control?from=add'),
    opt('hue', 'Philips Hue Bridge verbinden', 'disabled', '/admin/plugins')
  ];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      urls.push(url);
      return json({ options });
    })
  );
});
afterEach(() => vi.unstubAllGlobals());

test('groups the integrations (network first), with status in words and links to their add pages', async () => {
  render(AddDeviceDialog, { oncancel: () => {} });
  const region = await screen.findByRole('region', { name: 'Integrationen zum Hinzufügen' });
  expect(urls).toEqual(['/api/v1/admin/add-device-options']);
  expect(within(region).getAllByRole('heading', { level: 3 }).map((h) => h.textContent)).toEqual(['Funk & Netzwerk', 'Integrationen', 'Nicht aktiv']);
  const links = within(region).getAllByRole('link');
  expect(links.map((a) => [a.querySelector('.name')!.textContent, a.getAttribute('href')])).toEqual([
    ['Matter-Gerät hinzufügen', '/p/matter/matter?from=add'],
    ['Zigbee-Gerät koppeln', '/p/zigbee/pair?from=add'],
    ['Simulator-Gerät', '/p/simulator/control?from=add'],
    ['Philips Hue Bridge verbinden', '/admin/plugins']
  ]);
  expect(links[0].textContent).toContain('Nicht bereit – wartet auf Neustart');
  expect(links[0].textContent).toContain('kein Border Router');
  expect(links[1].textContent).toContain('Bereit');
  expect(links[3].textContent).toContain('Integration nicht aktiv – aktivieren');
  expect(screen.getByRole('link', { name: 'Integration aus dem Marktplatz holen' }).getAttribute('href')).toBe('/admin/marktplatz/entdecken?type=plugin');
});

test('search narrows the list; no match says so; close cancels', async () => {
  const oncancel = vi.fn();
  render(AddDeviceDialog, { oncancel });
  await screen.findByRole('region');
  await fireEvent.input(screen.getByLabelText('Integration suchen'), { target: { value: 'hue' } });
  const region = screen.getByRole('region');
  expect(within(region).getAllByRole('link').map((a) => a.getAttribute('href'))).toEqual(['/admin/plugins']);
  expect(within(region).getAllByRole('heading', { level: 3 }).map((h) => h.textContent)).toEqual(['Nicht aktiv']);
  await fireEvent.input(screen.getByLabelText('Integration suchen'), { target: { value: 'xyz' } });
  expect(screen.getByRole('status').textContent).toBe('Keine Integration passt zu „xyz“.');
  await fireEvent.click(screen.getAllByRole('button', { name: 'Schließen' }).at(-1)!);
  expect(oncancel).toHaveBeenCalled();
});

test('without entries or on an error it says so', async () => {
  options = [];
  const { unmount } = render(AddDeviceDialog, { oncancel: () => {} });
  expect(await screen.findByText('Keine Integration bietet das Hinzufügen von Geräten an.')).toBeTruthy();
  unmount();
  vi.stubGlobal('fetch', vi.fn(async () => json({ error: { code: 'internal', message: 'kaputt' } }, 500)));
  render(AddDeviceDialog, { oncancel: () => {} });
  await waitFor(() => expect(screen.getByRole('alert')).toBeTruthy());
});
