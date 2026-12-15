<script lang="ts">
  import { mdiTrendingDown, mdiTrendingNeutral, mdiTrendingUp } from '@mdi/js';
  import { onMount } from 'svelte';
  import Icon from '$lib/components/Icon.svelte';
  import { formatNumber } from '$lib/i18n';
  import { createCapabilityWatcher } from '$lib/live';
  import { states } from '$lib/ws';
  import type { WidgetProps } from '../contract';
  import { deviceSource } from '../device-source';
  import { entryColor, entryIcon, entryName, shows } from '../display';
  import { fitRows } from '../fit-rows';
  import { cachedHistory } from '../history-cache';
  import { inView } from '../in-view';
  import { stripRoom } from '../room-name';
  import { linePath, toSeries, type Series } from './series';
  import { temperatureGroups, trendOf, type Trend } from '../home-data';

  /**
   * `temperature_list` (Temperaturen): all temperature sensors in the order
   * floor, room, sensor name, each with its value, the humidity of the same
   * device and a trend arrow (last hour). config: `area_ids` (only these
   * rooms), `include_ids` (only these sensors), `exclude_ids`.
   * Display: `show_area` (the room names the rows: "Küche" for a room with
   * one sensor, "Küche · Klimasensor" for a room with several; the sensor
   * name is the tooltip; no heading rows), `show_humidity`, `show_trend`,
   * `show_sparkline` (the last 24 hours as a small line in a column of its
   * own between name and value when the tile is at least 23rem wide, else only the
   * arrow; loaded lazily once the widget is on screen and cached for ten minutes),
   * `labels`, `icons` and `colors` per sensor (see ../display). A sensor named
   * in `include_ids` may also be a humidity or pressure sensor.
   */
  let { config, host }: WidgetProps = $props();

  const groups = $derived(temperatureGroups($deviceSource.devices, (id) => $states.get(id), config));
  const showArea = $derived(shows(config, 'show_area'));
  const showHumidity = $derived(shows(config, 'show_humidity'));
  const showTrend = $derived(shows(config, 'show_trend'));
  const showSpark = $derived(config.show_sparkline === true);
  const ids = $derived(showTrend ? groups.flatMap((g) => g.rows.map((r) => r.capabilityId)) : []);
  const idKey = $derived(ids.join('|'));
  const allIds = $derived(groups.flatMap((g) => g.rows.map((r) => r.capabilityId)));
  const allKey = $derived(allIds.join('|'));

  const watcher = createCapabilityWatcher();
  $effect(() => watcher.set($deviceSource.devices.flatMap((d) => d.capabilities.filter((c) => c.display_type === 'temperature' || c.display_type === 'humidity').map((c) => c.id))));

  // The history of the last hour per sensor, once per set of sensors and then every 10 minutes: only for the arrow.
  let history = $state<Record<string, Awaited<ReturnType<typeof cachedHistory>>>>({});
  $effect(() => {
    const list = idKey ? idKey.split('|').slice(0, 60) : [];
    let live = true;
    const load = () =>
      list.forEach((id) =>
        cachedHistory(id, '1h').then(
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
  // The last 24 hours per sensor for the faint line behind a row: only once the widget is on screen.
  let onScreen = $state(false);
  let sparks = $state<Record<string, Series | null>>({});
  $effect(() => {
    if (!showSpark || !onScreen || !allKey) return;
    const list = allKey.split('|').slice(0, 60);
    let live = true;
    const load = () =>
      list.forEach((id) =>
        cachedHistory(id, '24h').then(
          (p) => live && (sparks = { ...sparks, [id]: toSeries(p) }),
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
  /** The line column exists only once there is a history to draw: no empty reserved column, the names keep the room. */
  const hasLine = $derived(showSpark && Object.values(sparks).some((v) => v !== null && v !== undefined));
  onMount(() => () => watcher.stop());

  const icons: Record<Trend, string> = { up: mdiTrendingUp, down: mdiTrendingDown, flat: mdiTrendingNeutral };
  const trend = (id: string, value: number | null): Trend | null => (history[id] ? trendOf(history[id], value) : null);
  const one = (n: number) => formatNumber(n, { maximumFractionDigits: 1 });

  // Compact summary: the mean of all temperatures.
  const values = $derived(groups.flatMap((g) => g.rows).filter((r) => r.value !== null && r.kind === 'temperature'));
  const mean = $derived(values.length === 0 ? null : values.reduce((n, r) => n + (r.value ?? 0), 0) / values.length);

  /** One row per sensor, in the order of the groups (floor, room, sensor). */
  const list = $derived(
    groups.flatMap((g) =>
      g.rows.map((r) => {
        const custom = entryName(config, r.capabilityId, r.name);
        const named = custom !== r.name; // a label chosen for the sensor wins
        const label = named || !showArea || !g.area ? custom : g.rows.length === 1 ? g.area : `${g.area} · ${stripRoom(r.name, g.area)}`;
        const who = named || !showArea || !g.area ? custom : `${r.name} (${g.area})`;
        return { r, label, title: showHumidity && r.humidity !== null ? `${who} · ${one(r.humidity)} %` : who };
      })
    )
  );
</script>

<div class="temps" class:has-spark={hasLine} use:fitRows={(n) => host.t('widgets.more_rows', { n })} use:inView={(v) => (onScreen = v)}>
  <div class="summary">
    {#if mean !== null}
      <strong class="big">{one(mean)} {values[0]?.unit}</strong>
      <span class="meta">{host.t('widgets.temperatures.title')}</span>
    {:else}
      <span class="meta">{host.t($deviceSource.loaded ? 'widgets.temperatures.empty' : 'common.loading')}</span>
    {/if}
  </div>
  <div class="full">
  <h3>{host.t('widgets.temperatures.title')}{#if mean !== null} <span class="count">Ø {one(mean)} {values[0]?.unit}</span>{/if}</h3>
  {#if !$deviceSource.loaded}
    <p class="meta" role="status">{host.t('common.loading')}</p>
  {:else if groups.length === 0}
    <p class="meta">{host.t('widgets.temperatures.empty')}</p>
  {:else}
    <ul>
      {#each list as { r, label, title } (r.capabilityId)}
        {@const tr = trend(r.capabilityId, r.value)}
        {@const own = entryIcon(config, r.capabilityId)}
        {@const color = entryColor(config, r.capabilityId)}
        {@const spark = showSpark ? sparks[r.capabilityId] : null}
        <li style:--row-color={color} {title}>
          <span class="name">{#if color}<span class="dot" aria-hidden="true"></span>{/if}{#if own}<Icon path={own} size="1.1em" />{/if}{label}</span>
          {#if hasLine}<span class="sparkcell">{#if spark}<svg class="spark" viewBox="0 0 100 24" preserveAspectRatio="none" aria-hidden="true" data-testid="sparkline"><path d={linePath(spark, 100, 24, 2)} fill="none" stroke="currentColor" stroke-width="1.5" vector-effect="non-scaling-stroke" /></svg>{/if}</span>{/if}
          {#if showHumidity && r.humidity !== null}<span class="meta hum">{one(r.humidity)} %</span>{:else}<span></span>{/if}
          <span class="value">{r.value === null ? '–' : `${one(r.value)} ${r.unit}`}</span>
          <span class="trend">{#if showTrend && tr}<Icon path={icons[tr]} size="1.1em" label={host.t(`widgets.temperatures.trend.${tr}`)} />{/if}</span>
        </li>
      {/each}
    </ul>
  {/if}
  </div>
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
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .count {
    margin-inline-start: var(--space-1);
    font-weight: 400;
    color: var(--color-text-muted);
    font-size: var(--font-size-s);
    font-variant-numeric: tabular-nums;
  }
  .summary {
    display: none;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--space-1);
  }
  li {
    position: relative;
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto auto 1.5rem;
    align-items: center;
    gap: var(--space-3);
  }
  .name {
    position: relative;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  /* the colour chosen for a sensor: a dot before the name, and the line behind the row */
  .dot {
    display: inline-block;
    width: 0.6rem;
    height: 0.6rem;
    margin-right: var(--space-2);
    border-radius: 50%;
    background: var(--row-color);
  }
  /* The sparkline has a column of its own between name and value. The name has priority: its column is as wide as the longest name (all rows share the columns), the line gets what is left and is hidden when that is less than 3rem. */
  .sparkcell {
    display: none;
    min-width: 0;
    container: spark / inline-size;
  }
  .spark {
    display: block;
    width: 100%;
    height: 1.5rem;
    color: var(--row-color, var(--color-text-muted));
    opacity: 0.75;
  }
  @container spark (max-width: 3rem) {
    .spark {
      display: none;
    }
  }
  @container tile (min-width: 23rem) {
    .has-spark ul {
      grid-template-columns: minmax(0, max-content) minmax(0, 1fr) auto auto 1.5rem;
      column-gap: var(--space-3);
    }
    .has-spark li {
      grid-template-columns: subgrid;
      grid-column: 1 / -1;
      gap: var(--space-3);
    }
    .sparkcell {
      display: block;
    }
  }
  .value,
  .hum,
  .trend {
    position: relative;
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
  /* Narrow: no humidity column (it is in the row's tooltip), the name keeps the room. */
  @container tile (max-width: 17rem) {
    li {
      grid-template-columns: minmax(0, 1fr) auto 1.25rem;
      gap: var(--space-2);
    }
    .hum {
      display: none;
    }
  }
  /* One column: value on top, name below, no trend. */
  @container tile (max-width: 8rem) {
    li {
      grid-template-columns: minmax(0, 1fr);
      gap: 0;
    }
    .value {
      grid-row: 1;
      text-align: left;
    }
    .name {
      grid-row: 2;
      font-size: var(--font-size-s);
    }
    .trend {
      display: none;
    }
    ul {
      gap: var(--space-2);
    }
    h3 {
      font-size: var(--font-size-s);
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
    .temps {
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
