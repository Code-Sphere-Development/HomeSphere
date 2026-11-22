/**
 * Apps (Teilprojekt 5): an app (cmd/fake-app, an upstream on
 * 127.0.0.1:18200) is embedded in port mode, shown only to a role that is
 * granted it, framed with a ticket login, kept apart from the platform's
 * cookies and locked again when the grant is revoked. Runs after
 * acceptance.spec.ts (installation, administrator) and independently of the
 * other files; it creates its own role and user.
 */
import { expect, test, type BrowserContext, type Page } from '@playwright/test';
import { adminContext, api, ok, PASSWORD } from './helpers';

test.describe.configure({ mode: 'serial' });

let admin: BrowserContext;
let user: BrowserContext;
let userPage: Page;
let appId = '';
let roleId = '';
let origin = '';

test.beforeAll(async ({ browser }) => {
  admin = await adminContext(browser);
});

test.afterAll(async () => {
  await user?.close();
  await admin?.close();
});

const nav = (page: Page) => page.getByRole('navigation', { name: 'Hauptnavigation' });

test('Admin legt die App "Fake" im Port-Modus an; ein Benutzer ohne Freigabe sieht sie nicht', async ({ browser }) => {
  const app = await ok(admin.request, 'POST', '/admin/apps', { name: 'Fake', upstream_url: 'http://127.0.0.1:18200', open_mode: 'frame', port: 8100 });
  appId = app.id;
  expect(app.slug).toBe('fake');
  origin = app.origin;
  expect(origin).toMatch(/^http:\/\/127\.0\.0\.1:8100$/);

  roleId = (await ok(admin.request, 'POST', '/admin/roles', { name: 'App-Nutzer' })).id;
  const invite = await ok(admin.request, 'POST', '/admin/invites', { role_ids: [roleId], expires_in_hours: 24 });
  user = await browser.newContext();
  userPage = await user.newPage();
  await userPage.goto(invite.url.replace(/^https?:\/\/[^/]+/, ''));
  await userPage.getByLabel('Benutzername').fill('appnutzer');
  await userPage.getByLabel('Anzeigename').fill('App Nutzer');
  await userPage.getByLabel('Passwort').fill(PASSWORD);
  await userPage.getByRole('button', { name: 'Konto anlegen' }).click();
  await expect(nav(userPage)).toBeVisible();

  await expect(nav(userPage).getByRole('link', { name: 'Fake' })).toHaveCount(0);
  await userPage.goto('/apps/fake');
  await expect(userPage.getByRole('heading', { name: 'App nicht gefunden' })).toBeVisible();
  // The launch endpoint gives the same answer as for an app that does not exist.
  expect((await api(user.request, 'POST', `/apps/${appId}/launch`, {})).status).toBe(404);
});

test('Nach der Freigabe der Rolle öffnet der Benutzer die App im Frame', async () => {
  await ok(admin.request, 'PUT', `/admin/apps/${appId}/access`, [{ role_id: roleId, allowed: true }]);
  await userPage.goto('/devices');
  await nav(userPage).getByRole('link', { name: 'Fake' }).click();
  await expect(userPage).toHaveURL(/\/apps\/fake$/);
  await expect(userPage.frameLocator('iframe').getByRole('heading', { name: 'Fake App' })).toBeVisible();
});

test('Die App erhält keine Cookies der Plattform (sh_…)', async () => {
  // Cookies are shared between ports of one host: the browser sends the
  // platform session to the app origin too, the proxy has to strip it.
  const cookies = await user.cookies();
  expect(cookies.some((c) => c.name === 'sh_session')).toBe(true);
  expect(cookies.some((c) => c.name.startsWith('sh_app_'))).toBe(true);
  const res = await userPage.goto(`${origin}/whoami-cookies`);
  expect(res?.status()).toBe(200);
  const body = await userPage.locator('body').innerText();
  expect(body).toContain('cookies:');
  expect(body).not.toContain('sh_');
});

test('Eine Weiterleitung der App landet auf dem App-Origin, nicht auf dem Upstream', async () => {
  await userPage.goto(`${origin}/redirect`);
  expect(userPage.url()).toBe(`${origin}/`);
  await expect(userPage.getByRole('heading', { name: 'Fake App' })).toBeVisible();
});

test('Ein Set-Cookie sh_session der App wird verworfen; die Plattform-Sitzung gilt weiter', async () => {
  await userPage.goto(`${origin}/set-platform-cookie`);
  expect((await user.cookies()).filter((c) => c.name === 'sh_session' && c.value === 'evil')).toHaveLength(0);
  expect((await api(user.request, 'GET', '/me')).status).toBe(200);
});

test('Der Direktaufruf des App-Ports ohne Cookie führt zur Anmeldung der Plattform', async ({ browser }) => {
  const anon = await browser.newContext();
  try {
    const page = await anon.newPage();
    await page.goto(`${origin}/`);
    await expect(page).toHaveURL(/127\.0\.0\.1:8080\/login/);
  } finally {
    await anon.close();
  }
});

test('Widerruf der Freigabe sperrt die App; nach spätestens 11 s landet der Aufruf bei "nicht gefunden"', async () => {
  await ok(admin.request, 'PUT', `/admin/apps/${appId}/access`, []);
  // The app session is rechecked every 10 s: poll until the proxy sends the browser away.
  await expect
    .poll(
      async () => {
        const res = await user.request.get(`${origin}/`, { maxRedirects: 0 });
        return res.status() >= 300 && res.status() < 400;
      },
      { timeout: 15_000, intervals: [1000] }
    )
    .toBe(true);
  await userPage.goto(`${origin}/`);
  await expect(userPage).toHaveURL(/127\.0\.0\.1:8080\/apps\/fake/);
  await expect(userPage.getByRole('heading', { name: 'App nicht gefunden' })).toBeVisible();
});
