import { beforeEach, expect, test, vi } from 'vitest';
import de from './i18n/de.json';
import en from './i18n/en.json';
import { setLocale } from './i18n';
import { REPORT_CODES, canImportDashboard, importHADashboard, listHADashboards, previewHADashboard, reportText, sortDashboards, sortReport, type HADashboard, type ReportItem } from './hadashboards';

beforeEach(() => setLocale('de'));

const dash = (over: Partial<HADashboard>): HADashboard => ({ url_path: 'a', title: 'A', mode: 'storage', default: false, error: '', views: 1, ...over });
const rep = (over: Partial<ReportItem>): ReportItem => ({ view: 'V', path: 'p', card: 'tile', status: 'adopted', ...over });

test('every report code of the core has a text in de and en', () => {
  for (const m of [de, en]) {
    for (const code of REPORT_CODES) expect((m.haimport.dash.code as Record<string, string>)[code], code).toBeTruthy();
  }
  expect(Object.keys(de.haimport.dash.code).sort()).toEqual(['adopted', ...REPORT_CODES].sort());
  expect(Object.keys(en.haimport.dash.code).sort()).toEqual(Object.keys(de.haimport.dash.code).sort());
});

test('reportText: no code is a 1:1 adoption, the detail is filled in, an unknown code shows itself', () => {
  expect(reportText(rep({}))).toBe(de.haimport.dash.code.adopted);
  expect(reportText(rep({ status: 'impossible', code: 'unsupported_card', detail: 'custom:x' }))).toContain('custom:x');
  expect(reportText(rep({ status: 'replaced', code: 'brand_new', detail: 'x' }))).toBe('brand_new: x');
  setLocale('en');
  expect(reportText(rep({ code: 'no_entity' }))).toBe(en.haimport.dash.code.no_entity);
});

test('sortReport: not possible first, then replaced, then adopted; then view and card', () => {
  const l = [
    rep({ path: '1', status: 'adopted', card: 'b' }),
    rep({ path: '2', status: 'impossible', card: 'z' }),
    rep({ path: '3', status: 'replaced', card: 'a' }),
    rep({ path: '4', status: 'adopted', card: 'a' }),
    rep({ path: '5', status: 'impossible', card: 'c' })
  ];
  expect(sortReport(l, 'de').map((i) => i.path)).toEqual(['5', '2', '3', '4', '1']);
});

test('sortDashboards: the default first, then by title, then url_path', () => {
  const l = [dash({ url_path: 'z', title: 'Zeta' }), dash({ url_path: 'd', title: 'Übersicht', default: true }), dash({ url_path: 'a2', title: 'alpha' }), dash({ url_path: 'a1', title: 'Alpha' })];
  expect(sortDashboards(l, 'de').map((d) => d.url_path)).toEqual(['d', 'a1', 'a2', 'z']);
});

test('canImportDashboard: only with a configuration', () => {
  expect(canImportDashboard(dash({}))).toBe(true);
  expect(canImportDashboard(dash({ error: 'unavailable' }))).toBe(false);
});

test('requests go to the admin routes with the url_path in the body (the default dashboard is "")', async () => {
  const f = vi.fn(async () => new Response(JSON.stringify({}), { status: 200 }));
  vi.stubGlobal('fetch', f);
  await listHADashboards();
  await previewHADashboard('');
  await importHADashboard('mein-board');
  const calls = f.mock.calls as unknown as [string, RequestInit][];
  expect(calls[0][0]).toContain('/admin/ha-import/dashboards');
  expect(calls[0][1].method).toBe('GET');
  expect(calls[1][0]).toContain('/admin/ha-import/dashboards/preview');
  expect(JSON.parse(calls[1][1].body as string)).toEqual({ url_path: '' });
  expect(calls[2][1].method).toBe('POST');
  expect(JSON.parse(calls[2][1].body as string)).toEqual({ url_path: 'mein-board' });
  vi.unstubAllGlobals();
});
