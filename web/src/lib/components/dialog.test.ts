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

test('sheet: nur auf Wunsch als Blatt von unten, sonst unverändert', () => {
  const a = render(Dialog, { title: 'Titel', oncancel: () => {}, children: body });
  expect(screen.getByRole('dialog').classList.contains('sheet')).toBe(false);
  a.unmount();
  render(Dialog, { title: 'Titel', oncancel: () => {}, children: body, sheet: true });
  expect(screen.getByRole('dialog').classList.contains('sheet')).toBe(true);
});

test('mit titleContent ersetzt es den Überschrifttext, der Dialogname kommt aus aria-label', () => {
  const tc = createRawSnippet(() => ({ render: () => '<a href="/x">Titel</a>' }));
  render(Dialog, { title: 'Titel', titleContent: tc, oncancel: () => {}, children: body });
  expect(screen.getByRole('dialog', { name: 'Titel' })).toBeTruthy();
  expect(screen.getByRole('link').getAttribute('href')).toBe('/x');
});
