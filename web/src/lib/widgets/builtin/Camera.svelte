<script lang="ts">
  import { onMount } from 'svelte';
  import { formatDate } from '$lib/i18n';
  import type { WidgetProps } from '../contract';
  import { tileName } from './describe';

  /**
   * `camera`: a snapshot, refreshed every 2 s but only while the tile is on
   * screen (IntersectionObserver) and the page is visible. When the host
   * hands out a live stream (Task 11) that is shown instead (the handle is
   * closed as soon as the tile or page is hidden).
   */
  let { bound, host }: WidgetProps = $props();

  const REFRESH_MS = 2000;
  const b = $derived(bound[0]);
  const name = $derived(b ? tileName(b) : '');

  let root = $state<HTMLElement>();
  let src = $state('');
  let updated = $state<Date | null>(null);
  let failed = $state(false);
  let onScreen = $state(false);
  let pageVisible = $state(true);
  let live = $state(false);

  const active = $derived(onScreen && pageVisible);

  onMount(() => {
    pageVisible = document.visibilityState !== 'hidden';
    const onVis = () => (pageVisible = document.visibilityState !== 'hidden');
    document.addEventListener('visibilitychange', onVis);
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
      io?.disconnect();
    };
  });

  function refresh(capId: string) {
    // Cache-busting: the browser must fetch a new still image every time.
    src = `${host.snapshotUrl(capId)}?t=${Date.now()}`;
  }

  $effect(() => {
    const capId = b?.cap.id;
    if (!capId || !active) return;
    const handle = host.stream(capId);
    if (handle) {
      live = true;
      return () => {
        live = false;
        handle.close();
      };
    }
    refresh(capId);
    const timer = setInterval(() => refresh(capId), REFRESH_MS);
    return () => clearInterval(timer);
  });
</script>

<div class="camera" bind:this={root}>
  {#if b}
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
    <p class="caption">
      <strong>{name}</strong>
      {#if live}<span>{host.t('widgets.camera.live')}</span>
      {:else if updated}<span>{host.t('widgets.camera.updated', { time: formatDate(updated, { timeStyle: 'medium' }) })}</span>{/if}
    </p>
  {/if}
</div>

<style>
  .camera {
    position: relative;
    height: 100%;
    background: var(--color-surface-sunken, #000);
  }
  img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }
  .none {
    margin: 0;
    height: 100%;
    display: grid;
    place-items: center;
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
