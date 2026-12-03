<script lang="ts">
  import { mdiTrendingDown, mdiTrendingNeutral, mdiTrendingUp } from '@mdi/js';
  import { onMount } from 'svelte';
  import Icon from '$lib/components/Icon.svelte';
  import { formatNumber } from '$lib/i18n';
  import { createCapabilityWatcher } from '$lib/live';
  import { states } from '$lib/ws';
  import type { WidgetProps } from '../contract';
  import { deviceSource } from '../device-source';
  import { fetchHistory } from '../host';
  import { temperatureGroups, trendOf, type Trend } from '../home-data';

  /**
   * `temperature_list` (Temperaturen): all temperature sensors grouped by
   * room (rooms by name, sensors by name), each with its value, the humidity
   * of the same device and a trend arrow (last hour). config: `area_ids`
   * (only these rooms), `include_ids` (only these sensors), `exclude_ids`.
   */
  let { config, host }: WidgetProps = $props();

  const groups = $derived(temperatureGroups($deviceSource.devices, (id) => $states.get(id), config));
  const ids = $derived(groups.flatMap((g) => g.rows.map((r) => r.capabilityId)));
  const idKey = $derived(ids.join('|'));

  const watcher = createCapabilityWatcher();
  $effect(() => watcher.set($deviceSource.devices.flatMap((d) => d.capabilities.filter((c) => c.display_type === 'temperature' || c.display_type === 'humidity').map((c) => c.id))));

  // The history of the last hour per sensor, once per set of sensors and then every 10 minutes: only for the arrow.
  let history = $state<Record<string, Awaited<ReturnType<typeof fetchHistory>>>>({});
  $effect(() => {
    const list = idKey ? idKey.split('|').slice(0, 60) : [];
    let live = true;
    const load = () =>
      list.forEach((id) =>
        fetchHistory(id, '1h').then(
          (p) => live && (history = { ...history, [id]: p }),
          () => {}
        )
      );
    load();
    const h = setInterval(load, 600_000);
    return () => {
      live = false;
      clearInterval(h);
    };
  });
  onMount(() => () => watcher.stop());

  const icons: Record<Trend, string> = { up: mdiTrendingUp, down: mdiTrendingDown, flat: mdiTrendingNeutral };
  const trend = (id: string, value: number | null): Trend | null => (history[id] ? trendOf(history[id], value) : null);
  const one = (n: number) => formatNumber(n, { maximumFractionDigits: 1 });
</script>

<div class="temps">
  <h3>{host.t('widgets.temperatures.title')}</h3>
  {#if !$deviceSource.loaded}
    <p class="meta" role="status">{host.t('common.loading')}</p>
  {:else if groups.length === 0}
    <p class="meta">{host.t('widgets.temperatures.empty')}</p>
  {:else}
    {#each groups as g (g.areaId)}
      <section>
        <h4>{g.area || host.t('devices.no_area')}</h4>
        <ul>
          {#each g.rows as r (r.capabilityId)}
            {@const tr = trend(r.capabilityId, r.value)}
            <li>
              <span class="name">{r.name}</span>
              {#if r.humidity !== null}<span class="meta hum">{one(r.humidity)} %</span>{:else}<span></span>{/if}
              <span class="value">{r.value === null ? '–' : `${one(r.value)} ${r.unit}`}</span>
              <span class="trend">{#if tr}<Icon path={icons[tr]} size="1.1em" label={host.t(`widgets.temperatures.trend.${tr}`)} />{/if}</span>
            </li>
          {/each}
        </ul>
      </section>
    {/each}
  {/if}
</div>

<style>
  .temps {
    height: 100%;
    box-sizing: border-box;
    padding: var(--space-3);
    overflow: auto;
    min-width: 0;
  }
  h3 {
    font-size: var(--font-size-m);
    margin: 0 0 var(--space-2);
  }
  h4 {
    margin: var(--space-2) 0 var(--space-1);
    font-size: var(--font-size-s);
    text-transform: uppercase;
    letter-spacing: 0.03em;
    color: var(--color-text-muted);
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
    grid-template-columns: minmax(5rem, 1fr) auto minmax(4rem, auto) 1.5rem;
    align-items: center;
    gap: var(--space-3);
  }
  .name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .value {
    text-align: right;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .hum {
    font-variant-numeric: tabular-nums;
  }
  .trend {
    color: var(--color-text-muted);
  }
</style>
