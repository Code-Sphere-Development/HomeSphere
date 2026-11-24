import { expect, test } from 'vitest';
import { createHistory } from './undo';

test('undo and redo walk the pushed states', () => {
  const h = createHistory('a');
  expect(h.canUndo()).toBe(false);
  expect(h.canRedo()).toBe(false);
  h.push('b');
  h.push('c');
  expect(h.current).toBe('c');
  expect(h.undo()).toBe('b');
  expect(h.undo()).toBe('a');
  expect(h.canUndo()).toBe(false);
  expect(h.undo()).toBe('a'); // nothing left: stays
  expect(h.redo()).toBe('b');
  expect(h.canRedo()).toBe(true);
  expect(h.redo()).toBe('c');
  expect(h.canRedo()).toBe(false);
});

test('a push after undo drops the redo branch', () => {
  const h = createHistory(1);
  h.push(2);
  h.push(3);
  h.undo();
  h.push(4);
  expect(h.canRedo()).toBe(false);
  expect(h.undo()).toBe(2);
  expect(h.undo()).toBe(1);
});

test('keeps at most `limit` steps to undo', () => {
  const h = createHistory(0, 3);
  for (let i = 1; i <= 10; i++) h.push(i);
  let steps = 0;
  while (h.canUndo()) {
    h.undo();
    steps++;
  }
  expect(steps).toBe(3);
  expect(h.current).toBe(7);
});

test('reset starts a new history', () => {
  const h = createHistory('a');
  h.push('b');
  h.reset('x');
  expect(h.current).toBe('x');
  expect(h.canUndo()).toBe(false);
  expect(h.canRedo()).toBe(false);
});

test('the editor default keeps 100 steps to undo', () => {
  const h = createHistory(0);
  for (let i = 1; i <= 150; i++) h.push(i);
  let steps = 0;
  while (h.canUndo()) {
    h.undo();
    steps++;
  }
  expect(steps).toBe(100);
  expect(h.current).toBe(50);
  // Redoing everything does not grow the history past the limit either.
  while (h.canRedo()) h.redo();
  h.push(151);
  steps = 0;
  while (h.canUndo()) {
    h.undo();
    steps++;
  }
  expect(steps).toBe(100);
});

test('map changes every state alike and keeps the steps', () => {
  const h = createHistory(1);
  h.push(2);
  h.push(3);
  h.undo();
  h.map((v) => v * 10);
  expect(h.current).toBe(20);
  expect(h.undo()).toBe(10);
  expect(h.redo()).toBe(20);
  expect(h.redo()).toBe(30);
});
