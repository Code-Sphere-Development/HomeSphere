/**
 * Marktplatz (Teilprojekt 6, design §16): a test source built and signed
 * here with `smarthome market keygen/pack/index/sign` (key made in the
 * test), served by cmd/fake-market on 127.0.0.1:18300 from MARKET_DIR (both
 * started by run.sh). It offers a widget (e2e/fixtures/market/widget), a
 * plugin (e2e/fixtures/market/plugin with the program cmd/fake-market-plugin)
 * and a dashboard template (e2e/fixtures/market/template.json).
 *
 * The cases build on each other and run after acceptance.spec.ts (simulator
 * devices) and zigbee.spec.ts (the bundled Zigbee plugin is configured).
 * In the container the plugin is installed through the launcher.
 */
import { expect, test, type BrowserContext, type Page } from '@playwright/test';
import { execFileSync, spawnSync } from 'node:child_process';
import { chmodSync, copyFileSync, cpSync, mkdtempSync, readFileSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { adminContext, api, ok, type Json } from './helpers';

test.describe.configure({ mode: 'serial' });

const BIN = process.env.SMARTHOME_BIN ?? '/fake/smarthome';
const PLUGIN_BIN = process.env.MARKET_PLUGIN_BIN ?? '/fake/fake-market-plugin';
const MARKET_DIR = process.env.MARKET_DIR ?? '/tmp/market';
const MARKET_URL = process.env.MARKET_URL ?? 'http://127.0.0.1:18300';
const PLATFORM = process.env.MARKET_PLATFORM ?? 'linux/amd64';
const FIXTURES = join(__dirname, 'fixtures', 'market');
const RELEASED = '2026-11-20';

let admin: BrowserContext;
let page: Page;
let work = '';
let secretKey = '';
let publicKey = '';
let sourceId = '';
let lampCap = '';
let dashSlug = '';

function market(args: string[], env: Record<string, string> = {}): string {
  // stderr piped: its hints stay out of the report; a failure throws with it.
  return execFileSync(BIN, ['market', ...args], { env: { ...process.env, ...env }, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] });
}

/** The fixture directory `name` copied to the work directory with VERSION / version: 0.0.0 replaced. */
function versioned(name: string, file: string, version: string): string {
  const dir = join(work, `${name}-${version}`);
  cpSync(join(FIXTURES, name), dir, { recursive: true });
  for (const f of [file, ...(name === 'widget' ? ['widget.js'] : [])]) {
    const p = join(dir, f);
    writeFileSync(p, readFileSync(p, 'utf8').replace('version: 0.0.0', `version: ${version}`).replaceAll('VERSION', version));
  }
  return dir;
}

function pack(dir: string, type: string, file: string) {
  const out = join(MARKET_DIR, file);
  market(['pack', dir, '--type', type, '--out', out]);
  return { url: `${MARKET_URL}/${file}`, file: out };
}

const text = (s: string) => ({ de: s, en: s });

/**
 * Builds the source: the widget in `widgetVersions` (newest first), the
 * plugin 1.0.0 and the template 1.0.0; index (serial + 1) and signature.
 */
function publish(widgetVersions: string[]) {
  const widget = widgetVersions.map((v) => {
    const a = pack(versioned('widget', 'widget.yaml', v), 'widget', `e2e-schalter-${v}.zip`);
    return { version: v, released: RELEASED, changelog: text(`Version ${v}`), artifacts: [{ platform: 'any', ...a }] };
  });
  const pluginDir = versioned('plugin', 'plugin.yaml', '1.0.0');
  copyFileSync(PLUGIN_BIN, join(pluginDir, 'fake-market-plugin'));
  chmodSync(join(pluginDir, 'fake-market-plugin'), 0o755);
  const plugin = pack(pluginDir, 'plugin', 'e2e-markt-1.0.0.tar.gz');
  const template = pack(join(FIXTURES, 'template.json'), 'template', 'e2e-vorlage-1.0.0.json');
  const pkg = (type: string, id: string, name: string, versions: Json[]) => ({
    type,
    id,
    name: text(name),
    summary: text(`${name} für die Ende-zu-Ende-Tests`),
    author: 'E2E',
    license: 'MIT',
    versions
  });
  const source = {
    name: 'E2E Quelle',
    packages: [
      pkg('widget', 'e2e-schalter', 'E2E Schalter', widget),
      pkg('plugin', 'e2e-markt', 'E2E Marktplugin', [{ version: '1.0.0', released: RELEASED, artifacts: [{ platform: PLATFORM, ...plugin }] }]),
      pkg('template', 'e2e-vorlage', 'E2E Vorlage', [{ version: '1.0.0', released: RELEASED, artifacts: [{ platform: 'any', ...template }] }])
    ]
  };
  // JSON is YAML: packages.yaml in its simplest form.
  const yaml = join(work, 'packages.yaml');
  writeFileSync(yaml, JSON.stringify(source, null, 2));
  market(['index', yaml, '--out', MARKET_DIR]);
  market(['sign', MARKET_DIR], { SMARTHOME_MARKET_KEY: secretKey });
}

