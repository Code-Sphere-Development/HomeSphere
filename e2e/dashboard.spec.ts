/**
 * Oberfläche (Teilprojekt 3, Design §12): dashboard editor with layouts per
 * form factor, converting a standard dashboard (Verwaltung), guest view, camera live
 * image, colour scheme, kiosk mode and widget packages. Runs after
 * acceptance.spec.ts (installation, simulator devices, the role "Gast" with
 * the user "gast") and independently of the Zigbee cases.
 */
import { expect, test, type BrowserContext, type Locator, type Page } from '@playwright/test';
import { join } from 'node:path';
import { crc32 } from 'node:zlib';
import { adminContext, api, ok, PASSWORD, type Json } from './helpers';

test.describe.configure({ mode: 'serial' });

let admin: BrowserContext;
let page: Page;
let slug = '';
let dashboardId = '';

test.beforeAll(async ({ browser }) => {
  admin = await adminContext(browser);
  page = await admin.newPage();
});

test.afterAll(async () => {
  await admin?.close();
});

// --- helpers ------------------------------------------------------------------

/** The edit tile of a widget (by a part of its label). */
function tile(p: Page, name: string): Locator {
  return p.locator(`[data-edit-tile][aria-label*="${name}"]`).first();
}

/** Column, row, width and height read from a tile's label. */
async function geometry(t: Locator) {
  const label = (await t.getAttribute('aria-label')) ?? '';
  const m = /Spalte (\d+), Zeile (\d+), Größe (\d+) × (\d+)/.exec(label);
  if (!m) throw new Error(`no geometry in "${label}"`);
  return { x: +m[1], y: +m[2], w: +m[3], h: +m[4] };
}

/** The "Meine Endgeräte" entry of the browser the page runs in. */
function thisClient(p: Page): Locator {
  return p.locator('li.client').filter({ hasText: 'dieses Endgerät' });
}

async function addWidget(p: Page, search: string) {
  await p.getByRole('toolbar').getByRole('button', { name: 'Widget hinzufügen' }).click();
  const dialog = p.getByRole('dialog', { name: 'Widget hinzufügen' });
  await dialog.getByRole('searchbox', { name: 'Suche' }).fill(search);
  await dialog.getByRole('button', { name: 'Hinzufügen' }).first().click();
  await expect(dialog).toBeHidden();
}

async function save(p: Page) {
  await p.getByRole('button', { name: 'Speichern', exact: true }).click();
  await expect(p.getByRole('status').filter({ hasText: 'Gespeichert.' })).toBeVisible();
}

async function layoutOf(ctx: BrowserContext, slugOrId: string, ff: string): Promise<Json> {
  return ok(ctx.request, 'GET', `/dashboards/${slugOrId}?form_factor=${ff}`);
}

/** The grid widgets of all tabs (layout version 3). */
function widgetsOf(view: Json): Json[] {
  expect(view.layout.version).toBe(3);
  return (view.layout.tabs as Json[]).flatMap((t) => (t.sections as Json[]).flatMap((s) => s.widgets as Json[]));
}

