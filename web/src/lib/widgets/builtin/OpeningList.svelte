<script lang="ts">
  import { mdiChevronDown, mdiDoorClosed, mdiDoorOpen, mdiHelpCircleOutline, mdiWindowClosedVariant, mdiWindowOpenVariant } from '@mdi/js';
  import { onMount } from 'svelte';
  import { now } from '$lib/calendar/store.svelte';
  import Icon from '$lib/components/Icon.svelte';
  import { createCapabilityWatcher } from '$lib/live';
  import { states } from '$lib/ws';
  import type { WidgetProps } from '../contract';
  import { deviceSource } from '../device-source';
  import { entryIcon, entryName, shows } from '../display';
  import { fitRows } from '../fit-rows';
  import { openCount, openingRows, sinceText, type OpeningMember, type OpeningRow } from '../home-data';

  /**
   * `opening_list` (Fenster & Türen): the door and window sensors, open ones
   * first (longest open first, "offen seit 14:32"), then the closed ones by
   * room and name; the header counts the open ones. config: `area_ids` (only
   * these rooms), `include_ids` (only these, in this order),
   * `exclude_ids`, `show_closed` false: only what is open. Display: `layout`
   * "grid" with `columns` (default 3) shows only icon and name per entry, the
   * state by colour (and as tooltip); in the list `show_area`, `show_status`,
   * `show_icon` hide those parts; `labels`/`icons` per entry (see ../display).
   * In the list the state is short on the right ("seit 14:38" for an open
   * one, whose colour and icon say "open"; "geschlossen", "zu" when narrow;
   * the full text is the accessible name and tooltip) and a long name wraps to
   * two lines; only whole rows show, with "+N weitere" below.
   */
  let { config, host }: WidgetProps = $props();

  const all = $derived(openingRows($deviceSource.devices, (id) => $states.get(id), config));
  const open = $derived(openCount(all));
  const rows = $derived(config.show_closed === false ? all.filter((r) => r.state !== 'closed') : all);
  const at = $derived(new Date($now));
  const grid = $derived(config.layout === 'grid');
  const columns = $derived(typeof config.columns === 'number' && Number.isFinite(config.columns) ? Math.min(8, Math.max(2, Math.round(config.columns))) : 3);
  const showArea = $derived(shows(config, 'show_area'));
  const showStatus = $derived(shows(config, 'show_status'));
  const showIcon = $derived(shows(config, 'show_icon'));
  const iconOf = (r: OpeningRow) => entryIcon(config, r.capabilityId, icon(r));

  const watcher = createCapabilityWatcher();
  $effect(() => watcher.set($deviceSource.devices.flatMap((d) => d.capabilities.filter((c) => c.display_type === 'door' || c.display_type === 'window').map((c) => c.id))));
  onMount(() => () => watcher.stop());

  const icon = (r: OpeningRow) =>
    r.state === 'unknown' ? mdiHelpCircleOutline : r.kind === 'door' ? (r.state === 'open' ? mdiDoorOpen : mdiDoorClosed) : r.state === 'open' ? mdiWindowOpenVariant : mdiWindowClosedVariant;
  const uid = $props.id();
  let expanded = $state<Record<string, boolean>>({});
  const toggle = (id: string) => (expanded[id] = !expanded[id]);
  const openIn = (r: OpeningRow) => r.members?.filter((m) => m.state === 'open').length ?? 0;
  /** "3 Fenster" / "1 Tür": how many contacts the viewer sees in a group. */
  const countText = (r: OpeningRow) => {
    const n = r.members?.length ?? 0;
    return host.t(`widgets.openings.members_${r.kind}${n === 1 ? '_one' : ''}`, { n });
  };
  const sub = (r: OpeningRow) => (showArea && r.area ? `${r.area} · ${countText(r)}` : countText(r));
  const memberIcon = (m: OpeningMember, kind: 'door' | 'window') =>
    m.state === 'unknown' ? mdiHelpCircleOutline : kind === 'door' ? (m.state === 'open' ? mdiDoorOpen : mdiDoorClosed) : m.state === 'open' ? mdiWindowOpenVariant : mdiWindowClosedVariant;
  const memberStatus = (m: OpeningMember) =>
    m.state === 'unknown' ? host.t('state.unknown') : m.state === 'open' ? sinceText(m.since, at, host.t) || host.t('widgets.openings.open') : host.t('widgets.openings.closed');
  /** The group's state, "1 von 3 offen" or "geschlossen"; `since` is the earliest open member's time. */
  const groupStatus = (r: OpeningRow) => {
    if (r.state === 'unknown') return host.t('state.unknown');
    if (r.state === 'closed') return host.t('widgets.openings.closed');
    return host.t('widgets.openings.open_of', { open: openIn(r), total: r.members?.length ?? 0 });
  };
  const status = (r: OpeningRow) => {
    if (r.members) {
      const since = r.state === 'open' ? sinceText(r.since, at, host.t) : '';
      return since ? `${groupStatus(r)}, ${since}` : groupStatus(r);
    }
    if (r.state === 'unknown') return host.t('state.unknown');
    const since = sinceText(r.since, at, host.t);
    return r.state === 'open' ? (since ? host.t('widgets.openings.open_since', { since }) : host.t('widgets.openings.open')) : host.t('widgets.openings.closed');
  };
  /** What shows on the right of an open row: the time only ("seit 14:38"), the colour and icon say "open". */
  const shortOpen = (r: OpeningRow) => sinceText(r.since, at, host.t) || host.t('widgets.openings.open');
