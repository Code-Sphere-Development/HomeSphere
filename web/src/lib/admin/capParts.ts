// The parts of a capability that get a row of their own on the device page.
// Pure and independent of the UI; extendable for fan, cover and climate.

import { mediaList, stringAttr } from '$lib/media';

export type LightPart = 'power' | 'brightness' | 'color_temp' | 'color';
export type MediaPart = 'power' | 'now' | 'transport' | 'shuffle' | 'repeat' | 'mute' | 'volume' | 'source' | 'media' | 'remote';
export type CapPart = LightPart | MediaPart;

/** i18n key of a part's row name; the power row is "An/Aus", the box's title already names the capability. */
export const PART_LABEL: Record<CapPart, string> = {
  power: 'controls.power',
  brightness: 'controls.brightness',
  color_temp: 'controls.color_temp',
  color: 'controls.color',
  now: 'controls.part_now',
  transport: 'controls.part_transport',
  shuffle: 'controls.shuffle',
  repeat: 'controls.repeat',
  mute: 'controls.mute',
  volume: 'controls.volume',
  source: 'controls.source',
  media: 'controls.part_media',
  remote: 'controls.remote'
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

/**
 * The rows of a media player, in order: on/off, now playing, transport, shuffle,
 * repeat, mute, volume, source, playlist, remote. The offered commands decide
 * (source and playlist also need entries in source_list / media_list); the
 * "now playing" row always exists, a TV with only send_key still has it.
 */
export function mediaParts(commands: readonly string[], attributes: Record<string, unknown> = {}): MediaPart[] {
  const has = (c: string) => commands.includes(c);
  const parts: MediaPart[] = [];
  if (has('turn_on') || has('turn_off')) parts.push('power');
  parts.push('now');
  if (['previous', 'play', 'pause', 'next'].some(has)) parts.push('transport');
  if (has('shuffle')) parts.push('shuffle');
  if (has('repeat')) parts.push('repeat');
  if (has('mute')) parts.push('mute');
  if (has('set_volume')) parts.push('volume');
  if (has('select_source') && stringAttr({ attributes }, 'source_list').length > 0) parts.push('source');
  if (has('play_media') && mediaList({ attributes }).length > 0) parts.push('media');
  if (has('send_key')) parts.push('remote');
  return parts;
}

/** The parts of a capability by its type; empty for a type without parts. */
export function capParts(type: string, commands: readonly string[], attributes?: Record<string, unknown>): CapPart[] {
  if (type === 'light') return lightParts(commands);
  if (type === 'media_player') return mediaParts(commands, attributes);
  return [];
}
