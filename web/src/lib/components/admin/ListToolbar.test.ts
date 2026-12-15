// @vitest-environment happy-dom
import { beforeEach, expect, test } from 'vitest';
import { createRawSnippet } from 'svelte';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import ListToolbar from './ListToolbar.svelte';

beforeEach(() => locale.set('de'));

const snip = (html: string) => createRawSnippet(() => ({ render: () => html }));

test('the search field has a "… suchen" placeholder, a label for screen readers and a magnifier', () => {
  const { container } = render(ListToolbar, { placeholder: 'Geräte suchen' });
  const input = screen.getByRole('searchbox', { name: 'Suche' }) as HTMLInputElement;
  expect(input.placeholder).toBe('Geräte suchen');
  // the label text is there for assistive technology only (sr-only), the magnifier is decorative
  expect(container.querySelector('label .sr')!.textContent).toBe('Suche');
  expect(container.querySelector('svg[aria-hidden="true"]')).toBeTruthy();
});

test('the query is bound: typing changes it', async () => {
  let value = '';
  render(ListToolbar, {
    placeholder: 'Geräte suchen',
    get value() {
      return value;
    },
    set value(v: string) {
      value = v;
    }
  });
  await fireEvent.input(screen.getByRole('searchbox'), { target: { value: 'lampe' } });
  expect(value).toBe('lampe');
});

test('filters and sort render right of the search, in this order', () => {
  const { container } = render(ListToolbar, { placeholder: 'x', filters: snip('<span id="f">F</span>'), sort: snip('<span id="s">S</span>') });
  expect([...container.querySelector('.tools')!.children].map((c) => c.id)).toEqual(['f', 's']);
  expect(screen.queryByRole('searchbox')).toBeTruthy();
});

test('search=false leaves only the slots', () => {
  render(ListToolbar, { placeholder: 'x', search: false, filters: snip('<span>F</span>') });
  expect(screen.queryByRole('searchbox')).toBeNull();
  expect(screen.getByText('F')).toBeTruthy();
});
