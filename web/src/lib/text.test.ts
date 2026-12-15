import { expect, test } from 'vitest';
import { displayName } from './text';

test('displayName drops enclosing Markdown marks and surrounding spaces', () => {
  expect(displayName('**ZX-2820**')).toBe('ZX-2820');
  expect(displayName('*ZX-2820*')).toBe('ZX-2820');
  expect(displayName('__Steckdose__')).toBe('Steckdose');
  expect(displayName('_Lampe_')).toBe('Lampe');
  expect(displayName('`Sensor 1`')).toBe('Sensor 1');
  expect(displayName('***fett kursiv***')).toBe('fett kursiv');
  expect(displayName('**_gemischt_**')).toBe('gemischt');
  expect(displayName('  **ZX-2820**  ')).toBe('ZX-2820');
  expect(displayName('** ZX-2820 **')).toBe('ZX-2820');
  expect(displayName('  Stehlampe ')).toBe('Stehlampe');
});

test('displayName leaves names alone that are not enclosed by marks', () => {
  expect(displayName('Stehlampe')).toBe('Stehlampe');
  expect(displayName('Lampe_')).toBe('Lampe_');
  expect(displayName('_Lampe')).toBe('_Lampe');
  expect(displayName('2*3 Regler')).toBe('2*3 Regler');
  expect(displayName('snake_case_name')).toBe('snake_case_name');
  expect(displayName('Küche (EG)')).toBe('Küche (EG)');
});

test('displayName falls back to the raw value when nothing is left', () => {
  expect(displayName('**')).toBe('**');
  expect(displayName('****')).toBe('****');
  expect(displayName('  ')).toBe('  ');
  expect(displayName('')).toBe('');
  expect(displayName(undefined)).toBe('');
  expect(displayName(null)).toBe('');
});
