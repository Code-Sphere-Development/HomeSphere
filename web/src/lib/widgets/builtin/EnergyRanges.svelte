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
  /* One segmented row, the four choices equally wide (they must fit 390 px without wrapping). */
  .ranges {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    width: 100%;
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    background: var(--color-surface-raised);
    overflow: hidden;
  }
  .ranges button {
    min-width: 0;
    padding-inline: var(--space-1);
    border: 0;
    border-radius: 0;
    box-shadow: none;
    white-space: nowrap;
    font-size: var(--font-size-s, 0.9rem);
  }
  .ranges button + button {
    border-left: 1px solid var(--color-border);
  }
  /* The focus ring stays inside the clipped group. */
  .ranges button:focus-visible {
    outline-offset: -3px;
  }
</style>
