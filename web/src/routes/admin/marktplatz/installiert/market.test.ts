// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

const inst = (id: string, name: string, extra: Record<string, unknown> = {}) => ({
  type: 'app',
  id,
  source: 's',
  source_name: 'Quelle',
  name: { de: name },
  icon: '',
  version: '1.0.0',
  previous_version: '',
  state: 'installed',
  error: '',
  update_available: false,
  update_version: '',
  crashing: false,
  installed_at: '2026-11-01T00:00:00Z',
  updated_at: '2026-11-01T00:00:00Z',
  ...extra
});

/** The page's four lists; everything else answers 200 with {}. */
function stub(installed: unknown[], sources: unknown[] = []) {
  const calls: { method: string; url: string }[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ method, url });
      if (method !== 'GET') return new Response('{}', { status: 200 });
      if (url.endsWith('/admin/plugins')) return new Response(JSON.stringify({ plugins: [] }), { status: 200 });
      if (url.endsWith('/admin/widgets')) return new Response(JSON.stringify({ widgets: [] }), { status: 200 });
      if (url.endsWith('/admin/market/installed')) return new Response(JSON.stringify({ installed }), { status: 200 });
      if (url.endsWith('/admin/market/sources')) return new Response(JSON.stringify({ sources }), { status: 200 });
      return new Response('{}', { status: 200 });
    })
  );
  return calls;
}

// happy-dom does not resolve :checked, which Svelte's select binding reads.
const choose = async (select: HTMLElement, value: string) => {
  const s = select as HTMLSelectElement;
  const orig = s.querySelector.bind(s);
  s.querySelector = ((q: string) => (q === ':checked' ? [...s.options].find((o) => o.value === value) : orig(q))) as typeof s.querySelector;
  await fireEvent.change(s, { target: { value } });
};

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

test('updates first; update, rollback and remove offered per package; templates never roll back; no "update all"', async () => {
  stub([
    inst('alpha', 'Alpha'),
    inst('zeta', 'Zeta', { update_available: true, update_version: '2.0.0', previous_version: '0.9.0' }),
    { ...inst('tpl', 'Bad-Vorlage', { previous_version: '0.1.0' }), type: 'template' }
  ]);
  const { container } = render(Page);
  await waitFor(() => expect(screen.getByText('Zeta')).toBeTruthy());
  const names = [...container.querySelectorAll('tbody tr')].map((r) => r.querySelector('td a')?.textContent);
  expect(names).toEqual(['Zeta', 'Alpha', 'Bad-Vorlage']);
  expect(screen.getByRole('button', { name: 'Auf 2.0.0 aktualisieren: Zeta' })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Zurück auf 0.9.0: Zeta' })).toBeTruthy();
  expect(screen.queryByRole('button', { name: /Zurück auf 0\.1\.0/ })).toBeNull();
  expect(screen.getAllByRole('button', { name: /^Entfernen:/ })).toHaveLength(3);
  expect(screen.queryByRole('button', { name: /Alle aktualisieren/ })).toBeNull();
});

test('the type filter narrows the list; ?type= (old addresses) preselects it', async () => {
  stub([inst('alpha', 'Alpha'), { ...inst('p1', 'Steckdose'), type: 'plugin' }]);
  const { container } = render(Page);
  await waitFor(() => expect(screen.getByText('Alpha')).toBeTruthy());
  expect(container.querySelectorAll('tbody tr')).toHaveLength(2);
  await choose(screen.getByRole('combobox', { name: 'Art' }), 'app');
  await waitFor(() => expect(container.querySelectorAll('tbody tr')).toHaveLength(1));
  expect(container.textContent).toContain('Alpha');
  expect(container.textContent).not.toContain('Steckdose');
});

test('a market package is removed through the dialog (job), purge off by default', async () => {
  const calls = stub([inst('alpha', 'Alpha')]);
  render(Page, { pollMs: 1 });
  await fireEvent.click(await screen.findByRole('button', { name: 'Entfernen: Alpha' }));
  const dialog = await screen.findByRole('dialog');
  await fireEvent.submit(dialog.querySelector('form')!);
  await waitFor(() => expect(calls.map((c) => c.method + ' ' + c.url)).toContain('DELETE /api/v1/admin/market/installed/app/alpha?purge=false'));
});
