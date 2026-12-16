// @vitest-environment happy-dom
import { beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { tick } from 'svelte';
import { locale } from '$lib/i18n';
import ActionMenu from './ActionMenu.svelte';

beforeEach(() => locale.set('de'));

const setup = () => {
  const edit = vi.fn();
  const remove = vi.fn();
  render(ActionMenu, {
    name: 'Abendlicht',
    items: [
      { label: 'Bearbeiten', onclick: edit },
      { label: 'Details', href: '/x/1' },
      { label: 'Löschen', onclick: remove, danger: true }
    ]
  });
  return { edit, remove, button: screen.getByRole('button', { name: 'Weitere Aktionen: Abendlicht' }) };
};

test('the button is a menu button and the entries appear on a click', async () => {
  const { button } = setup();
  expect(button.getAttribute('aria-haspopup')).toBe('menu');
  expect(button.getAttribute('aria-expanded')).toBe('false');
  expect(screen.queryByRole('menu')).toBeNull();
  await fireEvent.click(button);
  expect(button.getAttribute('aria-expanded')).toBe('true');
  expect(screen.getAllByRole('menuitem').map((m) => m.textContent!.trim())).toEqual(['Bearbeiten', 'Details', 'Löschen']);
  expect(screen.getByRole('menuitem', { name: 'Details' }).getAttribute('href')).toBe('/x/1');
  // opening moves the focus into the menu
  expect(document.activeElement).toBe(screen.getByRole('menuitem', { name: 'Bearbeiten' }));
});

test('arrow keys, Home and End move through the entries (wrapping)', async () => {
  const { button } = setup();
  await fireEvent.click(button);
  const menu = screen.getByRole('menu');
  await fireEvent.keyDown(menu, { key: 'ArrowDown' });
  expect(document.activeElement).toBe(screen.getByRole('menuitem', { name: 'Details' }));
  await fireEvent.keyDown(menu, { key: 'End' });
  expect(document.activeElement).toBe(screen.getByRole('menuitem', { name: 'Löschen' }));
  await fireEvent.keyDown(menu, { key: 'ArrowDown' });
  expect(document.activeElement).toBe(screen.getByRole('menuitem', { name: 'Bearbeiten' }));
  await fireEvent.keyDown(menu, { key: 'ArrowUp' });
  expect(document.activeElement).toBe(screen.getByRole('menuitem', { name: 'Löschen' }));
  await fireEvent.keyDown(menu, { key: 'Home' });
  expect(document.activeElement).toBe(screen.getByRole('menuitem', { name: 'Bearbeiten' }));
});

test('the arrow keys on the button open the menu at the first or last entry', async () => {
  const { button } = setup();
  button.focus();
  await fireEvent.keyDown(button, { key: 'ArrowUp' });
  await tick();
  expect(document.activeElement).toBe(screen.getByRole('menuitem', { name: 'Löschen' }));
});

test('Esc closes the menu and returns the focus to the button', async () => {
  const { button } = setup();
  await fireEvent.click(button);
  await fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' });
  expect(screen.queryByRole('menu')).toBeNull();
  expect(button.getAttribute('aria-expanded')).toBe('false');
  expect(document.activeElement).toBe(button);
});

test('a click outside closes the menu', async () => {
  const { button } = setup();
  await fireEvent.click(button);
  await fireEvent.pointerDown(document.body);
  expect(screen.queryByRole('menu')).toBeNull();
  // a press inside the menu does not
  await fireEvent.click(button);
  await fireEvent.pointerDown(screen.getByRole('menu'));
  expect(screen.queryByRole('menu')).not.toBeNull();
});

test('choosing an entry runs it, closes the menu and returns the focus', async () => {
  const { button, remove, edit } = setup();
  await fireEvent.click(button);
  await fireEvent.click(screen.getByRole('menuitem', { name: 'Löschen' }));
  expect(remove).toHaveBeenCalledOnce();
  expect(edit).not.toHaveBeenCalled();
  expect(screen.queryByRole('menu')).toBeNull();
  expect(document.activeElement).toBe(button);
});

test('a disabled entry does nothing', async () => {
  const run = vi.fn();
  render(ActionMenu, { items: [{ label: 'Weg', onclick: run, disabled: true }, { label: 'Da', onclick: () => {} }] });
  await fireEvent.click(screen.getByRole('button', { name: 'Weitere Aktionen' }));
  await fireEvent.click(screen.getByRole('menuitem', { name: 'Weg' }));
  expect(run).not.toHaveBeenCalled();
  expect(screen.queryByRole('menu')).not.toBeNull();
});

test('the open list lives directly in <body> (a sticky table cell would otherwise cover it) and leaves with the menu', async () => {
  const { unmount } = render(ActionMenu, { props: { label: 'Weitere Aktionen', name: 'Regel', items: [{ label: 'Bearbeiten', onclick: () => {} }] } });
  await fireEvent.click(screen.getByRole('button', { name: 'Weitere Aktionen: Regel' }));
  const menu = await screen.findByRole('menu');
  expect(menu.parentElement).toBe(document.body);
  await fireEvent.keyDown(menu, { key: 'Escape' });
  expect(screen.queryByRole('menu')).toBeNull();
  await fireEvent.click(screen.getByRole('button', { name: 'Weitere Aktionen: Regel' }));
  expect(await screen.findByRole('menu')).toBeTruthy();
  unmount();
  expect(document.body.querySelector('[role="menu"]')).toBeNull();
});
