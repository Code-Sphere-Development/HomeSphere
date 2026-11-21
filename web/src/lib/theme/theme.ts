/** Colour scheme: fixed light or dark, or "auto" (follow the system setting). */
export type Theme = 'light' | 'dark' | 'auto';

export const THEMES: readonly Theme[] = ['auto', 'light', 'dark'];

export function isTheme(v: unknown): v is Theme {
  return v === 'light' || v === 'dark' || v === 'auto';
}

/**
 * The scheme in effect: the client's own setting, else the user's, else
 * "auto" (same inheritance as identity.ResolveTheme in the core).
 * null/undefined (and unknown values) mean "not set".
 */
export function resolveTheme(userTheme?: Theme | null, clientTheme?: Theme | null): Theme {
  if (isTheme(clientTheme)) return clientTheme;
  if (isTheme(userTheme)) return userTheme;
  return 'auto';
}

/**
 * Applies t via data-theme on <html>; tokens.css picks the colours, and
 * "auto" follows prefers-color-scheme there (no listener needed).
 */
export function applyTheme(t: Theme, root: HTMLElement = document.documentElement): void {
  root.setAttribute('data-theme', t);
}
