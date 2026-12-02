<script lang="ts">
  import { ENERGY_RANGES, energyRange } from '$lib/energy';
  import type { WidgetHost } from '../contract';

  /**
   * The period switch of the consumption widgets: one choice for the whole
   * dashboard (`energyRange`), so the chart and the table always agree.
   */
  let { host }: { host: WidgetHost } = $props();
</script>

<div class="ranges" role="group" aria-label={host.t('widgets.energy.range')}>
  {#each ENERGY_RANGES as r (r)}
    <button type="button" class:secondary={$energyRange !== r} aria-pressed={$energyRange === r} onclick={() => energyRange.set(r)}>
      {host.t(`widgets.energy.ranges.${r}`)}
    </button>
  {/each}
</div>

<style>
  .ranges {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-1);
  }
</style>
