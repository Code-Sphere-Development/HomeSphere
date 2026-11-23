// @vitest-environment happy-dom
import { expect, test } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import BottomBar from './BottomBar.svelte';

locale.set('de');

const entry = (href: string, label: string, updates?: number) => ({ href, label, icon: 'M0 0', ...(updates ? { updates } : {}) });

test('the bottom bar shows the available updates on Verwaltung, like the sidebar', () => {
  render(BottomBar, { props: { entries: [entry('/d/a', 'A'), entry('/admin', 'Verwaltung', 3), entry('/settings', 'Einstellungen')], path: '/d/a' } });
  const count = screen.getByRole('img', { name: '3 Updates' });
  expect(count.textContent).toBe('3');
  expect(count.closest('a')?.getAttribute('href')).toBe('/admin');
});

test('updates of an entry behind "Mehr" are counted on its button', () => {
  const entries = [entry('/d/a', 'A'), entry('/d/b', 'B'), entry('/d/c', 'C'), entry('/d/d', 'D'), entry('/d/e', 'E'), entry('/admin', 'Verwaltung', 1)];
  render(BottomBar, { props: { entries, path: '/d/a' } });
  const count = screen.getByRole('img', { name: '1 Update' });
  expect(count.closest('button')).not.toBeNull();
});
