// @vitest-environment happy-dom
import { createRawSnippet } from 'svelte';
import { beforeEach, expect, test, vi } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';

const state = vi.hoisted(() => ({ page: { url: new URL('http://x/admin/marktplatz/installiert') } }));
vi.mock('$app/state', () => state);

import Layout from './+layout.svelte';

const body = createRawSnippet(() => ({ render: () => '<p>Inhalt</p>' }));
const at = (path: string) => (state.page.url = new URL('http://x' + path));

beforeEach(() => locale.set('de'));

test('the three tabs Installiert, Entdecken, Quellen under the title "Marktplatz"', () => {
  at('/admin/marktplatz/installiert');
  render(Layout, { children: body });
  expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('Marktplatz');
  const nav = screen.getByRole('navigation', { name: 'Marktplatz' });
  const links = [...nav.querySelectorAll('a')];
  expect(links.map((a) => [a.textContent, a.getAttribute('href')])).toEqual([
    ['Installiert', '/admin/marktplatz/installiert'],
    ['Entdecken', '/admin/marktplatz/entdecken'],
    ['Quellen', '/admin/marktplatz/quellen']
  ]);
  expect(links.map((a) => a.getAttribute('aria-current'))).toEqual(['page', null, null]);
  expect(screen.getByText('Inhalt')).toBeTruthy();
});

test('the current tab is marked on every tab', () => {
  for (const [path, index] of [
    ['/admin/marktplatz/entdecken', 1],
    ['/admin/marktplatz/quellen', 2]
  ] as const) {
    at(path);
    const { unmount } = render(Layout, { children: body });
    const links = [...screen.getByRole('navigation', { name: 'Marktplatz' }).querySelectorAll('a')];
    expect(links.findIndex((a) => a.getAttribute('aria-current') === 'page')).toBe(index);
    unmount();
  }
});

test('a package page below Entdecken has no tab row of its own (it has its heading and back link)', () => {
  at('/admin/marktplatz/entdecken/official/widget/clock');
  render(Layout, { children: body });
  expect(screen.queryByRole('navigation', { name: 'Marktplatz' })).toBeNull();
  expect(screen.queryByRole('heading', { level: 1 })).toBeNull();
  expect(screen.getByText('Inhalt')).toBeTruthy();
});
