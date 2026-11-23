import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { ApiError } from './api';
import { locale } from './i18n';
import type { Device } from './devices';
import {
  canRollback,
  compareSemver,
  confirmationItems,
  followMarketJob,
  insecureURL,
  listPackages,
  marketError,
  missingSlots,
  originLabel,
  safeHttpUrl,
  safeMediaUrl,
  packageStatus,
  rollbackLabel,
  slotAssignment,
  slotOptions,
  sortInstalled,
  sortPackages,
  templateExportHref,
  type InstalledPackage,
  type MarketPackage,
  type TemplateSlot
} from './market';

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

beforeEach(() => locale.set('de'));
afterEach(() => vi.unstubAllGlobals());

const pkg = (id: string, name: string, extra: Partial<MarketPackage> = {}): MarketPackage => ({
  source: 'src',
  source_name: 'Quelle',
  source_key_id: 'abcd',
  insecure_http: false,
  type: 'widget',
  id,
  name: { de: name, en: `${name} EN` },
  summary: null,
  description: null,
  author: '',
  license: '',
  homepage: '',
  icon: '',
  screenshots: [],
  rating: null,
  requires: [],
  latest: { version: '1.0.0', released: '2026-01-01', min_platform: '', changelog: null, platforms: ['any'], compatible: true, incompatible: '' },
  compatible: true,
  incompatible: '',
  installed: null,
  update_available: false,
  update_version: '',
  ...extra
});

const ids = (l: { id: string }[]) => l.map((p) => p.id);

test('sortPackages: name A–Z in the user language by default, umlauts and case ignored', () => {
  const list = [pkg('z', 'zähler'), pkg('a', 'Uhr'), pkg('b', 'Ärger'), pkg('c', 'licht')];
  expect(ids(sortPackages(list, 'name', 'de'))).toEqual(['b', 'c', 'a', 'z']);
  // English names in English.
  const en = [pkg('x', 'B', { name: { de: 'B', en: 'Zulu' } }), pkg('y', 'A', { name: { de: 'Z', en: 'Alpha' } })];
  expect(ids(sortPackages(en, 'name', 'en'))).toEqual(['y', 'x']);
});

test('sortPackages: rating by average, then count, then name; unrated last', () => {
  const r = (average: number, count: number) => ({ average, count, url: '', source: 'Quelle' });
  const list = [pkg('none', 'A'), pkg('low', 'B', { rating: r(3, 50) }), pkg('few', 'C', { rating: r(4.5, 2) }), pkg('many', 'D', { rating: r(4.5, 9) }), pkg('tie', 'Aa', { rating: r(4.5, 9) })];
  expect(ids(sortPackages(list, 'rating', 'de'))).toEqual(['tie', 'many', 'few', 'low', 'none']);
});

test('sortPackages: updated by the newest release, then name; the input stays untouched', () => {
  const at = (released: string) => ({ latest: { ...pkg('', '').latest, released } });
  const list = [pkg('old', 'A', at('2025-05-01')), pkg('new', 'Z', at('2026-03-01')), pkg('new2', 'B', at('2026-03-01'))];
  expect(ids(sortPackages(list, 'updated', 'de'))).toEqual(['new2', 'new', 'old']);
  expect(ids(list)).toEqual(['old', 'new', 'new2']);
});

const inst = (id: string, name: string, update = false): InstalledPackage => ({
  type: 'widget',
  id,
  source: 'src',
  source_name: 'Quelle',
  name: { de: name },
  icon: '',
  version: '1.0.0',
  previous_version: '',
  state: 'installed',
  error: '',
  update_available: update,
  update_version: update ? '2.0.0' : '',
  crashing: false,
  installed_at: '',
  updated_at: ''
});

test('installed list puts updates and crashing plugins first, then by name', () => {
  const crashing = { ...inst('d', 'Dora'), crashing: true };
  const list = [inst('a', 'Anton'), inst('z', 'Zeta', true), inst('b', 'Berta'), crashing, inst('c', 'Cäsar', true)];
  expect(ids(sortInstalled(list, 'de'))).toEqual(['c', 'd', 'z', 'a', 'b']);
});

test('SemVer order and the rollback label after a rollback (versions swapped)', () => {
  expect(compareSemver('1.10.0', '1.9.3')).toBe(1);
  expect(compareSemver('2.0.0-rc.1', '2.0.0')).toBe(-1);
  expect(compareSemver('2.0.0-rc.2', '2.0.0-rc.10')).toBe(-1);
  expect(compareSemver('v1.2.3', '1.2.3')).toBe(0);
  expect(rollbackLabel({ version: '1.2.0', previous_version: '1.1.0' })).toBe('Zurück auf 1.1.0');
  expect(rollbackLabel({ version: '1.1.0', previous_version: '1.2.0' })).toBe('Wieder auf 1.2.0');
});

