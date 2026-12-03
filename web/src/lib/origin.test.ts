import { beforeEach, expect, test } from 'vitest';
import { setLocale } from './i18n';
import { isUnofficial, originNote, originOf, originSortKey, originText } from './origin';

const sources = [
  { id: 'official', name: 'HomeSphere', official: true },
  { id: 'friends', name: 'Freunde', official: false }
];

beforeEach(() => setLocale('de'));

test('origin: bundled, official source, other source, GitHub, by hand', () => {
  expect(originOf({ origin: 'bundled' }, sources)).toEqual({ kind: 'builtin', detail: '' });
  expect(originOf({ origin: 'market', market_source: 'official' }, sources)).toEqual({ kind: 'official', detail: 'HomeSphere' });
  expect(originOf({ origin: 'market', market_source: 'friends' }, sources)).toEqual({ kind: 'community', detail: 'Freunde' });
  // a source that is gone or not loaded is not official
  expect(originOf({ origin: 'market', market_source: 'weg' }, sources)).toEqual({ kind: 'community', detail: 'weg' });
  expect(originOf({ origin: 'github', github: { repo: 'acme/tuya' } }, sources)).toEqual({ kind: 'github', detail: 'acme/tuya' });
  expect(originOf({ origin: 'manual' }, sources).kind).toBe('manual');
  expect(originOf({ origin: 'upload' }, sources).kind).toBe('manual');
});

test('the badge words, de and en', () => {
  expect(originText({ kind: 'builtin', detail: '' })).toBe('Eingebaut');
  expect(originText({ kind: 'official', detail: 'HomeSphere' })).toBe('Offiziell');
  expect(originText({ kind: 'community', detail: 'Freunde' })).toBe('Community · Freunde');
  expect(originText({ kind: 'github', detail: 'acme/tuya' })).toBe('Nicht geprüft · acme/tuya');
  expect(originText({ kind: 'manual', detail: '' })).toBe('Manuell hochgeladen');
  setLocale('en');
  expect(originText({ kind: 'github', detail: 'acme/tuya' })).toBe('Unchecked · acme/tuya');
  expect(originText({ kind: 'builtin', detail: '' })).toBe('Built in');
});

test('only bundled and official packages are checked; the others get a note', () => {
  expect(isUnofficial({ kind: 'builtin', detail: '' })).toBe(false);
  expect(isUnofficial({ kind: 'official', detail: '' })).toBe(false);
  for (const kind of ['community', 'github', 'manual'] as const) expect(isUnofficial({ kind, detail: '' })).toBe(true);
  expect(originNote({ kind: 'official', detail: '' }, 'plugin')).toBe('');
  expect(originNote({ kind: 'github', detail: 'a/b' }, 'plugin')).toContain('Nicht von HomeSphere geprüft');
  expect(originNote({ kind: 'github', detail: 'a/b' }, 'plugin')).toContain('Rechten');
});

test('sort order: bundled, official, community, GitHub, manual, then by name', () => {
  const kinds = [
    { kind: 'manual', detail: '' },
    { kind: 'github', detail: 'b/b' },
    { kind: 'github', detail: 'a/a' },
    { kind: 'community', detail: 'x' },
    { kind: 'builtin', detail: '' },
    { kind: 'official', detail: 'HomeSphere' }
  ] as const;
  const sorted = [...kinds].sort((a, b) => {
    const ka = originSortKey(a);
    const kb = originSortKey(b);
    return (ka[0] as number) - (kb[0] as number) || String(ka[1]).localeCompare(String(kb[1]));
  });
  expect(sorted.map((o) => o.kind + ':' + o.detail)).toEqual(['builtin:', 'official:HomeSphere', 'community:x', 'github:a/a', 'github:b/b', 'manual:']);
});
