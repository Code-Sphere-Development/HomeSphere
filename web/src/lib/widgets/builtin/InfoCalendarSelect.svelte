<script lang="ts">
  import { mdiCheck } from '@mdi/js';
  import { colorOf } from '$lib/calendar/format';
  import { hiddenCalendars, pruneHidden, sortedCalendars, toggleHidden } from '$lib/calendar/selection';
  import { calendarList } from '$lib/calendar/store.svelte';
  import Icon from '$lib/components/Icon.svelte';
  import type { WidgetProps } from '../contract';

  /**
   * `info_calendar_select` (Kalenderauswahl): one toggle chip per calendar
   * the viewer may see (colour dot, name, check mark when shown; sorted by
   * name) plus "Alle". The choice is remembered per browser; calendar
   * widgets with follow_selection show only the chosen calendars. Nothing to
   * choose (fewer than two calendars): nothing is shown.
   */
  let { host }: WidgetProps = $props();

  const calendars = $derived(sortedCalendars($calendarList.data ?? []));
  const ids = $derived(calendars.map((c) => c.id));
  const hidden = $derived($hiddenCalendars);
  const all = $derived(!ids.some((id) => hidden.includes(id)));

  // Calendars that vanished leave the stored choice (new ones show by default).
  $effect(() => {
    if ($calendarList.status !== 'ready') return;
    const next = pruneHidden(hidden, ids);
    if (next.length !== hidden.length) hiddenCalendars.set(next);
  });
</script>

{#if calendars.length > 1}
  <div class="select" role="group" aria-label={host.t('calendar.select.label')}>
    <button type="button" class="opt" aria-pressed={all} onclick={() => hiddenCalendars.set([])}>
      {#if all}<Icon path={mdiCheck} size="1em" />{/if}{host.t('calendar.select.all')}
    </button>
    {#each calendars as c (c.id)}
      {@const on = !hidden.includes(c.id)}
      <button type="button" class="opt" aria-pressed={on} onclick={() => hiddenCalendars.set(toggleHidden(hidden, c.id, ids))}>
        <span class="dot" style:background={colorOf(c.color, c.id)} aria-hidden="true"></span>
        {#if on}<Icon path={mdiCheck} size="1em" />{/if}{c.name}
      </button>
    {/each}
  </div>
{/if}

<style>
  .select {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-1);
    min-width: 0;
    padding: var(--space-1) var(--space-2);
  }
  .opt {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
    margin: 0;
    min-height: 2.25rem;
    padding: var(--space-1) var(--space-3);
    border: 1px solid var(--color-border-subtle);
    border-radius: 999px;
    background: none;
    color: var(--color-text-muted);
    font: inherit;
    font-weight: 400;
    cursor: pointer;
  }
  .opt[aria-pressed='true'] {
    color: var(--color-text);
    border-color: var(--color-accent);
    background: color-mix(in srgb, var(--color-accent) 12%, transparent);
    font-weight: 600;
  }
  .opt:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
  }
  .dot {
    flex: none;
    width: 0.65rem;
    height: 0.65rem;
    border-radius: 50%;
  }
</style>
