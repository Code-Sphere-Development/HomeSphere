import { num, str } from '$lib/devices';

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
 * colour; only those the device offers commands for. Colour temperature and
 * colour need a value to show (a group has none and starts at a default),
 * as in LightControl.
 */
export function lightParts(commands: readonly string[], reported: unknown, isGroup: boolean): LightPart[] {
  const parts: LightPart[] = [];
  if (commands.includes('turn_on') || commands.includes('turn_off')) parts.push('power');
  if (commands.includes('set_brightness')) parts.push('brightness');
  if (commands.includes('set_color_temp') && (isGroup || num(reported, 'color_temp') !== undefined)) parts.push('color_temp');
  if (commands.includes('set_color') && (isGroup || str(reported, 'color') !== undefined)) parts.push('color');
  return parts;
}

/** The parts of a capability by its type; empty for a type without parts. */
export function capParts(type: string, commands: readonly string[], reported: unknown, isGroup: boolean): CapPart[] {
  return type === 'light' ? lightParts(commands, reported, isGroup) : [];
}
