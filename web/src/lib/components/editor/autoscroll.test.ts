import { expect, test, vi } from 'vitest';
import { createAutoScroll, EDGE } from './autoscroll';

test('auto-scroll: near the top scrolls up, near the bottom down, in between and after stop not at all', () => {
  const frames: FrameRequestCallback[] = [];
  const win = {
    innerHeight: 800,
    scrollBy: vi.fn(),
    requestAnimationFrame: (cb: FrameRequestCallback) => (frames.push(cb), frames.length),
    cancelAnimationFrame: vi.fn()
  } as unknown as Window;
  const run = () => frames.splice(0).forEach((f) => f(0));
  const s = createAutoScroll(win);
  s.update(400);
  run();
  expect(win.scrollBy).not.toHaveBeenCalled();
  s.update(EDGE / 2);
  run();
  expect((win.scrollBy as ReturnType<typeof vi.fn>).mock.calls.at(-1)![1]).toBeLessThan(0);
  s.update(800 - 4);
  run();
  expect((win.scrollBy as ReturnType<typeof vi.fn>).mock.calls.at(-1)![1]).toBeGreaterThan(0);
  const n = (win.scrollBy as ReturnType<typeof vi.fn>).mock.calls.length;
  s.stop();
  run();
  expect((win.scrollBy as ReturnType<typeof vi.fn>).mock.calls.length).toBe(n);
});
