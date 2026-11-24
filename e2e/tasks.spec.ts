/**
 * Aufgaben (Teilprojekt 7a, Design §13): the administrator creates a list in
 * Verwaltung › Aufgaben and gives a role "Abhaken"; on the standard dashboard
 * "Aufgaben" (created for new installations) a weekly task with a rotation
 * of two helper persons is set up in the widget's dialog; a user of the role
 * ticks it off (the next person is due, the due date jumps a week), undoes
 * it and ticks it in the week grid; a user without an entry sees neither the
 * list nor its name (widget "Keine Berechtigung", API 404). Runs after
 * acceptance.spec.ts (installation) and independently of the other files.
 *
 * Dates are the platform's (its time zone), read from the API ("today" of
 * GET /tasks/lists/{id}), not the test runner's clock.
 */
import { expect, test, type Browser, type BrowserContext, type Locator, type Page } from '@playwright/test';
import { adminContext, api, ok, PASSWORD, type Json } from './helpers';

test.describe.configure({ mode: 'serial' });

const LIST = 'E2E Putzplan';
const TASK = 'Bad putzen';
const ROLE = 'E2E Haushalt';
const ANNA = 'E2E Anna';
const BEN = 'E2E Ben';

let browser: Browser;
let admin: BrowserContext;
let page: Page;
let listId = '';
let taskSlug = '';
const persons: Record<string, string> = {};
let member: BrowserContext | undefined;
let outsider: BrowserContext | undefined;
let outsiderId = '';

test.beforeAll(async ({ browser: b }) => {
  browser = b;
  admin = await adminContext(browser);
  page = await admin.newPage();
});

test.afterAll(async () => {
  await member?.close();
  await outsider?.close();
  await admin?.close();
});

// --- helpers ------------------------------------------------------------------

/** A browser context signed in as a (non-admin) user created by this file. */
async function userContext(username: string): Promise<BrowserContext> {
  const ctx = await browser.newContext();
  await ok(ctx.request, 'POST', '/auth/login', { username, password: PASSWORD });
  return ctx;
}

async function createUser(username: string, displayName: string, roleIds: string[]): Promise<string> {
  return (await ok(admin.request, 'POST', '/admin/users', { username, display_name: displayName, password: PASSWORD, role_ids: roleIds })).id;
}

/** The list as the caller sees it (tasks and the platform's today). */
async function listAs(ctx: BrowserContext): Promise<Json> {
  return ok(ctx.request, 'GET', `/tasks/lists/${listId}`);
}

async function theTask(ctx: BrowserContext): Promise<Json> {
  const task = ((await listAs(ctx)).tasks as Json[]).find((x) => x.title === TASK);
  expect(task, `task ${TASK}`).toBeTruthy();
  return task;
}

/** YYYY-MM-DD plus n days (calendar arithmetic, no time zone involved). */
function addDays(d: string, n: number): string {
  const t = new Date(`${d}T00:00:00Z`);
  t.setUTCDate(t.getUTCDate() + n);
  return t.toISOString().slice(0, 10);
}

/** The row of the task in the task_list widget (the one with the tick circle or the edit button). */
function taskRow(p: Page, button: string): Locator {
  return p.locator('li').filter({ has: p.getByRole('button', { name: button, exact: true }) });
}

// --- Verwaltung › Aufgaben ----------------------------------------------------------

