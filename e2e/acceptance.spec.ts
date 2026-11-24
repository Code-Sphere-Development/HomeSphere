/**
 * Acceptance tests of the Fundament (spec 7.11 "Abnahmekriterien" and 7.12
 * "Gesundheit") against a fresh container built from deploy/Dockerfile with
 * SMARTHOME_TEST_HOOKS=1 and the simulator plugin. The cases build on one
 * installation and run in order. The fresh installation with install.sh is
 * e2e/install-test.sh (Docker-in-Docker); the HA cases need Collin's Home
 * Assistant and are a manual test (README).
 */
import { expect, test, type APIRequestContext, type Browser, type BrowserContext, type Page } from '@playwright/test';
import { api, BASE, deviceCard, freshCode, ok, PASSWORD, saveTotpSecret, type Json } from './helpers';

test.describe.configure({ mode: 'serial' });

const PROXY_CLIENT_IP = '203.0.113.7'; // TEST-NET-3: the "real" client behind the proxy

// --- helpers ------------------------------------------------------------------

/** Subscribes to capabilities on a new WebSocket of the page's session; returns how many were rejected. */
async function wsRejected(page: Page, capIds: string[]): Promise<number> {
  return page.evaluate(
    (ids) =>
      new Promise<number>((resolve, reject) => {
        const ws = new WebSocket(`${location.origin.replace(/^http/, 'ws')}/api/v1/ws`);
        const timer = setTimeout(() => reject(new Error('no ack within 10 s')), 10_000);
        ws.onopen = () => ws.send(JSON.stringify({ id: 1, type: 'subscribe', capability_ids: ids }));
        ws.onmessage = (e) => {
          const m = JSON.parse(e.data);
          if (m.type === 'ack' && m.id === 1) {
            clearTimeout(timer);
            ws.close();
            resolve(m.rejected);
          }
        };
        ws.onerror = () => reject(new Error('WebSocket error'));
      }),
    capIds
  );
}

/** Signs in through the login page (user without second factor). */
async function uiLogin(page: Page, username: string) {
  await page.goto('/login');
  await page.getByLabel('Benutzername').fill(username);
  await page.getByLabel('Passwort').fill(PASSWORD);
  await page.getByRole('button', { name: 'Anmelden' }).click();
  await expect(page.getByRole('navigation', { name: 'Hauptnavigation' })).toBeVisible();
}

interface SimDevice {
  id: string;
  caps: Record<string, string>; // capability key -> ID
}

// --- shared state of the installation ------------------------------------------

let browser: Browser;
let admin: BrowserContext; // the administrator's browser (setup, 2FA)
let adminPage: Page;
let adminId = '';
let totpSecret = '';
let guest: BrowserContext;
let guestPage: Page;
const sim: Record<string, SimDevice> = {};

test.beforeAll(async ({ browser: b }) => {
  browser = b;
  admin = await browser.newContext();
  adminPage = await admin.newPage();
});

test.afterAll(async () => {
  await guest?.close();
  await admin?.close();
});

/** Creates a user with password (admin API) and returns its ID. */
async function createUser(username: string, displayName: string, roleIds: string[] = []): Promise<string> {
  const u = await ok(admin.request, 'POST', '/admin/users', {
    username,
    display_name: displayName,
    password: PASSWORD,
    role_ids: roleIds
  });
  return u.id;
}

async function grant(g: Record<string, string>) {
  await ok(admin.request, 'POST', '/admin/grants', g);
}

// --- 1. setup -----------------------------------------------------------------

