/**
 * Kalender (Teilprojekt 7b, Design §14): the administrator adds a CalDAV
 * source in Verwaltung › Kalender (the fake server cmd/fake-caldav on
 * 127.0.0.1:18400, started by run.sh, with a one-off, a weekly and an all-day
 * event), takes its calendar and gives a role "Ansehen" and a user
 * "Bearbeiten". A user of the role sees the events on the standard dashboard
 * "Kalender" (created for new installations) and cannot write; the editor
 * creates an event in the widget's dialog, which reaches the fake server and
 * comes back with the next sync; a user without an entry sees nothing. Runs
 * after acceptance.spec.ts (installation) and independently of the others.
 */
import { expect, test, type Browser, type BrowserContext, type Page } from '@playwright/test';
import { adminContext, api, ok, PASSWORD, type Json } from './helpers';

test.describe.configure({ mode: 'serial' });

const FAKE = process.env.FAKE_CALDAV_URL ?? 'http://127.0.0.1:18400';
const ROLE = 'E2E Kalenderrolle';
const CALENDAR = 'E2E Familie';
const NEW_EVENT = 'E2E Elternabend';

let browser: Browser;
let admin: BrowserContext;
let page: Page;
let calendarId = '';
let dashSlug = '';
let viewer: BrowserContext | undefined;
let editor: BrowserContext | undefined;
let outsider: BrowserContext | undefined;

test.beforeAll(async ({ browser: b }) => {
  browser = b;
  admin = await adminContext(browser);
  page = await admin.newPage();
});

test.afterAll(async () => {
  await viewer?.close();
  await editor?.close();
  await outsider?.close();
  await admin?.close();
});

async function userContext(username: string): Promise<BrowserContext> {
  const ctx = await browser.newContext();
  await ok(ctx.request, 'POST', '/auth/login', { username, password: PASSWORD });
  return ctx;
}

async function createUser(username: string, displayName: string, roleIds: string[]): Promise<string> {
  return (await ok(admin.request, 'POST', '/admin/users', { username, display_name: displayName, password: PASSWORD, role_ids: roleIds })).id;
}

/** YYYY-MM-DD plus n days (calendar arithmetic, no time zone involved). */
function addDays(d: string, n: number): string {
  const t = new Date(`${d}T00:00:00Z`);
  t.setUTCDate(t.getUTCDate() + n);
  return t.toISOString().slice(0, 10);
}

/** The titles of the events of the next days as the caller sees them. */
async function titlesAs(ctx: BrowserContext): Promise<string[]> {
  const from = new Date().toISOString().slice(0, 10);
  const r = await api(ctx.request, 'GET', `/calendars/events?from=${addDays(from, -1)}&to=${addDays(from, 9)}`);
  expect(r.status).toBe(200);
  return (r.body.events as Json[]).map((e) => e.title);
}

async function puts(): Promise<string[]> {
  const res = await fetch(`${FAKE}/debug/puts`);
  return (await res.json()) as string[];
}

