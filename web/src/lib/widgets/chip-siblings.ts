import { getContext, setContext } from 'svelte';

const KEY = Symbol('chip-siblings');

/** Called by the subheader: `count(deviceId)` = how many of its info_value chips without an own name show a value of that device. */
export function provideChipSiblings(count: (deviceId: string) => number): void {
  setContext(KEY, count);
}

/** Call while a chip initialises; read later. Outside a subheader nothing is shared (0). */
export function useChipSiblings(): (deviceId: string) => number {
  const count = getContext<((deviceId: string) => number) | undefined>(KEY);
  return (id) => count?.(id) ?? 0;
}
