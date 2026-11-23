<script lang="ts">
  import { formatNumber, t } from '$lib/i18n';
  import type { PackageRating } from '$lib/market';

  /** The rating of a source: five stars (filled to the average) and the number of ratings. */
  let { rating }: { rating: PackageRating | null } = $props();
  const avg = $derived(Math.max(0, Math.min(5, rating?.average ?? 0)));
  const words = $derived(
    rating && rating.count > 0
      ? t('market.rating', { avg: formatNumber(avg, { maximumFractionDigits: 1 }), count: rating.count })
      : t('market.rating_none')
  );
</script>

{#if rating && rating.count > 0}
  <span class="stars" role="img" aria-label={words} title={words}>
    <span class="track" aria-hidden="true">★★★★★<span class="fill" style:width={`${(avg / 5) * 100}%`}>★★★★★</span></span>
    <span class="num" aria-hidden="true">{formatNumber(avg, { maximumFractionDigits: 1 })} ({rating.count})</span>
  </span>
{:else}
  <span class="none">{words}</span>
{/if}

<style>
  .stars {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
  }
  .track {
    position: relative;
    color: var(--color-border);
    letter-spacing: 1px;
  }
  .fill {
    position: absolute;
    inset: 0 auto 0 0;
    overflow: hidden;
    white-space: nowrap;
    color: var(--color-on);
  }
  .num {
    font-variant-numeric: tabular-nums;
  }
  .none {
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
  }
</style>