test('Einrichtung: erstes Admin-Konto; eingeschaltete Zwei-Faktor-Pflicht verlangt die Einrichtung', async () => {
  const state = await ok(admin.request, 'GET', '/auth/state');
  expect(state.setup_required).toBe(true);

  await adminPage.goto('/');
  await expect(adminPage).toHaveURL(/\/setup$/);
  await adminPage.getByLabel('Benutzername').fill('collin');
  await adminPage.getByLabel('Anzeigename').fill('Collin');
  await adminPage.getByLabel('Passwort').fill(PASSWORD);
  await adminPage.getByRole('button', { name: 'Konto anlegen' }).click();

  // The 2FA duty for admins is off by default: setup ends in the app.
  await expect(adminPage.getByRole('navigation', { name: 'Hauptnavigation' })).toBeVisible();
  await expect(adminPage).not.toHaveURL(/\/enroll$/);
  expect((await ok(admin.request, 'GET', '/auth/state')).totp_enrollment_required).toBe(false);

  // Switched on, the administrator must set up 2FA before anything else
  // (the later cases sign in with password and second factor).
  await ok(admin.request, 'PATCH', '/admin/settings', { 'security.require_admin_2fa': true });
  await adminPage.goto('/');
  await expect(adminPage).toHaveURL(/\/enroll$/);
  const secret = adminPage.locator('p', { hasText: 'Oder gib diesen Schlüssel manuell ein:' }).locator('code');
  await expect(secret).toHaveText(/^[A-Z2-7]+=*$/);
  totpSecret = (await secret.textContent())!.trim();
  saveTotpSecret(totpSecret);
  expect((await api(admin.request, 'GET', '/devices')).status).toBe(403); // totp_enrollment_required

  await adminPage.getByLabel('Code aus der App').fill(await freshCode(totpSecret));
  await adminPage.getByRole('button', { name: 'Bestätigen' }).click();
  await expect(adminPage.getByRole('heading', { name: 'Wiederherstellungscodes' })).toBeVisible();
  expect(await adminPage.locator('ul.codes li').count()).toBeGreaterThanOrEqual(8);
  await adminPage.getByRole('button', { name: 'Ich habe die Codes gesichert' }).click();
  await expect(adminPage.getByRole('navigation', { name: 'Hauptnavigation' })).toBeVisible();

  const after = await ok(admin.request, 'GET', '/auth/state');
  expect(after).toMatchObject({ setup_required: false, authenticated: true, mfa_pending: false, totp_enrollment_required: false });
  adminId = after.user.id;

  // Many sign-ins from one address follow; the default is 10 per minute.
  await ok(admin.request, 'PATCH', '/admin/settings', { login_rate_per_minute: 1000 });

  // The simulator's devices arrive through the isolated plugin. It is not
  // built in (run.sh adds it from its repository), so like every other
  // plugin it starts disabled.
  await ok(admin.request, 'POST', '/admin/plugins/simulator/enable');
  await expect
    .poll(
      async () => {
        const list = (await ok(admin.request, 'GET', '/admin/devices')).devices as Json[];
        for (const d of list) {
          const key = d.name as string;
          sim[key] = { id: d.id, caps: Object.fromEntries((d.capabilities as Json[]).map((c) => [c.key, c.id])) };
        }
        return ['Simulator Lock', 'Simulator Camera', 'Simulator Temperature Sensor', 'Simulator Lamp', 'Simulator Lamp 2', 'Simulator Plug', 'Simulator TV'].every(
          (n) => sim[n]
        );
      },
      { timeout: 30_000 }
    )
    .toBe(true);
});

// --- 2. admin sign-in behind a reverse proxy -----------------------------------

