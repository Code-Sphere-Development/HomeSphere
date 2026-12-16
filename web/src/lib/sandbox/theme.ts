import type { ThemeData } from './protocol';

/**
 * The design tokens a sandbox frame gets (the names of tokens.css, which
 * plugins and widgets rely on), read with their current values.
 */
export const THEME_VARS = [
  '--color-bg',
  '--color-surface',
  '--color-surface-raised',
  '--color-surface-sunken',
  '--color-text',
  '--color-text-muted',
  '--color-accent',
  '--color-accent-text',
  '--color-on',
  '--color-on-text',
  '--color-accent-soft',
  '--color-on-soft',
  '--color-on-border',
  '--color-warn',
  '--color-ok',
  '--color-problem',
  '--color-border',
  '--color-focus',
  '--space-1',
  '--space-2',
  '--space-3',
  '--space-4',
  '--space-5',
  '--space-6',
  '--radius-s',
  '--radius-m',
  '--radius-l',
  '--shadow-1',
  '--shadow-2',
  '--font-size-s',
  '--font-size-m',
  '--font-size-l',
  '--font-size-xl',
  '--tile-row',
  '--tile-gap',
  '--font-family'
] as const;

/** The theme in effect on root: its token values and colour scheme. */
export function currentTheme(root: HTMLElement = document.documentElement): ThemeData {
  const cs = getComputedStyle(root);
  const vars: Record<string, string> = {};
  for (const name of THEME_VARS) {
    const v = cs.getPropertyValue(name).trim();
    if (v) vars[name] = v;
  }
  return { vars, scheme: cs.colorScheme?.includes('dark') ? 'dark' : 'light' };
}