test('Verwaltung › Aufgaben: Liste anlegen und einer Rolle „Abhaken“ geben', async () => {
  const roleId = (await ok(admin.request, 'POST', '/admin/roles', { name: ROLE })).id;
  await createUser('lena', 'Lena', [roleId]);
  outsiderId = await createUser('tom', 'Tom', []);
  for (const name of [ANNA, BEN]) persons[name] = (await ok(admin.request, 'POST', '/admin/persons', { name })).id;

  // The standard dashboard "Aufgaben" exists on a new installation.
  const dashboards = (await ok(admin.request, 'GET', '/admin/dashboards')).dashboards as Json[];
  const todo = dashboards.find((d) => d.template === 'todo');
  expect(todo, `dashboards: ${dashboards.map((d) => d.title).join(', ')}`).toBeTruthy();
  taskSlug = todo.slug;

  await page.goto('/admin/tasks');
  await page.getByRole('button', { name: 'Liste anlegen' }).click();
  const create = page.getByRole('dialog', { name: 'Liste anlegen' });
  await create.getByLabel('Name').fill(LIST);
  await create.getByRole('button', { name: 'Liste anlegen' }).click();
  await expect(page).toHaveURL(/\/admin\/tasks\/[^/]+$/);
  listId = page.url().split('/').pop() ?? '';

  await page.getByRole('button', { name: 'Recht hinzufügen' }).click();
  const grant = page.getByRole('dialog', { name: 'Recht hinzufügen' });
  await grant.getByRole('radio', { name: 'Rolle' }).check();
  await grant.getByRole('combobox', { name: 'Rolle' }).selectOption({ label: ROLE });
  await grant.getByRole('combobox', { name: 'Stufe' }).selectOption({ label: 'Abhaken' });
  await grant.getByRole('button', { name: 'Speichern' }).click();
  await expect(grant).toBeHidden();
  await expect(page.getByRole('row').filter({ hasText: ROLE }).filter({ hasText: 'Abhaken' })).toBeVisible();

  const access = await ok(admin.request, 'GET', `/admin/tasks/lists/${listId}/access`);
  const entries = (Array.isArray(access) ? access : access.access) as Json[];
  expect(entries).toEqual([expect.objectContaining({ role_id: roleId, level: 'complete' })]);

  await page.goto('/admin/tasks');
  await expect(page.getByRole('row').filter({ hasText: LIST }).filter({ hasText: 'Abhaken' })).toBeVisible();
});

test('Aufgaben-Dashboard: wöchentliche Aufgabe mit Wechsel zweier Personen im Widget-Dialog anlegen', async () => {
  const today = (await listAs(admin)).today as string;
  expect(today).toMatch(/^\d{4}-\d{2}-\d{2}$/);

  await page.goto(`/d/${taskSlug}`);
  const field = page.getByRole('textbox', { name: 'Neue Aufgabe' });
  await field.fill(TASK);
  await page.locator('form.new').getByRole('button', { name: 'Hinzufügen' }).click();
  await page.getByRole('button', { name: `„${TASK}“ bearbeiten`, exact: true }).click();

  const dialog = page.getByRole('dialog', { name: 'Aufgabe bearbeiten' });
  await dialog.getByLabel('Fällig am').fill(today);
  await dialog.getByLabel('Wiederholen').check();
  await dialog.getByLabel('Abstand').selectOption({ label: 'Woche(n)' });
  await expect(dialog.getByRole('radio', { name: 'Nach festem Plan' })).toBeChecked();
  // The weekday of the due date is taken over; the preview starts with it.
  await expect(dialog.locator('.preview li')).toHaveCount(3);
  for (const name of [ANNA, BEN]) {
    await dialog.getByRole('combobox', { name: 'Person wählen' }).selectOption({ label: name });
    await dialog.getByRole('button', { name: 'Person hinzufügen' }).click();
  }
  await expect(dialog.locator('.rotation li')).toHaveText([`1. ${ANNA}`, `2. ${BEN}`].map((s) => new RegExp(s)));
  await dialog.getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog).toBeHidden();

  const task = await theTask(admin);
  expect(task.due_date).toBe(today);
  expect(task.recurrence).toMatchObject({ freq: 'weekly', interval: 1, mode: 'fixed' });
  expect(task.rotation).toEqual([persons[ANNA], persons[BEN]]);
  // Without an assignee the rotation's first person is due.
  expect(task.assignee_id).toBe(persons[ANNA]);
  await expect(taskRow(page, `„${TASK}“ abhaken`)).toContainText(ANNA);
});

