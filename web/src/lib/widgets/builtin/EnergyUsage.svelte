<script lang="ts">
  import EnergyBars from '$lib/components/EnergyBars.svelte';
  import { energyRange, formatEnergy } from '$lib/energy';
  import { priceOf } from '$lib/energy-model';
  import type { WidgetProps } from '../contract';
  import { energyData } from '../energy-source';
  import EnergyRanges from './EnergyRanges.svelte';

  /**
   * `energy_usage` ("Verbrauch"): the consumption per hour, day or month as
   * bars (EnergyBars: with the comparison period beside them, the mean and
   * the running period highlighted), from the long-term statistics of the
   * viewer's energy counters, with the switch for the period (shared with the
   * ranking). The values in words are the accessible name.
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
    <span class="rng"><EnergyRanges {host} /></span>
  </div>
  {#if data}
    <p class="sum">
      <span class="total">{formatEnergy(data.kwh)}</span>
      <span class="meta">{host.t(`widgets.energy.ranges.${data.range}`)}</span>
    </p>
    {#if data.meters === 0 || data.total.every((p) => p.kwh === 0)}
      <p class="meta" role="status">{host.t('widgets.energy.usage_empty')}</p>
    {:else}
      <EnergyBars {data} price={priceOf(data)} t={(k, p) => host.t(k, p)} />
    {/if}
    {#if data.meters > 1}<p class="meta note">{host.t('widgets.energy.meters_note', { count: data.meters })}</p>{/if}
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
  /* The period switch takes what is left beside the title and wraps below it, full width, where that is too little. */
  .rng {
    flex: 1 1 17rem;
    max-width: 22rem;
    margin-left: auto;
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
  .head strong {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .sum .total {
    white-space: nowrap;
  }
  @container tile (max-width: 8rem) {
    .usage {
      padding: var(--space-2);
    }
    .total {
      font-size: var(--font-size-m);
    }
  }
  /* Short (two rows): the chart gets the room, the period switch and notes go. */
  @container tile (max-height: 11rem) {
    .rng,
    .usage > p.meta {
      display: none;
    }
  }
  /* One row high: the total of the period only. */
  @container tile (max-height: 6.5rem) {
    .rng,
    .usage :global(.box) {
      display: none;
    }
    .usage {
      justify-content: center;
      overflow: hidden;
    }
    .sum {
      flex-wrap: wrap;
      gap: 0 var(--space-2);
    }
  }
</style>