test('Admin-Anmeldung verlangt den zweiten Faktor; hinter dem Proxy steht die echte Client-IP im Protokoll', async () => {
  // As behind Zoraxy: the proxy (here the loopback peer) is trusted.
  await ok(admin.request, 'PATCH', '/admin/settings', { trusted_proxies: ['127.0.0.1', '::1'] });
  const proxied = await browser.newContext({ extraHTTPHeaders: { 'X-Forwarded-For': PROXY_CLIENT_IP } });
  try {
    const page = await proxied.newPage();
    await page.goto('/login');
    await page.getByLabel('Benutzername').fill('collin');
    await page.getByLabel('Passwort').fill(PASSWORD);
    await page.getByRole('button', { name: 'Anmelden' }).click();

    // Password alone is not enough.
    await expect(page).toHaveURL(/\/mfa$/);
    const pending = await ok(proxied.request, 'GET', '/auth/state');
    expect(pending.mfa_pending).toBe(true);
    expect((await api(proxied.request, 'GET', '/devices')).status).toBe(403);
    expect((await api(proxied.request, 'GET', '/admin/users')).status).toBe(403);

    await page.getByLabel('Code').fill(await freshCode(totpSecret));
    await page.getByRole('button', { name: 'Bestätigen' }).click();
    await expect(page.getByRole('navigation', { name: 'Hauptnavigation' })).toBeVisible();
    expect((await api(proxied.request, 'GET', '/admin/users')).status).toBe(200);
  } finally {
    await proxied.close();
    await ok(admin.request, 'PATCH', '/admin/settings', { trusted_proxies: [] });
  }

  const audit = (await ok(admin.request, 'GET', `/admin/audit?actor_id=${adminId}&limit=100`)).entries as Json[];
  // Security entries keep their details under "change".
  const login = audit.find((e) => e.action === 'auth.login' && e.details?.change?.ip === PROXY_CLIENT_IP);
  expect(login, JSON.stringify(audit.slice(0, 4))).toBeTruthy();
  expect(login.details.change.mfa_pending).toBe(true);
  expect(audit.some((e) => e.action === 'auth.mfa' && e.details?.change?.ip === PROXY_CLIENT_IP)).toBe(true);

  // The audit page shows the address too.
  await adminPage.goto('/admin/audit');
  await expect(adminPage.getByRole('row').filter({ hasText: PROXY_CLIENT_IP }).first()).toBeVisible();
});

// --- 3. guest scenario -----------------------------------------------------------

