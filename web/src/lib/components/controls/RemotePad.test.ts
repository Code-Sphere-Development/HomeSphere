// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import { locale, t } from '$lib/i18n';
import RemotePad from './RemotePad.svelte';

const ALL = ['up', 'down', 'left', 'right', 'select', 'back', 'home', 'menu', 'play_pause', 'volume_up', 'volume_down', 'channel_up', 'channel_down'];
const APPLE_TV = ['up', 'down', 'left', 'right', 'select', 'back', 'home', 'menu', 'play_pause', 'volume_up', 'volume_down'];

beforeEach(() => locale.set('de'));
afterEach(cleanup);

const mount = (keys: string[], over: Record<string, unknown> = {}) => {
  const press = vi.fn();
  const r = render(RemotePad, { keys, disabled: false, press, t, ...over } as never);
  return { ...r, press };
};
const dataKeys = (el: Element) => [...el.querySelectorAll<HTMLElement>('[data-key]')].map((b) => b.dataset.key);

test('a real remote: d-pad, back/home/menu, then volume, play/pause and channel', () => {
  const { container } = mount(ALL);
  expect(dataKeys(container.querySelector('.dpad')!)).toEqual(['up', 'left', 'select', 'right', 'down']);
  expect(dataKeys(container.querySelector('.nav')!)).toEqual(['back', 'home', 'menu']);
  const bottom = container.querySelector('.bottom')!;
  expect(dataKeys(bottom)).toEqual(['volume_up', 'volume_down', 'play_pause', 'channel_up', 'channel_down']);
  expect(bottom.querySelectorAll('.rocker')).toHaveLength(2);
  // Order of the blocks: d-pad, nav, bottom.
  const blocks = [...container.querySelector('.remote')!.children].map((c) => c.classList[0]);
  expect(blocks).toEqual(['dpad', 'nav', 'bottom']);
});

test('without channel keys (Apple TV) only the volume rocker and play/pause stay, no channel rocker', () => {
  const { container } = mount(APPLE_TV);
  const rockers = container.querySelectorAll('.bottom .rocker');
  expect(rockers).toHaveLength(1);
  expect(screen.getByRole('group', { name: 'Lautstärke' })).toBeTruthy();
  expect(screen.queryByRole('group', { name: 'Kanal' })).toBeNull();
  expect(screen.getByRole('button', { name: 'Play/Pause' })).toBeTruthy();
});

test('a group without keys is left out, the rest moves together', () => {
  const { container } = mount(['volume_up', 'volume_down']);
  expect(container.querySelector('.dpad')).toBeNull();
  expect(container.querySelector('.nav')).toBeNull();
  expect(container.querySelectorAll('.round')).toHaveLength(0);
  expect(dataKeys(container.querySelector('.bottom')!)).toEqual(['volume_up', 'volume_down']);
  cleanup();
  const d = mount(['up', 'select']);
  expect(dataKeys(d.container.querySelector('.dpad')!)).toEqual(['up', 'select']);
  expect(d.container.querySelector('.bottom')).toBeNull();
});

test('a single key of a rocker shows alone', () => {
  const { container } = mount(['channel_up']);
  expect(dataKeys(container.querySelector('.rocker')!)).toEqual(['channel_up']);
});

test('no keys declared: the common ones', () => {
  const { container } = mount([]);
  expect(dataKeys(container).sort()).toEqual([...ALL].sort());
});

test('further declared keys follow as a row, sorted by name', () => {
  const { container } = mount([...APPLE_TV, 'red', 'netflix', 'green']);
  expect(dataKeys(container.querySelector('.extra')!)).toEqual(['green', 'netflix', 'red']);
  expect(container.querySelector('.remote')!.lastElementChild!.classList.contains('extra')).toBe(true);
});

test('every key sends its name; disabled blocks all of them', async () => {
  const a = mount(APPLE_TV);
  await fireEvent.click(screen.getByRole('button', { name: 'Hoch' }));
  await fireEvent.click(screen.getByRole('button', { name: 'OK' }));
  await fireEvent.click(screen.getByRole('button', { name: 'Zurück' }));
  await fireEvent.click(screen.getByRole('button', { name: 'Lauter' }));
  expect(a.press.mock.calls.map((c) => c[0])).toEqual(['up', 'select', 'back', 'volume_up']);
  a.unmount();
  const b = mount(APPLE_TV, { disabled: true });
  expect([...b.container.querySelectorAll('button')].every((x) => x.disabled)).toBe(true);
  await fireEvent.click(screen.getByRole('button', { name: 'Hoch' }));
  expect(b.press).not.toHaveBeenCalled();
});

test('accessible names in German and English', () => {
  mount(ALL);
  expect(screen.getByRole('group', { name: 'Fernbedienung' })).toBeTruthy();
  for (const n of ['Hoch', 'Runter', 'Links', 'Rechts', 'OK', 'Zurück', 'Start', 'Menü', 'Lauter', 'Leiser', 'Play/Pause', 'Kanal +', 'Kanal −']) {
    expect(screen.getByRole('button', { name: n }), n).toBeTruthy();
  }
  cleanup();
  locale.set('en');
  mount(ALL);
  expect(screen.getByRole('group', { name: 'Remote control' })).toBeTruthy();
  for (const n of ['Up', 'Down', 'Back', 'Home', 'Menu', 'Volume up', 'Volume down', 'Channel +']) expect(screen.getByRole('button', { name: n }), n).toBeTruthy();
  expect(screen.getByRole('group', { name: 'Volume' })).toBeTruthy();
  expect(screen.getByRole('group', { name: 'Channel' })).toBeTruthy();
});
