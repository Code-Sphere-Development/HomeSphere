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

  // Compact summary (one row or one column): the lowest battery and how many are low.
  const lowest = $derived(batteries.find((b) => b.percent !== null));
  const lowCount = $derived(all.filter((b) => b.level === 'warning' || b.level === 'problem').length);
  const message = $derived(
    !$deviceSource.loaded ? host.t('common.loading') : batteries.length === 0 ? host.t(config.only_low === true && all.length > 0 ? 'widgets.battery.all_ok' : 'health.no_batteries') : null
  );

  const watcher = createCapabilityWatcher();
  $effect(() => watcher.set($deviceSource.devices.flatMap((d) => d.capabilities.filter((c) => c.display_type === 'battery' || c.key === 'battery_state').map((c) => c.id))));
  onMount(() => () => watcher.stop());
</script>

<div class="health">
  <div class="summary" data-level={lowest?.level ?? 'ok'}>
    {#if message}
      <p class="meta" role={$deviceSource.loaded ? undefined : 'status'}>{message}</p>
    {:else if lowest}
      <strong class="big">{Math.round(lowest.percent ?? 0)} %</strong>
      <span class="what">
        <span class="sname">{lowest.name}</span>
        <span class="meta">{lowCount > 0 ? host.t('widgets.battery.low_count', { n: lowCount }) : host.t('widgets.battery.all_ok')}</span>
      </span>
    {/if}
  </div>
  <div class="full">
    <h3>{host.t('health.batteries')}</h3>
    {#if message}
      <p class="meta" role={$deviceSource.loaded ? undefined : 'status'}>{message}</p>
    {:else}
      <ul class="batteries">
        {#each batteries as b (b.capabilityId)}
          <li data-level={b.level}>
            <span class="nm">{b.name}</span>
            <span class="bar" aria-hidden="true"><span style:width="{b.percent ?? 0}%"></span></span>
            <span class="pct">
              {#if b.charging === 'charging'}<Icon path={mdiBatteryCharging} size="1em" label={host.t('widgets.battery.charging')} />{/if}
              {b.percent === null ? '–' : `${Math.round(b.percent)} %`}{#if b.replace}<span class="replace"> · {host.t('health.replace_battery')}</span>{/if}
            </span>
            {#if b.reportedAt}<span class="meta date">{formatDate(new Date(b.reportedAt))}</span>{/if}
          </li>
        {/each}
      </ul>
    {/if}
  </div>
</div>

<style>
  .health {
    margin: 0;
    height: 100%;
    box-sizing: border-box;
    padding: var(--space-3);
    overflow: auto;
    min-width: 0;
  }
  h3 {
    font-size: var(--font-size-m);
    margin: 0 0 var(--space-2);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .summary {
    display: none;
  }
  .batteries {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--space-2);
  }
  /* Wide (about three columns and more): name, bar, value. */
  .batteries li {
    display: grid;
    grid-template-areas: 'nm bar pct';
    grid-template-columns: minmax(0, 1fr) minmax(3rem, 10rem) auto;
    align-items: center;
    gap: var(--space-3);
  }
  .nm {
    grid-area: nm;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .bar {
    grid-area: bar;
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
    grid-area: pct;
    text-align: right;
    white-space: nowrap;
    font-variant-numeric: tabular-nums;
  }
  .date {
    display: none;
    white-space: nowrap;
  }
  @container tile (min-width: 28rem) {
    .batteries li {
      grid-template-areas: 'nm bar pct date';
      grid-template-columns: minmax(0, 1fr) minmax(3rem, 10rem) auto auto;
    }
    .date {
      display: inline;
    }
  }
  @container tile (max-width: 22rem) {
    .replace {
      display: none;
    }
  }
  /* Narrow (two columns): name and value on one line, the bar below. */
  @container tile (max-width: 19rem) {
    .batteries li {
      grid-template-areas:
        'nm pct'
        'bar bar';
      grid-template-columns: minmax(0, 1fr) auto;
      gap: var(--space-1) var(--space-2);
    }
  }
  /* One column: value on top, name below, bar at the bottom. */
  @container tile (max-width: 8rem) {
    .batteries li {
      grid-template-areas:
        'pct'
        'nm'
        'bar';
      grid-template-columns: minmax(0, 1fr);
      gap: 0.125rem;
    }
    .pct {
      text-align: left;
      font-weight: 600;
    }
    .nm {
      font-size: var(--font-size-s);
    }
    .batteries {
      gap: var(--space-3);
    }
    h3 {
      font-size: var(--font-size-s);
    }
  }
  /* One row high: no list, only the lowest battery. */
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
    .summary[data-level='warning'] .big {
      color: var(--color-warn);
    }
    .summary[data-level='problem'] .big {
      color: var(--color-problem);
    }
    .sname {
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
    }
    .what {
      display: grid;
      min-width: 0;
      flex: 1 1 4rem;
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
    .health {
      padding: var(--space-2);
    }
    .summary {
      flex-direction: column;
      flex-wrap: nowrap;
      align-items: flex-start;
      justify-content: center;
      gap: 0;
    }
    .sname {
      display: none;
    }
    .what {
      flex: none;
      width: 100%;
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
