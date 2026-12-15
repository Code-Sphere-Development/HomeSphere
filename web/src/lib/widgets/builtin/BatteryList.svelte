<script lang="ts">
  import { mdiBatteryCharging } from '@mdi/js';
  import { onMount } from 'svelte';
  import { portal } from '$lib/actions/portal';
  import { batteryIcon } from '$lib/battery';
  import Dialog from '$lib/components/Dialog.svelte';
  import Icon from '$lib/components/Icon.svelte';
  import { formatDate } from '$lib/i18n';
  import { createCapabilityWatcher } from '$lib/live';
  import { states } from '$lib/ws';
  import type { WidgetProps } from '../contract';
  import { deviceSource } from '../device-source';
  import { entryIcon, entryName, pickBatteries, shows } from '../display';
  import { fitRows } from '../fit-rows';

  /**
   * `battery_list`: the battery levels of all devices the viewer may see,
   * lowest first, coloured by level (green, orange below `warn_below`, red
   * below `critical_below`; defaults 20 and 10 %), with "lädt" for a device
   * whose battery_state sensor says charging. `only_low`: only batteries
   * below the warning limit. `include_ids` (fixed order), `exclude_ids` and
   * `limit` (the N weakest) choose the entries. Display options: `show_icon`
   * (battery icon by level, a custom icon wins), `show_area` (room under the
   * name, default off), `show_bar`, `show_date`, `labels` and `icons` per
   * battery (see ../display). A wide tile spreads the list over several
   * columns; "+N weitere" opens the complete list. Values are live
   * (subscribed for what is listed).
   */
  let { config, host }: WidgetProps = $props();

  const picked = $derived(pickBatteries($deviceSource.devices, (id) => $states.get(id), config));
  const all = $derived(picked.all);
  const batteries = $derived(picked.shown);
  const showBar = $derived(shows(config, 'show_bar'));
  const showDate = $derived(shows(config, 'show_date'));
  const showIcon = $derived(shows(config, 'show_icon'));
  const showArea = $derived(config.show_area === true);
  const nameOf = (b: { capabilityId: string; name: string }) => entryName(config, b.capabilityId, b.name);
  let allOpen = $state(false);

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

