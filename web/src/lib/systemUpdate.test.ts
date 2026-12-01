import { expect, test } from 'vitest';
import { hasUpdate } from './systemUpdate';

test('an update is announced only with an agent, new commits and nothing running', () => {
  expect(hasUpdate({ agent: true, available: true, state: 'idle' })).toBe(true);
  expect(hasUpdate({ agent: false, available: true, state: 'idle' })).toBe(false);
  expect(hasUpdate({ agent: true, available: false, state: 'done' })).toBe(false);
  expect(hasUpdate({ agent: true, available: true, state: 'running' })).toBe(false);
});
