// @vitest-environment happy-dom
import { afterEach, expect, test } from 'vitest';
import { cleanup, render, screen } from '@testing-library/svelte';
import { createRawSnippet } from 'svelte';
import Dialog from './Dialog.svelte';

afterEach(cleanup);
const body = createRawSnippet(() => ({ render: () => '<p>Inhalt</p>' }));

test('ohne titleContent bleibt der Titel reiner Text und benennt den Dialog', () => {
  render(Dialog, { title: 'Titel', oncancel: () => {}, children: body });
  expect(screen.getByRole('dialog', { name: 'Titel' })).toBeTruthy();
  expect(screen.getByRole('heading').textContent).toBe('Titel');
});

test('titleContent ersetzt den Text der Überschrift, der Dialogname bleibt aus der Überschrift', () => {
  const tc = createRawSnippet(() => ({ render: () => '<a href="/x">Titel</a>' }));
  render(Dialog, { title: 'Titel', titleContent: tc, oncancel: () => {}, children: body });
  expect(screen.getByRole('dialog', { name: 'Titel' })).toBeTruthy();
  expect(screen.getByRole('link').getAttribute('href')).toBe('/x');
});