</script>

<div class="openings" use:fitRows={{ text: (n) => host.t('widgets.more_rows', { n }), rows: 'ul.rows > li' }}>
  <div class="summary" data-warn={open > 0}>
    {#if all.length > 0}
      <strong class="big">{open > 0 ? host.t('widgets.openings.open_count', { n: open }) : host.t('widgets.openings.all_closed')}</strong>
      <span class="meta">{host.t('widgets.openings.title')}</span>
    {:else}
      <span class="meta">{host.t($deviceSource.loaded ? 'widgets.openings.empty' : 'common.loading')}</span>
    {/if}
  </div>
  <div class="full">
  <h3>
    {host.t('widgets.openings.title')}
    {#if all.length > 0}<span class="count" class:warn={open > 0}>{open > 0 ? host.t('widgets.openings.open_count', { n: open }) : host.t('widgets.openings.all_closed')}</span>{/if}
  </h3>
  {#if !$deviceSource.loaded}
    <p class="meta" role="status">{host.t('common.loading')}</p>
  {:else if rows.length === 0}
    <p class="meta">{host.t(all.length > 0 ? 'widgets.openings.all_closed' : 'widgets.openings.empty')}</p>
  {:else}
    <ul class="rows" class:grid style:--cols={columns}>
      {#each rows as r (r.capabilityId)}
        {#if r.members}
          {@const isOpen = !!expanded[r.capabilityId]}
          <li class="group" class:cell={grid} data-state={r.state} data-group="true" title={status(r)}>
            <button type="button" class="row" class:no-icon={!showIcon && !grid} aria-expanded={isOpen} aria-controls="{uid}-{r.capabilityId}" onclick={() => toggle(r.capabilityId)}>
              {#if showIcon || grid}<Icon path={iconOf(r)} size={grid ? '1.5em' : undefined} />{/if}
              <span class="who">
                <span class="name">{entryName(config, r.capabilityId, r.name)}</span>
                {#if !grid}<span class="meta">{sub(r)}</span>{/if}
                {#if grid}<span class="sr">{status(r)}</span>{/if}
              </span>
              {#if showStatus || grid}
                <span class="status" class:chevron-only={grid}>
                  {#if !grid}
                    <span class="stack">
                      {#if r.state === 'closed'}
                        <span class="long">{groupStatus(r)}</span><span class="short" aria-hidden="true">{host.t('widgets.openings.closed_short')}</span>
                      {:else}
                        <span>{groupStatus(r)}</span>
                        {#if r.state === 'open' && sinceText(r.since, at, host.t)}<span class="since">{sinceText(r.since, at, host.t)}</span>{/if}
                      {/if}
                    </span>
                  {/if}
                  <span class="chev" class:turned={isOpen}><Icon path={mdiChevronDown} size="1.2em" /></span>
                </span>
              {/if}
            </button>
            {#if isOpen}
              <ul class="members" id="{uid}-{r.capabilityId}">
                {#each r.members as m (m.capabilityId)}
                  <li data-state={m.state}>
                    <Icon path={memberIcon(m, r.kind)} size="1.1em" />
                    <span class="name">{m.name}</span>
                    <span class="status">{memberStatus(m)}</span>
                  </li>
                {/each}
              </ul>
            {/if}
          </li>
        {:else if grid}
          <li class="cell" data-state={r.state} title={status(r)}>
            <Icon path={iconOf(r)} size="1.5em" label={status(r)} />
            <span class="name">{entryName(config, r.capabilityId, r.name)}</span>
          </li>
        {:else}
          <li data-state={r.state} class:no-icon={!showIcon} class:no-status={!showStatus}>
            {#if showIcon}<Icon path={iconOf(r)} />{/if}
            <span class="who">
              <span class="name">{entryName(config, r.capabilityId, r.name)}</span>
              {#if showArea && r.area}<span class="meta">{r.area}</span>{/if}
            </span>
            {#if showStatus}
              {#if r.state === 'open'}
                <span class="status" title={status(r)}><span aria-hidden="true">{shortOpen(r)}</span><span class="sr">{status(r)}</span></span>
              {:else if r.state === 'closed'}
                <span class="status"><span class="long">{status(r)}</span><span class="short" aria-hidden="true">{host.t('widgets.openings.closed_short')}</span></span>
              {:else}
                <span class="status">{status(r)}</span>
              {/if}
            {/if}
          </li>
        {/if}
      {/each}
    </ul>
  {/if}
  </div>
</div>

<style>
  .openings {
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
  .summary {
    display: none;
  }
  .count {
    font-weight: 400;
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
  }
  .count.warn {
    font-weight: 600;
    color: var(--color-warn);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--space-2);
  }
  li:not(.group),
  .row {
    position: relative;
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto;
    align-items: center;
    gap: var(--space-3);
  }
  .who {
    display: grid;
    min-width: 0;
  }
  .who .meta {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .name {
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    overflow: hidden;
    overflow-wrap: anywhere;
  }
  .status {
    text-align: right;
    white-space: nowrap;
  }
  .short {
    display: none;
  }
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
  /* A group row is a button (opens the member list); same look as a plain row, 44 px high. */
  .row {
    width: 100%;
    min-height: 2.75rem;
    padding: 0;
    border: 0;
    background: none;
    color: inherit;
    font: inherit;
    text-align: left;
    cursor: pointer;
    border-radius: var(--radius-s, 0.375rem);
  }
  .row:focus-visible {
    outline: 2px solid var(--color-focus);
    outline-offset: 2px;
  }
  .row.no-icon {
    grid-template-columns: minmax(0, 1fr) auto;
  }
  .stack {
    display: grid;
    justify-items: end;
    line-height: 1.2;
  }
  .since {
    font-size: var(--font-size-s);
    font-weight: 400;
  }
  .status:has(.stack) {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
  }
  .chev {
    display: inline-flex;
    transition: transform 0.15s;
  }
  .chev.turned {
    transform: rotate(180deg);
  }
  .members {
    margin: var(--space-1) 0 var(--space-1) var(--space-6, 1.5rem);
    font-size: var(--font-size-s);
    gap: var(--space-1);
  }
  .members li {
    min-height: 1.75rem;
    gap: var(--space-2);
  }
  .members li[data-state='open'] {
    color: var(--color-warn);
  }
  .members li[data-state='closed'],
  .members li[data-state='unknown'] {
    color: var(--color-text-muted);
  }
  .members .name {
    display: block;
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  }
  li.group.cell {
    display: block;
  }
  li.cell .row {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    justify-items: center;
    text-align: center;
    gap: var(--space-1);
  }
  li.cell .row .who {
    justify-items: center;
  }
  li.cell .row .status {
    display: inline-flex;
    justify-content: center;
  }
  li.cell .members {
    text-align: left;
    margin-left: 0;
  }
  li.no-icon {
    grid-template-columns: minmax(0, 1fr) auto;
  }
  li.no-status {
    grid-template-columns: auto minmax(0, 1fr);
  }
  li.no-icon.no-status {
    grid-template-columns: minmax(0, 1fr);
  }
  /* Grid layout: icon over name, N columns, the state shows by colour. */
  ul.grid {
    grid-template-columns: repeat(var(--cols, 3), minmax(0, 1fr));
    gap: var(--space-3) var(--space-2);
  }
  li.cell {
    grid-template-columns: minmax(0, 1fr);
    justify-items: center;
    text-align: center;
    gap: var(--space-1);
  }
  ul.grid li.cell :global(svg) {
    display: block;
  }
  li.cell .name {
    display: block;
    white-space: nowrap;
    text-overflow: ellipsis;
    max-width: 100%;
    font-size: var(--font-size-s);
  }
  li.cell[data-state='closed'] {
    color: var(--color-ok, var(--color-text-muted));
  }
  li[data-state='open'] {
    color: var(--color-warn);
  }
  li[data-state='open'] .status {
    font-weight: 600;
  }
  li[data-state='closed'],
  li[data-state='unknown'] {
    color: var(--color-text-muted);
  }
  /* Narrow: the room is dropped, "closed" shrinks to "zu". */
  @container tile (max-width: 19rem) {
    li:not(.group),
    .row {
      gap: 0 var(--space-2);
    }
    .status {
      font-size: var(--font-size-s);
    }
    .who .meta {
      display: none;
    }
    .long {
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip-path: inset(50%);
    }
    .short {
      display: inline;
    }
  }
  /* Narrow: the status moves below the name. */
  @container tile (max-width: 14rem) {
    li:not(.group),
    .row {
      grid-template-columns: auto minmax(0, 1fr);
    }
    .status {
      grid-column: 2;
      text-align: left;
    }
  }
  /* One column: no icon, name over status. */
  @container tile (max-width: 8rem) {
    li:not(.group),
    .row {
      grid-template-columns: minmax(0, 1fr);
    }
    li :global(svg),
    .row > :global(svg) {
      display: none;
    }
    .status {
      grid-column: 1;
      text-align: left;
    }
    .name {
      font-size: var(--font-size-s);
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
      font-size: var(--font-size-l);
      line-height: 1.15;
    }
    .summary[data-warn='true'] .big {
      color: var(--color-warn);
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
    .openings {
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
