// @vitest-environment happy-dom
import { expect, test, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import ConfirmDialog from './controls/ConfirmDialog.svelte';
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

test('full sidebar collapses to an icon rail and remembers it', async () => {
  locale.set('de');
  localStorage.removeItem('homesphere.sidebar.collapsed');
  const model = { main: [{ href: '/d/licht', label: 'Licht', icon: '' }], apps: [], tail: [] };
  const first = render(Sidebar, { model, path: '/d/licht' });
  const nav = screen.getByRole('navigation', { name: 'Hauptnavigation' });
  expect(nav.classList.contains('icon-only')).toBe(false);
  await fireEvent.click(screen.getByRole('button', { name: 'Navigation einklappen' }));
  expect(nav.classList.contains('icon-only')).toBe(true);
  expect(localStorage.getItem('homesphere.sidebar.collapsed')).toBe('1');
  expect(screen.getByRole('link', { name: 'Licht' }).getAttribute('title')).toBe('Licht');
  first.unmount();
  render(Sidebar, { model, path: '/d/licht' });
  const again = screen.getByRole('navigation', { name: 'Hauptnavigation' });
  expect(again.classList.contains('icon-only')).toBe(true);
  const toggle = screen.getByRole('button', { name: 'Navigation aufklappen' });
  expect(toggle.getAttribute('aria-expanded')).toBe('false');
  await fireEvent.click(toggle);
  expect(localStorage.getItem('homesphere.sidebar.collapsed')).toBe('0');
});