async function packageKeys(): Promise<string[]> {
  const list = (await ok(admin.request, 'GET', '/admin/market/packages')).packages as Json[];
  return list.map((p) => `${p.source}/${p.type}/${p.id}@${p.latest.version}`).sort();
}

async function lampOn(): Promise<boolean | undefined> {
  const devs = (await ok(admin.request, 'GET', '/devices')).devices as Json[];
  const c = devs.flatMap((d) => d.capabilities as Json[]).find((x) => x.id === lampCap);
  return c?.state?.reported?.on;
}

async function openDetail(type: string, id: string) {
  await page.goto(`/admin/market/${sourceId}/${type}/${id}`);
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
}

async function expectDone() {
  await expect(page.getByRole('status').filter({ hasText: /Erledigt\.|Neue Plugins sind zunächst deaktiviert/ })).toBeVisible({ timeout: 60_000 });
}

/** The widget's sandbox frame on the market dashboard. */
async function widgetFrame() {
  await page.goto(`/d/${dashSlug}`);
  const frame = page.locator('iframe[title="x-e2e-schalter"]');
  await expect(frame).toHaveAttribute('sandbox', 'allow-scripts');
  return page.frameLocator('iframe[title="x-e2e-schalter"]');
}

test.beforeAll(async ({ browser }) => {
  admin = await adminContext(browser);
  page = await admin.newPage();
  work = mkdtempSync(join(tmpdir(), 'market-'));
  const kg = spawnSync(BIN, ['market', 'keygen'], { encoding: 'utf8' });
  expect(kg.status, kg.stderr).toBe(0);
  secretKey = kg.stdout.trim();
  publicKey = kg.stderr.split('\n')[0].trim();
  expect(secretKey).toMatch(/^smarthome-market-secret-v1:/);
  expect(publicKey).toMatch(/^smarthome-market-v1:/);
  publish(['1.0.0']);

  const devices = (await ok(admin.request, 'GET', '/admin/devices')).devices as Json[];
  const lamp = devices.find((d) => d.name === 'Simulator Lamp');
  lampCap = (lamp.capabilities as Json[]).find((c) => c.key === 'light').id;
});

test.afterAll(async () => {
  await admin?.close();
});

test('Quelle hinzufügen: signierter Index, die Pakete erscheinen', async () => {
  await page.goto('/admin/market/sources');
  await page.getByRole('button', { name: 'Quelle hinzufügen' }).click();
  const dialog = page.getByRole('dialog', { name: 'Quelle hinzufügen' });
  await dialog.getByRole('textbox', { name: /^Name/ }).fill('E2E Quelle');
  await dialog.getByRole('textbox', { name: /^Adresse/ }).fill(MARKET_URL);
  // HTTP is allowed, with a note.
  await expect(dialog.getByRole('note')).toContainText('HTTP');
  await dialog.getByRole('textbox', { name: /^Öffentlicher Schlüssel/ }).fill(publicKey);
  await dialog.getByRole('button', { name: 'Quelle hinzufügen' }).click();
  await expect(dialog).toBeHidden();
  const row = page.getByRole('row').filter({ hasText: 'E2E Quelle' });
  await expect(row.getByText('OK', { exact: true })).toBeVisible();

  const sources = (await ok(admin.request, 'GET', '/admin/market/sources')).sources as Json[];
  const src = sources.find((s) => s.name === 'E2E Quelle');
  expect(src).toMatchObject({ serial: 1, last_error: '', insecure_http: true });
  sourceId = src.id;

  await page.goto('/admin/market');
  for (const name of ['E2E Marktplugin', 'E2E Schalter', 'E2E Vorlage']) {
    await expect(page.getByRole('link', { name: new RegExp(name) })).toBeVisible();
  }
});

