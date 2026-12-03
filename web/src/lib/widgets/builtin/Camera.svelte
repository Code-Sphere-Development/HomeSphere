<script lang="ts">
  import { onMount } from 'svelte';
  import { mdiFullscreen, mdiFullscreenExit, mdiVolumeHigh, mdiVolumeOff } from '@mdi/js';
  import Icon from '$lib/components/Icon.svelte';
  import { formatDate } from '$lib/i18n';
  import { appIcons } from '$lib/icons';
  import type { StreamStatus, WidgetProps } from '../contract';
  import { tileName, unavailableReason } from './describe';

  /**
   * `camera`: the live stream (host.stream) while the tile is on screen
   * (IntersectionObserver) and the page is visible; snapshots refreshed
   * every 2 s until the first live frame arrives and whenever there is no
   * live stream (none offered, go2rtc missing, connection broken – retried
   * after RETRY_MS). The stream is closed as soon as the tile or page is
   * hidden. An unavailable camera is said so in text; nothing is fetched.
   * Live video: a mute toggle (muted at first; only when the stream carries
   * video) and fullscreen (where the browser offers it).
   */
  let { bound, config, host }: WidgetProps = $props();

  let muted = $state(true);
  let fullscreen = $state(false);
  const canFullscreen = $derived(typeof document !== 'undefined' && !!document.fullscreenEnabled);

  function toggleFullscreen() {
    if (document.fullscreenElement) void document.exitFullscreen().catch(() => {});
    else void root?.requestFullscreen?.().catch(() => {});
  }
  const REFRESH_MS = 2000;
  const RETRY_MS = 60_000;
  const b = $derived(bound[0]);
  // A string: effects keyed on it do not rerun when `bound` is rebuilt with the same camera.
  const camId = $derived(b?.cap.id);
  const name = $derived(b ? tileName(b, config) : '');
  const s = $derived(b ? host.state(b.cap.id) : undefined);
  const unavailable = $derived(s?.availability === 'unavailable');

  let root = $state<HTMLElement>();
  let video = $state<HTMLVideoElement>();
  let liveImg = $state<HTMLImageElement>();
  let src = $state('');
  let updated = $state<Date | null>(null);
  let failed = $state(false);
  let onScreen = $state(false);
  let pageVisible = $state(true);
  let streamStatus = $state<StreamStatus | null>(null);
  /** Bumped to try the live stream again after it failed. */
  let attempt = $state(0);

  const active = $derived(onScreen && pageVisible && !unavailable);
  /** Frames are arriving: the snapshot is stale and hidden. */
  const live = $derived(streamStatus === 'video' || streamStatus === 'image');

  onMount(() => {
    pageVisible = document.visibilityState !== 'hidden';
    const onVis = () => (pageVisible = document.visibilityState !== 'hidden');
    document.addEventListener('visibilitychange', onVis);
    const onFs = () => (fullscreen = !!root && document.fullscreenElement === root);
    document.addEventListener('fullscreenchange', onFs);
    let io: IntersectionObserver | undefined;
    if (typeof IntersectionObserver === 'undefined') onScreen = true;
    else if (root) {
      io = new IntersectionObserver((entries) => {
        const last = entries[entries.length - 1];
        if (last) onScreen = last.isIntersecting;
      });
      io.observe(root);
    }
    return () => {
      document.removeEventListener('visibilitychange', onVis);
      document.removeEventListener('fullscreenchange', onFs);
      io?.disconnect();
    };
  });

  function refresh(capId: string) {
    // Cache-busting: the browser must fetch a new still image every time.
    src = `${host.snapshotUrl(capId)}?t=${Date.now()}`;
  }

  // The live stream while visible.
  $effect(() => {
    const capId = camId;
    void attempt;
    if (!capId || !active || !video || !liveImg) return;
    const handle = host.stream(capId);
    if (!handle) return;
    let retry: ReturnType<typeof setTimeout> | undefined;
    streamStatus = handle.status;
    const off = handle.onStatus((st) => {
      streamStatus = st;
      if (st === 'failed') retry = setTimeout(() => attempt++, RETRY_MS);
    });
    handle.attach(video, liveImg);
    return () => {
      off();
      clearTimeout(retry);
      handle.close();
      streamStatus = null;
    };
  });

  // Snapshots while visible and not live.
  $effect(() => {
    const capId = camId;
    if (!capId || !active || live) return;
    refresh(capId);
    const timer = setInterval(() => refresh(capId), REFRESH_MS);
    return () => clearInterval(timer);
  });
