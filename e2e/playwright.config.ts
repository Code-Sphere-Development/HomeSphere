import { defineConfig, devices } from '@playwright/test';

// Runs against an already started container (make e2e: e2e/run.sh starts
// it and runs this in the Playwright image inside the container's network
// namespace, so 127.0.0.1:8080 is the core). The cases build on each other
// (one installation), hence one worker and no retries.
// The files build on each other (one installation): acceptance.spec.ts
// sets the installation up, the others need it. Playwright orders files by
// path, not by testMatch, so the order is made explicit with projects and
// their dependencies.
const use = {
  ...devices['Desktop Chrome'],
  baseURL: process.env.BASE_URL ?? 'http://127.0.0.1:8080',
  locale: 'de-DE',
  timezoneId: 'Europe/Berlin',
  trace: 'retain-on-failure' as const
};

export default defineConfig({
  testDir: '.',
  projects: [
    { name: 'acceptance', testMatch: 'acceptance.spec.ts', use },
    { name: 'hardware', testMatch: 'hardware.spec.ts', dependencies: ['acceptance'], use },
    { name: 'zigbee', testMatch: 'zigbee.spec.ts', dependencies: ['hardware'], use },
    // Teilprojekt 3 (Oberfläche): needs the installation and the simulator
    // devices of acceptance.spec.ts, not the Zigbee configuration.
    { name: 'dashboard', testMatch: 'dashboard.spec.ts', dependencies: ['acceptance'], use },
    // Teilprojekt 4 (Automationen, Benachrichtigungen): needs the installation,
    // the simulator devices and the role "Gast" of acceptance.spec.ts.
    { name: 'automations', testMatch: 'automations.spec.ts', dependencies: ['acceptance'], use },
    // Teilprojekt 5 (Apps): needs the installation; the upstream is
    // cmd/fake-app on 127.0.0.1:18200 (started by run.sh).
    { name: 'apps', testMatch: 'apps.spec.ts', dependencies: ['acceptance'], use },
    // Teilprojekt 6 (Marktplatz): needs the simulator devices and, for the
    // check that bundled plugin pages stay in-origin, the configured Zigbee
    // plugin; the source is cmd/fake-market on 127.0.0.1:18300 (run.sh).
    { name: 'market', testMatch: 'market.spec.ts', dependencies: ['zigbee'], use },
    // Teilprojekt 7a (Aufgaben): needs the installation only; the standard
    // dashboard "Aufgaben" comes with every new installation.
    { name: 'tasks', testMatch: 'tasks.spec.ts', dependencies: ['acceptance'], use },
    // Teilprojekt 7b (Kalender): needs the installation only; the CalDAV
    // server is cmd/fake-caldav on 127.0.0.1:18400 (started by run.sh).
    { name: 'calendar', testMatch: 'calendar.spec.ts', dependencies: ['acceptance'], use }
  ],
  fullyParallel: false,
  workers: 1,
  retries: 0,
  timeout: 90_000,
  expect: { timeout: 15_000 },
  reporter: [['list']],
  outputDir: 'test-results'
});
