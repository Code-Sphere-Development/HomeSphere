<script lang="ts">
  import { API_BASE } from '$lib/api';
  import { t } from '$lib/i18n';
  import type { ControlProps } from './types';

  /** Still image fetched through the core (live streams: Teilprojekt 3). */
  let { cap, current }: ControlProps = $props();

  let stamp = $state(Date.now());
  let failed = $state(false);
  const src = $derived(`${API_BASE}/capabilities/${encodeURIComponent(cap.id)}/snapshot?t=${stamp}`);
</script>

{#if failed}
  <p class="meta">{t('controls.snapshot_failed')}</p>
{:else}
  <img {src} alt={t('controls.snapshot_alt', { name: cap.name })} loading="lazy" onerror={() => (failed = true)} />
{/if}
<div class="row">
  <button
    type="button"
    class="secondary"
    disabled={current.availability === 'unavailable'}
    onclick={() => {
      failed = false;
      stamp = Date.now();
    }}>{t('controls.refresh')}</button
  >
</div>

<style>
  img {
    width: 100%;
    border-radius: 0.5rem;
    background: var(--color-bg);
    aspect-ratio: 16 / 9;
    object-fit: contain;
  }
</style>