test('Benutzer mit „Abhaken“ hakt ab: nächste Person, Fälligkeit springt, Rückgängig stellt her', async () => {
  member = await userContext('lena');
  const before = await theTask(member);
  const today = (await listAs(member)).today as string;
  expect(before.due_date).toBe(today);

  // Abhaken only: no field for new tasks, no edit dialog, no edit API.
  expect((await api(member.request, 'PATCH', `/tasks/${before.id}`, { title: 'x' })).status).toBe(403);

  const mp = await member.newPage();
  await mp.goto(`/d/${taskSlug}`);
  const tick = mp.getByRole('button', { name: `„${TASK}“ abhaken`, exact: true });
  const row = taskRow(mp, `„${TASK}“ abhaken`);
  await expect(row).toContainText(ANNA);
  await expect(row).toContainText('heute');
  await expect(mp.getByRole('textbox', { name: 'Neue Aufgabe' })).toHaveCount(0);
  await expect(mp.getByRole('button', { name: `„${TASK}“ bearbeiten` })).toHaveCount(0);

  await tick.click();
  const bar = mp.getByRole('status').filter({ hasText: `„${TASK}“ erledigt.` });
  await expect(bar).toBeVisible();
  // The recurring task stays open, moved on by a week and to the next person.
  await expect(row).toContainText(BEN);
  await expect(row).not.toContainText('heute');
  const after = await theTask(member);
  expect(after.id).toBe(before.id);
  expect(after.due_date).toBe(addDays(today, 7));
  expect(after.assignee_id).toBe(persons[BEN]);
  expect(after.done_at ?? null).toBeNull();

  await bar.getByRole('button', { name: 'Rückgängig' }).click();
  await expect(row).toContainText(ANNA);
  await expect(row).toContainText('heute');
  const undone = await theTask(member);
  expect(undone.due_date).toBe(today);
  expect(undone.assignee_id).toBe(persons[ANNA]);

  // Ticked in the week grid (today's cell) it moves on the same way.
  await mp.getByRole('button', { name: `„${TASK}“ für heute abhaken`, exact: true }).click();
  await expect.poll(async () => (await theTask(member!)).due_date).toBe(addDays(today, 7));
  expect((await theTask(member)).assignee_id).toBe(persons[BEN]);
  await expect(row).toContainText(BEN);
  await mp.close();
});

test('Benutzer ohne Eintrag sieht die Liste nicht: Widget „Keine Berechtigung“, API 404', async () => {
  outsider = await userContext('tom');
  const before = await theTask(admin);
  const taskId = before.id;

  expect(((await ok(outsider.request, 'GET', '/tasks/lists')).lists as Json[]).map((l) => l.id)).not.toContain(listId);
  expect((await api(outsider.request, 'GET', `/tasks/lists/${listId}`)).status).toBe(404);
  expect((await api(outsider.request, 'GET', `/tasks/${taskId}/history`)).status).toBe(404);
  expect((await api(outsider.request, 'POST', `/tasks/${taskId}/complete`, { expected_due: before.due_date })).status).toBe(404);
  // The refused tick changed nothing.
  const after = await theTask(admin);
  expect([after.due_date, after.assignee_id, after.last_done_at, after.updated_at]).toEqual([before.due_date, before.assignee_id, before.last_done_at, before.updated_at]);
  // The standard dashboard is only for those who see at least one list.
  expect((await api(outsider.request, 'GET', `/dashboards/${taskSlug}?form_factor=desktop`)).status).toBe(404);

  // A dashboard shared with him that holds the list's widget shows no name.
  const d = await ok(admin.request, 'POST', '/admin/dashboards', { title: 'E2E Fremde Liste', position: 98 });
  await ok(admin.request, 'PUT', `/admin/dashboards/${d.id}/access`, [{ user_id: outsiderId, allowed: true }]);
  const view = await ok(admin.request, 'GET', `/dashboards/${d.slug}?form_factor=desktop`);
  const layout = {
    version: 3,
    fit: view.layout.fit,
    tabs: [
      {
        id: view.layout.tabs[0].id,
        subheader: [],
        sections: [{ id: 's1', title: '', area_id: '', collapsible: false, widgets: [{ id: 'w1', type: 'task_list', x: 0, y: 0, w: 4, h: 4, config: { list_id: listId } }] }]
      }
    ]
  };
  await ok(admin.request, 'PUT', `/admin/dashboards/${d.id}/layouts/desktop`, { revision: view.revision, layout });

  const op = await outsider.newPage();
  await op.goto(`/d/${d.slug}`);
  await expect(op.getByText('Keine Berechtigung')).toBeVisible();
  await expect(op.getByText(LIST)).toHaveCount(0);
  await expect(op.getByText(TASK)).toHaveCount(0);
  await op.close();
});
