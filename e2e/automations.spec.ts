/**
 * Automationen und Benachrichtigungen (Teilprojekt 4): a rule "Taste doppelt
 * → Modus Kino an" built in the editor (dry run, simulator double press,
 * trace), a state rule on presence that does not override a manual command,
 * a critical notification in the center that is acknowledged, and the guest
 * view filter (no notification about a device the guest may not see). Runs
 * after acceptance.spec.ts (installation, simulator devices, the role "Gast"
 * with the user "gast") and independently of the other files.
 *
 * The simulator's "Simulator Button" is pressed with the action
 * trigger_event (reported {event, seq}; the seq has to change per press).
 */
import { expect, test, type BrowserContext, type Page } from '@playwright/test';
import { adminContext, api, ok, PASSWORD, type Json } from './helpers';

test.describe.configure({ mode: 'serial' });

let admin: BrowserContext;
let page: Page;
const caps: Record<string, string> = {};
let seq = 0;

test.beforeAll(async ({ browser }) => {
  admin = await adminContext(browser);
  page = await admin.newPage();
  const list = (await ok(admin.request, 'GET', '/admin/devices')).devices as Json[];
  for (const d of list) {
    for (const c of d.capabilities as Json[]) caps[`${d.name}/${c.key}`] = c.id;
  }
  for (const key of ['Simulator Button/button', 'Simulator Lamp/light', 'Simulator Double Switch/switch_1', 'Simulator Door Sensor/contact', 'Simulator Lock/lock']) {
    expect(caps[key], `capability ${key}: ${Object.keys(caps).join(', ')}`).toBeTruthy();
  }
});

test.afterAll(async () => {
  await admin?.close();
});

// --- helpers ------------------------------------------------------------------

/** A device-side change of a simulator capability (as if the device did it itself). */
async function simSet(externalId: string, reported: Json) {
  await ok(admin.request, 'POST', '/plugins/simulator/actions/trigger_event', { external_capability_id: externalId, reported });
}

/** The button was pressed (event is press, double_press, …). */
async function pressButton(event: string) {
  seq += 1;
  await simSet('sim-button.button', { event, seq });
}

/** The simulator's own view of a capability's reported state. */
async function simReported(externalId: string): Promise<Json> {
  const res = (await ok(admin.request, 'POST', '/plugins/simulator/actions/list_devices', {})).result;
  for (const d of res.devices as Json[]) {
    const c = (d.capabilities as Json[]).find((x) => x.id === externalId);
    if (c) return c.reported;
  }
  throw new Error(`no simulator capability ${externalId}`);
}

async function modeByName(name: string): Promise<Json | undefined> {
  return ((await ok(admin.request, 'GET', '/admin/modes')).modes as Json[]).find((m) => m.name === name);
}

async function traces(id: string): Promise<Json[]> {
  return (await ok(admin.request, 'GET', `/admin/automations/${id}/traces`)).traces as Json[];
}

// --- Taste doppelt -> Modus Kino an --------------------------------------------

