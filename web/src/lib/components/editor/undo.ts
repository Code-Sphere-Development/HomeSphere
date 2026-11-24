/** Undo/redo over immutable snapshots (the editor pushes a new layout per change). */
export interface History<T> {
  readonly current: T;
  /** Adds a new state; anything that could have been redone is dropped. */
  push(v: T): void;
  /** Goes one step back and returns the state then current (unchanged at the start). */
  undo(): T;
  /** Goes one step forward and returns the state then current (unchanged at the end). */
  redo(): T;
  canUndo(): boolean;
  canRedo(): boolean;
  /** Starts over with `v` and no steps (after loading or saving). */
  reset(v: T): void;
  /** Changes every state (to undo, current and to redo) alike, keeping the steps. */
  map(fn: (v: T) => T): void;
}

/** A history keeping at most `limit` steps to undo; older ones are forgotten. */
export function createHistory<T>(initial: T, limit = 100): History<T> {
  let past: T[] = [];
  let future: T[] = [];
  let current = initial;
  return {
    get current() {
      return current;
    },
    push(v) {
      past.push(current);
      if (past.length > limit) past = past.slice(past.length - limit);
      current = v;
      future = [];
    },
    undo() {
      const prev = past.pop();
      if (prev !== undefined) {
        future.push(current);
        current = prev;
      }
      return current;
    },
    redo() {
      const next = future.pop();
      if (next !== undefined) {
        past.push(current);
        current = next;
      }
      return current;
    },
    canUndo: () => past.length > 0,
    canRedo: () => future.length > 0,
    reset(v) {
      past = [];
      future = [];
      current = v;
    },
    map(fn) {
      past = past.map(fn);
      future = future.map(fn);
      current = fn(current);
    }
  };
}
