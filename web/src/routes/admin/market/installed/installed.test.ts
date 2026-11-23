// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { render, screen, waitFor } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import Page from './+page.svelte';

const inst = (id: string, name: string, extra: Record<string, unknown> = {}) => ({
  type: 'plugin',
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

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

test('updates first; update, rollback and remove offered per package; templates never roll back', async () => {
  const installed = [
    inst('alpha', 'Alpha'),
    inst('zeta', 'Zeta', { update_available: true, update_version: '2.0.0', previous_version: '0.9.0' }),
    { ...inst('tpl', 'Bad-Vorlage', { previous_version: '0.1.0' }), type: 'template' }
  ];
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ installed }), { status: 200 })));
  const { container } = render(Page);
  await waitFor(() => expect(screen.getByText('Zeta')).toBeTruthy());
  const names = [...container.querySelectorAll('tbody tr')].map((r) => r.querySelector('td a')?.textContent);
  expect(names).toEqual(['Zeta', 'Alpha', 'Bad-Vorlage']);
  expect(screen.getByRole('button', { name: 'Auf 2.0.0 aktualisieren' })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Zurück auf 0.9.0' })).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Zurück auf 0.1.0' })).toBeNull();
  expect(screen.getAllByRole('button', { name: 'Entfernen' })).toHaveLength(3);
  expect(screen.queryByRole('button', { name: /Alle aktualisieren/ })).toBeNull();
});
