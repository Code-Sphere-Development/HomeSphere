// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { locale } from '$lib/i18n';
import { EXIT_PRESS_MS } from '$lib/kiosk';
import KioskExit from './KioskExit.svelte';

beforeEach(() => {
  locale.set('de');
  vi.useFakeTimers();
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
});

test('a long press asks to leave kiosk mode', async () => {
  render(KioskExit);
  await fireEvent.pointerDown(screen.getByTestId('kiosk-exit'));
  await vi.advanceTimersByTimeAsync(EXIT_PRESS_MS);
  expect(screen.getByRole('dialog')).toBeTruthy();
});

test('a press still running when the corner goes away leaves no timer behind', async () => {
  const set = vi.spyOn(globalThis, 'setTimeout');
  const clear = vi.spyOn(globalThis, 'clearTimeout');
  const { unmount } = render(KioskExit);
  await fireEvent.pointerDown(screen.getByTestId('kiosk-exit'));
  const i = set.mock.calls.findIndex((c) => c[1] === EXIT_PRESS_MS);
  expect(i).toBeGreaterThanOrEqual(0);
  const press = set.mock.results[i].value;
  clear.mockClear();
  unmount();
  expect(clear).toHaveBeenCalledWith(press);
});