/** A zip with stored (uncompressed) entries: enough for a widget package. */
function makeZip(files: Record<string, string>): Buffer {
  const parts: Buffer[] = [];
  const central: Buffer[] = [];
  let offset = 0;
  for (const [name, text] of Object.entries(files)) {
    const nameB = Buffer.from(name);
    const data = Buffer.from(text);
    const crc = crc32(data);
    const local = Buffer.alloc(30);
    local.writeUInt32LE(0x04034b50, 0);
    local.writeUInt16LE(20, 4); // version needed
    local.writeUInt32LE(crc >>> 0, 14);
    local.writeUInt32LE(data.length, 18);
    local.writeUInt32LE(data.length, 22);
    local.writeUInt16LE(nameB.length, 26);
    parts.push(local, nameB, data);
    const c = Buffer.alloc(46);
    c.writeUInt32LE(0x02014b50, 0);
    c.writeUInt16LE((3 << 8) | 20, 4); // made by Unix, so the mode below counts
    c.writeUInt16LE(20, 6);
    c.writeUInt32LE(crc >>> 0, 16);
    c.writeUInt32LE(data.length, 20);
    c.writeUInt32LE(data.length, 24);
    c.writeUInt16LE(nameB.length, 28);
    c.writeUInt32LE((0o100644 << 16) >>> 0, 38); // external attributes: regular file 0644
    c.writeUInt32LE(offset, 42);
    central.push(c, nameB);
    offset += local.length + nameB.length + data.length;
  }
  const dir = Buffer.concat(central);
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50, 0);
  end.writeUInt16LE(central.length / 2, 8);
  end.writeUInt16LE(central.length / 2, 10);
  end.writeUInt32LE(dir.length, 12);
  end.writeUInt32LE(offset, 16);
  return Buffer.concat([...parts, dir, end]);
}

// --- editor ---------------------------------------------------------------------

test('Editor: Dashboard anlegen, zwei Kacheln hinzufügen, verschieben, vergrößern, speichern', async () => {
  const d = await ok(admin.request, 'POST', '/admin/dashboards', { title: 'E2E Wohnung', position: 99 });
  slug = d.slug;
  dashboardId = d.id;
  const roles = (await ok(admin.request, 'GET', '/admin/roles')).roles as Json[];
  const guestRole = roles.find((r) => r.name === 'Gast');
  expect(guestRole).toBeTruthy();
  await ok(admin.request, 'PUT', `/admin/dashboards/${d.id}/access`, [{ role_id: guestRole.id, allowed: true }]);

  await page.goto(`/d/${slug}`);
  await page.getByRole('button', { name: 'Bearbeiten' }).click();
  const toolbar = page.getByRole('toolbar', { name: 'Dashboard bearbeiten' });
  await expect(toolbar.getByRole('button', { name: 'Desktop', exact: true })).toHaveAttribute('aria-pressed', 'true');

  await addWidget(page, 'Simulator Lamp');
  await addWidget(page, 'Simulator Lock');
  await addWidget(page, 'Simulator Camera');
  await expect(page.locator('[data-edit-tile]')).toHaveCount(3);

  // Keyboard: arrow keys move, Shift+arrow keys resize (same code path as dragging).
  const lamp = tile(page, 'Simulator Lamp');
  const before = await geometry(lamp);
  await lamp.focus();
  await page.keyboard.press('ArrowDown');
  await expect.poll(async () => (await geometry(lamp)).y).toBe(before.y + 1);
  await page.keyboard.press('Shift+ArrowRight');
  await expect.poll(async () => (await geometry(lamp)).w).toBe(before.w + 1);
  const edited = await geometry(lamp);
  await expect(toolbar.getByRole('button', { name: 'Speichern', exact: true })).toBeEnabled();

  await save(page);
  await page.getByRole('button', { name: 'Fertig' }).click();

  // The reload shows the same.
  await page.reload();
  await expect(page.getByText('Simulator Lock').first()).toBeVisible();
  const stored = widgetsOf(await layoutOf(admin, slug, 'desktop'));
  expect(stored).toHaveLength(3);
  const lampStored = stored.find((w) => w.capability_id && w.w === edited.w && w.h === edited.h && w.x === edited.x - 1 && w.y === edited.y - 1);
  expect(lampStored, JSON.stringify(stored)).toBeTruthy();
  await page.getByRole('button', { name: 'Bearbeiten' }).click();
  expect(await geometry(tile(page, 'Simulator Lamp'))).toEqual(edited);
  await page.getByRole('button', { name: 'Fertig' }).click();
});

