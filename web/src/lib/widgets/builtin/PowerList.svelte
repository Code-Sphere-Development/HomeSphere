<script lang="ts">
  import { onMount } from 'svelte';
  import { formatPower, powerCapabilities, powerRows, totalWatts } from '$lib/energy';
  import { nowRows } from '$lib/energy-model';
  import { createCapabilityWatcher } from '$lib/live';
  import { states } from '$lib/ws';
  import type { WidgetProps } from '../contract';
  import { entryName, shows } from '../display';
  import { energySource } from '../energy-source';
  import { fitRows } from '../fit-rows';

  /**
   * `power_list` ("Gerade an"): the devices with their current power,
   * highest first, each with a bar relative to the biggest; below 5 W a
   * device only idles ("Standby"); devices without a value are left out. Data: the viewer's own device list
   * (no capability is bound to the widget), live states subscribed for
   * exactly the power sensors listed here. Display: `show_bar`, `labels` per
   * device (see ../display).
   */
  let { config, host }: WidgetProps = $props();

  const watcher = createCapabilityWatcher();
  const ids = $derived(powerCapabilities($energySource.devices).map((p) => p.cap.id));
  $effect(() => watcher.set(ids));
  onMount(() => () => watcher.stop());

  const rows = $derived(powerRows($energySource.devices, (id) => $states.get(id)));
  const total = $derived(totalWatts(rows));
  const list = $derived(nowRows(rows));
  const showBar = $derived(shows(config, 'show_bar'));
</script>

<div class="power" use:fitRows={(n) => host.t('widgets.more_rows', { n })} role="group" aria-label={host.t('widgets.energy.now_title')}>
  <div class="summary">
    {#if total !== null}
      <strong class="big">{formatPower(total)}</strong>
      <span class="meta">{host.t('widgets.energy.now_title')}</span>
    {:else}
      <span class="meta">{$energySource.loaded ? host.t('widgets.energy.power_empty') : host.t('widgets.graph.loading')}</span>
    {/if}
  </div>
  <div class="full">
  <p class="head">
    <strong>{host.t('widgets.energy.now_title')}</strong>
    {#if total !== null}<span class="total">{rows.length === 1 ? host.t('widgets.energy.now_count_one', { total: formatPower(total) }) : host.t('widgets.energy.now_count', { count: rows.length, total: formatPower(total) })}</span>{/if}
  </p>
  {#if rows.length === 0}
    <p class="meta" role="status">{$energySource.loaded ? host.t('widgets.energy.power_empty') : host.t('widgets.graph.loading')}</p>
  {:else}
    <ul>
      {#each list as r (r.deviceId)}
        <li class:no-bar={!showBar} class:standby={r.standby}>
          <span class="name">{entryName(config, r.deviceId, r.name)}{#if r.standby}<span class="tag">{' · '}{host.t('widgets.energy.standby')}</span>{/if}</span>
          {#if showBar}<span class="bar" aria-hidden="true"><span style:width="{Math.max(r.watts > 0 ? 2 : 0, Math.round(r.rel * 100))}%"></span></span>{/if}
          <span class="value">{formatPower(r.watts)}</span>
        </li>
      {/each}
    </ul>
  {/if}
  </div>
</div>

<style>
  .power {
    height: 100%;
    box-sizing: border-box;
    padding: var(--space-3);
    overflow: auto;
    min-width: 0;
  }
  .summary {
    display: none;
  }
  .head {
    min-width: 0;
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    gap: var(--space-2);
    margin: 0 0 var(--space-2);
  }
  .total {
    white-space: nowrap;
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
    grid-template-columns: minmax(0, 1fr) minmax(2rem, 6rem) auto;
    align-items: center;
    gap: var(--space-3);
  }
  /* Without the bar (zero specificity, so the narrow rules below still win). */
  :where(li.no-bar) {
    grid-template-columns: minmax(0, 1fr) auto;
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
  .tag {
    color: var(--color-text-muted);
    font-size: var(--font-size-s);
  }
  li.standby .bar span {
    background: var(--color-text-muted);
  }
  .value {
    text-align: right;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .head strong {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  /* Narrow: name and value on one line, the bar below; no footnote. */
  @container tile (max-width: 19rem) {
    li {
      grid-template-columns: minmax(0, 1fr) auto;
      gap: var(--space-1) var(--space-2);
    }
    .bar {
      grid-column: 1 / -1;
      grid-row: 2;
    }
    ul {
      gap: var(--space-2);
    }
  }
  /* One column: value over name over bar. */
  @container tile (max-width: 8rem) {
    .head {
      flex-direction: column;
      gap: 0;
      font-size: var(--font-size-s);
    }
    li {
      grid-template-columns: minmax(0, 1fr);
    }
    .value {
      grid-row: 1;
      text-align: left;
      font-weight: 600;
    }
    .name {
      grid-row: 2;
      font-size: var(--font-size-s);
    }
    .bar {
      grid-row: 3;
    }
  }
  @container tile (max-height: 6.5rem) {
    .full {
      display: none;
    }
    .summary {
      display: flex;
      flex-wrap: wrap;
      align-items: center;
      align-content: center;
      gap: var(--space-1) var(--space-3);
      height: 100%;
      min-width: 0;
    }
    .big {
      font-size: var(--font-size-xl);
      font-variant-numeric: tabular-nums;
      line-height: 1.1;
    }
  }
  .summary .meta {
    display: block;
    max-width: 100%;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  /* One cell: the summary shrinks to value and label. */
  @container tile (max-height: 6.5rem) and (max-width: 8rem) {
    .power {
      padding: var(--space-2);
    }
    .summary {
      flex-direction: column;
      flex-wrap: nowrap;
      align-items: flex-start;
      justify-content: center;
      gap: 0;
    }
    .big {
      max-width: 100%;
      font-size: var(--font-size-m);
      line-height: 1.15;
      overflow: hidden;
      display: -webkit-box;
      -webkit-box-orient: vertical;
      -webkit-line-clamp: 2;
      line-clamp: 2;
    }
  }
</style>
