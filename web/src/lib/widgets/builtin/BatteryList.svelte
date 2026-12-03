<script lang="ts">
  import { mdiBatteryCharging } from '@mdi/js';
  import { onMount } from 'svelte';
  import { batteryRows, BATTERY_PROBLEM, BATTERY_WARNING } from '$lib/battery';
  import Icon from '$lib/components/Icon.svelte';
  import { formatDate } from '$lib/i18n';
  import { createCapabilityWatcher } from '$lib/live';
  import { states } from '$lib/ws';
  import type { WidgetProps } from '../contract';
  import { deviceSource } from '../device-source';

  /**
   * `battery_list`: the battery levels of all devices the viewer may see,
   * lowest first, coloured by level (green, orange below `warn_below`, red
   * below `critical_below`; defaults 20 and 10 %), with "lädt" for a device
   * whose battery_state sensor says charging. `only_low`: only batteries
   * below the warning limit. Values are live (subscribed for what is listed).
   */
  let { config, host }: WidgetProps = $props();

  const limit = (v: unknown, def: number) => (typeof v === 'number' && Number.isFinite(v) ? Math.min(100, Math.max(1, Math.round(v))) : def);
  const warn = $derived(limit(config.warn_below, BATTERY_WARNING));
  const problem = $derived(Math.min(limit(config.critical_below, BATTERY_PROBLEM), warn));
  const all = $derived(batteryRows($deviceSource.devices, (id) => $states.get(id), { warning: warn, problem }));
  const batteries = $derived(config.only_low === true ? all.filter((b) => b.level === 'warning' || b.level === 'problem') : all);

  const watcher = createCapabilityWatcher();
  $effect(() => watcher.set($deviceSource.devices.flatMap((d) => d.capabilities.filter((c) => c.display_type === 'battery' || c.key === 'battery_state').map((c) => c.id))));
  onMount(() => () => watcher.stop());
</script>

<div class="health">
  <h3>{host.t('health.batteries')}</h3>
  {#if !$deviceSource.loaded}
    <p class="meta" role="status">{host.t('common.loading')}</p>
  {:else if batteries.length === 0}
    <p class="meta">{host.t(config.only_low === true && all.length > 0 ? 'widgets.battery.all_ok' : 'health.no_batteries')}</p>
  {:else}
    <ul class="batteries">
      {#each batteries as b (b.capabilityId)}
        <li data-level={b.level}>
          <span>{b.name}</span>
          <span class="bar" aria-hidden="true"><span style:width="{b.percent ?? 0}%"></span></span>
          <span class="pct">
            {#if b.charging === 'charging'}<Icon path={mdiBatteryCharging} size="1em" label={host.t('widgets.battery.charging')} />{/if}
            {b.percent === null ? '–' : `${Math.round(b.percent)} %`}{#if b.replace}<span class="replace"> · {host.t('health.replace_battery')}</span>{/if}
          </span>
          {#if b.reportedAt}<span class="meta">{formatDate(new Date(b.reportedAt))}</span>{/if}
        </li>
      {/each}
    </ul>
  {/if}
</div>

<style>
  .health {
    margin: 0;
    height: 100%;
    box-sizing: border-box;
    padding: var(--space-3);
    overflow: auto;
  }
  h3 {
    font-size: var(--font-size-m);
    margin: 0 0 var(--space-2);
  }
  .batteries {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--space-1);
  }
  .batteries li {
    display: grid;
    grid-template-columns: minmax(8rem, 1fr) minmax(4rem, 10rem) minmax(3.5rem, auto) auto;
    align-items: center;
    gap: var(--space-3);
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
  li[data-level='warning'] .bar span {
    background: var(--color-warn);
  }
  li[data-level='problem'] .bar span {
    background: var(--color-problem);
  }
  li[data-level='warning'] .pct,
  li[data-level='problem'] .pct {
    font-weight: 600;
    color: var(--color-problem);
  }
  .pct {
    text-align: right;
    font-variant-numeric: tabular-nums;
  }
</style>