test('the template export link uses the API base', () => {
  expect(templateExportHref('d 1')).toBe('/api/v1/dashboards/d%201/template');
});

test('confirmation lists actions with levels (missing level: admin), pages and widgets by title', () => {
  const c = confirmationItems(
    {
      version: '1.0.0',
      pages: [{ id: 'main', title: { de: 'Übersicht', en: 'Overview' } }, { id: 'raw', title: null }],
      widgets: [{ type: 'p-x-scene', title: { de: 'Szene' } }],
      actions: [
        { id: 'toggle', min: 'control' },
        { id: 'look', min: 'view' },
        { id: 'reset', min: '' }
      ],
      mqtt_topics: ['x/#'],
      runtime: 'binary',
      needs: []
    },
    'de'
  );
  expect(c.actions).toEqual([
    { id: 'toggle', level: 'control' },
    { id: 'look', level: 'view' },
    { id: 'reset', level: 'admin' }
  ]);
  expect(c.pages).toEqual(['Übersicht', 'raw']);
  expect(c.widgets).toEqual(['Szene']);
  expect(c.mqtt).toEqual(['x/#']);
});

test('status plaque: failed, update, installed, incompatible, none', () => {
  const i = (state: string) => ({ version: '1', previous_version: '', state, error: '' });
  expect(packageStatus({ installed: i('failed'), update_available: true, compatible: true })).toBe('failed');
  expect(packageStatus({ installed: i('installed'), update_available: true, compatible: true })).toBe('update');
  expect(packageStatus({ installed: i('installed'), update_available: false, compatible: false })).toBe('installed');
  expect(packageStatus({ installed: null, update_available: false, compatible: false })).toBe('incompatible');
  expect(packageStatus({ installed: null, update_available: false, compatible: true })).toBeNull();
});

test('insecure http hint: only plain http addresses', () => {
  expect(insecureURL('http://192.168.1.5:8000/market/')).toBe(true);
  expect(insecureURL('  HTTP://x/')).toBe(true);
  expect(insecureURL('https://market.example/')).toBe(false);
  expect(insecureURL('')).toBe(false);
});

test('rollback: never for templates, only with a previous version', () => {
  expect(canRollback({ type: 'plugin', previous_version: '1.0.0' })).toBe(true);
  expect(canRollback({ type: 'plugin', previous_version: '' })).toBe(false);
  expect(canRollback({ type: 'template', previous_version: '1.0.0' })).toBe(false);
});

const dev = (id: string, name: string, area: string | null, caps: { id: string; name: string; type: string }[]): Device =>
  ({
    id,
    name,
    area: area ? { id: `a-${area}`, name: area, position: 0 } : null,
    manufacturer: '',
    model: '',
    category: '',
    is_group: false,
    capabilities: caps.map((c) => ({ ...c, key: c.id, device_id: id }))
  }) as unknown as Device;

const slots: TemplateSlot[] = [
  { id: 'light', kind: 'capability', capability_type: 'switch', label: { de: 'Licht' }, optional: false },
  { id: 'room', kind: 'area', label: { de: 'Raum' }, optional: false },
  { id: 'extra', kind: 'device', label: { de: 'Extra' }, optional: true }
];

test('template slot step requires required slots; optional ones may stay empty and are not sent', () => {
  expect(missingSlots(slots, {}).map((s) => s.id)).toEqual(['light', 'room']);
  expect(missingSlots(slots, { light: 'c1' }).map((s) => s.id)).toEqual(['room']);
  expect(missingSlots(slots, { light: 'c1', room: 'a1', extra: '' })).toEqual([]);
  expect(slotAssignment(slots, { light: 'c1', room: 'a1', extra: '' })).toEqual({ light: 'c1', room: 'a1' });
});

test('slot options: by area name, then device and capability name; capability type filtered', () => {
  const devices = [
    dev('d1', 'Stehlampe', 'Wohnzimmer', [{ id: 'c1', name: 'Schalter', type: 'switch' }, { id: 'c2', name: 'Helligkeit', type: 'brightness' }]),
    dev('d2', 'Deckenlampe', 'Bad', [{ id: 'c3', name: 'Schalter', type: 'switch' }]),
    dev('d3', 'Ampel', 'Wohnzimmer', [{ id: 'c4', name: 'An', type: 'switch' }])
  ];
  const areas = [
    { id: 'w', name: 'Wohnzimmer', position: 0 },
    { id: 'b', name: 'Bad', position: 1 }
  ];
  expect(slotOptions(slots[0], devices, areas, 'de').map((o) => [o.id, o.label])).toEqual([
    ['c3', 'Bad · Deckenlampe · Schalter'],
    ['c4', 'Wohnzimmer · Ampel · An'],
    ['c1', 'Wohnzimmer · Stehlampe · Schalter']
  ]);
  expect(slotOptions(slots[1], devices, areas, 'de').map((o) => o.id)).toEqual(['b', 'w']);
  expect(slotOptions(slots[2], devices, areas, 'de').map((o) => o.id)).toEqual(['d2', 'd3', 'd1']);
});

