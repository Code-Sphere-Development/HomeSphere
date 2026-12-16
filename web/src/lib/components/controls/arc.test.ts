import { expect, test } from 'vitest';
import { angleToValue, ARC_END, ARC_START, clampAngle, pointAngle, pointToValue, snap, valueToAngle } from './arc';

test('Wert und Winkel: Minimum links unten, Maximum rechts unten, Mitte oben', () => {
  expect(valueToAngle(5, 5, 30)).toBe(ARC_START);
  expect(valueToAngle(30, 5, 30)).toBe(ARC_END);
  expect(valueToAngle(17.5, 5, 30)).toBe(270);
  expect(valueToAngle(-10, 5, 30)).toBe(ARC_START);
  expect(valueToAngle(99, 5, 30)).toBe(ARC_END);
});

test('Winkel zurück in den Wert', () => {
  expect(angleToValue(270, 5, 30)).toBe(17.5);
  expect(angleToValue(ARC_START, 5, 30)).toBe(5);
  expect(angleToValue(ARC_END, 5, 30)).toBe(30);
});

test('pointAngle: oben 270, rechts 360, links 180, unten 90', () => {
  expect(pointAngle(0, -1)).toBeCloseTo(270);
  expect(pointAngle(1, 0)).toBeCloseTo(360);
  expect(pointAngle(-1, 0)).toBeCloseTo(180);
  expect(pointAngle(0, 1)).toBeCloseTo(90);
});

test('Lücke unten: nähere Seite gewinnt, kein Umklappen von Max nach Min', () => {
  expect(pointToValue(-0.2, 1, 5, 30, 0.5)).toBe(5);
  expect(pointToValue(0.2, 1, 5, 30, 0.5)).toBe(30);
  expect(clampAngle(100)).toBe(ARC_START);
  expect(clampAngle(430)).toBe(ARC_END);
  expect(pointToValue(1, 1, 5, 30, 0.5)).toBe(30);
  expect(pointToValue(-1, 1, 5, 30, 0.5)).toBe(5);
});

test('Rasten auf die Schrittweite und Klemmen', () => {
  expect(snap(21.26, 5, 30, 0.5)).toBe(21.5);
  expect(snap(21.2, 5, 30, 0.5)).toBe(21);
  expect(snap(21.4, 5, 30, 1)).toBe(21);
  expect(snap(0.1 + 0.2, 0, 30, 0.1)).toBe(0.3);
  expect(snap(99, 5, 30, 0.5)).toBe(30);
  expect(snap(1, 5, 30, 0.5)).toBe(5);
  expect(pointToValue(0, -1, 5, 30, 0.5)).toBe(17.5);
});
