// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import type { MarketPackage } from '$lib/market';
import InstallConfirm from './InstallConfirm.svelte';

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

const pkg = { source: 'src', source_name: 'Test-Quelle', source_key_id: 'feedfacecafebeef', type: 'plugin', id: 'demo', name: { de: 'Demo' } } as unknown as MarketPackage;

test('confirmation lists actions with levels, network access and origin; installs only on confirm', async () => {
  const summary = {
    version: '1.2.0',
    pages: [{ id: 'main', title: { de: 'Übersicht' } }],
    widgets: [],
    actions: [{ id: 'toggle', min: 'control' }, { id: 'reset', min: 'admin' }],
    mqtt_topics: ['demo/#'],
    runtime: 'binary',
    needs: []
  };
  const f = vi.fn(async () => new Response(JSON.stringify({ summary }), { status: 200 }));
  vi.stubGlobal('fetch', f);
  const onconfirm = vi.fn();
  render(InstallConfirm, { pkg, version: '1.2.0', onconfirm, oncancel: () => {} });
  expect(screen.getByRole('button', { name: 'Installieren' }).hasAttribute('disabled')).toBe(true);
  await waitFor(() => expect(screen.getByText('toggle')).toBeTruthy());
  expect(JSON.parse(String((f.mock.calls[0] as unknown[])[1] && ((f.mock.calls[0] as unknown[])[1] as RequestInit).body))).toMatchObject({ dry_run: true, version: '1.2.0' });
  expect(screen.getByText('Stufe: Steuern')).toBeTruthy();
  expect(screen.getByText('Stufe: Administrator')).toBeTruthy();
  expect(screen.getByText('Übersicht')).toBeTruthy();
  expect(screen.getByText('demo/#')).toBeTruthy();
  expect(screen.getByText('Plugins haben Netzwerkzugriff.')).toBeTruthy();
  expect(screen.getByText('Herkunft: Test-Quelle, Schlüssel feedfacecafebeef')).toBeTruthy();
  await fireEvent.click(screen.getByRole('button', { name: 'Installieren' }));
  expect(onconfirm).toHaveBeenCalledOnce();
});
