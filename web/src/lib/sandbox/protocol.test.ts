import { expect, test } from 'vitest';
import { MAX_CATALOG_BYTES, sanitizeCatalog } from './protocol';

test('sanitizeCatalog keeps only known languages and string values', () => {
  const c = sanitizeCatalog({ de: { a: 'x', n: 1, o: {}, nul: null }, en: { b: 'y' }, fr: { a: 'z' } });
  expect(c).toEqual({ de: { a: 'x' }, en: { b: 'y' } });
});

test('sanitizeCatalog tolerates anything that is not a catalog', () => {
  for (const v of [null, undefined, 'x', 5, [], { de: 'x' }, { de: [] }]) expect(sanitizeCatalog(v)).toEqual({});
});

test('sanitizeCatalog leaves out a language over the size cap', () => {
  const big = { k: 'x'.repeat(MAX_CATALOG_BYTES) };
  expect(sanitizeCatalog({ de: big, en: { k: 'ok' } })).toEqual({ en: { k: 'ok' } });
});

test('sanitizeCatalog does not let a key reach the prototype', () => {
  const c = sanitizeCatalog({ de: JSON.parse('{"__proto__":"evil","a":"b"}') });
  // Null prototypes: "__proto__" is a plain own key, never the prototype.
  expect(Object.getPrototypeOf(c.de)).toBeNull();
  expect(Object.getPrototypeOf(c)).toBeNull();
  expect(c.de.a).toBe('b');
  expect(Object.hasOwn(c.de, '__proto__')).toBe(true);
});