test('listPackages sends type and search, leaves the default sort out', async () => {
  const f = vi.fn(async () => json({ packages: null }));
  vi.stubGlobal('fetch', f);
  expect(await listPackages({ type: 'widget', q: ' uhr ', sort: 'name' })).toEqual([]);
  expect(f).toHaveBeenCalledWith('/api/v1/admin/market/packages?type=widget&q=uhr', expect.objectContaining({ method: 'GET' }));
});

test('followMarketJob polls until done; an abort stops it', async () => {
  const steps = [
    { id: 'j', step: 'download', done: false, error: '' },
    { id: 'j', step: 'done', done: true, error: '' }
  ];
  let n = 0;
  vi.stubGlobal('fetch', vi.fn(async () => json(steps[Math.min(n++, 1)])));
  const seen: string[] = [];
  const j = await followMarketJob('j', (u) => seen.push(u.step), 1);
  expect(j?.step).toBe('done');
  expect(seen).toEqual(['download', 'done']);
  const ctl = new AbortController();
  ctl.abort();
  expect(await followMarketJob('j', undefined, 1, ctl.signal)).toBeNull();
});

test('followMarketJob: an abort cancels the pending request and the pause', async () => {
  const signals: (AbortSignal | undefined)[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (_url: string, init?: RequestInit) => {
      signals.push(init?.signal ?? undefined);
      return json({ id: 'j', step: 'download', done: false, error: '' });
    })
  );
  const ctl = new AbortController();
  const started = Date.now();
  const p = followMarketJob('j', () => setTimeout(() => ctl.abort(), 0), 60_000, ctl.signal);
  expect(await p).toBeNull(); // not after the minute-long pause
  expect(Date.now() - started).toBeLessThan(5_000);
  expect(signals[0]).toBe(ctl.signal);
});

test('marketError names the core reason for fetch problems only', () => {
  expect(marketError(new ApiError('source_check_failed', 400, 'signature invalid'))).toBe('Die Quelle konnte nicht geprüft werden. Grund: signature invalid');
  expect(marketError(new ApiError('busy', 409, 'another installation is running'))).toBe('Es läuft schon eine Installation.');
});

test('origin label: marketplace with the source name, else bundled, by hand or uploaded', () => {
  const sources = [{ id: 's1', name: 'Offiziell' }];
  expect(originLabel('market', 's1', sources)).toBe('Marktplatz (Offiziell)');
  expect(originLabel('market', 'gone', sources)).toBe('Marktplatz (gone)');
  expect(originLabel('bundled', '', sources)).toBe('Mitgeliefert');
  expect(originLabel('upload', '', sources)).toBe('Hochgeladen');
});

test('safeHttpUrl: absolute http(s) links only', () => {
  expect(safeHttpUrl('https://example.org/a?b=1')).toBe('https://example.org/a?b=1');
  expect(safeHttpUrl('http://example.org')).toBe('http://example.org/');
  expect(safeHttpUrl('javascript:alert(1)')).toBeUndefined();
  expect(safeHttpUrl('JavaScript:alert(1)')).toBeUndefined();
  expect(safeHttpUrl('data:text/html,<script>1</script>')).toBeUndefined();
  expect(safeHttpUrl('/admin/users')).toBeUndefined();
  expect(safeHttpUrl('//evil.example/')).toBeUndefined();
  expect(safeHttpUrl('')).toBeUndefined();
  expect(safeHttpUrl(null)).toBeUndefined();
});

test('safeMediaUrl: only the core media route of the same origin', () => {
  const ok = '/api/v1/admin/market/media/src/' + 'a'.repeat(64);
  expect(safeMediaUrl(ok)).toBe(ok);
  expect(safeMediaUrl('https://evil.example/x.png')).toBeUndefined();
  expect(safeMediaUrl('javascript:alert(1)')).toBeUndefined();
  expect(safeMediaUrl('data:image/png;base64,AAAA')).toBeUndefined();
  expect(safeMediaUrl('/api/v1/admin/market/media/../../me')).toBeUndefined();
  expect(safeMediaUrl('/api/v1/admin/users')).toBeUndefined();
  expect(safeMediaUrl('')).toBeUndefined();
});
