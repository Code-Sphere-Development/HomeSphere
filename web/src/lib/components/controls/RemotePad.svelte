<script lang="ts">
  import {
    mdiArrowULeftTop,
    mdiChevronDown,
    mdiChevronLeft,
    mdiChevronRight,
    mdiChevronUp,
    mdiHome,
    mdiMenu,
    mdiMinus,
    mdiPlayPause,
    mdiPlus,
    mdiTriangleSmallDown,
    mdiTriangleSmallUp
  } from '@mdi/js';
  import Icon from '../Icon.svelte';
  import { PAD_KEYS } from '$lib/media';

  /**
   * The remote control of a media player or TV, laid out like a real one:
   * a round d-pad with OK in the middle; below it back, home and menu; at the
   * bottom a volume rocker, play/pause and a channel rocker. Only the keys the
   * device offers show (`keys` = its declared keys; none declared: the common
   * ones); a group without any key is left out and the others move together.
   * Further declared keys follow as a row, sorted by name. Used by the details
   * dialog, the large media card and the `media_remote` widget, so every
   * remote looks and works the same. Every press is `press(key)`.
   */
  let {
    keys,
    disabled,
    press,
    t,
    label
  }: {
    keys: string[];
    disabled: boolean;
    press: (key: string) => void;
    t: (key: string) => string;
    /** The accessible name of the whole remote. */
    label?: string;
  } = $props();

  const offered = $derived(new Set<string>(keys.length ? keys : PAD_KEYS));
  const has = (k: string) => offered.has(k);
  const name = (k: string) => {
    const key = `controls.keys.${k}`;
    const s = t(key);
    return s === key ? k : s;
  };

  // The d-pad: [key, left %, top %, size %] of the circle (the centre is the larger OK).
  const PAD: { key: string; icon?: string; x: number; y: number; size: number }[] = [
    { key: 'up', icon: mdiChevronUp, x: 36.25, y: 3, size: 27.5 },
    { key: 'left', icon: mdiChevronLeft, x: 3, y: 36.25, size: 27.5 },
    { key: 'select', x: 30, y: 30, size: 40 },
    { key: 'right', icon: mdiChevronRight, x: 69.5, y: 36.25, size: 27.5 },
    { key: 'down', icon: mdiChevronDown, x: 36.25, y: 69.5, size: 27.5 }
  ];
  const NAV: { key: string; icon: string }[] = [
    { key: 'back', icon: mdiArrowULeftTop },
    { key: 'home', icon: mdiHome },
    { key: 'menu', icon: mdiMenu }
  ];
  const known = [...PAD.map((p) => p.key), ...NAV.map((n) => n.key), 'play_pause', 'volume_up', 'volume_down', 'channel_up', 'channel_down'];

  const pad = $derived(PAD.filter((p) => has(p.key)));
  const nav = $derived(NAV.filter((n) => has(n.key)));
  const volume = $derived(['volume_up', 'volume_down'].filter(has));
  const channel = $derived(['channel_up', 'channel_down'].filter(has));
  const playPause = $derived(has('play_pause'));
  const rest = $derived([...offered].filter((k) => !known.includes(k)).sort((a, c) => a.localeCompare(c)));
</script>