test('Widget installieren, auf ein Dashboard legen: es läuft im Rahmen und schaltet eine Lampe', async () => {
  await page.goto('/admin/market');
  await page.getByRole('link', { name: /E2E Schalter/ }).click();
  await expect(page).toHaveURL(new RegExp(`/admin/market/${sourceId}/widget/e2e-schalter$`));
  await page.getByRole('button', { name: 'Installieren' }).click();
  await expectDone();

  const d = await ok(admin.request, 'POST', '/admin/dashboards', { title: 'E2E Markt', position: 98 });
  dashSlug = d.slug;
  const view = await ok(admin.request, 'GET', `/dashboards/${d.slug}?form_factor=desktop`);
  const layout = {
    version: 3,
    fit: view.layout.fit,
    tabs: [
      {
        id: view.layout.tabs[0].id,
        subheader: [],
        sections: [{ id: 's1', title: 'Markt', area_id: '', collapsible: false, widgets: [{ id: 'w1', type: 'x-e2e-schalter', w: 2, h: 1, capability_id: lampCap }] }]
      }
    ]
  };
  await ok(admin.request, 'PUT', `/admin/dashboards/${d.id}/layouts/desktop`, { revision: view.revision, layout });

  const frame = await widgetFrame();
  await expect(frame.getByText('E2E-Version 1.0.0')).toBeVisible();
  const before = (await lampOn()) === true;
  const button = frame.getByRole('button', { name: /Licht ist/ });
  await expect(button).toHaveText(before ? 'Licht ist an' : 'Licht ist aus');
  await button.click();
  await expect.poll(lampOn).toBe(!before);
  await expect(button).toHaveText(before ? 'Licht ist aus' : 'Licht ist an');
});

test('Widget: Update aus der eigenen Quelle und zurück auf die vorige Version', async () => {
  publish(['1.1.0', '1.0.0']);
  const src = await ok(admin.request, 'POST', `/admin/market/sources/${sourceId}/refresh`);
  expect(src.serial).toBe(2);

  await openDetail('widget', 'e2e-schalter');
  await page.getByRole('button', { name: 'Auf 1.1.0 aktualisieren' }).click();
  await expectDone();
  await expect((await widgetFrame()).getByText('E2E-Version 1.1.0')).toBeVisible();

  await openDetail('widget', 'e2e-schalter');
  await page.getByRole('button', { name: /^Zurück auf 1\.0\.0/ }).click();
  await expectDone();
  await expect((await widgetFrame()).getByText('E2E-Version 1.0.0')).toBeVisible();
  const installed = (await ok(admin.request, 'GET', '/admin/market/installed')).installed as Json[];
  expect(installed.find((p) => p.id === 'e2e-schalter')).toMatchObject({ version: '1.0.0', previous_version: '1.1.0' });
});

test('Plugin installieren und aktivieren: Seite im Rahmen ohne Sitzung, Aktion funktioniert', async () => {
  await openDetail('plugin', 'e2e-markt');
  await page.getByRole('button', { name: 'Installieren' }).click();
  const confirm = page.getByRole('dialog', { name: '„E2E Marktplugin“ installieren?' });
  await expect(confirm.getByText('Plugins haben Netzwerkzugriff.')).toBeVisible();
  await expect(confirm.getByText('Marktseite')).toBeVisible();
  await confirm.getByRole('button', { name: 'Installieren' }).click();
  await expectDone();

  // First install: disabled until the admin enables it.
  await page.goto('/admin/plugins');
  const row = page.getByRole('row').filter({ hasText: 'E2E Marktplugin' });
  await expect(row).toContainText('Marktplatz (E2E Quelle)');
  await row.getByRole('button', { name: 'Aktivieren' }).click();
  await expect
    .poll(async () => ((await ok(admin.request, 'GET', '/admin/plugins')).plugins as Json[]).find((p) => p.id === 'e2e-markt')?.status, { timeout: 30_000 })
    .toBe('ready');

  await page.goto('/p/e2e-markt/main');
  const frameEl = page.locator('iframe[title="e2e-market-page"]');
  await expect(frameEl).toHaveAttribute('sandbox', 'allow-scripts');
  const frame = page.frameLocator('iframe[title="e2e-market-page"]');
  await expect(frame.getByRole('heading', { name: 'Marktseite' })).toBeVisible();
  // The frame's code sees no cookie and cannot call the API with the session.
  await expect(frame.locator('#probe-cookie')).toHaveText(/^cookie=(""|blocked)$/);
  await expect(frame.locator('#probe-api')).toHaveText(/^api=(failed|status 401)$/);
  await frame.getByRole('button', { name: 'Aktion ausführen' }).click();
  await expect(frame.locator('#result')).toHaveText('Hallo E2E vom Marktplatz-Plugin');
});

