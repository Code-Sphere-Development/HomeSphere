import { defineConfig, devices } from '@playwright/test';

// Runs against an already started container (make e2e: e2e/run.sh starts
// it and runs this in the Playwright image inside the container's network
// namespace, so 127.0.0.1:8080 is the core). The cases build on each other
// (one installation), hence one worker and no retries.
export default defineConfig({
  testDir: '.',
  // The files build on each other (one installation) and run in this order.
  testMatch: ['acceptance.spec.ts', 'hardware.spec.ts', 'zigbee.spec.ts'],
  fullyParallel: false,
  workers: 1,
  retries: 0,
  timeout: 90_000,
  expect: { timeout: 15_000 },
  reporter: [['list']],
  outputDir: 'test-results',
  use: {
    ...devices['Desktop Chrome'],
    baseURL: process.env.BASE_URL ?? 'http://127.0.0.1:8080',
    locale: 'de-DE',
    timezoneId: 'Europe/Berlin',
    trace: 'retain-on-failure'
  }
});
