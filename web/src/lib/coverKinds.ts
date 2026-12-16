import { str } from '$lib/devices';

type Translate = (key: string, params?: Record<string, string | number>) => string;

/**
 * The kinds of cover a capability of type `cover` can be shown as
 * (internal/devices displayCompat); "cover" is the automatic choice.
 */
export const COVER_KINDS = ['shade', 'blind', 'curtain', 'awning', 'garage', 'gate', 'window_cover', 'desk'] as const;

/** Whose wording a display type of a cover uses: most are worded like a shutter. */
export type CoverWords = 'cover' | 'awning' | 'desk';

export function coverWords(displayType?: string | null): CoverWords {
  return displayType === 'desk' ? 'desk' : displayType === 'awning' ? 'awning' : 'cover';
}

/** The parts of a cover's wording. */
export type CoverPart = 'open' | 'close' | 'stop' | 'position' | 'state_open' | 'state_closed' | 'state_percent' | 'state_opening' | 'state_closing';

/** The shutter wording is the general one and lives in the shared keys; awning and desk have their own (`cover_kinds.*`). */
const GENERAL: Record<CoverPart, string> = {
  open: 'commands.open',
  close: 'commands.close',
  stop: 'commands.stop',
  position: 'controls.cover_position',
  state_open: 'tile.open',
  state_closed: 'tile.closed',
  state_percent: 'tile.open_percent',
  state_opening: 'tile.opening',
  state_closing: 'tile.closing'
};

/** A word of a cover in the wording of its display type ("Hoch" for a desk, "Öffnen" for a shutter). */
export function coverWord(t: Translate, displayType: string | null | undefined, part: CoverPart, params?: Record<string, string | number>): string {
  const words = coverWords(displayType);
  return t(words === 'cover' ? GENERAL[part] : `cover_kinds.${words}.${part}`, params);
}

/** A cover's command ("open", "close", "stop") in the wording of its display type; other commands keep their general word. */
export function coverCommandLabel(t: Translate, displayType: string | null | undefined, command: string): string {
  return command === 'open' || command === 'close' || command === 'stop' ? coverWord(t, displayType, command) : t(`commands.${command}`);
}

/** Whether a cover reports to be moving: "opening" or "closing" (Home Assistant and ESPHome name it state, current_operation or operation). */
export function coverMotion(reported: unknown): 'opening' | 'closing' | undefined {
  for (const key of ['state', 'current_operation', 'operation']) {
    const v = str(reported, key);
    if (v === 'opening' || v === 'closing') return v;
  }
  return undefined;
}
