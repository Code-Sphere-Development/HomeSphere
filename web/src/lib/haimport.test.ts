import { beforeEach, expect, test, vi } from 'vitest';
import de from './i18n/de.json';
import en from './i18n/en.json';
import { setLocale } from './i18n';
import { GAP_CODES, canImport, gapText, importHAAutomation, listHAAutomations, sortItems, splitGaps, type HAItem } from './haimport';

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
  expect(gapText({ path: 'actions[0]', code: 'unknown_entity', severity: 'gap', detail: 'light.x' })).toContain('light.x');
  expect(gapText({ path: 'a', code: 'brand_new', severity: 'gap', detail: 'x' })).toBe('brand_new: x');
  setLocale('en');
  expect(gapText({ path: 'a', code: 'no_actions', severity: 'gap' })).toBe(en.haimport.gap.no_actions);
});

test('splitGaps separates gaps from notes', () => {
  const g = [
    { path: 'a', code: 'template', severity: 'gap' as const },
    { path: 'b', code: 'ha_start', severity: 'note' as const }
  ];
  expect(splitGaps(g).gaps.map((x) => x.path)).toEqual(['a']);
  expect(splitGaps(g).notes.map((x) => x.path)).toEqual(['b']);
});

test('canImport: not untranslatable and not yet imported', () => {
  expect(canImport(item({}))).toBe(true);
  expect(canImport(item({ status: 'partial' }))).toBe(true);
  expect(canImport(item({ status: 'untranslatable' }))).toBe(false);
  expect(canImport(item({ imported_rule_id: 'r1' }))).toBe(false);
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
