import { expect, test } from 'vitest';
import { waitForRestart } from './restart';

function clock() {
  let t = 0;
  return { now: () => t, sleep: async (ms: number) => void (t += ms) };
}

test('ignores the old process still answering, returns once it was down and is back', async () => {
  const c = clock();
  const answers = [true, true, false, false, true];
  let i = 0;
  const up = await waitForRestart({ ...c, probe: async () => answers[Math.min(i++, answers.length - 1)] });
  expect(up).toBe(true);
  expect(i).toBe(5);
});

test('a restart too quick to notice counts after minUpMs', async () => {
  const c = clock();
  expect(await waitForRestart({ ...c, probe: async () => true, intervalMs: 1000, minUpMs: 5000 })).toBe(true);
  expect(c.now()).toBe(5000);
});

test('gives up after the timeout', async () => {
  const c = clock();
  expect(await waitForRestart({ ...c, probe: async () => false, timeoutMs: 10000 })).toBe(false);
});
