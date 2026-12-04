<script lang="ts">
  import { onMount } from 'svelte';
  import { formatNumber } from '$lib/i18n';
  import type { HistoryPoint, HistoryRange, WidgetProps } from '../contract';
  import { tileName, unitOf } from './describe';
  import { linePath, toSeries } from './series';

  /**
   * `graph`: the history of one capability as an SVG line (no chart library).
   * Config: range (1h | 24h | 7d, default 24h), show_min_max. States a
   * viewer cannot tell apart by colour are not involved: the line is
   * accompanied by min/max/current as text, also as the accessible name.
   */
  let { bound, config, host }: WidgetProps = $props();

  const W = 200;
  const H = 80;
  const b = $derived(bound[0]);
  // A string: the history is not fetched again when `bound` is rebuilt with the same capability.
  const capId = $derived(b?.cap.id);
  const range = $derived<HistoryRange>(
    config.range === '1h' || config.range === '24h' || config.range === '7d' ? config.range : '24h'
  );
  const showMinMax = $derived(config.show_min_max === true);

  let points = $state<HistoryPoint[] | null>(null);
  let failed = $state(false);
  let seq = 0;

  $effect(() => {
    const cap = capId;
    const r = range;
    if (!cap) return;
    const my = ++seq;
    points = null;
    failed = false;
    host
      .history(cap, r)
      .then((p) => {
        if (my === seq) points = p;
      })
      .catch(() => {
        if (my === seq) failed = true;
      });
  });
  onMount(() => () => void seq++);

  const series = $derived(points ? toSeries(points) : null);
  const unit = $derived.by(() => {
    const s = b ? host.state(b.cap.id) : undefined;
    return b && s ? unitOf(b.cap, s) : typeof b?.cap.attributes.unit === 'string' ? b.cap.attributes.unit : '';
  });
  const fmt = (n: number) => `${formatNumber(n, { maximumFractionDigits: 1 })}${unit ? ` ${unit}` : ''}`;
  const rangeLabel = $derived(host.t(`widgets.graph.range_${range}`));
  const name = $derived(b ? tileName(b, config) : '');
  const summary = $derived(
    series
      ? host.t('widgets.graph.summary', {
          name,
          range: rangeLabel,
          current: fmt(series.current),
          min: fmt(series.min),
          max: fmt(series.max)
        })
      : ''
  );
</script>

{#if b}
  <div class="graph">
    <p class="head"><strong>{name}</strong><span class="meta">{rangeLabel}</span></p>
    {#if series}
      <p class="current">{fmt(series.current)}</p>
      <svg viewBox="0 0 {W} {H}" preserveAspectRatio="none" role="img" aria-label={summary}>
        <path d={linePath(series, W, H)} fill="none" stroke="currentColor" stroke-width="1.5" vector-effect="non-scaling-stroke" />
      </svg>
      {#if showMinMax}
        <p class="minmax meta">
          <span>{host.t('widgets.graph.min', { value: fmt(series.min) })}</span>
          <span>{host.t('widgets.graph.max', { value: fmt(series.max) })}</span>
        </p>
      {/if}
    {:else if failed}
      <p class="empty meta" role="status">{host.t('widgets.graph.failed')}</p>
    {:else if points === null}
      <p class="empty meta" role="status">{host.t('widgets.graph.loading')}</p>
    {:else}
      <p class="empty meta" role="status">{host.t('widgets.graph.empty')}</p>
    {/if}
  </div>
{/if}

<style>
  .graph {
    height: 100%;
    box-sizing: border-box;
    padding: var(--space-3);
    display: flex;
    flex-direction: column;
    gap: var(--space-1);
    color: var(--color-text);
  }
  p {
    margin: 0;
  }
  .head {
    display: flex;
    justify-content: space-between;
    gap: var(--space-2);
  }
  .current {
    font-size: var(--font-size-l);
    font-weight: 600;
  }
  svg {
    flex: 1;
    min-height: 0;
    width: 100%;
    color: var(--color-accent, currentColor);
  }
  .minmax {
    display: flex;
    justify-content: space-between;
  }
  .empty {
    margin: auto;
  }
  .head strong,
  .head .meta {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .head .meta {
    flex: none;
    max-width: 50%;
  }
  .minmax span {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  @container tile (max-width: 8rem) {
    .graph {
      padding: var(--space-2);
    }
    .head .meta {
      display: none;
    }
  }
  /* One row high: name and current value only. */
  @container tile (max-height: 6.5rem) {
    svg,
    .minmax {
      display: none;
    }
    .graph {
      justify-content: center;
    }
  }
  @container tile (max-height: 9rem) {
    .minmax {
      display: none;
    }
  }
</style>
