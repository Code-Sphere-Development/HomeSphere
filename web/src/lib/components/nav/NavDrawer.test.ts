// @vitest-environment happy-dom
import { afterEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import NavDrawer from './NavDrawer.svelte';

locale.set('de');

const model = {
  main: [
    { href: '/d/licht', label: 'Licht', icon: 'M0 0' },
    { href: '/d/heizung', label: 'Heizung', icon: 'M0 0' }
  ],
  apps: [],
  tail: [{ href: '/admin', label: 'Verwaltung', icon: 'M0 0', updates: 2 }]
};

afterEach(() => {
  document.body.style.overflow = '';
});

test('shows the sidebar content incl. update badge, no collapse toggle', () => {
  render(NavDrawer, { model, path: '/d/licht', id: 'nav-drawer', onclose: () => {} });
  const dialog = screen.getByRole('dialog', { name: 'Hauptnavigation' });
  expect(dialog.getAttribute('id')).toBe('nav-drawer');
  expect(screen.getByRole('link', { name: /Verwaltung/ })).toBeTruthy();
  expect(screen.getByRole('img', { name: '2 Updates' })).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Navigation einklappen' })).toBeNull();
});

test('focus moves in, body scroll is locked and restored, focus returns to the opener', () => {
  const opener = document.createElement('button');
  document.body.append(opener);
  opener.focus();
  const { unmount } = render(NavDrawer, { model, path: '/d/licht', id: 'nav-drawer', onclose: () => {} });
  const dialog = screen.getByRole('dialog');
  expect(dialog.contains(document.activeElement)).toBe(true);
  expect(document.body.style.overflow).toBe('hidden');
  unmount();
  expect(document.body.style.overflow).toBe('');
  expect(document.activeElement).toBe(opener);
  opener.remove();
});

test('scrim, Escape, close button and swipe left close it', async () => {
  const onclose = vi.fn();
  render(NavDrawer, { model, path: '/d/licht', id: 'nav-drawer', onclose });
  await fireEvent.click(screen.getByTestId('nav-scrim'));
  await fireEvent.keyDown(window, { key: 'Escape' });
  await fireEvent.click(screen.getByRole('button', { name: 'Schließen' }));
  expect(onclose).toHaveBeenCalledTimes(3);
  const dialog = screen.getByRole('dialog');
  await fireEvent.touchStart(dialog, { touches: [{ clientX: 200, clientY: 100 }] });
  await fireEvent.touchEnd(dialog, { changedTouches: [{ clientX: 80, clientY: 110 }] });
  expect(onclose).toHaveBeenCalledTimes(4);
  // a mostly vertical move is a scroll, not a swipe
  await fireEvent.touchStart(dialog, { touches: [{ clientX: 200, clientY: 100 }] });
  await fireEvent.touchEnd(dialog, { changedTouches: [{ clientX: 120, clientY: 400 }] });
  expect(onclose).toHaveBeenCalledTimes(4);
});

test('Tab is trapped inside the drawer', async () => {
  render(NavDrawer, { model, path: '/d/licht', id: 'nav-drawer', onclose: () => {} });
  const close = screen.getByRole('button', { name: 'Schließen' });
  const last = screen.getByRole('link', { name: /Verwaltung/ });
  last.focus();
  await fireEvent.keyDown(window, { key: 'Tab' });
  expect(document.activeElement).toBe(close);
  await fireEvent.keyDown(window, { key: 'Tab', shiftKey: true });
  expect(document.activeElement).toBe(last);
});