test('Vorlage aus dem Marktplatz anwenden: Plätze zuordnen, Dashboard entsteht', async () => {
  await openDetail('template', 'e2e-vorlage');
  await page.getByRole('button', { name: 'Installieren' }).click();
  await expectDone();

  await page.goto('/admin/dashboards');
  await page.getByRole('button', { name: 'Dashboard anlegen' }).click();
  const dialog = page.getByRole('dialog', { name: 'Dashboard anlegen' });
  await dialog.getByLabel('Vorlage').selectOption({ label: 'E2E Vorlage' });
  await dialog.getByLabel('Name', { exact: true }).fill('E2E aus Vorlage');
  await dialog.getByRole('button', { name: 'Weiter' }).click();
  await expect(dialog.getByText('Plätze zuordnen')).toBeVisible();
  // The required slot must be assigned first.
  await expect(dialog.getByRole('button', { name: 'Dashboard anlegen' })).toBeDisabled();
  await dialog.getByLabel(/^Deckenlicht/).selectOption(lampCap);
  await dialog.getByRole('button', { name: 'Dashboard anlegen' }).click();
  await expect(dialog).toBeHidden();

  const list = (await ok(admin.request, 'GET', '/admin/dashboards')).dashboards as Json[];
  const d = list.find((x) => x.title === 'E2E aus Vorlage');
  expect(d).toBeTruthy();
  const view = await ok(admin.request, 'GET', `/dashboards/${d.slug}?form_factor=desktop`);
  // The template's layout is version 2; it is stored as version 3.
  expect(view.layout.version).toBe(3);
  const widgets = (view.layout.tabs as Json[]).flatMap((t) => (t.sections as Json[]).flatMap((s) => s.widgets as Json[]));
  expect(widgets).toEqual(expect.arrayContaining([expect.objectContaining({ type: 'light', capability_id: lampCap })]));
});

test('Manipulierter Index: die Quelle zeigt den Fehler, der Paketstand bleibt', async () => {
  const before = await packageKeys();
  const tamper = await admin.request.post(`${MARKET_URL}/__tamper`);
  expect(tamper.status()).toBe(204);
  try {
    await page.goto('/admin/market/sources');
    const row = page.getByRole('row').filter({ hasText: 'E2E Quelle' });
    await row.getByRole('button', { name: 'Jetzt abrufen' }).click();
    await expect(row.getByText('Fehler', { exact: true })).toBeVisible();
    const src = ((await ok(admin.request, 'GET', '/admin/market/sources')).sources as Json[]).find((s) => s.id === sourceId);
    expect(src.serial).toBe(2);
    expect(src.last_error).not.toBe('');
    expect(await packageKeys()).toEqual(before);
  } finally {
    await admin.request.delete(`${MARKET_URL}/__tamper`);
  }
  const res = await api(admin.request, 'POST', `/admin/market/sources/${sourceId}/refresh`);
  expect(res.status).toBe(200);
  expect(res.body.last_error).toBe('');
});

test('Mitgelieferte Plugin-Seite (Zigbee) läuft weiter im Ursprung, ohne Rahmen', async () => {
  await page.goto('/p/zigbee/pair');
  await expect(page.locator('zigbee-pairing-page').getByText('Schritt 1 von 3')).toBeVisible();
  await expect(page.locator('iframe')).toHaveCount(0);
});