test('Gast-Szenario: Einladung, keine Kamera, Aufschließen per Wischen, Eintrag im Protokoll', async () => {
  const lock = sim['Simulator Lock'];
  const camera = sim['Simulator Camera'];
  const guestRoleId = (await ok(admin.request, 'POST', '/admin/roles', { name: 'Gast' })).id;
  await grant({ role_id: guestRoleId, target_kind: 'device', target_id: lock.id, level: 'control' });
  await grant({ role_id: guestRoleId, target_kind: 'device', target_id: camera.id, level: 'none' });

  // The standard dashboard "Sicherheit" is opened for the role.
  const dashboards = (await ok(admin.request, 'GET', '/admin/dashboards')).dashboards as Json[];
  const security = dashboards.find((d) => d.template === 'security');
  expect(security).toBeTruthy();
  await ok(admin.request, 'PUT', `/admin/dashboards/${security.id}/access`, [{ role_id: guestRoleId, allowed: true }]);

  // Invitation → guest account.
  const invite = await ok(admin.request, 'POST', '/admin/invites', { role_ids: [guestRoleId], expires_in_hours: 24 });
  expect(invite.url).toContain('/invite/');
  guest = await browser.newContext();
  guestPage = await guest.newPage();
  await guestPage.goto(invite.url.replace(/^https?:\/\/[^/]+/, ''));
  await guestPage.getByLabel('Benutzername').fill('gast');
  await guestPage.getByLabel('Anzeigename').fill('Gast Gästin');
  await guestPage.getByLabel('Passwort').fill(PASSWORD);
  await guestPage.getByRole('button', { name: 'Konto anlegen' }).click();
  await expect(guestPage.getByRole('navigation', { name: 'Hauptnavigation' })).toBeVisible();
  const guestId = (await ok(guest.request, 'GET', '/auth/state')).user.id;

  // Device list: the lock, no camera.
  await guestPage.goto('/devices');
  await expect(deviceCard(guestPage, 'Simulator Lock')).toBeVisible();
  await expect(guestPage.getByRole('heading', { name: 'Simulator Camera' })).toHaveCount(0);
  await expect(guestPage.locator('article.card')).toHaveCount(1);

  // Dashboard "Sicherheit": the lock, no camera.
  await guestPage.getByRole('navigation', { name: 'Hauptnavigation' }).getByRole('link', { name: 'Sicherheit' }).click();
  await expect(guestPage).toHaveURL(new RegExp(`/d/${security.slug}$`));
  await expect(guestPage.getByText('Simulator Lock').first()).toBeVisible();
  await expect(guestPage.getByText('Simulator Camera')).toHaveCount(0);
  await expect(guestPage.getByText('Camera', { exact: true })).toHaveCount(0);

  // Neither over the API nor the WebSocket.
  const list = (await ok(guest.request, 'GET', '/devices')).devices as Json[];
  expect(list.map((d) => d.id)).toEqual([lock.id]);
  expect((await api(guest.request, 'GET', `/devices/${camera.id}`)).status).toBe(404);
  expect((await api(guest.request, 'GET', `/capabilities/${camera.caps.camera}/snapshot`)).status).toBe(404);
  expect(await wsRejected(guestPage, [lock.caps.lock, camera.caps.camera])).toBe(1);

  // Unlock by swiping the slider to the end (a tap does nothing).
  await guestPage.goto('/devices');
  const card = deviceCard(guestPage, 'Simulator Lock');
  await expect(card.getByText('verriegelt', { exact: true })).toBeVisible();
  const handle = card.getByRole('slider', { name: 'Zum Entriegeln schieben' });
  await handle.click();
  await guestPage.keyboard.press('Enter');
  await guestPage.waitForTimeout(1000); // a command would have been confirmed by now
  await expect(card.getByText('verriegelt', { exact: true })).toBeVisible();
  const hb = (await handle.boundingBox())!;
  const tb = (await card.locator('.slider').boundingBox())!;
  await guestPage.mouse.move(hb.x + hb.width / 2, hb.y + hb.height / 2);
  await guestPage.mouse.down();
  await guestPage.mouse.move(tb.x + tb.width + 20, hb.y + hb.height / 2, { steps: 15 });
  await guestPage.mouse.up();
  await expect(card.getByText('entriegelt', { exact: true })).toBeVisible();

  // The administrator finds the action in the audit log.
  await expect
    .poll(async () => {
      const entries = (await ok(admin.request, 'GET', `/admin/audit?target_id=${lock.caps.lock}`)).entries as Json[];
      return entries.some((e) => e.action === 'command' && e.actor_id === guestId && e.result === 'ok' && e.security_relevant === true);
    })
    .toBe(true);
  await adminPage.goto('/admin/audit');
  await expect(adminPage.getByRole('row').filter({ hasText: 'Gast Gästin' }).filter({ hasText: 'Befehl' }).first()).toBeVisible();
});

// --- 4. capability exception ----------------------------------------------------

test('Funktions-Ausnahme: Gerät steuerbar, Batterie unsichtbar in Liste, API und WebSocket', async () => {
  const sensor = sim['Simulator Temperature Sensor'];
  const userId = await createUser('mia', 'Mia');
  await grant({ user_id: userId, target_kind: 'device', target_id: sensor.id, level: 'control' });
  await grant({ user_id: userId, target_kind: 'capability', target_id: sensor.caps.battery, level: 'none' });

  const ctx = await browser.newContext();
  try {
    const page = await ctx.newPage();
    await uiLogin(page, 'mia');
    await page.goto('/devices');
    const card = deviceCard(page, 'Simulator Temperature Sensor');
    await expect(card.getByRole('region', { name: 'Temperature' })).toBeVisible();
    await expect(card.getByRole('region', { name: 'Battery' })).toHaveCount(0);
    await expect(card.getByText('Battery')).toHaveCount(0);

    const dev = await ok(ctx.request, 'GET', `/devices/${sensor.id}`);
    expect((dev.capabilities as Json[]).map((c) => c.key)).toEqual(['temperature']);
    expect((await api(ctx.request, 'GET', `/capabilities/${sensor.caps.battery}/history`)).status).toBe(404);
    expect(await wsRejected(page, [sensor.caps.temperature, sensor.caps.battery])).toBe(1);
  } finally {
    await ctx.close();
  }
});

