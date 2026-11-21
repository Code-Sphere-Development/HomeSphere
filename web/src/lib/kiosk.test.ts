// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { inDimWindow, startKiosk } from './kiosk';

const at = (h: number, m = 0) => new Date(2026, 10, 21, h, m, 0);

describe('inDimWindow', () => {
  test('window across midnight 22:00-06:00, end exclusive', () => {
    const dim = { from: '22:00', to: '06:00' };
    expect(inDimWindow(at(21, 59), dim)).toBe(false);
    expect(inDimWindow(at(22, 0), dim)).toBe(true);
    expect(inDimWindow(at(23, 30), dim)).toBe(true);
    expect(inDimWindow(at(0, 0), dim)).toBe(true);
    expect(inDimWindow(at(5, 59), dim)).toBe(true);
    expect(inDimWindow(at(6, 0), dim)).toBe(false);
    expect(inDimWindow(at(12, 0), dim)).toBe(false);
  });
  test('same-day window and unset or invalid windows', () => {
    expect(inDimWindow(at(13, 0), { from: '12:00', to: '14:00' })).toBe(true);
    expect(inDimWindow(at(14, 0), { from: '12:00', to: '14:00' })).toBe(false);
    expect(inDimWindow(at(3), null)).toBe(false);
    expect(inDimWindow(at(3), { from: '', to: '' })).toBe(false);
    expect(inDimWindow(at(3), { from: '07:00', to: '07:00' })).toBe(false);
    expect(inDimWindow(at(3), { from: '25:00', to: '06:00' })).toBe(false);
  });
});

describe('startKiosk', () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => {
    vi.useRealTimers();
    document.body.innerHTML = '';
    delete (navigator as unknown as { wakeLock?: unknown }).wakeLock;
  });

  test('returns to the start path after the idle time; input resets the timer', () => {
    const navigate = vi.fn();
    const stop = startKiosk({ idleMinutes: 5, startPath: '/d/home', navigate });
    vi.advanceTimersByTime(4 * 60_000);
    document.dispatchEvent(new Event('pointerdown'));
    vi.advanceTimersByTime(4 * 60_000);
    expect(navigate).not.toHaveBeenCalled();
    vi.advanceTimersByTime(60_000);
    expect(navigate).toHaveBeenCalledExactlyOnceWith('/d/home');
    stop();
    vi.advanceTimersByTime(10 * 60_000);
    expect(navigate).toHaveBeenCalledTimes(1);
  });

  test('no navigation when already on the start path', () => {
    const navigate = vi.fn();
    const stop = startKiosk({ idleMinutes: 1, startPath: '/d/home', navigate, currentPath: () => '/d/home' });
    vi.advanceTimersByTime(3 * 60_000);
    expect(navigate).not.toHaveBeenCalled();
    stop();
  });

  test('dims within the window, a touch lifts it for 60 s', () => {
    let clock = at(23, 0);
    const stop = startKiosk({ idleMinutes: 5, startPath: '/', navigate: vi.fn(), dim: { from: '22:00', to: '06:00' }, now: () => clock });
    expect(document.querySelector('[data-kiosk-dim]')).not.toBeNull();
    document.dispatchEvent(new Event('pointerdown'));
    expect(document.querySelector('[data-kiosk-dim]')).toBeNull();
    clock = new Date(clock.getTime() + 60_000);
    vi.advanceTimersByTime(60_000);
    expect(document.querySelector('[data-kiosk-dim]')).not.toBeNull();
    clock = at(7, 0);
    vi.advanceTimersByTime(30_000);
    expect(document.querySelector('[data-kiosk-dim]')).toBeNull();
    stop();
  });

  test('no dimming outside the window; stop removes the overlay', () => {
    const noon = startKiosk({ idleMinutes: 5, startPath: '/', navigate: vi.fn(), dim: { from: '22:00', to: '06:00' }, now: () => at(12) });
    expect(document.querySelector('[data-kiosk-dim]')).toBeNull();
    noon();
    const night = startKiosk({ idleMinutes: 5, startPath: '/', navigate: vi.fn(), dim: { from: '22:00', to: '06:00' }, now: () => at(2) });
    expect(document.querySelector('[data-kiosk-dim]')).not.toBeNull();
    night();
    expect(document.querySelector('[data-kiosk-dim]')).toBeNull();
  });

  test('requests the wake lock when supported, re-acquires when visible again, releases on stop', async () => {
    const release = vi.fn().mockResolvedValue(undefined);
    const request = vi.fn().mockResolvedValue({ release });
    Object.defineProperty(navigator, 'wakeLock', { value: { request }, configurable: true });
    const stop = startKiosk({ idleMinutes: 5, startPath: '/', navigate: vi.fn() });
    await vi.advanceTimersByTimeAsync(0);
    expect(request).toHaveBeenCalledWith('screen');
    document.dispatchEvent(new Event('visibilitychange'));
    await vi.advanceTimersByTimeAsync(0);
    expect(request).toHaveBeenCalledTimes(2);
    stop();
    expect(release).toHaveBeenCalled();
  });

  test('works without wake lock support or when it is refused', async () => {
    const stop = startKiosk({ idleMinutes: 5, startPath: '/', navigate: vi.fn() });
    await vi.advanceTimersByTimeAsync(0);
    stop();
    const request = vi.fn().mockRejectedValue(new Error('denied'));
    Object.defineProperty(navigator, 'wakeLock', { value: { request }, configurable: true });
    const stop2 = startKiosk({ idleMinutes: 5, startPath: '/', navigate: vi.fn() });
    await vi.advanceTimersByTimeAsync(0);
    expect(request).toHaveBeenCalled();
    stop2();
  });
});
