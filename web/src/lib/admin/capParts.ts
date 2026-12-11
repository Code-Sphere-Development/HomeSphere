// The parts of a capability that get a row of their own on the device page.
// Pure and independent of the UI; extendable for fan, cover and climate.

export type LightPart = 'power' | 'brightness' | 'color_temp' | 'color';
export type CapPart = LightPart;

/** i18n key of a part's row name; the power row is "An/Aus", the box's title already names the capability. */
export const PART_LABEL: Record<CapPart, string> = {
  power: 'controls.power',
  brightness: 'controls.brightness',
  color_temp: 'controls.color_temp',
  color: 'controls.color'
};

/**
 * The rows of a light, in order: on/off, brightness, colour temperature,
 * colour; the offered commands decide, not a currently reported value (a lamp
 * that switches its mode would otherwise lose a row with its open dialog or
 * error). A row without a value shows a dash or a start value. A light that
 * only offers "toggle" still gets its on/off row.
 */
export function lightParts(commands: readonly string[]): LightPart[] {
  const parts: LightPart[] = [];
  if (['turn_on', 'turn_off', 'toggle'].some((c) => commands.includes(c))) parts.push('power');
  if (commands.includes('set_brightness')) parts.push('brightness');
  if (commands.includes('set_color_temp')) parts.push('color_temp');
  if (commands.includes('set_color')) parts.push('color');
  return parts;
}

/** The parts of a capability by its type; empty for a type without parts. */
export function capParts(type: string, commands: readonly string[]): CapPart[] {
  return type === 'light' ? lightParts(commands) : [];
}
