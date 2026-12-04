<script lang="ts">
  import { mdiApps, mdiPuzzleOutline, mdiViewDashboardOutline, mdiWidgetsOutline } from '@mdi/js';
  import { safeMediaUrl, type PackageType } from '$lib/market';
  import { safeLogoUrl } from '$lib/plugin-logo';
  import Icon from '../Icon.svelte';
  import PluginLogo from '../PluginLogo.svelte';

  /** The icon of a package from its source (cached by the core), else a symbol for its type. */
  let { src, type, size = 3, logo = '' }: { src: string; type: PackageType; size?: number; logo?: string } = $props();
  const FALLBACK: Record<PackageType, string> = { plugin: mdiPuzzleOutline, widget: mdiWidgetsOutline, template: mdiViewDashboardOutline, app: mdiApps };
  let broken = $state(false);
  const url = $derived(safeMediaUrl(src)); // the core's media route only
</script>

{#if safeLogoUrl(logo)}
  <PluginLogo logoUrl={logo} fallback={FALLBACK[type] ?? mdiPuzzleOutline} {size} />
{:else}
  <span class="icon" style:--size={`${size}rem`} aria-hidden="true">
    {#if url && !broken}
      <img src={url} alt="" loading="lazy" onerror={() => (broken = true)} />
    {:else}
      <Icon path={FALLBACK[type] ?? mdiPuzzleOutline} size={`${size * 0.55}rem`} />
    {/if}
  </span>
{/if}

<style>
  .icon {
    flex: none;
    display: inline-grid;
    place-items: center;
    width: var(--size);
    height: var(--size);
    border-radius: var(--radius-m);
    background: var(--color-accent-soft);
    color: var(--color-accent);
    overflow: hidden;
  }
  img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
</style>
