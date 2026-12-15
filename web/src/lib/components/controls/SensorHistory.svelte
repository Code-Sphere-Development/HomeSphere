<script lang="ts">
  import { formatDate, formatNumber, t } from '$lib/i18n';
  import { cachedHistory } from '$lib/widgets/history-cache';
  import { linePath, toSeries, type Series } from '$lib/widgets/builtin/series';

  /**
   * The last 24 hours of a numeric sensor in its details dialog: the curve with
   * low and high and "last reported". Shows nothing while loading and when
   * there is nothing to show (no data, not allowed, an error): the dialog
   * then looks as it always did, without an error message.
   */
  let { capId, unit = '', reportedAt = null }: { capId: string; unit?: string; reportedAt?: string | null } = $props();

  const W = 300;
  const H = 70;
  let series = $state<Series | null>(null);
  let seq = 0;

  $effect(() => {
    const id = capId;
    const my = ++seq;
    series = null;
    cachedHistory(id, '24h').then(
      (points) => {
        if (my === seq) series = toSeries(points);
      },
      () => {}
    );
    return () => void seq++;
  });

  const fmt = (n: number) => `${formatNumber(n, { maximumFractionDigits: 1 })}${unit ? ` ${unit}` : ''}`;
  // At least two samples make a curve.
  const shown = $derived(series && series.samples.length >= 2 ? series : null);
  const when = $derived.by(() => {
    const d = reportedAt ? new Date(reportedAt) : null;
    if (!d || Number.isNaN(d.getTime())) return '';
    const today = new Date().toDateString() === d.toDateString();
    return today ? formatDate(d, { timeStyle: 'short' }) : formatDate(d, { dateStyle: 'short', timeStyle: 'short' });
  });
  const summary = $derived(shown ? `${t('controls.history_low', { value: fmt(shown.min) })} · ${t('controls.history_high', { value: fmt(shown.max) })}` : '');
</script>

{#if shown}
  <div class="curve" data-testid="sensor-history">
    <svg viewBox="0 0 {W} {H}" preserveAspectRatio="none" role="img" aria-label={t('controls.history_label', { summary })}>
      <path d={linePath(shown, W, H)} fill="none" stroke="currentColor" stroke-width="2" stroke-linejoin="round" vector-effect="non-scaling-stroke" />
    </svg>
    <p class="meta line"><span>{t('controls.history_title')}</span><span>{summary}</span></p>
    {#if when}<p class="meta">{t('controls.last_reported', { time: when })}</p>{/if}
  </div>
{/if}

<style>
  .curve {
    display: grid;
    gap: var(--space-1);
    margin-top: var(--space-2);
  }
  svg {
    width: 100%;
    height: 5rem;
    color: var(--color-accent);
  }
  p {
    margin: 0;
  }
  .line {
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    gap: 0 var(--space-3);
  }
</style>
