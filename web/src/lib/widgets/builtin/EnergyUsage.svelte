<script lang="ts">
  import StatChart from '$lib/components/StatChart.svelte';
  import { chartRows, energyRange, formatEnergy, periodLabel } from '$lib/energy';
  import type { WidgetProps } from '../contract';
  import { energyData } from '../energy-source';
  import EnergyRanges from './EnergyRanges.svelte';

  /**
   * `energy_usage` ("Verbrauch"): the consumption per hour, day or month as
   * bars, from the long-term statistics of the viewer's energy counters, with
   * the switch for the period (shared with the per-device table). The values
   * in words are the accessible name.
   */
  let { host }: WidgetProps = $props();

  const state = $derived($energyData);
  const data = $derived(state.status === 'ready' ? state.data : null);
  const summary = $derived(
    data ? host.t('widgets.energy.usage_summary', { range: host.t(`widgets.energy.ranges.${$energyRange}`), total: formatEnergy(data.kwh) }) : host.t('widgets.energy.usage_title')
  );
</script>

<div class="usage" role="group" aria-label={summary}>
  <div class="head">
    <strong>{host.t('widgets.energy.usage_title')}</strong>
    <EnergyRanges {host} />
  </div>
  {#if data}
    <p class="sum">
      <span class="total">{formatEnergy(data.kwh)}</span>
      <span class="meta">{host.t(`widgets.energy.ranges.${data.range}`)}</span>
    </p>
    {#if data.meters === 0 || data.total.every((p) => p.kwh === 0)}
      <p class="meta" role="status">{host.t('widgets.energy.usage_empty')}</p>
    {:else}
      <StatChart rows={chartRows(data)} kind="meter" label={(r) => periodLabel(data.period, r.start)} value={formatEnergy} axis={formatEnergy} />
    {/if}
    {#if data.meters > 1}<p class="meta">{host.t('widgets.energy.meters_note', { count: data.meters })}</p>{/if}
  {:else if state.status === 'failed'}
    <p class="meta" role="status">{host.t('widgets.energy.failed')}</p>
  {:else}
    <p class="meta" role="status">{host.t('widgets.graph.loading')}</p>
  {/if}
</div>

<style>
  .usage {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    height: 100%;
    box-sizing: border-box;
    padding: var(--space-3);
    overflow: auto;
    min-width: 0;
  }
  .head {
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    align-items: center;
    gap: var(--space-2);
  }
  .sum {
    display: flex;
    align-items: baseline;
    gap: var(--space-2);
    margin: 0;
  }
  .total {
    font-size: var(--font-size-l, 1.125rem);
    font-weight: 700;
    font-variant-numeric: tabular-nums;
  }
</style>