test('Modus anlegen und Regel "Taste doppelt → Modus Kino an" im Editor bauen; Probelauf zeigt die Aktion', async () => {
  await page.goto('/admin/helpers');
  await page.getByRole('button', { name: 'Modus anlegen' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Name').fill('Kino');
  await dialog.getByRole('button', { name: 'Speichern' }).click();
  await expect(page.getByRole('row').filter({ hasText: 'Kino' })).toBeVisible();
  expect((await modeByName('Kino'))?.on).toBe(false);

  await page.goto('/admin/automations/new?kind=event');
  await page.getByPlaceholder('z. B. Licht bei Bewegung').fill('E2E Kino per Doppeldruck');

  const trigger = page.getByTestId('trigger');
  await trigger.getByLabel('Art').selectOption({ label: 'Taste / Ereignis' });
  await trigger.getByLabel('Gerät / Fähigkeit').selectOption(caps['Simulator Button/button']);
  await trigger.getByLabel('Ereignisse').fill('double_press');
  await trigger.getByLabel('Ereignisse').press('Tab');

  await page.getByLabel('Aktion hinzufügen').selectOption({ label: 'Modus setzen' });
  const action = page.getByTestId('action');
  const selects = action.locator('select');
  await selects.nth(1).selectOption({ label: 'Kino' });
  await selects.nth(2).selectOption({ label: 'an' });
  await expect(page.getByText('So liest sich die Regel:')).toBeVisible();

  await page.getByLabel('Nach dem Speichern einschalten').check();

  // Dry run: the first trigger is simulated, nothing is switched.
  await page.getByRole('button', { name: 'Probelauf starten' }).click();
  const dry = page.locator('section[aria-labelledby="h-dry"]');
  await expect(dry.getByTestId('step').filter({ hasText: 'Modus setzen' }).filter({ hasText: 'würde ausgeführt' })).toBeVisible();
  expect((await modeByName('Kino'))?.on).toBe(false);

  await page.getByRole('button', { name: 'Speichern', exact: true }).click();
  await expect(page).toHaveURL(/\/admin\/automations\/(?!new)[^/]+$/);
  await expect(page.getByText('aktiv', { exact: true }).first()).toBeVisible();
});

test('Doppeldruck am Simulator löst die Regel aus, Ablaufprotokoll zeigt den Lauf', async () => {
  // A single press does not match "double_press".
  await pressButton('press');
  await page.waitForTimeout(500);
  expect((await modeByName('Kino'))?.on).toBe(false);

  await pressButton('double_press');
  await expect.poll(async () => (await modeByName('Kino'))?.on, { timeout: 20_000 }).toBe(true);

  const section = page.locator('section[aria-labelledby="h-trace"]');
  await section.getByRole('button', { name: 'Aktualisieren' }).click();
  const run = section.getByTestId('trace');
  await expect(run).toHaveCount(1);
  await expect(run.locator('[data-result="ok"]').first()).toBeVisible();
  await run.getByRole('button').first().click(); // expand the steps
  await expect(run.getByTestId('step').filter({ hasText: 'Modus setzen' })).toBeVisible();

  const list = (await ok(admin.request, 'GET', '/admin/automations')).automations as Json[];
  const rule = list.find((a) => a.name === 'E2E Kino per Doppeldruck');
  expect(rule).toBeTruthy();
  const stored = await traces(rule!.id);
  expect(stored).toHaveLength(1);
  expect(stored[0].trigger.event).toBe('double_press');
});

// --- Zustandsregel, Anwesenheit, Handbefehl ------------------------------------

test('Zustandsregel hält das Licht aus; ein Handbefehl "an" bleibt bestehen', async () => {
  const door = caps['Simulator Door Sensor/contact'];
  const lamp = caps['Simulator Double Switch/switch_1'];

  // Someone is home (the door sensor is the presence source), the light is on.
  // The first switch of the double switch stands in for the lamp: acceptance.spec.ts
  // commanded both lamps by hand, which locks them against rules for 60 minutes.
  await simSet('sim-door.contact', { on: true });
  await simSet('sim-double-switch.1', { on: true });
  const person = await ok(admin.request, 'POST', '/admin/persons', { name: 'E2E Person', user_id: '', debounce_seconds: 0, sources: [door] });
  await expect
    .poll(async () => ((await ok(admin.request, 'GET', '/admin/persons')).persons as Json[]).find((p) => p.id === person.id)?.present, { timeout: 20_000 })
    .toBe(true);

  const rule = await ok(admin.request, 'POST', '/admin/automations', {
    name: 'E2E Licht aus bei Abwesenheit',
    kind: 'state',
    enabled: true,
    definition: {
      version: 1,
      condition: { type: 'presence', person_id: person.id, to: 'absent' },
      target: { type: 'command', capability_id: lamp, name: 'turn_off' },
      else_target: null,
      delay_seconds: 0
    }
  });
  const away = async () => {
    await simSet('sim-door.contact', { on: false });
    await expect
      .poll(async () => ((await ok(admin.request, 'GET', '/admin/persons')).persons as Json[]).find((p) => p.id === person.id)?.present, { timeout: 20_000 })
      .toBe(false);
  };
  const home = async () => {
    await simSet('sim-door.contact', { on: true });
    await expect
      .poll(async () => ((await ok(admin.request, 'GET', '/admin/persons')).persons as Json[]).find((p) => p.id === person.id)?.present, { timeout: 20_000 })
      .toBe(true);
  };

  // Nobody home: the rule switches the lamp off.
  await away();
  await expect.poll(async () => (await simReported('sim-double-switch.1')).on, { timeout: 20_000 }).toBe(false);

  // A person switches it on by hand ...
  await ok(admin.request, 'POST', `/capabilities/${lamp}/command`, { name: 'turn_on' });
  await expect.poll(async () => (await simReported('sim-double-switch.1')).on, { timeout: 20_000 }).toBe(true);

  // ... and the rule, whose condition becomes true again, leaves it alone.
  await home();
  await away();
  await expect
    .poll(async () => JSON.stringify(await traces(rule.id)).includes('manual_override'), { timeout: 20_000, message: 'trace shows the manual override' })
    .toBe(true);
  expect((await simReported('sim-double-switch.1')).on).toBe(true);
  await page.waitForTimeout(1000);
  expect((await simReported('sim-double-switch.1')).on).toBe(true);

  await ok(admin.request, 'POST', `/admin/automations/${rule.id}/disable`);
});

// --- Benachrichtigungen ---------------------------------------------------------

test('Kritische Mitteilung erscheint im Zentrum und wird bestätigt; Gast ohne Sicht auf die Lampe bekommt nichts darüber', async ({ browser }) => {
  const rule = await ok(admin.request, 'POST', '/admin/automations', {
    name: 'E2E Taste meldet',
    kind: 'event',
    enabled: true,
    definition: {
      version: 1,
      triggers: [{ type: 'event', capability_id: caps['Simulator Button/button'], events: ['triple_press'] }],
      conditions: [],
      actions: [
        {
          type: 'notify',
          level: 'critical',
          title: 'E2E Lampe kritisch',
          body: 'Die Lampe meldet etwas.',
          key: 'e2e-lamp',
          capability_ids: [caps['Simulator Lamp/light']],
          recipients: { all_users: true }
        },
        {
          type: 'notify',
          level: 'info',
          title: 'E2E Schloss Info',
          body: 'Das Schloss meldet etwas.',
          key: 'e2e-lock',
          capability_ids: [caps['Simulator Lock/lock']],
          recipients: { all_users: true }
        }
      ]
    }
  });

  await pressButton('triple_press');

  // The administrator sees both in the center; the critical one needs an acknowledgement.
  await page.goto('/devices');
  const bell = page.getByRole('button', { name: /^Mitteilungen/ });
  await expect(bell).toBeVisible();
  await bell.click();
  const center = page.getByRole('dialog', { name: 'Mitteilungen' });
  const critical = center.locator('li.item').filter({ hasText: 'E2E Lampe kritisch' });
  await expect(critical).toBeVisible();
  await expect(critical.getByText('Bestätigung erforderlich')).toBeVisible();
  await expect(center.locator('li.item').filter({ hasText: 'E2E Schloss Info' })).toBeVisible();
  await critical.getByRole('button', { name: 'Bestätigen' }).click();
  await expect(critical.getByText('Bestätigt')).toBeVisible();
  await expect(critical.getByText('Bestätigung erforderlich')).toHaveCount(0);

  // The guest ("Gast": control on the lock, nothing on the lamp) gets the lock message only.
  const guest = await browser.newContext();
  try {
    await ok(guest.request, 'POST', '/auth/login', { username: 'gast', password: PASSWORD });
    await expect
      .poll(async () => ((await ok(guest.request, 'GET', '/me/notifications')).notifications as Json[]).map((n) => n.title), { timeout: 20_000 })
      .toContain('E2E Schloss Info');
    const titles = ((await ok(guest.request, 'GET', '/me/notifications')).notifications as Json[]).map((n) => n.title);
    expect(titles).not.toContain('E2E Lampe kritisch');
    expect((await api(guest.request, 'POST', '/me/notifications/read-all')).status).toBeLessThan(300);

    const guestPage = await guest.newPage();
    await guestPage.goto('/devices');
    await guestPage.getByRole('button', { name: /^Mitteilungen/ }).click();
    const gc = guestPage.getByRole('dialog', { name: 'Mitteilungen' });
    await expect(gc.getByText('E2E Schloss Info')).toBeVisible();
    await expect(gc.getByText('E2E Lampe kritisch')).toHaveCount(0);
  } finally {
    await guest.close();
  }

  await ok(admin.request, 'POST', `/admin/automations/${rule.id}/disable`);
});
