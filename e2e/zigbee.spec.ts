/**
 * Zigbee end-to-end (Teilprojekt 2, design §12): the core's embedded MQTT
 * broker (127.0.0.1:1883 in the container), cmd/fake-z2m as the
 * Zigbee2MQTT behind it, and the zigbee plugin in mode "external" at level
 * "manage". The fake runs as a child process of this worker (run.sh mounts
 * its binary and the fixtures; the worker shares the core's network
 * namespace) and is driven through its loopback control endpoint.
 *
 * The cases build on each other and run after acceptance.spec.ts and
 * hardware.spec.ts (playwright.config.ts: project dependencies). Whatever
 * an earlier file left of the zigbee plugin (hardware.spec.ts enables it
 * in mode "builtin") is reset in beforeAll: disabled, configured from
 * scratch, enabled.
 */
import { expect, test, type BrowserContext, type Page } from '@playwright/test';
import { spawn, type ChildProcess } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { adminContext, api, deviceCard, ok, PASSWORD, type Json } from './helpers';

test.describe.configure({ mode: 'serial' });

const MQTT_URL = 'mqtt://127.0.0.1:1883';
const CONTROL = 'http://127.0.0.1:8099';
const FAKE_BIN = process.env.FAKE_Z2M_BIN ?? '/fake/fake-z2m';
const FIXTURES = process.env.FAKE_Z2M_FIXTURES ?? '/fixtures';
const MQTT_USER = 'fake-z2m';
const MQTT_PASS = 'e2e-mqtt-pass-0123456789';

// The new device of the pairing case: the FP300 fixture, held back at start.
const FP300 = JSON.parse(readFileSync(`${FIXTURES}/aqara_fp300.json`, 'utf8'));
const FP300_IEEE: string = FP300.ieee_address; // 0x…
const FP300_ID = FP300_IEEE.replace(/^0x/, '');
const FP300_MODEL: string = FP300.definition.model;
const NEW_NAME = 'Flur Präsenz';

let admin: BrowserContext;
let page: Page;
let fake: ChildProcess | undefined;
let fakeLog = '';

