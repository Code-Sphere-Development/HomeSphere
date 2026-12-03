import { beforeEach, expect, test, vi } from 'vitest';
import de from './i18n/de.json';
import en from './i18n/en.json';
import { setLocale } from './i18n';
import { GAP_CODES, canImport, gapText, haImportAvailable, importHAAutomation, listHAAutomations, sortItems, splitGaps, unavailableInfo, type HAItem } from './haimport';

beforeEach(() => setLocale('de'));

const item = (over: Partial<HAItem>): HAItem => ({
  id: 'a',
  entity_id: 'automation.a',
  alias: 'A',
  ha_enabled: true,
  status: 'translatable',
  gaps: [],
  suggestion: '',
  imported_rule_id: '',
  ...over
});

test('every gap code of the core has a text in de and en', () => {
  for (const m of [de, en]) {
    for (const code of GAP_CODES) expect((m.haimport.gap as Record<string, string>)[code], code).toBeTruthy();
  }
  expect(Object.keys(de.haimport.gap).sort()).toEqual([...GAP_CODES].sort());
});

test('gapText fills in the detail; an unknown code shows itself', () => {
  expect(gapText({ path: 'actions[0]', code: 'unknown_entity', severity: 'omit', detail: 'light.x' })).toContain('light.x');
  expect(gapText({ path: 'a', code: 'brand_new', severity: 'omit', detail: 'x' })).toBe('brand_new: x');
  setLocale('en');
  expect(gapText({ path: 'a', code: 'no_actions', severity: 'omit' })).toBe(en.haimport.gap.no_actions);
});

test('splitGaps separates loosened, omitted and notes', () => {
  const g = [
    { path: 'a', code: 'template', severity: 'omit' as const },
    { path: 'b', code: 'ha_start', severity: 'note' as const },
    { path: 'c', code: 'incomplete_condition', severity: 'loosened' as const }
  ];
  const s = splitGaps(g);
  expect(s.omitted.map((x) => x.path)).toEqual(['a']);
  expect(s.notes.map((x) => x.path)).toEqual(['b']);
  expect(s.loosened.map((x) => x.path)).toEqual(['c']);
});

test('canImport: not untranslatable, nothing loosened, not yet imported', () => {
  expect(canImport(item({}))).toBe(true);
  expect(canImport(item({ status: 'partial' }))).toBe(true);
  expect(canImport(item({ status: 'untranslatable' }))).toBe(false);
  expect(canImport(item({ imported_rule_id: 'r1' }))).toBe(false);
  expect(canImport(item({ status: 'partial', gaps: [{ path: 'c', code: 'incomplete_condition', severity: 'loosened' }] }))).toBe(false);
});

test('sortItems: alias case-insensitive, then id', () => {
  const l = [item({ id: '2', alias: 'beta' }), item({ id: '9', alias: 'Alpha' }), item({ id: '1', alias: 'alpha' }), item({ id: '3', alias: 'Beta' })];
  expect(sortItems(l, 'de').map((i) => i.id)).toEqual(['1', '9', '2', '3']);
});

test('requests go to the admin routes; the HA id is encoded', async () => {
  const calls: { method: string; url: string }[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init: RequestInit) => {
      calls.push({ method: init.method ?? 'GET', url });
      return new Response(JSON.stringify({ available: true, reason: '', automations: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } });
    })
  );
  await listHAAutomations();
  await importHAAutomation('a/b c');
  vi.unstubAllGlobals();
  expect(calls).toEqual([
    { method: 'GET', url: '/api/v1/admin/ha-import/automations' },
    { method: 'POST', url: '/api/v1/admin/ha-import/automations/a%2Fb%20c' }
  ]);
});

test('unavailableInfo: no_plugin points to the marketplace, the other reasons to the plugins', () => {
  expect(unavailableInfo('no_plugin')).toEqual({
    text: 'Das Plugin „Home Assistant“ (Repo HSP-HA-Import) ist nicht installiert. Installiere es über den Marktplatz oder lege es von Hand in ein Plugin-Verzeichnis.',
    href: '/admin/marktplatz/entdecken',
    link: de.haimport.empty.market
  });
  expect(unavailableInfo('not_running')).toEqual({ text: de.haimport.empty.not_running, href: '/admin/marktplatz/installiert?type=plugin', link: de.haimport.empty.plugins });
  expect(unavailableInfo('').text).toBe(de.haimport.empty.unreachable);
  setLocale('en');
  expect(unavailableInfo('no_plugin').text).toBe('The “Home Assistant” plugin (repo HSP-HA-Import) is not installed. Install it from the Marketplace or place it in a plugin directory by hand.');
});

test('the HA import is available only with the bridge plugin (hass)', () => {
  expect(haImportAvailable([])).toBe(false);
  expect(haImportAvailable([{ plugin_id: 'zigbee' }] as never)).toBe(false);
  expect(haImportAvailable([{ plugin_id: 'zigbee' }, { plugin_id: 'hass' }] as never)).toBe(true);
});