<div class="remote" role="group" aria-label={label ?? t('controls.remote')} data-testid="remote-pad">
  {#if pad.length > 0}
    <div class="dpad">
      {#each pad as p (p.key)}
        <button
          type="button"
          class="dkey"
          class:ok={p.key === 'select'}
          data-key={p.key}
          {disabled}
          aria-label={name(p.key)}
          style:left="{p.x}%"
          style:top="{p.y}%"
          style:width="{p.size}%"
          style:height="{p.size}%"
          onclick={() => press(p.key)}
        >
          {#if p.icon}<Icon path={p.icon} size="1.6rem" />{:else}{name(p.key)}{/if}
        </button>
      {/each}
    </div>
  {/if}

  {#if nav.length > 0}
    <div class="nav">
      {#each nav as n (n.key)}
        <button type="button" class="key" data-key={n.key} {disabled} onclick={() => press(n.key)}>
          <Icon path={n.icon} size="1.3rem" />
          <span>{name(n.key)}</span>
        </button>
      {/each}
    </div>
  {/if}

  {#if volume.length > 0 || channel.length > 0 || playPause}
    <div class="bottom">
      {#if volume.length > 0}
        <div class="rocker" role="group" aria-label={t('controls.remote_volume')}>
          {#if has('volume_up')}
            <button type="button" data-key="volume_up" {disabled} aria-label={name('volume_up')} onclick={() => press('volume_up')}><Icon path={mdiPlus} size="1.4rem" /></button>
          {/if}
          <em aria-hidden="true">{t('controls.remote_volume_short')}</em>
          {#if has('volume_down')}
            <button type="button" data-key="volume_down" {disabled} aria-label={name('volume_down')} onclick={() => press('volume_down')}><Icon path={mdiMinus} size="1.4rem" /></button>
          {/if}
        </div>
      {/if}
      {#if playPause}
        <button type="button" class="round" data-key="play_pause" {disabled} aria-label={name('play_pause')} onclick={() => press('play_pause')}>
          <Icon path={mdiPlayPause} size="1.8rem" />
        </button>
      {/if}
      {#if channel.length > 0}
        <div class="rocker" role="group" aria-label={t('controls.remote_channel')}>
          {#if has('channel_up')}
            <button type="button" data-key="channel_up" {disabled} aria-label={name('channel_up')} onclick={() => press('channel_up')}><Icon path={mdiTriangleSmallUp} size="1.8rem" /></button>
          {/if}
          <em aria-hidden="true">{t('controls.remote_channel')}</em>
          {#if has('channel_down')}
            <button type="button" data-key="channel_down" {disabled} aria-label={name('channel_down')} onclick={() => press('channel_down')}><Icon path={mdiTriangleSmallDown} size="1.8rem" /></button>
          {/if}
        </div>
      {/if}
    </div>
  {/if}

  {#if rest.length > 0}
    <div class="nav extra">
      {#each rest as k (k)}
        <button type="button" class="key" data-key={k} {disabled} onclick={() => press(k)}><span>{name(k)}</span></button>
      {/each}
    </div>
  {/if}
</div>

<style>
  .remote {
    display: grid;
    justify-items: center;
    gap: var(--space-3);
    min-width: 0;
  }
  button {
    display: inline-grid;
    place-items: center;
    min-height: 0;
    padding: 0;
    color: var(--color-text);
    font: inherit;
  }
  button:disabled {
    opacity: 0.5;
  }
  button:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
  }
  .dpad {
    position: relative;
    width: max(10.5rem, min(12.75rem, 100%));
    aspect-ratio: 1;
    border-radius: 50%;
    background: var(--color-surface);
    border: 1px solid var(--color-border);
  }
  .dkey {
    position: absolute;
    border: 0;
    border-radius: 50%;
    background: none;
    min-width: 2.75rem;
    min-height: 2.75rem;
  }
  .dkey.ok {
    background: var(--color-accent);
    color: var(--color-accent-text);
    font-weight: 700;
  }
  .nav {
    display: flex;
    flex-wrap: wrap;
    justify-content: center;
    gap: var(--space-2);
  }
  .key {
    min-width: 4rem;
    min-height: 3.25rem;
    padding: 0.2rem var(--space-3);
    gap: 0;
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    background: var(--color-surface);
    font-size: var(--font-size-s);
    line-height: 1.15;
    text-align: center;
  }
  .key span {
    color: var(--color-text-muted);
  }
  .bottom {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: center;
    gap: var(--space-3);
  }
  .rocker {
    display: grid;
    width: 3.75rem;
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    background: var(--color-surface);
    overflow: hidden;
  }
  .rocker button {
    min-height: 2.75rem;
    border: 0;
    background: none;
    border-radius: 0;
  }
  .rocker em {
    font-style: normal;
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
    text-align: center;
    padding: 0.1rem 0;
    border-block: 1px solid var(--color-border);
  }
  .rocker em:first-child {
    border-top: 0;
  }
  .rocker em:last-child {
    border-bottom: 0;
  }
  .round {
    width: 3.75rem;
    height: 3.75rem;
    border-radius: 50%;
    border: 1px solid var(--color-border);
    background: var(--color-surface);
  }
</style>
