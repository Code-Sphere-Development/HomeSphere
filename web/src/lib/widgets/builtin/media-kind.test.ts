import { describe, expect, it } from 'vitest';
import type { Capability } from '$lib/devices';
import { mediaKind } from './describe';

const cap = (attributes: Record<string, unknown> = {}, commands: string[] = ['play']): Capability =>
  ({ id: 'c', device_id: 'd', key: 'player', name: 'Wiedergabe', type: 'media_player', display_type: 'media_player', attributes, commands }) as unknown as Capability;

describe('mediaKind', () => {
  it('video: device class, remote keys, app list, video content', () => {
    expect(mediaKind(cap({ device_class: 'tv' }), {})).toBe('video');
    expect(mediaKind(cap({}, ['play', 'send_key']), {})).toBe('video');
    expect(mediaKind(cap({ media_list: [{ id: 'x' }] }), {})).toBe('video');
    expect(mediaKind(cap(), { media_content_type: 'movie' })).toBe('video');
  });
  it('audio: device class, artist or album', () => {
    expect(mediaKind(cap({ device_class: 'speaker' }), {})).toBe('audio');
    expect(mediaKind(cap(), { media_artist: 'Marconi Union' })).toBe('audio');
    expect(mediaKind(cap(), { media_album: 'Weightless' })).toBe('audio');
  });
  it('video wins when both are hinted', () => {
    expect(mediaKind(cap({ device_class: 'tv' }), { media_artist: 'x' })).toBe('video');
  });
  it('unknown: null (keeps the usual symbol)', () => {
    expect(mediaKind(cap(), { on: true })).toBeNull();
    expect(mediaKind(cap(), undefined)).toBeNull();
  });
});