/** A POST to the fake's control endpoint. */
async function control(path: string, body: Record<string, unknown> = {}) {
  const res = await fetch(`${CONTROL}${path}`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  expect(res.status, `fake ${path}: ${await res.clone().text()}`).toBe(200);
}

/** The FP300's device in the core (found by its IEEE identifier). */
async function coreDevices(): Promise<Json[]> {
  const list = (await ok(admin.request, 'GET', '/admin/devices')).devices as Json[];
  return list.filter((d) => (d.sources ?? []).some((s: Json) => s.plugin_id === 'zigbee' && s.identifiers.some((i: Json) => i.kind === 'ieee' && i.value === FP300_ID)));
}
const coreDevice = async (): Promise<Json | undefined> => (await coreDevices())[0];

/** An action of the zigbee plugin (result of its action API). */
async function zigbee(action: string, args: Record<string, unknown> = {}): Promise<Json> {
  return (await ok(admin.request, 'POST', `/plugins/zigbee/actions/${action}`, args)).result;
}

test.beforeAll(async ({ browser }) => {
  admin = await adminContext(browser);
  page = await admin.newPage();

  // The external MQTT account of the fake and the plugin (pattern zigbee2mqtt/#).
  await ok(admin.request, 'POST', '/admin/mqtt/accounts', {
    username: MQTT_USER,
    password: MQTT_PASS,
    acl: [{ pattern: 'zigbee2mqtt/#', read: true, write: true }]
  });

  fake = spawn(
    FAKE_BIN,
    ['-url', MQTT_URL, '-user', MQTT_USER, '-pass', MQTT_PASS, '-fixtures', FIXTURES, '-hold', 'aqara_fp300', '-control', CONTROL.replace('http://', '')],
    { stdio: ['ignore', 'pipe', 'pipe'] }
  );
  fake.stdout?.on('data', (d) => (fakeLog += d));
  fake.stderr?.on('data', (d) => (fakeLog += d));
  await expect
    .poll(async () => (await fetch(`${CONTROL}/devices`).catch(() => null))?.status, { timeout: 20_000, message: `fake-z2m did not start: ${fakeLog}` })
    .toBe(200);

  await ok(admin.request, 'POST', '/admin/plugins/zigbee/disable');
  await ok(admin.request, 'PUT', '/admin/plugins/zigbee/config', {
    mode: 'external',
    level: 'manage',
    mqtt_url: MQTT_URL,
    mqtt_username: MQTT_USER,
    mqtt_password: MQTT_PASS
  });
  await ok(admin.request, 'POST', '/admin/plugins/zigbee/enable');

  // The fixture devices arrive in the core.
  await expect
    .poll(async () => ((await ok(admin.request, 'GET', '/admin/devices')).devices as Json[]).some((d) => d.name === 'Wohnzimmer Schalter'), {
      timeout: 30_000,
      message: `zigbee devices did not arrive; fake log: ${fakeLog}`
    })
    .toBe(true);
});

test.afterAll(async () => {
  fake?.kill();
  await admin?.close();
});

test('zigbee: "Gerät hinzufügen" on the Integrationen tab opens the pairing in the dialog', async () => {
  await page.goto('/admin/geraete-dienste/integrationen');
  await page.getByRole('button', { name: 'Gerät hinzufügen' }).click();
  const dialog = page.getByRole('dialog', { name: 'Gerät hinzufügen' });
  await expect(dialog).toBeVisible();
  await dialog.getByRole('link', { name: /Zigbee-Gerät koppeln/ }).click();
  // Pairing runs inside the dialog; the page stays where it was.
  await expect(page).toHaveURL(/\/admin\/geraete-dienste\/integrationen$/);
  const pairing = page.getByRole('dialog', { name: 'Zigbee-Gerät koppeln' });
  await expect(pairing.locator('zigbee-pairing-page').getByText('Schritt 1 von 3')).toBeVisible();
  await pairing.getByRole('button', { name: 'Zurück zur Auswahl' }).click();
  await expect(page.getByRole('dialog', { name: 'Gerät hinzufügen' })).toBeVisible();
  await page.getByRole('dialog').getByRole('button', { name: 'Schließen' }).last().click();
});

test('zigbee: pair, name, area, settings, rejoin restores', async () => {
  const area = await ok(admin.request, 'POST', '/admin/areas', { name: 'Flur' });

  // Step 1: open the network.
  await page.goto('/p/zigbee/pair');
  const zigbeePage = page.locator('zigbee-pairing-page');
  await expect(zigbeePage.getByText('Schritt 1 von 3')).toBeVisible();
  await zigbeePage.getByRole('button', { name: 'Kopplung starten' }).click();
  await expect(zigbeePage.getByText('Schritt 2 von 3')).toBeVisible();
  await expect(zigbeePage.getByText(/Noch \d+:\d\d offen/)).toBeVisible();

  // Step 2: the fake joins a new FP300; the stages follow one after the other.
  await control('/join', { fixture: 'aqara_fp300' });
  await expect(zigbeePage.getByText('Beigetreten')).toBeVisible();
  await control('/event', { type: 'device_interview', data: { friendly_name: FP300.friendly_name, ieee_address: FP300_IEEE, status: 'started' } });
  await expect(zigbeePage.getByText('Wird eingerichtet (Interview)')).toBeVisible();
  await control('/event', {
    type: 'device_interview',
    data: { friendly_name: FP300.friendly_name, ieee_address: FP300_IEEE, status: 'successful', supported: true, definition: { model: FP300_MODEL } }
  });
  await expect(zigbeePage.getByText('Fertig eingerichtet')).toBeVisible();

  // Step 3: name and room.
  await zigbeePage.getByRole('button', { name: 'Weiter: benennen und Raum wählen' }).click();
  await expect(zigbeePage.getByText('Schritt 3 von 3')).toBeVisible();
  await zigbeePage.getByLabel('Name').fill(NEW_NAME);
  await zigbeePage.getByLabel('Raum').selectOption({ label: 'Flur' });
  await zigbeePage.getByRole('button', { name: 'Fertig' }).click();
  await expect(zigbeePage.getByText(`„${NEW_NAME}“ ist eingerichtet.`)).toBeVisible();
  await expect(zigbeePage.getByText(/noch nicht angelegt/)).toHaveCount(0); // the room was set

  // The device is in the core's list, in "Flur", under the new name (the
  // pairing page sets it in the core too).
  await expect.poll(async () => (await coreDevice())?.area_id ?? null).toBe(area.id);
  await expect.poll(async () => (await coreDevice())?.name ?? null).toBe(NEW_NAME);
  // Zigbee2MQTT (the plugin's device list) knows it under the new name as well.
  await expect.poll(async () => ((await zigbee('list_devices')) as Json[]).find((d) => d.ieee === FP300_ID)?.name).toBe(NEW_NAME);

  // Change a setting: the plugin takes a snapshot once the device reports it.
  await page.goto(`/p/zigbee/device?ieee=${FP300_ID}`);
  const device = page.locator('zigbee-device-page');
  await expect(device.getByRole('heading', { name: NEW_NAME })).toBeVisible();
  await device.getByLabel(/sensitivity/i).selectOption('high');
  await device.getByRole('button', { name: 'Einstellungen speichern' }).click();
  await expect(device.getByText('Einstellungen gesendet.')).toBeVisible();
  await expect
    .poll(async () => ((await zigbee('settings_backups', { ieee: FP300_ID })).history as Json[]).map((h) => h.values.presence_sensitivity))
    .toEqual(['high']);

  // Leave and rejoin: the device comes back with factory settings (the fake
  // reports "low"), the plugin writes the stored ones back.
  await control('/event', { type: 'device_leave', data: { friendly_name: NEW_NAME, ieee_address: FP300_IEEE } });
  await control('/event', { type: 'device_joined', data: { friendly_name: NEW_NAME, ieee_address: FP300_IEEE } });
  await control('/report', { name: NEW_NAME, state: { presence_sensitivity: 'low' } });
  await control('/event', { type: 'device_interview', data: { friendly_name: NEW_NAME, ieee_address: FP300_IEEE, status: 'successful' } });
  await expect
    .poll(async () => (await zigbee('settings_backups', { ieee: FP300_ID })).last_result?.restored ?? [], { timeout: 30_000 })
    .toEqual(['presence_sensitivity']);

  await page.goto(`/p/zigbee/device?ieee=${FP300_ID}`);
  await expect(device.getByText('Letzte Wiederherstellung')).toBeVisible();
  await expect(device.getByText('✔ Wiederhergestellt: presence_sensitivity')).toBeVisible();
  const settings = await zigbee('get_settings', { ieee: FP300_ID });
  expect(settings.fields.find((f: Json) => f.property === 'presence_sensitivity').value).toBe('high');
  // Still one device in the core, still in "Flur" (no duplicate from the rejoin).
  expect(await coreDevices()).toHaveLength(1);
  expect((await coreDevice())?.area_id).toBe(area.id);
});

test('zigbee: double press reaches the device card', async () => {
  await page.goto('/devices');
  const card = deviceCard(page, 'Wohnzimmer Schalter');
  await expect(card).toBeVisible();
  await control('/press', { name: 'Wohnzimmer Schalter', action: 'double' });
  await expect(card.getByText(/Zuletzt: Doppelt gedrückt/)).toBeVisible();
});

test('zigbee: user without admin cannot open zigbee pages', async ({ browser }) => {
  await ok(admin.request, 'POST', '/admin/users', { username: 'zigbee-gast', display_name: 'Zigbee Gast', password: PASSWORD, role_ids: [] });
  const guest = await browser.newContext();
  try {
    await ok(guest.request, 'POST', '/auth/login', { username: 'zigbee-gast', password: PASSWORD });
    const gp = await guest.newPage();
    for (const path of ['/p/zigbee/overview', '/p/zigbee/pair', `/p/zigbee/device?ieee=${FP300_ID}`, '/p/zigbee/map']) {
      await gp.goto(path);
      await expect(gp.getByRole('heading', { name: 'Seite nicht gefunden' }), path).toBeVisible();
      await expect(gp.locator('zigbee-overview-page, zigbee-pairing-page, zigbee-device-page, zigbee-map-page')).toHaveCount(0);
    }
    // Neither the actions nor the scripts.
    for (const path of ['/plugins/zigbee/actions/list_devices', '/plugins/zigbee/actions/permit_join']) {
      expect([403, 404], path).toContain((await api(guest.request, 'POST', path, {})).status);
    }
    expect([403, 404]).toContain((await api(guest.request, 'GET', '/plugins/zigbee/assets/ui/zigbee-overview.js')).status);
  } finally {
    await guest.close();
  }
});

test('health: mass outage', async () => {
  // Mass outages count only for a plugin ready for 2 minutes (no false
  // alarms while it starts): the poll waits that out if needed.
  test.setTimeout(240_000);
  const names = (await (await fetch(`${CONTROL}/devices`)).json()) as string[];
  expect(names.length).toBeGreaterThanOrEqual(10);
  try {
    // 10 of the 11 devices (the fixtures minus the coordinator, FP300 included) drop out.
    for (const n of names.slice(0, 10)) await control('/availability', { name: n, online: false });
    await expect
      .poll(async () => ((await ok(admin.request, 'GET', '/health')).problems as Json[]).some((p) => p.kind === 'mass_outage' && p.plugin_id === 'zigbee'), {
        timeout: 180_000
      })
      .toBe(true);
    await page.goto('/admin/health');
    // The health page names the plugin by its title ("Zigbee").
    await expect(page.getByRole('row').filter({ hasText: /Massenausfall bei Zigbee: \d+ von \d+ Geräten nicht verfügbar/ })).toBeVisible();
  } finally {
    for (const n of names) await control('/availability', { name: n, online: true });
  }
  await expect
    .poll(async () => ((await ok(admin.request, 'GET', '/health')).problems as Json[]).some((p) => p.kind === 'mass_outage'), { timeout: 30_000 })
    .toBe(false);
});
