<script lang="ts">
  import { mdiPause, mdiPlay, mdiRepeat, mdiRepeatOff, mdiRepeatOnce, mdiShuffle, mdiSkipNext, mdiSkipPrevious, mdiVolumeHigh, mdiVolumeOff } from '@mdi/js';
  import Icon from '$lib/components/Icon.svelte';
  import { bool, num, str } from '$lib/devices';
  import { clock, mediaList, nowPlaying, stringAttr } from '$lib/media';
  import type { WidgetProps } from '../contract';
  import { isReadOnly, tileName, unavailableReason } from './describe';

  /**
   * Large variant of `media` (three rows or more): now playing with cover,
   * title/artist/album, a progress bar that ticks locally while playing,
   * transport, volume, shuffle/repeat, source and playlist pickers. Every
   * control only shows when the player offers its command.
   */
  let { bound, config, host, readOnly }: WidgetProps = $props();

  const REPEAT = ['off', 'all', 'one'];
  const b = $derived(bound[0]);
  const s = $derived(b ? host.state(b.cap.id) : undefined);
  const r = $derived(s?.reported);
  const offered = $derived(new Set([...(b?.cap.commands ?? []), ...(b ? stringAttr(b.cap, 'supported_commands') : [])]));
  const has = (c: string) => offered.has(c);
  const unavailable = $derived(s?.availability === 'unavailable');
  const locked = $derived(!b || !s || unavailable || isReadOnly(readOnly, b.cap));
  const on = $derived(bool(r, 'on'));
  const playing = $derived(bool(r, 'playing') === true && on !== false);
  const media = $derived(nowPlaying(r));
  const volume = $derived(num(r, 'volume'));
  const muted = $derived(bool(r, 'muted') === true);
  const shuffle = $derived(bool(r, 'shuffle') === true);
  const repeat = $derived(REPEAT.includes(str(r, 'repeat') ?? '') ? (str(r, 'repeat') as string) : 'off');
  const source = $derived(str(r, 'source'));
  const sources = $derived.by(() => {
    const l = b ? stringAttr(b.cap, 'source_list') : [];
    if (source && !l.includes(source)) l.push(source);
    return l;
  });
  const items = $derived(b ? mediaList(b.cap) : []);

  // The progress ticks locally between two reports while playing.
  let anchor = $state({ pos: 0, at: Date.now() });
  let now = $state(Date.now());
  $effect(() => {
    void r;
    anchor = { pos: media.position ?? 0, at: Date.now() };
    now = Date.now();
  });
  $effect(() => {
    if (!playing || media.position === undefined) return;
    const timer = setInterval(() => (now = Date.now()), 1000);
    return () => clearInterval(timer);
  });
  const position = $derived.by(() => {
    if (media.position === undefined) return undefined;
    const p = playing ? anchor.pos + Math.max(0, now - anchor.at) / 1000 : anchor.pos;
    return media.duration ? Math.min(p, media.duration) : p;
  });

  const run = (name: string, args?: Record<string, unknown>) => b && void host.command(b.cap.id, name, args).catch(() => {});
  const nextRepeat = $derived(REPEAT[(REPEAT.indexOf(repeat) + 1) % REPEAT.length]);
  const play = $derived(playing ? { name: 'pause', icon: mdiPause } : { name: 'play', icon: mdiPlay });
</script>

