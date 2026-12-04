<script lang="ts">
  import { safeLogoUrl } from '$lib/plugin-logo';
  import Icon from './Icon.svelte';

  /**
   * The brand logo of an integration in a fixed square tile, or, without a
   * logo (or when it fails to load), the coloured symbol. The logo is shown
   * on a light tile (monochrome marks stay readable in the dark theme too)
   * and only ever through <img>, so an SVG cannot run script.
   */
  let {
    logoUrl = '',
    fallback,
    color = 'var(--color-accent)',
    size = 3,
    alt = ''
  }: { logoUrl?: string; fallback: string; color?: string; size?: number; alt?: string } = $props();

  const url = $derived(safeLogoUrl(logoUrl));
  let failed = $state('');
  const showLogo = $derived(url !== '' && failed !== url);
</script>

<span class="logo" class:brand={showLogo} style:--size={`${size}rem`} style:--tile={color} data-testid="plugin-logo">
  {#if showLogo}
    <img src={url} {alt} loading="lazy" onerror={() => (failed = url)} />
  {:else}
    <Icon path={fallback} size={`${size * 0.5}rem`} />
  {/if}
</span>

<style>
  .logo {
    flex: none;
    display: inline-grid;
    place-items: center;
    box-sizing: border-box;
    width: var(--size);
    height: var(--size);
    border-radius: var(--radius-m);
    /* Each integration its own colour (stable per id), softly tinted. */
    background: color-mix(in srgb, var(--tile) 16%, transparent);
    color: var(--tile);
    overflow: hidden;
  }
  /* A logo sits on a light tile in both themes. */
  .logo.brand {
    background: #fff;
    border: 1px solid var(--color-border, rgb(0 0 0 / 12%));
    padding: calc(var(--size) * 0.14);
  }
  img {
    width: 100%;
    height: 100%;
    object-fit: contain;
    display: block;
  }
</style>