// --- 5. group ----------------------------------------------------------------------

test('Gruppe: zwei Lampen und ein Stecker als Licht; wer nur zwei steuern darf, bekommt „1 übersprungen“', async () => {
  const lamp = sim['Simulator Lamp'];
  const lamp2 = sim['Simulator Lamp 2'];
  const plug = sim['Simulator Plug'];
  await ok(admin.request, 'PATCH', `/admin/capabilities/${plug.caps.switch}`, { display_override: 'light' });
  const group = await ok(admin.request, 'POST', '/admin/groups', {
    name: 'Wohnzimmerlicht',
    display_type: 'light',
    member_ids: [lamp.caps.light, plug.caps.switch, lamp2.caps.light]
  });
  expect(group.id).toBeTruthy();

  const userId = await createUser('ben', 'Ben');
  await grant({ user_id: userId, target_kind: 'device', target_id: lamp.id, level: 'control' });
  await grant({ user_id: userId, target_kind: 'device', target_id: lamp2.id, level: 'control' });
  // Ben sees the plug but may not switch it. (A member the user cannot see
  // at all is skipped without being mentioned, so the group reveals nothing.)
  await grant({ user_id: userId, target_kind: 'device', target_id: plug.id, level: 'view' });

  const ctx = await browser.newContext();
  try {
    const page = await ctx.newPage();
    await uiLogin(page, 'ben');
    await page.goto('/devices');
    const card = deviceCard(page, 'Wohnzimmerlicht');
    await expect(card).toBeVisible();
    await card.getByRole('switch').click();
    await expect(card.getByRole('status')).toContainText('1 Mitglied wurde übersprungen');
  } finally {
    await ctx.close();
  }

  // Only the two permitted lamps switched; the plug stayed off.
  const on = async (cap: string) => {
    const devs = (await ok(admin.request, 'GET', '/devices')).devices as Json[];
    const c = devs.flatMap((d) => d.capabilities as Json[]).find((x) => x.id === cap);
    return c?.state?.reported?.on;
  };
  await expect.poll(() => on(lamp.caps.light)).toBe(true);
  await expect.poll(() => on(lamp2.caps.light)).toBe(true);
  expect(await on(plug.caps.switch)).toBe(false);

  // The administrator switches all three together.
  const devs = (await ok(admin.request, 'GET', '/devices')).devices as Json[];
  const groupCap = (devs.find((d) => d.id === group.id).capabilities as Json[])[0].id;
  const res = await ok(admin.request, 'POST', `/capabilities/${groupCap}/command`, { name: 'turn_off' });
  expect(res.skipped).toEqual([]);
  for (const cap of [lamp.caps.light, lamp2.caps.light, plug.caps.switch]) {
    await expect.poll(() => on(cap)).toBe(false);
  }
});

