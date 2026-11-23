// @vitest-environment happy-dom
import { expect, test, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import ConfirmDialog from './controls/ConfirmDialog.svelte';
import BottomBar from './nav/BottomBar.svelte';
import Sidebar from './nav/Sidebar.svelte';

test('dialog keeps focus inside (Tab cycles) and Escape cancels', async () => {
  locale.set('de');
  const oncancel = vi.fn();
  render(ConfirmDialog, { message: 'Sicher?', onconfirm: () => {}, oncancel });
  const cancel = screen.getByRole('button', { name: 'Abbrechen' });
  const run = screen.getByRole('button', { name: 'Ausführen' });
  expect(document.activeElement).toBe(cancel); // the safe choice first
  run.focus();
  await fireEvent.keyDown(run, { key: 'Tab' });
  expect(document.activeElement).toBe(cancel);
  await fireEvent.keyDown(cancel, { key: 'Tab', shiftKey: true });
  expect(document.activeElement).toBe(run);
  await fireEvent.keyDown(run, { key: 'Escape' });
  expect(oncancel).toHaveBeenCalledTimes(1);
});

test('a dialog without footer still wraps its content in the padded body', () => {
  locale.set('de');
  render(ConfirmDialog, { message: 'Sicher?', onconfirm: () => {}, oncancel: () => {} });
  const body = screen.getByRole('dialog').querySelector(':scope > .body');
  expect(body).not.toBeNull();
  expect(body!.textContent).toContain('Sicher?');
  expect(body!.querySelector('button')).not.toBeNull();
});

test('"Mehr" sheet (four entries in the bar): focus moves in, Escape closes it and returns focus', async () => {
  locale.set('de');
  const entries = Array.from({ length: 7 }, (_, i) => ({ href: `/d/${i}`, label: `D${i}`, icon: '' }));
  render(BottomBar, { entries, path: '/d/0' });
  const more = screen.getByRole('button', { name: 'Mehr' });
  await fireEvent.click(more);
  expect(more.getAttribute('aria-expanded')).toBe('true');
  expect(document.activeElement).toBe(screen.getByRole('link', { name: 'D4' }));
  await fireEvent.keyDown(window, { key: 'Escape' });
  expect(screen.queryByRole('link', { name: 'D4' })).toBeNull();
  expect(document.activeElement).toBe(more);
});

test('compact sidebar: icons keep their names, the toggle unfolds and Escape folds', async () => {
  locale.set('de');
  const model = {
    main: [{ href: '/d/licht', label: 'Licht', icon: '' }],
    apps: [{ href: '/apps/a', label: 'Steuerpult', icon: '' }],
    tail: [{ href: '/settings', label: 'Einstellungen', icon: '' }]
  };
  render(Sidebar, { model, path: '/d/licht', compact: true });
  const nav = screen.getByRole('navigation', { name: 'Hauptnavigation' });
  expect(nav.classList.contains('icon-only')).toBe(true);
  expect(screen.getByRole('link', { name: 'Steuerpult' })).toBeTruthy();
  expect(screen.getByRole('link', { name: 'Licht' }).getAttribute('aria-current')).toBe('page');
  const toggle = screen.getByRole('button', { name: 'Navigation aufklappen' });
  await fireEvent.click(toggle);
  expect(toggle.getAttribute('aria-expanded')).toBe('true');
  expect(nav.classList.contains('icon-only')).toBe(false);
  await fireEvent.keyDown(window, { key: 'Escape' });
  expect(toggle.getAttribute('aria-expanded')).toBe('false');
  expect(document.activeElement).toBe(toggle);
});

test('full sidebar has no toggle', () => {
  locale.set('de');
  render(Sidebar, { model: { main: [], apps: [], tail: [] }, path: '/' });
  expect(screen.queryByRole('button')).toBeNull();
});
