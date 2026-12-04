// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import HADashboards from './HADashboards.svelte';

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

const list = {
  available: true,
  reason: '',
  dashboards: [
    { url_path: 'uebersicht', title: 'Übersicht', mode: 'storage', default: false, error: '', views: 2 },
    { url_path: '', title: 'Home Assistant', mode: 'storage', default: true, error: '', views: 1 },
    { url_path: 'yaml', title: 'YAML', mode: 'yaml', default: false, error: 'unavailable', views: 0 }
  ]
};
const preview = {
  title: 'Übersicht (Import)',
  counts: { adopted: 1, replaced: 1, impossible: 1 },
  widgets: 2,
  tabs: [],
  layout: {},
  items: [
    { view: 'V', path: 'a', card: 'tile · light.x', status: 'adopted', widget: 'light' },
    { view: 'V', path: 'b', card: 'custom:fancy-card', status: 'impossible', code: 'unsupported_card', detail: 'custom:fancy-card' },
    { view: 'V', path: 'c', card: 'glance', status: 'replaced', code: 'shows_all', detail: 'opening_list', widget: 'opening_list' }
  ]
};

test('lists the dashboards (default first), previews one with the report and creates it after a confirmation', async () => {
  const calls: { method: string; url: string; body?: string }[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init: RequestInit) => {
      calls.push({ method: init.method ?? 'GET', url, body: init.body as string | undefined });
      if (url.endsWith('/preview')) return json(preview);
      if (init.method === 'POST') return json({ dashboard: { id: 'd1', slug: 'uebersicht-import', title: 'Übersicht (Import)' }, items: preview.items, counts: preview.counts }, 201);
      return json(list);
    })
  );
  render(HADashboards);
  await screen.findByText('Home Assistant (Standard)');
  const rows = screen.getAllByRole('row').slice(1);
  expect(within(rows[0]).getByText('Home Assistant (Standard)')).toBeTruthy();
  // The YAML dashboard HA cannot deliver is not importable.
  const yaml = rows.find((r) => within(r).queryByText('YAML'))!;
  expect((within(yaml).getByRole('button', { name: 'Vorschau' }) as HTMLButtonElement).disabled).toBe(true);

  const row = rows.find((r) => within(r).queryByText('Übersicht'))!;
  await fireEvent.click(within(row).getByRole('button', { name: 'Vorschau' }));
  await screen.findByText('Vorschau: Übersicht (Import)');
  expect(JSON.parse(calls[1].body!)).toEqual({ url_path: 'uebersicht' });
  expect(screen.getByText(/1 übernommen, 1 ersetzt, 1 nicht möglich/)).toBeTruthy();
  // The report: not possible first.
  const report = screen.getByRole('table', { name: 'Bericht je Karte' });
  const lines = within(report).getAllByRole('row').slice(1);
  expect(within(lines[0]).getByText('nicht möglich')).toBeTruthy();
  expect(lines[0].textContent).toContain('custom:fancy-card');

  await fireEvent.click(screen.getByRole('button', { name: 'Als neues Dashboard anlegen' }));
  const dialog = await screen.findByRole('dialog');
  // Nothing is created before the confirmation.
  expect(calls.filter((c) => c.method === 'POST' && !c.url.endsWith('/preview'))).toHaveLength(0);
  await fireEvent.click(within(dialog).getByRole('button', { name: 'Als neues Dashboard anlegen' }));
  await waitFor(() => expect(screen.getByRole('link', { name: 'Dashboard öffnen' }).getAttribute('href')).toBe('/d/uebersicht-import'));
  expect(JSON.parse(calls[calls.length - 1].body!)).toEqual({ url_path: 'uebersicht' });
});

test('without a running bridge it shows the reason', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => json({ available: false, reason: 'not_running', dashboards: [] })));
  render(HADashboards);
  await screen.findByText(/läuft aber gerade nicht/);
  expect(screen.getByRole('link', { name: 'Zu den Plugins' })).toBeTruthy();
});