{#snippet rows(list: typeof batteries)}
  <ul class="batteries" class:no-bar={!showBar}>
    {#each list as b (b.capabilityId)}
      {@const own = entryIcon(config, b.capabilityId)}
      {@const area = showArea ? b.area : null}
      {@const dated = showDate && b.reportedAt}
      {@const auto = showIcon && !own}
      <li data-level={b.level}>
        <span class="nm">{#if own}<span class="ico"><Icon path={own} size="1.1em" /></span>{:else if showIcon}<span class="ico auto"><Icon path={batteryIcon(b)} size="1.35em" /></span>{/if}<span class="txt"><span class="n" title={nameOf(b)}>{nameOf(b)}</span>{#if area || dated || b.replace}<span class="meta sub">{#if area}<span class="area">{area}</span>{/if}{#if b.replace}<span class="replace">{host.t('health.replace_battery')}</span>{/if}{#if dated}<span class="date">{formatDate(new Date(b.reportedAt!))}</span>{/if}</span>{/if}</span></span>
        {#if showBar}<span class="bar" aria-hidden="true"><span style:width="{b.percent ?? 0}%"></span></span>{/if}
        <span class="pct">
          {#if b.charging === 'charging'}{#if auto}<span class="sr-only">{host.t('widgets.battery.charging')}</span>{:else}<Icon path={mdiBatteryCharging} size="1em" label={host.t('widgets.battery.charging')} />{/if}{/if}
          {b.percent === null ? '–' : `${Math.round(b.percent)} %`}
        </span>
      </li>
    {/each}
  </ul>
{/snippet}

<div class="health" use:fitRows={{ text: (n) => host.t('widgets.more_rows', { n }), onmore: () => (allOpen = true) }}>
  <div class="summary" data-level={lowest?.level ?? 'ok'}>
    {#if message}
      <p class="meta" role={$deviceSource.loaded ? undefined : 'status'}>{message}</p>
    {:else if lowest}
      <strong class="big">{Math.round(lowest.percent ?? 0)} %</strong>
      <span class="what">
        <span class="sname">{nameOf(lowest)}</span>
        <span class="meta">{lowCount > 0 ? host.t('widgets.battery.low_count', { n: lowCount }) : host.t('widgets.battery.all_ok')}</span>
      </span>
    {/if}
  </div>
  <div class="full">
    <h3>{host.t('health.batteries')}</h3>
    {#if message}
      <p class="meta" role={$deviceSource.loaded ? undefined : 'status'}>{message}</p>
    {:else}
      {@render rows(batteries)}
    {/if}
  </div>
</div>

{#if allOpen}
  <div use:portal>
    <Dialog title={host.t('health.batteries')} wide closable backdropCancel oncancel={() => (allOpen = false)}>
      <div class="all">{@render rows(batteries)}</div>
    </Dialog>
  </div>
{/if}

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
    /* A wide tile gets several columns (reading order: weakest first, left to right). */
    grid-template-columns: repeat(auto-fill, minmax(min(100%, 19rem), 1fr));
    gap: var(--space-2) var(--space-5, 1.5rem);
  }
  /* Name (with icon), bar, value. */
  .batteries li {
    display: grid;
    grid-template-areas: 'nm bar pct';
    /* Fixed value column ("100 %" plus charging icon) so the bars line up. */
    grid-template-columns: minmax(0, 1fr) 3.5rem calc(5ch + 1.6em);
    align-items: center;
    gap: var(--space-3);
  }
  .nm {
    grid-area: nm;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: var(--space-2);
  }
  .txt {
    display: grid;
    min-width: 0;
  }
  .sub {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  /* The name gets the room: up to two lines (word boundaries; a single long word is hyphenated, only then cut) so two similar
     names ("Bewegungsmelder Flur" / "… Keller") stay apart; the full name is in the title. */
  .n {
    min-width: 0;
    overflow: hidden;
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    hyphens: auto;
    hyphenate-limit-chars: 11 4 4;
    overflow-wrap: anywhere;
    line-height: 1.25;
  }
  .sub {
    font-size: var(--font-size-s);
  }
  .ico {
    flex: none;
    display: inline-flex;
  }
  /* Only the automatic level icon is coloured; a custom icon keeps the text colour. */
  .ico.auto {
    color: var(--color-ok);
  }
  li[data-level='warning'] .ico.auto {
    color: var(--color-warn);
  }
  li[data-level='problem'] .ico.auto {
    color: var(--color-problem);
  }
  li[data-level='unknown'] .ico.auto {
    color: var(--color-text-muted);
  }
  .sr-only {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
  .replace {
    color: var(--color-warn);
    font-weight: 600;
  }
  .sub > :not(:first-child)::before {
    content: ' · ';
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
  /* The date only where the tile is wide enough; the cell truncates it. */
  .date {
    display: none;
  }
  @container tile (min-width: 28rem) {
    .date {
      display: inline;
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
    .area,
    .date {
      display: none;
    }
    .replace::before {
      content: none;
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
  /* Without the bar (option "Balken"): name and value. */
  .no-bar li {
    grid-template-areas: 'nm pct';
    grid-template-columns: minmax(0, 1fr) auto;
  }
  @container tile (max-width: 8rem) {
    .no-bar li {
      grid-template-areas:
        'pct'
        'nm';
      grid-template-columns: minmax(0, 1fr);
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
  /* The dialog is its own container: the same width rules as a tile. */
  .all {
    container: tile / inline-size;
  }
  .all .batteries {
    grid-template-columns: minmax(0, 1fr);
  }
</style>