test('Handy hat ein eigenes Layout, das Tablet erbt vom Desktop', async () => {
  const desktop = widgetsOf(await layoutOf(admin, slug, 'desktop'));
  let view = await layoutOf(admin, slug, 'phone');
  expect(view.inherited_from).toBe('desktop');

  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(`/d/${slug}`);
  await page.getByRole('button', { name: 'Bearbeiten' }).click();
  const toolbar = page.getByRole('toolbar', { name: 'Dashboard bearbeiten' });
  await expect(toolbar.getByRole('button', { name: 'Handy', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByText('Erbt von Desktop')).toBeVisible();
  await page.getByRole('button', { name: 'Eigenes Layout anlegen' }).click();
  await expect(toolbar).toContainText('Eigenes Layout· Ungespeicherte Änderungen');

  // The phone shows one tile less than the desktop.
  const cam = tile(page, 'Simulator Camera');
  await cam.focus();
  await page.keyboard.press('Delete');
  await expect(page.locator('[data-edit-tile]')).toHaveCount(desktop.length - 1);
  await save(page);
  await page.getByRole('button', { name: 'Fertig' }).click();

  view = await layoutOf(admin, slug, 'phone');
  expect(view.inherited_from).toBeNull();
  expect(widgetsOf(view)).toHaveLength(desktop.length - 1);
  expect(widgetsOf(await layoutOf(admin, slug, 'desktop'))).toHaveLength(desktop.length);

  // Tablet: nothing of its own, it inherits from the desktop (not from the phone).
  const tablet = await layoutOf(admin, slug, 'tablet');
  expect(tablet.inherited_from).toBe('desktop');
  expect(widgetsOf(tablet)).toHaveLength(desktop.length);
  await page.setViewportSize({ width: 820, height: 1180 });
  await page.goto(`/d/${slug}`);
  await page.getByRole('button', { name: 'Bearbeiten' }).click();
  await expect(toolbar.getByRole('button', { name: 'Tablet', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByText('Erbt von Desktop')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Eigenes Layout anlegen' })).toBeVisible();
  await expect(page.locator('[data-edit-tile]')).toHaveCount(desktop.length);
  await page.getByRole('button', { name: 'Fertig' }).click();
  await page.setViewportSize({ width: 1280, height: 720 });
});

test('Standard-Dashboard „Beleuchtung“ unter Verwaltung umwandeln und bearbeiten', async () => {
  const list = (await ok(admin.request, 'GET', '/admin/dashboards')).dashboards as Json[];
  const lighting = list.find((x) => x.template === 'lighting');
  expect(lighting).toBeTruthy();

  // A standard dashboard has no edit button on the dashboard itself.
  await page.goto(`/d/${lighting.slug}`);
  await expect(page.getByRole('heading', { name: lighting.title })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Bearbeiten' })).toHaveCount(0);

  // Converting happens under Verwaltung › Dashboards.
  await page.goto('/admin/dashboards');
  // The convert button sits in the edit dialog; a confirmation follows.
  await page.getByRole('row', { name: new RegExp(lighting.title) }).getByRole('button', { name: 'Bearbeiten' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'In eigenes Dashboard umwandeln' }).click();
  await page.getByRole('dialog').last().getByRole('button', { name: 'In eigenes Dashboard umwandeln' }).click();
  await page.getByRole('row', { name: new RegExp(lighting.title) }).getByRole('button', { name: 'Bearbeiten' }).click();
  await expect(page.getByRole('dialog').getByRole('button', { name: 'In eigenes Dashboard umwandeln' })).toHaveCount(0);
  await page.getByRole('dialog').getByRole('button', { name: 'Abbrechen' }).click();

  // Now it is editable on the dashboard: remove one tile and save.
  await page.goto(`/d/${lighting.slug}`);
  await page.getByRole('button', { name: 'Bearbeiten' }).click();
  await expect(page.locator('[data-edit-tile]').first()).toBeVisible();
  const count = await page.locator('[data-edit-tile]').count();
  expect(count).toBeGreaterThan(1);
  await page.locator('[data-edit-tile]').first().focus();
  await page.keyboard.press('Delete');
  await expect(page.locator('[data-edit-tile]')).toHaveCount(count - 1);
  await save(page);
  await page.getByRole('button', { name: 'Fertig' }).click();

  const after = (await ok(admin.request, 'GET', '/admin/dashboards')).dashboards as Json[];
  expect(after.find((x) => x.id === lighting.id)?.template).toBeNull();
  expect(widgetsOf(await layoutOf(admin, lighting.slug, 'desktop'))).toHaveLength(count - 1);
});

// --- guest ------------------------------------------------------------------------

test('Gast sieht auf dem freigegebenen Dashboard nur Kacheln seiner Geräte', async ({ browser }) => {
  const guest = await browser.newContext();
  try {
    await ok(guest.request, 'POST', '/auth/login', { username: 'gast', password: PASSWORD });
    const gp = await guest.newPage();
    await gp.goto(`/d/${slug}`);
    await expect(gp.getByText('Simulator Lock').first()).toBeVisible();
    await expect(gp.getByText('Simulator Lamp')).toHaveCount(0);
    await expect(gp.getByText('Simulator Camera')).toHaveCount(0);
    await expect(gp.getByRole('button', { name: 'Bearbeiten' })).toHaveCount(0);

    const view = widgetsOf(await layoutOf(guest, slug, 'desktop'));
    expect(view).toHaveLength(1);
    // Editing is for administrators only.
    expect((await api(guest.request, 'GET', `/admin/dashboards/${dashboardId}/layouts/desktop`)).status).toBeGreaterThanOrEqual(403);
  } finally {
    await guest.close();
  }
});

// --- tabs and subheader ------------------------------------------------------------

test('Zweiter Tab „Obergeschoss“ mit Info-Chip: ein Benutzer sieht unter /d/<slug>/obergeschoss die Anzahl', async ({ browser }) => {
  const d = await ok(admin.request, 'POST', '/admin/dashboards', { title: 'E2E Zonen', position: 97 });
  const devices = (await ok(admin.request, 'GET', '/devices')).devices as Json[];
  const lamp = devices.find((x) => x.name === 'Simulator Lamp');
  expect(lamp).toBeTruthy();
  const userId = (await ok(admin.request, 'POST', '/admin/users', { username: 'zoe', display_name: 'Zoe', password: PASSWORD, role_ids: [] })).id;
  await ok(admin.request, 'POST', '/admin/grants', { user_id: userId, target_kind: 'device', target_id: lamp.id, level: 'view' });
  await ok(admin.request, 'PUT', `/admin/dashboards/${d.id}/access`, [{ user_id: userId, allowed: true }]);

  // The administrator adds the tab and a light count chip in the editor.
  await page.goto(`/d/${d.slug}`);
  await page.getByRole('button', { name: 'Bearbeiten' }).click();
  await page.getByRole('button', { name: 'Tab hinzufügen' }).click();
  const titleDialog = page.getByRole('dialog');
  await titleDialog.getByLabel('Titel des Tabs').fill('Obergeschoss');
  await titleDialog.getByRole('button', { name: 'Hinzufügen' }).click();
  await expect(page.getByRole('button', { name: 'Obergeschoss', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await page.getByRole('button', { name: 'Info hinzufügen' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Info: Anzahl hinzufügen' }).click();
  // The required display type starts with the first value (light); the settings open at once.
  const settings = page.getByRole('dialog');
  await expect(settings.getByLabel(/^Anzeigeart/)).toHaveValue('light');
  await settings.getByRole('button', { name: 'Übernehmen' }).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Einstellungen von „Info: Anzahl: Lichter an“' })).toBeVisible();
  await save(page);
  await page.getByRole('button', { name: 'Fertig' }).click();

  const view = await ok(admin.request, 'GET', `/dashboards/${d.slug}?form_factor=desktop`);
  expect((view.tabs as Json[]).map((t) => t.id)).toEqual(['main', 'obergeschoss']);
  const og = (view.layout.tabs as Json[]).find((t) => t.id === 'obergeschoss');
  expect(og.subheader).toEqual([expect.objectContaining({ type: 'info_count', config: { display_type: 'light' } })]);

  // The user opens the tab directly and sees the chip with a number.
  const user = await browser.newContext();
  try {
    await ok(user.request, 'POST', '/auth/login', { username: 'zoe', password: PASSWORD });
    const up = await user.newPage();
    await up.goto(`/d/${d.slug}/obergeschoss`);
    await expect(up.getByRole('navigation', { name: 'Tabs' }).getByRole('link', { name: 'Obergeschoss' })).toHaveAttribute('aria-current', 'page');
    const chip = up.locator('ul.subheader li').filter({ hasText: 'Lichter an' });
    await expect(chip).toHaveCount(1);
    await expect(chip).toHaveText(/^\s*\d+\s+Lichter an\s*$/);
    // The first tab has no chip.
    await up.goto(`/d/${d.slug}`);
    await expect(up.getByRole('navigation', { name: 'Tabs' }).getByRole('link', { name: 'Übersicht' })).toHaveAttribute('aria-current', 'page');
    await expect(up.locator('ul.subheader')).toHaveCount(0);
  } finally {
    await user.close();
  }
});

// --- dashboard settings and background -------------------------------------------

test('Dashboard-Einstellungen: Titel und Hintergrund „Ozean“, dann eigenes Bild, das ein Benutzer mit Zugriff lädt', async ({ browser }) => {
  const d = await ok(admin.request, 'POST', '/admin/dashboards', { title: 'E2E Hintergrund', position: 96 });
  const roles = (await ok(admin.request, 'GET', '/admin/roles')).roles as Json[];
  const guestRole = roles.find((r) => r.name === 'Gast');
  expect(guestRole).toBeTruthy();
  await ok(admin.request, 'PUT', `/admin/dashboards/${d.id}/access`, [{ role_id: guestRole.id, allowed: true }]);

  // The admin opens the own dashboard, Bearbeiten, then the pencil next to the title.
  await page.goto(`/d/${d.slug}`);
  await page.getByRole('button', { name: 'Bearbeiten' }).click();
  await page.getByRole('button', { name: 'Dashboard-Einstellungen' }).click();
  let dialog = page.getByRole('dialog', { name: 'Dashboard-Einstellungen' });
  await dialog.getByLabel('Name').fill('E2E Meer');
  await dialog.locator('label.swatch').filter({ hasText: 'Ozean' }).click();
  await expect(dialog.getByRole('radio', { name: 'Ozean' })).toBeChecked();
  await dialog.getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByRole('heading', { name: 'E2E Meer' })).toBeVisible();
  await expect(page.locator('.dash-bg')).toHaveAttribute('style', /var\(--dash-bg-ocean\)/);
  let view = await ok(admin.request, 'GET', `/dashboards/${d.slug}`);
  expect(view.dashboard.title).toBe('E2E Meer');
  expect(view.dashboard.background).toEqual({ kind: 'preset', preset: 'ocean' });

  // Then an own image: stored at once, shown as the background after saving.
  await page.getByRole('button', { name: 'Dashboard-Einstellungen' }).click();
  dialog = page.getByRole('dialog', { name: 'Dashboard-Einstellungen' });
  await dialog.locator('input[type=file]').setInputFiles(join(__dirname, 'fixtures', 'dashboard-background.png'));
  await expect(dialog.getByRole('radio', { name: 'Eigenes Bild' })).toBeChecked();
  await expect(dialog.getByRole('slider', { name: 'Abdunkeln' })).toHaveValue('40');
  await dialog.getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog).toBeHidden();
  await page.getByRole('button', { name: 'Fertig' }).click();
  await expect(page.locator('.dash-bg img')).toBeVisible();
  view = await ok(admin.request, 'GET', `/dashboards/${d.slug}`);
  expect(view.dashboard.background).toMatchObject({ kind: 'image', dim: 40, has_image: true });
  expect(view.dashboard.background.url).toMatch(new RegExp(`^/api/v1/dashboards/${d.id}/background-image\\?v=`));

  // A user with access (role "Gast") loads the image.
  const guest = await browser.newContext();
  try {
    await ok(guest.request, 'POST', '/auth/login', { username: 'gast', password: PASSWORD });
    const gp = await guest.newPage();
    const image = gp.waitForResponse((r) => r.url().includes(`/dashboards/${d.id}/background-image`));
    await gp.goto(`/d/${d.slug}`);
    const res = await image;
    expect(res.status()).toBe(200);
    expect(res.headers()['content-type']).toBe('image/png');
    const img = gp.locator('.dash-bg img');
    await expect(img).toBeVisible();
    await expect.poll(() => img.evaluate((el: HTMLImageElement) => el.complete && el.naturalWidth > 0)).toBe(true);
    await expect(gp.getByRole('heading', { name: 'E2E Meer' })).toBeVisible();
  } finally {
    await guest.close();
  }
});

// --- camera ---------------------------------------------------------------------

test('Kamera-Kachel zeigt das Livebild des Simulators', async () => {
  const camId = widgetsOf(await layoutOf(admin, slug, 'desktop')).find((w) => w.type === 'camera')?.capability_id;
  expect(camId).toBeTruthy();
  // Entries of this test only (a little slack for the clocks of browser and core).
  const since = Date.now() - 5_000;
  await page.goto(`/d/${slug}`);
  const cam = page.locator('.camera');
  await expect(cam).toBeVisible();
  // Frames arrive: a playing video or the MJPEG image (the caption says "Live").
  await expect(cam.getByText('Live', { exact: true })).toBeVisible({ timeout: 30_000 });
  await expect
    .poll(
      () =>
        page.evaluate(() => {
          const v = document.querySelector<HTMLVideoElement>('.camera video');
          const i = document.querySelector<HTMLImageElement>('.camera img:not([hidden])');
          return (v && !v.hidden && v.readyState >= 2 && v.videoWidth > 0) || (i !== null && i.naturalWidth > 0);
        }),
      { timeout: 30_000 }
    )
    .toBe(true);

  // This stream start is in the audit log.
  const entries = (await ok(admin.request, 'GET', '/admin/audit?limit=100')).entries as Json[];
  expect(
    entries.some((e) => e.action === 'camera.stream' && e.result === 'ok' && e.target_id === camId && Date.parse(e.ts) >= since)
  ).toBe(true);
});

// --- colour scheme and kiosk -------------------------------------------------------

test('Dunkel-Modus lässt sich umschalten', async () => {
  await page.goto('/settings/endgeraete');
  const select = thisClient(page).getByLabel('Farbschema');
  await select.selectOption('dark');
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
  await page.reload();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
  await select.selectOption('light');
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
  await select.selectOption('inherit');
});

test('Kiosk: keine Navigation, Rückkehr zum Start-Dashboard nach der Leerlaufzeit', async () => {
  test.setTimeout(180_000);
  const clients = (await ok(admin.request, 'GET', '/me/clients')).clients as Json[];
  const me = clients.find((c) => c.current);
  expect(me).toBeTruthy();
  const nav = page.getByRole('navigation', { name: 'Hauptnavigation' });
  try {
    await page.goto('/settings/endgeraete');
    await expect(nav).toBeVisible();
    const idle = thisClient(page).getByLabel('Zurück zum Start-Dashboard nach (Minuten)');
    await idle.fill('1');
    await idle.blur();
    await expect(page.getByRole('status').filter({ hasText: 'Gespeichert' })).toBeVisible();
    await expect(idle).toHaveValue('1');
    await thisClient(page).getByRole('checkbox', { name: 'Kiosk-Modus' }).check();

    // Entering kiosk mode leads to the start dashboard, without navigation.
    await expect(page).toHaveURL(/\/d\//);
    await expect(nav).toHaveCount(0);
    const start = new URL(page.url()).pathname;
    expect(start).not.toBe(`/d/${slug}`);
    await expect(page.getByRole('button', { name: 'Bearbeiten' })).toHaveCount(0);

    // Another dashboard, then no input for a minute: back to the start.
    await page.goto(`/d/${slug}`);
    await expect(page).toHaveURL(new RegExp(`/d/${slug}$`));
    await expect(page).toHaveURL(new RegExp(`${start}$`), { timeout: 100_000 });
    await expect(nav).toHaveCount(0);
  } finally {
    await ok(admin.request, 'PATCH', `/me/clients/${me.id}`, { kiosk: false, kiosk_idle_minutes: 5 });
  }
  await page.goto('/devices');
  await expect(nav).toBeVisible();
});

// --- widget packages ----------------------------------------------------------------

test('Hochgeladenes Widget-Paket erscheint in der Widget-Auswahl und wird angezeigt', async () => {
  const manifest = `id: e2e-gruss
version: 1.0.0
title: {de: E2E Gruß, en: E2E Greeting}
icon: "mdi:hand-wave"
element: x-e2e-gruss
module: widget.js
sizes: {min: {w: 2, h: 1}, max: {w: 4, h: 2}, default: {desktop: {w: 3, h: 1}}}
binding: none
`;
  const module = `customElements.define('x-e2e-gruss', class extends HTMLElement {
  connectedCallback() { this.textContent = 'Hallo vom Paket'; }
});
`;
  await page.goto('/admin/widgets');
  try {
    await page.locator('input[type=file]').setInputFiles({
      name: 'e2e-gruss.zip',
      mimeType: 'application/zip',
      buffer: makeZip({ 'widget.yaml': manifest, 'widget.js': module })
    });
    await page.getByRole('button', { name: 'Hochladen' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'wurde installiert' })).toBeVisible();
    await expect(page.getByRole('row').filter({ hasText: 'x-e2e-gruss' })).toBeVisible();

    // In the palette of the editor, and on the dashboard.
    await page.goto(`/d/${slug}`);
    await page.getByRole('button', { name: 'Bearbeiten' }).click();
    await addWidget(page, 'E2E Gruß');
    await expect(tile(page, 'E2E Gruß')).toBeVisible();
    await save(page);
    await page.getByRole('button', { name: 'Fertig' }).click();
    // Widget packages run in the sandbox frame (Teilprojekt 6).
    const frame = page.locator('iframe[title="x-e2e-gruss"]');
    await expect(frame).toHaveAttribute('sandbox', 'allow-scripts');
    await expect(page.frameLocator('iframe[title="x-e2e-gruss"]').getByText('Hallo vom Paket')).toBeVisible();
  } finally {
    // Cleanup, also after a failure, so a re-run starts clean: tiles of a removed package type stay in
    // layouts (shown as an error tile), so the test's tile is taken out first, then the package.
    for (const ff of ['phone', 'tablet', 'desktop']) {
      const view = await layoutOf(admin, slug, ff);
      if (view.inherited_from || !widgetsOf(view).some((w) => w.type === 'x-e2e-gruss')) continue;
      const layout = {
        ...view.layout,
        tabs: (view.layout.tabs as Json[]).map((t) => ({
          ...t,
          sections: (t.sections as Json[]).map((s) => ({
            ...s,
            widgets: (s.widgets as Json[]).filter((w) => w.type !== 'x-e2e-gruss')
          }))
        }))
      };
      await ok(admin.request, 'PUT', `/admin/dashboards/${dashboardId}/layouts/${ff}`, { revision: view.revision, layout });
    }
    const r = await api(admin.request, 'DELETE', '/admin/widgets/e2e-gruss');
    expect([204, 404]).toContain(r.status);
  }
});