{#if b && s}
  <div class="media" data-testid="media-card">
    <header>
      <strong>{tileName(b, config)}</strong>
      <span class="meta">
        {#if unavailable}{host.t('tile.unavailable')}{#if unavailableReason(s, host.t)}: {unavailableReason(s, host.t)}{/if}
        {:else if on === false}{host.t('state.off')}
        {:else if bool(r, 'playing') !== undefined}{host.t(playing ? 'state.playing' : 'state.paused')}{/if}
      </span>
    </header>

    <div class="now" data-testid="now-playing">
      {#if media.image}<img class="cover" src={media.image} alt={host.t('controls.cover')} referrerpolicy="no-referrer" />{/if}
      <div class="text">
        {#if media.title || media.artist || media.album}
          {#if media.title}<strong class="title">{media.title}</strong>{/if}
          {#if media.artist}<span class="meta">{media.artist}</span>{/if}
          {#if media.album}<span class="meta">{media.album}</span>{/if}
        {:else}
          <span class="meta">{host.t('widgets.media.nothing')}</span>
        {/if}
      </div>
    </div>

    {#if position !== undefined && media.duration}
      <div class="progress">
        <span class="meta" data-testid="position">{clock(position)}</span>
        <progress max={media.duration} value={position} aria-label={host.t('controls.position')}></progress>
        <span class="meta">{clock(media.duration)}</span>
      </div>
    {/if}

    <div class="buttons">
      {#if has('shuffle')}
        <button type="button" class="secondary" disabled={locked} aria-pressed={shuffle} aria-label={host.t('controls.shuffle')} onclick={() => run('shuffle', { shuffle: !shuffle })}>
          <Icon path={mdiShuffle} size="1.3rem" />
        </button>
      {/if}
      {#each [{ name: 'previous', icon: mdiSkipPrevious }, play, { name: 'next', icon: mdiSkipNext }].filter((c) => has(c.name)) as c (c.name)}
        <button type="button" class="secondary" disabled={locked} aria-label={host.t(`commands.${c.name}`)} onclick={() => run(c.name)}>
          <Icon path={c.icon} size="1.5rem" />
        </button>
      {/each}
      {#if has('repeat')}
        <button
          type="button"
          class="secondary"
          disabled={locked}
          aria-pressed={repeat !== 'off'}
          aria-label={`${host.t('controls.repeat')}: ${host.t(`controls.repeat_${repeat}`)}`}
          onclick={() => run('repeat', { mode: nextRepeat })}
        >
          <Icon path={repeat === 'one' ? mdiRepeatOnce : repeat === 'all' ? mdiRepeat : mdiRepeatOff} size="1.3rem" />
        </button>
      {/if}
    </div>

    {#if has('set_volume') || has('mute')}
      <div class="volume">
        {#if has('mute')}
          <button type="button" class="secondary" disabled={locked} aria-pressed={muted} aria-label={host.t(muted ? 'controls.unmute' : 'controls.mute')} onclick={() => run('mute', { muted: !muted })}>
            <Icon path={muted ? mdiVolumeOff : mdiVolumeHigh} size="1.3rem" />
          </button>
        {/if}
        {#if has('set_volume')}
          <input
            type="range"
            min="0"
            max="100"
            step="1"
            value={volume ?? 0}
            disabled={locked}
            aria-label={host.t('controls.volume')}
            onchange={(e) => run('set_volume', { value: Number(e.currentTarget.value) })}
          />
          {#if volume !== undefined}<span class="meta">{volume} %</span>{/if}
        {/if}
      </div>
    {/if}

    {#if has('select_source') && sources.length > 0}
      <label class="field">
        <span class="meta">{host.t('widgets.media.device')}</span>
        <select value={source ?? ''} disabled={locked} onchange={(e) => e.currentTarget.value && run('select_source', { source: e.currentTarget.value })}>
          {#if !source}<option value="" disabled>–</option>{/if}
          {#each sources as o (o)}<option value={o}>{o}</option>{/each}
        </select>
      </label>
    {/if}

    {#if has('play_media') && items.length > 0}
      <label class="field">
        <span class="meta">{host.t('widgets.media.playlist')}</span>
        <select
          value=""
          disabled={locked}
          onchange={(e) => {
            const item = items.find((i) => i.id === e.currentTarget.value);
            e.currentTarget.value = '';
            if (item) run('play_media', item.kind ? { id: item.id, kind: item.kind } : { id: item.id });
          }}
        >
          <option value="" disabled>–</option>
          {#each items as i (i.id)}<option value={i.id}>{i.name}</option>{/each}
        </select>
      </label>
    {/if}
  </div>
{/if}

<style>
  .media {
    height: 100%;
    overflow: auto;
    padding: var(--space-3);
    display: grid;
    align-content: start;
    gap: var(--space-2);
  }
  header {
    display: flex;
    justify-content: space-between;
    gap: var(--space-2);
  }
  .now {
    display: flex;
    gap: var(--space-3);
    align-items: center;
    min-width: 0;
  }
  .cover {
    width: 5rem;
    height: 5rem;
    border-radius: var(--radius-m, 0.5rem);
    object-fit: cover;
    flex: none;
  }
  .text {
    display: grid;
    gap: 0.15rem;
    min-width: 0;
  }
  .title {
    overflow-wrap: anywhere;
  }
  .progress {
    display: grid;
    grid-template-columns: auto 1fr auto;
    gap: var(--space-2);
    align-items: center;
  }
  progress {
    width: 100%;
  }
  .buttons,
  .volume {
    display: flex;
    gap: var(--space-2);
    align-items: center;
    justify-content: center;
  }
  .volume input {
    flex: 1;
  }
  button {
    min-height: 2.75rem;
    min-width: 2.75rem;
    padding: 0;
    display: inline-grid;
    place-items: center;
  }
  .field {
    display: grid;
    gap: 0.15rem;
  }
  .buttons {
    flex-wrap: wrap;
  }
  @container tile (max-width: 14rem) {
    .cover {
      width: 3.5rem;
      height: 3.5rem;
    }
  }
</style>
