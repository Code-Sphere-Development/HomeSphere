<script lang="ts">
  import { onMount } from 'svelte';
  import { formatDuration } from '$lib/automations';
  import StatChart from '$lib/components/StatChart.svelte';
  import { formatDate, formatNumber } from '$lib/i18n';
  import { consumption, loadStatistics, METER_UNITS, STAT_RANGES, type StatPeriod, type StatRange } from '$lib/statistics';
  import type { WidgetProps } from '../contract';
  import { tileName, unitOf } from './describe';

  /**
   * `statistics`: the long-term statistics of one capability as a chart
   * (min–max band with the mean, or the on-time as bars). Config: range
   * (day | week | month | year, default week). The values in words are the
   * accessible name.
   */
  let { bound, config, host }: WidgetProps = $props();

  const b = $derived(bound[0]);
  const capId = $derived(b?.cap.id);
  const range = $derived<StatRange>(typeof config.range === 'string' && config.range in STAT_RANGES ? (config.range as StatRange) : 'week');

  let rows = $state<StatPeriod[] | null>(null);
  let failed = $state(false);
  let seq = 0;
  $effect(() => {
    const cap = capId;
    const r = range;
    if (!cap) return;
    const my = ++seq;
    rows = null;
    failed = false;
    loadStatistics(cap, r).then(
      (list) => {
        if (my === seq) rows = list;
      },
      () => {
        if (my === seq) failed = true;
      }
    );
  });
  onMount(() => () => void seq++);

  const unit = $derived.by(() => {
    const s = b ? host.state(b.cap.id) : undefined;
    return b && s ? unitOf(b.cap, s) : typeof b?.cap.attributes.unit === 'string' ? b.cap.attributes.unit : '';
  });
  const num = (v: number) => `${formatNumber(v, { maximumFractionDigits: 1 })}${unit ? ` ${unit}` : ''}`;
  const numeric = $derived(!!rows?.some((r) => r.min !== null));
  const when = (r: StatPeriod) => {
    const d = new Date(r.start);
    const p = STAT_RANGES[range].period;
    return p === 'hour' ? formatDate(d, { hour: '2-digit', minute: '2-digit' }) : p === 'month' ? formatDate(d, { month: 'short' }) : formatDate(d, { day: 'numeric', month: 'short' });
  };
  const name = $derived(b ? tileName(b, config) : '');
  const summary = $derived.by(() => {
    if (!rows?.length) return name;
    if (numeric && METER_UNITS.has(unit)) {
      const use = rows.reduce((s, r) => s + (consumption(r) ?? 0), 0);
      return host.t('widgets.statistics.summary_meter', { name, use: num(use) });
    }
    if (numeric) {
      const mins = rows.flatMap((r) => (r.min === null ? [] : [r.min]));
      const maxs = rows.flatMap((r) => (r.max === null ? [] : [r.max]));
      return host.t('widgets.statistics.summary_numeric', { name, min: num(Math.min(...mins)), max: num(Math.max(...maxs)) });
    }
    const on = rows.reduce((s, r) => s + (r.on_seconds ?? 0), 0);
    return host.t('widgets.statistics.summary_onoff', { name, on: formatDuration(on) });
  });
</script>

{#if b}
  <div class="stats" role="group" aria-label={summary}>
    <p class="head"><strong>{name}</strong><span class="meta">{host.t(`widgets.statistics.ranges.${range}`)}</span></p>
    {#if rows && rows.length > 0}
      <StatChart
        fill
        {rows}
        kind={numeric ? (METER_UNITS.has(unit) ? 'meter' : 'numeric') : 'onoff'}
        label={when}
        value={numeric ? num : (v) => formatDuration(v)}
        axis={numeric ? num : (v) => `${formatNumber(v / 3600, { maximumFractionDigits: 1 })} h`}
      />
    {:else if failed}
      <p class="meta" role="status">{host.t('widgets.statistics.failed')}</p>
    {:else if rows}
      <p class="meta" role="status">{host.t('widgets.statistics.empty')}</p>
    {:else}
      <p class="meta" role="status">{host.t('widgets.graph.loading')}</p>
    {/if}
  </div>
{/if}

<style>
  .stats {
    display: flex;
    flex-direction: column;
    gap: var(--space-1);
    height: 100%;
    box-sizing: border-box;
    padding: var(--space-2) var(--space-3);
    min-width: 0;
  }
  .head {
    display: flex;
    justify-content: space-between;
    gap: var(--space-2);
    margin: 0;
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
  @container tile (max-width: 8rem) {
    .head .meta {
      display: none;
    }
  }
</style>