test('Verwaltung › Kalender: CalDAV-Quelle anlegen, Kalender übernehmen, Rechte vergeben', async () => {
  const roleId = (await ok(admin.request, 'POST', '/admin/roles', { name: ROLE })).id;
  await createUser('paula', 'Paula', [roleId]);
  const erikId = await createUser('erik', 'Erik', []);
  await createUser('nora', 'Nora', []);

  const dashboards = (await ok(admin.request, 'GET', '/admin/dashboards')).dashboards as Json[];
  const cal = dashboards.find((d) => d.template === 'calendar');
  expect(cal, `dashboards: ${dashboards.map((d) => d.title).join(', ')}`).toBeTruthy();
  dashSlug = cal.slug;

  await page.goto('/admin/calendars');
  await page.getByRole('button', { name: 'Quelle hinzufügen' }).click();
  const dialog = page.getByRole('dialog', { name: 'Quelle hinzufügen' });
  await dialog.getByLabel('Name der Quelle').fill('E2E Server');
  await dialog.getByLabel('Adresse').fill(`${FAKE}/`);
  await dialog.getByLabel('Benutzername').fill('e2e');
  await dialog.getByLabel('Passwort').fill('e2e-secret');
  await dialog.getByRole('button', { name: 'Verbindung prüfen' }).click();
  await expect(dialog.getByRole('checkbox', { name: new RegExp(CALENDAR) })).toBeChecked();
  await dialog.getByRole('button', { name: 'Quelle speichern' }).click();
  await expect(page).toHaveURL(/\/admin\/calendars\/sources\/[^/]+$/);

  // The core syncs a new source by itself; "Jetzt abgleichen" makes sure.
  await expect(page.getByRole('link', { name: CALENDAR })).toBeVisible();
  await page.getByRole('button', { name: 'Jetzt abgleichen' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Abgleich abgeschlossen' })).toBeVisible();

  await page.getByRole('link', { name: CALENDAR }).click();
  await expect(page).toHaveURL(/\/admin\/calendars\/[^/]+$/);
  calendarId = decodeURIComponent(page.url().split('/').pop() ?? '');

  await page.getByRole('button', { name: 'Recht hinzufügen' }).click();
  const grant = page.getByRole('dialog', { name: 'Recht hinzufügen' });
  await grant.getByRole('radio', { name: 'Rolle' }).check();
  await grant.getByRole('combobox', { name: 'Rolle' }).selectOption({ label: ROLE });
  await grant.getByRole('combobox', { name: 'Stufe' }).selectOption({ label: 'Ansehen' });
  await grant.getByRole('button', { name: 'Speichern' }).click();
  await expect(grant).toBeHidden();
  await expect(page.getByRole('row').filter({ hasText: ROLE }).filter({ hasText: 'Ansehen' })).toBeVisible();

  await page.getByRole('button', { name: 'Recht hinzufügen' }).click();
  const grant2 = page.getByRole('dialog', { name: 'Recht hinzufügen' });
  await grant2.getByRole('radio', { name: 'Benutzer' }).check();
  await grant2.getByRole('combobox', { name: 'Benutzer' }).selectOption({ label: 'Erik' });
  await grant2.getByRole('combobox', { name: 'Stufe' }).selectOption({ label: 'Bearbeiten' });
  await grant2.getByRole('button', { name: 'Speichern' }).click();
  await expect(grant2).toBeHidden();

  const access = await ok(admin.request, 'GET', `/admin/calendars/${calendarId}/access`);
  const entries = (Array.isArray(access) ? access : access.access) as Json[];
  expect(entries).toEqual(
    expect.arrayContaining([expect.objectContaining({ role_id: roleId, level: 'view' }), expect.objectContaining({ user_id: erikId, level: 'edit' })])
  );
});

test('Benutzer mit „Ansehen“ sieht die Termine auf dem Kalender-Dashboard, ändern darf er nichts', async () => {
  viewer = await userContext('paula');
  await expect.poll(() => titlesAs(viewer!), { timeout: 30_000 }).toEqual(expect.arrayContaining(['E2E Zahnarzt', 'E2E Chor', 'E2E Ausflug']));

  const vp = await viewer.newPage();
  await vp.goto(`/d/${dashSlug}`);
  await expect(vp.getByText('E2E Zahnarzt').first()).toBeVisible();
  await expect(vp.getByText('E2E Ausflug').first()).toBeVisible();
  await expect(vp.getByRole('button', { name: 'Termin anlegen' })).toHaveCount(0);
  await vp.close();

  const create = await api(viewer.request, 'POST', `/calendars/${calendarId}/events`, {
    title: 'Nicht erlaubt',
    all_day: true,
    start: addDays(new Date().toISOString().slice(0, 10), 1),
    end: addDays(new Date().toISOString().slice(0, 10), 1)
  });
  expect(create.status).toBe(403);
});

test('Benutzer mit „Bearbeiten“ legt einen Termin an: er liegt auf dem Server und kommt mit dem Abgleich zurück', async () => {
  editor = await userContext('erik');
  const day = addDays(new Date().toISOString().slice(0, 10), 2);

  const ep = await editor.newPage();
  await ep.goto(`/d/${dashSlug}`);
  await ep.getByRole('button', { name: 'Termin anlegen' }).first().click();
  const dialog = ep.getByRole('dialog', { name: 'Neuer Termin' });
  await dialog.getByLabel('Titel', { exact: true }).fill(NEW_EVENT);
  await dialog.getByLabel('Beginn', { exact: true }).fill(`${day}T19:00`);
  await dialog.getByLabel('Ende', { exact: true }).fill(`${day}T20:00`);
  await dialog.getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog).toBeHidden();

  // Written through to the server ...
  await expect.poll(async () => (await puts()).some((b) => b.includes(`SUMMARY:${NEW_EVENT}`))).toBe(true);
  // ... and in the store once the next sync has run.
  await ep.reload();
  await expect.poll(() => titlesAs(editor!), { timeout: 30_000 }).toContain(NEW_EVENT);
  await expect(ep.getByText(NEW_EVENT).first()).toBeVisible();
  await ep.close();

  // The viewer sees it, too.
  expect(await titlesAs(viewer!)).toContain(NEW_EVENT);
});

test('Benutzer ohne Eintrag sieht den Kalender nicht', async () => {
  outsider = await userContext('nora');
  expect((await ok(outsider.request, 'GET', '/calendars')).calendars).toEqual([]);
  expect(await titlesAs(outsider)).toEqual([]);
  expect((await api(outsider.request, 'POST', `/calendars/${calendarId}/events`, { title: 'x', all_day: true, start: '2030-01-01', end: '2030-01-01' })).status).toBe(404);

  const op = await outsider.newPage();
  await op.goto(`/d/${dashSlug}`);
  await expect(op.getByText('E2E Zahnarzt')).toHaveCount(0);
  await expect(op.getByText(CALENDAR)).toHaveCount(0);
  await op.close();
});