</script>

<div class="camera" bind:this={root}>
  {#if b}
    <!-- svelte-ignore a11y_media_has_caption (camera video has no speech to caption) -->
    <video bind:this={video} hidden={streamStatus !== 'video'} {muted} playsinline autoplay aria-label={host.t('widgets.camera.live_alt', { name })}></video>
    <img bind:this={liveImg} hidden={streamStatus !== 'image'} alt={host.t('widgets.camera.live_alt', { name })} />
    {#if unavailable}
      <p class="none meta" role="status">
        <Icon path={appIcons.unavailable} size="1.2em" />
        <span>{host.t('tile.unavailable')}{#if s && unavailableReason(s, host.t)}: {unavailableReason(s, host.t)}{/if}</span>
      </p>
    {:else if !live}
      {#if src}
        <img
          {src}
          hidden={failed}
          alt={host.t('widgets.camera.alt', { name })}
          onload={() => {
            failed = false;
            updated = new Date();
          }}
          onerror={() => (failed = true)}
        />
      {/if}
      {#if failed}
        <p class="none meta" role="status">{host.t('widgets.camera.no_image')}</p>
      {/if}
    {/if}
    {#if !unavailable && (streamStatus === 'video' || canFullscreen)}
      <div class="tools">
        {#if streamStatus === 'video'}
          <button type="button" aria-pressed={!muted} aria-label={host.t(muted ? 'controls.unmute' : 'controls.mute')} onclick={() => (muted = !muted)}>
            <Icon path={muted ? mdiVolumeOff : mdiVolumeHigh} size="1.2rem" />
          </button>
        {/if}
        {#if canFullscreen}
          <button type="button" aria-label={host.t(fullscreen ? 'widgets.camera.exit_fullscreen' : 'widgets.camera.fullscreen')} onclick={toggleFullscreen}>
            <Icon path={fullscreen ? mdiFullscreenExit : mdiFullscreen} size="1.2rem" />
          </button>
        {/if}
      </div>
    {/if}
    <p class="caption">
      <strong>{name}</strong>
      {#if unavailable}<span>{host.t('tile.unavailable')}</span>
      {:else if live}<span>{host.t('widgets.camera.live')}</span>
      {:else if updated}<span>{host.t('widgets.camera.updated', { time: formatDate(updated, { timeStyle: 'medium' }) })}</span>{/if}
    </p>
  {/if}
</div>

<style>
  .camera {
    position: relative;
    height: 100%;
    background: var(--color-surface-sunken);
  }
  img,
  video {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }
  img[hidden],
  video[hidden] {
    display: none;
  }
  .camera:fullscreen img,
  .camera:fullscreen video {
    object-fit: contain;
    background: #000;
  }
  .none {
    margin: 0;
    height: 100%;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: var(--space-1);
    padding: var(--space-2);
    text-align: center;
  }
  .tools {
    position: absolute;
    inset: var(--space-1) var(--space-1) auto auto;
    display: flex;
    gap: var(--space-1);
  }
  .tools button {
    min-height: 2.25rem;
    min-width: 2.25rem;
    padding: 0;
    display: inline-grid;
    place-items: center;
    background: rgb(0 0 0 / 0.55);
    color: #fff;
    border: 0;
  }
  .caption {
    position: absolute;
    inset: auto 0 0 0;
    margin: 0;
    padding: var(--space-1) var(--space-2);
    display: flex;
    justify-content: space-between;
    gap: var(--space-2);
    background: rgb(0 0 0 / 0.65);
    color: #fff;
    font-size: var(--font-size-s);
  }
</style>