test('Gruppe über das Formular anlegen: Mitglieder sind Fähigkeiten, nicht Geräte', async () => {
  await adminPage.goto('/admin/groups');
  await adminPage.getByRole('button', { name: 'Gruppe anlegen' }).click();
  const dialog = adminPage.getByRole('dialog', { name: 'Gruppe anlegen' });
  await dialog.getByLabel('Name').fill('Formulargruppe');
  await dialog.getByRole('checkbox', { name: 'Simulator Lamp', exact: true }).check();
  await dialog.getByRole('checkbox', { name: 'Simulator Plug', exact: true }).check();
  await dialog.getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog).toBeHidden();
  await expect(adminPage.getByRole('row').filter({ hasText: 'Formulargruppe' })).toBeVisible();

  const groups = (await ok(admin.request, 'GET', '/admin/groups')).groups as Json[];
  const g = groups.find((x) => x.name === 'Formulargruppe');
  expect([...g.member_ids].sort()).toEqual([sim['Simulator Lamp'].caps.light, sim['Simulator Plug'].caps.switch].sort());
  await ok(admin.request, 'DELETE', `/admin/groups/${g.id}`);
});

// --- 6. plugin page ----------------------------------------------------------------

test('Plugin-Seite „Steuerpult“ des Simulators nur für Admins', async () => {
  // Administrator: Verwaltung › Geräte & Dienste › tab Integrationen › Simulator, the page loads the plugin's element.
  await adminPage.goto('/admin');
  await adminPage.getByRole('main').getByRole('link', { name: /^Geräte & Dienste/ }).click();
  // Geräte & Dienste opens on its Integrationen tab.
  await expect(adminPage).toHaveURL(/\/admin\/geraete-dienste\/integrationen$/);
  await adminPage.getByRole('main').getByRole('link', { name: /^Simulator/ }).click();
  await expect(adminPage).toHaveURL(/\/p\/simulator\/control$/);
  // The plugin's script renders the page (devices listed by its action list_devices).
  await expect(adminPage.locator('sim-control-page').getByRole('heading', { name: 'Simulator Lamp 2' })).toBeVisible();
  const ui = await ok(admin.request, 'GET', '/plugins/simulator/manifest-ui');
  expect(JSON.stringify(ui)).toContain('control');

  // Guest: no Verwaltung, the page in no navigation, not reachable.
  await guestPage.goto('/devices');
  const guestNav = guestPage.getByRole('navigation', { name: 'Hauptnavigation' });
  await expect(guestNav.getByRole('link', { name: 'Einstellungen' })).toBeVisible();
  await expect(guestNav.getByRole('link', { name: 'Verwaltung' })).toHaveCount(0);
  await expect(guestPage.getByRole('link', { name: 'Steuerpult' })).toHaveCount(0);
  const plugins = (await ok(guest.request, 'GET', '/plugins')) as Json;
  expect(JSON.stringify(plugins)).not.toContain('"control"');
  for (const path of ['/plugins/simulator/manifest-ui', '/plugins/simulator/assets/ui/control.js']) {
    const st = (await api(guest.request, 'GET', path)).status;
    expect([403, 404], `${path}: ${st}`).toContain(st);
  }
  const action = (await api(guest.request, 'POST', '/plugins/simulator/actions/list_devices', {})).status;
  expect([403, 404]).toContain(action);
  await guestPage.goto('/p/simulator/control');
  await expect(guestPage.getByRole('heading', { name: 'Seite nicht gefunden' })).toBeVisible();
  await expect(guestPage.locator('sim-control-page')).toHaveCount(0);
});

// --- 7. plugin crash (7.11, 7.12) ------------------------------------------------

