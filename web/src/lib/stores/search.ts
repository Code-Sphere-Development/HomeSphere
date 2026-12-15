import { writable } from 'svelte/store';

/** Whether the global search (⌘K) is open; the triggers (sidebar, phone header) set it. */
export const searchOpen = writable(false);
