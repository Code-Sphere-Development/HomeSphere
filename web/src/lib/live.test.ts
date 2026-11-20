import { expect, test, vi } from 'vitest';
import { createCapabilityWatcher } from './live';

test('watcher subscribes only what is shown and unsubscribes on change and stop', () => {
  const ws = { subscribe: vi.fn(), unsubscribe: vi.fn() };
  const w = createCapabilityWatcher(ws);
  w.set(['a', 'b', 'a']);
  expect(ws.subscribe).toHaveBeenLastCalledWith(['a', 'b']);
  w.set(['b', 'c']);
  expect(ws.subscribe).toHaveBeenLastCalledWith(['c']);
  expect(ws.unsubscribe).toHaveBeenLastCalledWith(['a']);
  w.set(['b', 'c']); // unchanged: nothing sent
  expect(ws.subscribe).toHaveBeenCalledTimes(2);
  expect(ws.unsubscribe).toHaveBeenCalledTimes(1);
  w.stop();
  expect(ws.unsubscribe).toHaveBeenLastCalledWith(['b', 'c']);
  w.stop();
  expect(ws.unsubscribe).toHaveBeenCalledTimes(2);
});
