<script lang="ts">
  import { onMount } from 'svelte';
  import { formatPower, powerCapabilities, powerRows, totalWatts } from '$lib/energy';
  import { createCapabilityWatcher } from '$lib/live';
  import { states } from '$lib/ws';
  import type { WidgetProps } from '../contract';
  import { energySource } from '../energy-source';

  /**
   * `power_list`: the devices with their current power, highest first, each
   * with its share of the total as a bar. Data: the viewer's own device list
   * (no capability is bound to the widget), live states subscribed for
   * exactly the power sensors listed here.
   */
  let { host }: WidgetProps = $props();

  const watcher = createCapabilityWatcher();
  const ids = $derived(powerCapabilities($energySource.devices).map((p) => p.cap.id));
  $effect(() => watcher.set(ids));
  onMount(() => () => watcher.stop());

  const rows = $derived(powerRows($energySource.devices, (id) => $states.get(id)));
  const total = $derived(totalWatts(rows));
</script>

<div class="power" role="group" aria-label={host.t('widgets.energy.power_title')}>
  <p class="head">
    <strong>{host.t('widgets.energy.power_title')}</strong>
    {#if total !== null}<span class="total">{formatPower(total)}</span>{/if}
  </p>
  {#if rows.length === 0}
    <p class="meta" role="status">{$energySource.loaded ? host.t('widgets.energy.power_empty') : host.t('widgets.graph.loading')}</p>
  {:else}
    <ul>
      {#each rows as r (r.deviceId)}
        <li>
          <span class="name">{r.name}</span>
          <span class="bar" aria-hidden="true"><span style:width="{Math.round(r.share * 100)}%"></span></span>
          <span class="value">{formatPower(r.watts)}</span>
        </li>
      {/each}
    </ul>
    <p class="meta note">{host.t('widgets.energy.power_note')}</p>
  {/if}
</div>

<style>
  .power {
    height: 100%;
    box-sizing: border-box;
    padding: var(--space-3);
    overflow: auto;
    min-width: 0;
  }
  .head {
    display: flex;
    justify-content: space-between;
    gap: var(--space-2);
    margin: 0 0 var(--space-2);
  }
  .total {
    font-weight: 700;
    font-variant-numeric: tabular-nums;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--space-1);
  }
  li {
    display: grid;
    grid-template-columns: minmax(5rem, 1fr) minmax(2rem, 6rem) auto;
    align-items: center;
    gap: var(--space-3);
  }
  .name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .bar {
    height: 0.5rem;
    border-radius: 1rem;
    background: var(--color-surface-sunken);
    overflow: hidden;
  }
  .bar span {
    display: block;
    height: 100%;
    background: var(--color-accent);
  }
  .value {
    text-align: right;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .note {
    margin: var(--space-2) 0 0;
  }
</style>
