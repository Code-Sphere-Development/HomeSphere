/**
 * Hardware page with a fake Zigbee stick (Teilprojekt 2): run.sh mounts a
 * by-id link and a sysfs tree (USB IDs 10c4:ea60, Sonoff) and points the
 * core at them with SMARTHOME_HARDWARE_SERIAL_DIR / SMARTHOME_HARDWARE_SYSFS.
 * Runs after acceptance.spec.ts (the installation exists) and before
 * zigbee.spec.ts, which replaces the configuration written here.
 */
import { expect, test, type BrowserContext, type Page } from '@playwright/test';
import { adminContext, ok, type Json } from './helpers';

test.describe.configure({ mode: 'serial' });

const STICK_DIR = '/dev/serial-e2e/by-id'; // as mounted by run.sh
const STICK = `${STICK_DIR}/usb-Sonoff_Zigbee_3.0_USB_Dongle_Plus-if00-port0`;

let admin: BrowserContext;
let page: Page;

test.beforeAll(async ({ browser }) => {
  admin = await adminContext(browser);
  page = await admin.newPage();
});

test.afterAll(async () => {
  await admin?.close();
});

test('hardware: fake Sonoff stick → activate zigbee', async () => {
  // The detection finds the stick and knows its adapter from the USB IDs.
  // (Network coordinators found by mDNS may be listed too, depending on what
  // else runs on the Docker network: only the serial one is of interest.)
  const report = await ok(admin.request, 'GET', '/admin/hardware');
  const serial = (report.coordinators as Json[]).filter((c) => c.kind === 'serial');
  expect(serial, JSON.stringify(report)).toEqual([
    expect.objectContaining({ path: STICK, adapter: 'zstack', name: expect.stringContaining('Sonoff') })
  ]);

  await page.goto('/admin/hardware');
  const row = page.getByRole('row').filter({ hasText: 'Sonoff' });
  await expect(row).toBeVisible();
  await expect(row).toContainText('zstack');
  await expect(row).toContainText(STICK);

  // The button writes the plugin configuration and enables the plugin.
  await row.getByRole('button', { name: 'Zigbee aktivieren' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Zigbee ist aktiviert' })).toBeVisible();

  const cfg = (await ok(admin.request, 'GET', '/admin/plugins/zigbee/config')) as Json;
  expect(cfg).toMatchObject({ mode: 'builtin', serial_port: STICK, adapter: 'zstack' });
  const plugins = (await ok(admin.request, 'GET', '/admin/plugins')).plugins as Json[];
  expect(plugins.find((p) => p.id === 'zigbee')).toMatchObject({ enabled: true });
});
