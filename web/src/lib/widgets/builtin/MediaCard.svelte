<script lang="ts">
  import { mdiPause, mdiPlay, mdiRepeat, mdiRepeatOff, mdiRepeatOnce, mdiShuffle, mdiSkipNext, mdiSkipPrevious, mdiVolumeHigh, mdiVolumeOff } from '@mdi/js';
  import Icon from '$lib/components/Icon.svelte';
  import { appIcons } from '$lib/icons';
  import OnOffSwitch from '$lib/components/controls/OnOffSwitch.svelte';
  import RemotePad from '$lib/components/controls/RemotePad.svelte';
  import { bool, num, str } from '$lib/devices';
  import { clock, mediaList, nowPlaying, stringAttr } from '$lib/media';
  import type { WidgetProps } from '../contract';
  import { shortcutsOf, shortcutItems, type Shortcut } from '../ha-widgets';
  import { isReadOnly, tileName, unavailableReason } from './describe';

  /**
   * Large variant of `media` (three rows or more): now playing with cover,
   * title/artist/album, a progress bar that ticks locally while playing,
   * transport, volume, shuffle/repeat, source and playlist pickers. Every
   * control only shows when the player offers its command.
   * `shortcuts` (config, up to 8 of {name, id or kind}): a row of buttons; one
   * with an `id` plays it at once, one with a `kind` (playlists, artists,
   * albums, tracks) opens the player's media list of that kind to pick from.
   * Only offered with play_media (and, for kinds, a media_list).
   * Built like the details dialog: header with the on/off switch, playback and
   * volume, pickers and, when the device offers keys, the remote control below
   * (option `show_remote`, on by default).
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
  const keys = $derived(b ? stringAttr(b.cap, 'keys') : []);
  const canPower = $derived(has('turn_on') && has('turn_off') && !locked);
  const showRemote = $derived(has('send_key') && config?.show_remote !== false);

  // Shortcuts: only with play_media; a kind needs items of that kind in the player's media list.
  const shortcuts = $derived(
    has('play_media') ? shortcutsOf(config).filter((sc) => sc.id !== undefined || shortcutItems(items, sc.kind).length > 0) : []
  );
  let openKey = $state<string | null>(null);
  const keyOf = (sc: Shortcut, i: number) => `${i}:${sc.name}`;
  const openShortcut = $derived.by(() => {
    const i = shortcuts.findIndex((sc, k) => keyOf(sc, k) === openKey);
    return i < 0 ? null : shortcuts[i];
  });
  function pressShortcut(sc: Shortcut, i: number) {
    if (sc.id !== undefined) {
      openKey = null;
      run('play_media', sc.itemKind ? { id: sc.id, kind: sc.itemKind } : { id: sc.id });
      return;
    }
    openKey = openKey === keyOf(sc, i) ? null : keyOf(sc, i);
  }
  function playItem(item: { id: string; kind: string }) {
    openKey = null;
    run('play_media', item.kind ? { id: item.id, kind: item.kind } : { id: item.id });
  }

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
      <div class="head-text">
        <strong>{tileName(b, config)}</strong>
        <span class="meta">
          {#if unavailable}{host.t('tile.unavailable')}{#if unavailableReason(s, host.t)}: {unavailableReason(s, host.t)}{/if}
          {:else if on === false}{host.t('state.off')}
          {:else if bool(r, 'playing') !== undefined}{host.t(playing ? 'state.playing' : 'state.paused')}{/if}
        </span>
      </div>
      {#if canPower}
        <OnOffSwitch compact {on} disabled={locked} label={`${tileName(b, config)}: ${host.t('controls.power')}`} onchange={(v) => run(v ? 'turn_on' : 'turn_off')} />
      {/if}
    </header>

    <div class="now" data-testid="now-playing">
      {#if media.image}
        <img class="cover" src={media.image} alt={host.t('controls.cover')} referrerpolicy="no-referrer" />
      {:else}
        <span class="cover placeholder" aria-hidden="true"><Icon path={appIcons.music} size="2rem" /></span>
      {/if}
      <div class="text">
        {#if media.title || media.artist || media.album}
          {#if media.title}<strong class="title" title={media.title}>{media.title}</strong>{/if}
          {#if media.artist}<span class="meta line" title={media.artist}>{media.artist}</span>{/if}
          {#if media.album}<span class="meta line" title={media.album}>{media.album}</span>{/if}
        {:else}
          <span class="meta">{host.t('widgets.media.nothing')}</span>
        {/if}
      </div>
    </div>

    {#if shortcuts.length > 0}
      <div class="shortcuts" role="group" aria-label={host.t('widgets.media.shortcuts')}>
        {#each shortcuts as sc, i (keyOf(sc, i))}
          <button
            type="button"
            class="secondary chip"
            disabled={locked}
            aria-expanded={sc.id === undefined ? openKey === keyOf(sc, i) : undefined}
            onclick={() => pressShortcut(sc, i)}>{sc.name}</button>
        {/each}
      </div>
      {#if openShortcut && openShortcut.kind}
        <!-- the wrapper keeps the grid from squashing the scrolling list to nothing in a short card -->
        <div class="picker-wrap">
          <ul class="picker" aria-label={openShortcut.name}>
            {#each shortcutItems(items, openShortcut.kind) as it (it.id)}
              <li><button type="button" class="pick" disabled={locked} onclick={() => playItem(it)}>{it.name}</button></li>
            {/each}
          </ul>
        </div>
      {/if}
    {/if}

    <!-- always there, dimmed while nothing reports a position: the card keeps its height whatever the player does -->
    {#if position !== undefined && media.duration}
      <div class="progress">
        <span class="meta" data-testid="position">{clock(position)}</span>
        <progress max={media.duration} value={position} aria-label={host.t('controls.position')}></progress>
        <span class="meta">{clock(media.duration)}</span>
      </div>
    {:else}
      <div class="progress idle" aria-hidden="true">
        <span class="meta">0:00</span>
        <progress max="1" value="0"></progress>
        <span class="meta">0:00</span>
      </div>
    {/if}

    <div class="buttons">
      {#each [{ name: 'previous', icon: mdiSkipPrevious }, play, { name: 'next', icon: mdiSkipNext }].filter((c) => has(c.name)) as c (c.name)}
        <button type="button" class="secondary" disabled={locked} aria-label={host.t(`commands.${c.name}`)} onclick={() => run(c.name)}>
          <Icon path={c.icon} size="1.5rem" />
        </button>
      {/each}
    </div>
    <!-- shuffle and repeat in a row of their own: the transport row never wraps in a narrow card, so the card's height is predictable -->
    {#if has('shuffle') || has('repeat')}
      <div class="buttons toggles">
      {#if has('shuffle')}
        <button type="button" class="secondary" disabled={locked} aria-pressed={shuffle} aria-label={host.t('controls.shuffle')} onclick={() => run('shuffle', { shuffle: !shuffle })}>
          <Icon path={mdiShuffle} size="1.3rem" />
        </button>
      {/if}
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
    {/if}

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

    {#if showRemote}
      <div class="remote-block" data-testid="media-card-remote">
        <span class="meta label">{host.t('controls.remote')}</span>
        <RemotePad keys={keys} disabled={locked} press={(k) => run('send_key', { key: k })} t={host.t} />
      </div>
    {/if}
  </div>
{/if}

<style>
  .media {
    box-sizing: border-box; /* with the padding inside the frame: no bottom edge cut off */
    height: 100%;
    overflow: auto;
    padding: var(--space-3);
    display: grid;
    /* one column that may shrink: otherwise the longest option of a select widens the whole card */
    grid-template-columns: minmax(0, 1fr);
    /* the rest of a tall frame goes between the blocks, not as a hole at the bottom */
    align-content: space-between;
    gap: var(--space-1);
  }
  header {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: var(--space-2);
  }
  .head-text {
    display: grid;
    min-width: 0;
  }
  .remote-block {
    display: grid;
    gap: var(--space-1);
  }
  .label {
    text-transform: uppercase;
    letter-spacing: 0.07em;
    font-weight: 600;
    font-size: var(--font-size-s);
  }
  .now {
    display: flex;
    gap: var(--space-3);
    align-items: center;
    min-width: 0;
    height: 5rem; /* fixed: cover slot beside up to three text lines */
  }
  .cover {
    width: 5rem;
    height: 5rem;
    border-radius: var(--radius-m, 0.5rem);
    object-fit: cover;
    flex: none;
  }
  .cover.placeholder {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    box-sizing: border-box;
    background: var(--color-surface);
    border: 1px solid var(--color-border);
    color: var(--color-text-muted);
  }
  .text {
    display: grid;
    gap: 0.15rem;
    min-width: 0;
    flex: 1;
  }
  .title,
  .line {
    min-width: 0;
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  }
  .progress.idle {
    opacity: 0.35;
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
    min-width: 0;
  }
  .volume .meta {
    white-space: nowrap;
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
    min-width: 0;
  }
  .field select {
    max-width: 100%;
    min-width: 0;
    text-overflow: ellipsis;
  }
  .buttons {
    flex-wrap: wrap;
  }
  .shortcuts {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
  .chip {
    width: auto;
    padding: 0 var(--space-3);
    border-radius: 999px;
    min-height: 2.25rem;
  }
  .picker {
    list-style: none;
    margin: 0;
    padding: 0;
    max-height: 9rem;
    overflow: auto;
    border-radius: var(--radius-m);
    background: var(--color-surface);
  }
  .pick {
    all: unset;
    box-sizing: border-box;
    display: block;
    width: 100%;
    min-height: 2.5rem;
    padding: var(--space-2) var(--space-3);
    cursor: pointer;
    overflow-wrap: anywhere;
  }
  .pick:hover {
    background: color-mix(in srgb, currentColor 7%, transparent);
  }
  .pick:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: -3px;
  }
  @container tile (max-width: 14rem) {
    .cover {
      width: 3.5rem;
      height: 3.5rem;
    }
  }
</style>
