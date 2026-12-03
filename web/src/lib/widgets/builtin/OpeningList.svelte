<script lang="ts">
  import { mdiDoorClosed, mdiDoorOpen, mdiHelpCircleOutline, mdiWindowClosedVariant, mdiWindowOpenVariant } from '@mdi/js';
  import { onMount } from 'svelte';
  import { now } from '$lib/calendar/store.svelte';
  import Icon from '$lib/components/Icon.svelte';
  import { createCapabilityWatcher } from '$lib/live';
  import { states } from '$lib/ws';
  import type { WidgetProps } from '../contract';
  import { deviceSource } from '../device-source';
  import { openCount, openingRows, sinceText, type OpeningRow } from '../home-data';

  /**
   * `opening_list` (Fenster & Türen): the door and window sensors, open ones
   * first (longest open first, "offen seit 14:32"), then the closed ones by
   * room and name; the header counts the open ones. config: `area_ids` (only
   * these rooms), `show_closed` false: only what is open.
   */
  let { config, host }: WidgetProps = $props();

  const all = $derived(openingRows($deviceSource.devices, (id) => $states.get(id), config));
  const open = $derived(openCount(all));
  const rows = $derived(config.show_closed === false ? all.filter((r) => r.state !== 'closed') : all);
  const at = $derived(new Date($now));

  const watcher = createCapabilityWatcher();
  $effect(() => watcher.set($deviceSource.devices.flatMap((d) => d.capabilities.filter((c) => c.display_type === 'door' || c.display_type === 'window').map((c) => c.id))));
  onMount(() => () => watcher.stop());

  const icon = (r: OpeningRow) =>
    r.state === 'unknown' ? mdiHelpCircleOutline : r.kind === 'door' ? (r.state === 'open' ? mdiDoorOpen : mdiDoorClosed) : r.state === 'open' ? mdiWindowOpenVariant : mdiWindowClosedVariant;
  const status = (r: OpeningRow) => {
    if (r.state === 'unknown') return host.t('state.unknown');
    const since = sinceText(r.since, at, host.t);
    return r.state === 'open' ? (since ? host.t('widgets.openings.open_since', { since }) : host.t('widgets.openings.open')) : host.t('widgets.openings.closed');
  };
</script>

<div class="openings">
  <h3>
    {host.t('widgets.openings.title')}
    {#if all.length > 0}<span class="count" class:warn={open > 0}>{open > 0 ? host.t('widgets.openings.open_count', { n: open }) : host.t('widgets.openings.all_closed')}</span>{/if}
  </h3>
  {#if !$deviceSource.loaded}
    <p class="meta" role="status">{host.t('common.loading')}</p>
  {:else if rows.length === 0}
    <p class="meta">{host.t(all.length > 0 ? 'widgets.openings.all_closed' : 'widgets.openings.empty')}</p>
  {:else}
    <ul>
      {#each rows as r (r.capabilityId)}
        <li data-state={r.state}>
          <Icon path={icon(r)} />
          <span class="who">
            <span class="name">{r.name}</span>
            {#if r.area}<span class="meta">{r.area}</span>{/if}
          </span>
          <span class="status">{status(r)}</span>
        </li>
      {/each}
    </ul>
  {/if}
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
  li {
    display: grid;
    grid-template-columns: auto minmax(5rem, 1fr) auto;
    align-items: center;
    gap: var(--space-3);
  }
  .who {
    display: grid;
    min-width: 0;
  }
  .name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .status {
    text-align: right;
    white-space: nowrap;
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
</style>