test('Plugin-Absturz: Kern läuft weiter, Gesundheit zeigt den Fehler, Plugin wieder bereit', async () => {
  const health = await ok(admin.request, 'GET', '/health');
  const simBefore = (health.plugins as Json[]).find((p) => p.id === 'simulator');
  expect(simBefore).toMatchObject({ status: 'ready', restarts_24h: 0 });
  // In the container the plugins run isolated (launcher, own UIDs).
  expect((health.problems as Json[]).map((p) => p.kind)).not.toContain('plugin_isolation_disabled');

  // Test hook: the simulator answers and then exits with code 3.
  expect(await ok(admin.request, 'POST', '/plugins/simulator/actions/crash', {})).toEqual({ result: { ok: true } });

  // The core is not affected.
  for (let i = 0; i < 5; i++) {
    expect((await ok(admin.request, 'GET', '/devices')).devices.length).toBeGreaterThan(0);
    await new Promise((r) => setTimeout(r, 200));
  }

  // Health shows the crash; the supervisor restarts the plugin.
  await expect
    .poll(
      async () => {
        const h = await ok(admin.request, 'GET', '/health');
        const p = (h.plugins as Json[]).find((x) => x.id === 'simulator');
        return { status: p.status, restarted: p.restarts_24h >= 1, error: p.last_error };
      },
      { timeout: 30_000 }
    )
    .toEqual({ status: 'ready', restarted: true, error: expect.stringContaining('exit status 3') });
  await expect
    .poll(async () => {
      const devs = (await ok(admin.request, 'GET', '/devices')).devices as Json[];
      const lamp = devs.find((d) => d.id === sim['Simulator Lamp'].id);
      return lamp.capabilities[0].state.availability;
    })
    .toBe('available');

  await adminPage.goto('/admin/health');
  await expect(adminPage.getByRole('row').filter({ hasText: 'simulator' }).filter({ hasText: 'exit status 3' })).toBeVisible();
});

// --- 8. health of devices (7.12) -------------------------------------------------

test('Gesundheit: reagiert nicht, „erwartet offline“ ohne Meldung, Gäste ohne Plattformdaten', async () => {
  test.setTimeout(240_000);
  const plug = sim['Simulator Plug'].caps.switch;
  const problems = async (ctx: APIRequestContext) => (await ok(ctx, 'GET', '/health')).problems as Json[];

  // Unresponsive: the simulator accepts commands but never confirms them.
  await ok(admin.request, 'PATCH', '/admin/settings', { command_confirm_timeout: '1s' });
  await ok(admin.request, 'POST', '/plugins/simulator/actions/set_failure_mode', { mode: 'no_confirm' });
  try {
    const res = await ok(admin.request, 'POST', `/capabilities/${plug}/command`, { name: 'turn_on' });
    expect(res.pending).toBe(true);
    await expect
      .poll(async () => (await problems(admin.request)).some((p) => p.kind === 'unresponsive' && p.capability_id === plug), {
        timeout: 30_000
      })
      .toBe(true);
    await adminPage.goto('/admin/health');
    await expect(adminPage.getByText('reagiert nicht auf Befehle').first()).toBeVisible();
  } finally {
    await ok(admin.request, 'POST', '/plugins/simulator/actions/set_failure_mode', { mode: 'none' });
    await ok(admin.request, 'PATCH', '/admin/settings', { command_confirm_timeout: '10s' });
  }

  // The TV is offline by default: a problem after two minutes, none once
  // it is marked "expected offline".
  const tvCap = sim['Simulator TV'].caps.player;
  await expect
    .poll(async () => (await problems(admin.request)).some((p) => p.kind === 'unavailable' && p.capability_id === tvCap), {
      timeout: 180_000,
      intervals: [5_000]
    })
    .toBe(true);
  await ok(admin.request, 'PATCH', `/admin/capabilities/${tvCap}`, { expected_offline: true });
  await expect
    .poll(async () => (await problems(admin.request)).some((p) => p.capability_id === tvCap), { timeout: 30_000 })
    .toBe(false);

  // Guests see only the state of devices they may see, nothing of the platform.
  const guestHealth = await ok(guest.request, 'GET', '/health');
  expect(guestHealth.plugins).toBeUndefined();
  expect(guestHealth.resources).toBeUndefined();
  expect(guestHealth.figures).toBeUndefined();
  const visible = new Set(Object.values(sim['Simulator Lock'].caps));
  for (const p of guestHealth.problems as Json[]) {
    expect(p.plugin_id, JSON.stringify(p)).toBeUndefined();
    expect(visible.has(p.capability_id), JSON.stringify(p)).toBe(true);
  }
});
