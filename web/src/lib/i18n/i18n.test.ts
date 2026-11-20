import { beforeEach, describe, expect, test } from 'vitest';
import de from './de.json';
import en from './en.json';
import { formatDate, formatNumber, resolveLocale, setLocale, t } from './index';

function flatKeys(o: Record<string, unknown>, prefix = ''): string[] {
  return Object.entries(o).flatMap(([k, v]) =>
    typeof v === 'object' && v !== null ? flatKeys(v as Record<string, unknown>, prefix + k + '.') : [prefix + k]
  );
}

beforeEach(() => setLocale('de'));

test('de and en have identical keys', () => {
  expect(flatKeys(en).sort()).toEqual(flatKeys(de).sort());
});

test('no empty translations', () => {
  for (const m of [de, en]) {
    for (const k of flatKeys(m)) expect(t(k)).not.toBe('');
  }
});

describe('t()', () => {
  test('interpolates params', () => {
    expect(t('home.welcome', { name: 'Anna' })).toContain('Anna');
  });

  test('uses the selected language', () => {
    setLocale('en');
    expect(t('login.title')).toBe(en['login']['title']);
    setLocale('de');
    expect(t('login.title')).toBe(de['login']['title']);
  });

  test('falls back to de when the key is missing in en', () => {
    (en as Record<string, unknown>)['onlyDe'] = 'nur deutsch';
    (de as Record<string, unknown>)['onlyDe'] = 'nur deutsch';
    delete (en as Record<string, unknown>)['onlyDe'];
    setLocale('en');
    expect(t('onlyDe')).toBe('nur deutsch');
    delete (de as Record<string, unknown>)['onlyDe'];
  });

  test('returns the key when it exists nowhere', () => {
    expect(t('does.not.exist')).toBe('does.not.exist');
  });

  test('unknown locale falls back to de', () => {
    expect(resolveLocale('fr')).toBe('de');
    expect(resolveLocale('en')).toBe('en');
    expect(resolveLocale(undefined)).toBe('de');
  });
});

test('Intl formatting follows the user language', () => {
  setLocale('de');
  expect(formatNumber(1234.5)).toBe('1.234,5');
  setLocale('en');
  expect(formatNumber(1234.5)).toBe('1,234.5');
  const d = new Date(Date.UTC(2026, 10, 20, 12, 0, 0));
  expect(formatDate(d, { timeZone: 'UTC', dateStyle: 'medium' })).toBe('Nov 20, 2026');
  setLocale('de');
  expect(formatDate(d, { timeZone: 'UTC', dateStyle: 'medium' })).toBe('20.11.2026');
});
