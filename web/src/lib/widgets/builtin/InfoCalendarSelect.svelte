<script lang="ts">
  import { mdiCalendarMonth, mdiChevronDown } from '@mdi/js';
  import { tick } from 'svelte';
  import type { Calendar } from '$lib/calendar/api';
  import { colorOf } from '$lib/calendar/format';
  import { hiddenCalendars, pruneHidden, sortedCalendars, toggleHidden } from '$lib/calendar/selection';
  import { calendarList } from '$lib/calendar/store.svelte';
  import Icon from '$lib/components/Icon.svelte';
  import type { WidgetProps } from '../contract';

  /**
   * `info_calendar_select` (Kalenderauswahl): one compact button
   * ("Kalender 3/5", "Kalender: Alle" when all show) that opens a popover
   * with a checkbox per calendar the viewer may see (colour dot, name),
   * grouped by account (source_name, sorted by name; calendars without
   * source in a trailing group without heading) and "Alle" on top. The
   * choice is remembered per browser; calendar widgets with
   * follow_selection show only the chosen calendars. Nothing to choose
   * (fewer than two calendars): nothing is shown. The popover sits in
   * <body> (position: fixed), so the subheader and tile overflow cannot
   * clip it; Escape, a click outside or leaving it with Tab closes it and
   * focus returns to the button.
   */
  let { host }: WidgetProps = $props();

  interface Group {
    key: string;
    name: string;
    calendars: Calendar[];
  }

  const calendars = $derived(sortedCalendars($calendarList.data ?? []));
  const ids = $derived(calendars.map((c) => c.id));
  const hidden = $derived($hiddenCalendars);
  const shown = $derived(ids.filter((id) => !hidden.includes(id)).length);
  const all = $derived(shown === ids.length);

  const groups = $derived.by<Group[]>(() => {
    const by = new Map<string, Group>();
    for (const c of calendars) {
      const named = !!c.source_id && !!c.source_name;
      const key = named ? c.source_id! : '';
      const g = by.get(key) ?? { key, name: named ? c.source_name! : '', calendars: [] };
      g.calendars.push(c);
      by.set(key, g);
    }
    return [...by.values()].sort((a, b) => {
      if (!a.key !== !b.key) return a.key ? -1 : 1;
      return a.name.localeCompare(b.name) || a.key.localeCompare(b.key);
    });
  });

  // Calendars that vanished leave the stored choice (new ones show by default).
  $effect(() => {
    if ($calendarList.status !== 'ready') return;
    const next = pruneHidden(hidden, ids);
    if (next.length !== hidden.length) hiddenCalendars.set(next);
  });

  let open = $state(false);
  let button = $state<HTMLButtonElement>();
  let pop = $state<HTMLDivElement>();
  let place = $state('');

  function position(): void {
    if (!button) return;
    const r = button.getBoundingClientRect();
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    const gap = 8;
    const top = Math.min(r.bottom + 4, vh - 120);
    const maxH = `max-height:${Math.max(120, vh - top - gap)}px;`;
    // Very narrow screens: a sheet over the full width.
    place =
      vw < 480
        ? `top:${top}px;left:${gap}px;right:${gap}px;${maxH}`
        : `top:${top}px;left:${Math.max(gap, Math.min(r.left, vw - 320 - gap))}px;${maxH}`;
  }

  async function show(): Promise<void> {
    position();
    open = true;
    await tick();
    pop?.querySelector<HTMLInputElement>('input')?.focus();
  }

  function close(refocus: boolean): void {
    if (!open) return;
    open = false;
    if (refocus) button?.focus();
  }

  /** Moves the popover into <body> (out of every clipping ancestor). */
  function portal(node: HTMLElement) {
    document.body.appendChild(node);
    return { destroy: () => node.remove() };
  }

  $effect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        close(true);
      }
    };
    const onDown = (e: Event) => {
      const t = e.target as Node | null;
      if (t && (pop?.contains(t) || button?.contains(t))) return;
      close(false);
    };
    window.addEventListener('keydown', onKey, true);
    document.addEventListener('pointerdown', onDown, true);
    window.addEventListener('resize', position);
    return () => {
      window.removeEventListener('keydown', onKey, true);
      document.removeEventListener('pointerdown', onDown, true);
      window.removeEventListener('resize', position);
    };
  });

  /**
   * Stores the choice and puts the checkbox back to what the store says: a
   * click may leave a different calendar chosen than the one toggled (from
   * "all" a click chooses that one alone), and Svelte does not rewrite a
   * value that did not change.
   */
  function choose(input: HTMLInputElement, next: string[], id?: string): void {
    hiddenCalendars.set(next);
    input.checked = id === undefined ? true : !next.includes(id);
  }

  function onFocusOut(e: FocusEvent): void {
    const to = e.relatedTarget as Node | null;
    if (to && !pop?.contains(to) && !button?.contains(to)) close(false);
  }

  const label = $derived(
    all ? host.t('calendar.select.button_all') : host.t('calendar.select.button', { shown, total: ids.length })
  );
</script>

{#if calendars.length > 1}
  <div class="select">
    <button
      bind:this={button}
      type="button"
      class="trigger"
      aria-haspopup="true"
      aria-expanded={open}
      onclick={() => (open ? close(true) : show())}
    >
      <Icon path={mdiCalendarMonth} size="1.1em" />
      <span>{label}</span>
      <Icon path={mdiChevronDown} size="1.1em" />
    </button>
    {#if open}
      <div
        bind:this={pop}
        use:portal
        class="pop"
        role="group"
        aria-label={host.t('calendar.select.label')}
        style={place}
        onfocusout={onFocusOut}
      >
        <label class="row all">
          <input
            type="checkbox"
            checked={all}
            indeterminate={!all && shown > 0}
            onchange={(e) => choose(e.currentTarget, [])}
          />
          <span class="name">{host.t('calendar.select.all')}</span>
        </label>
        {#each groups as g (g.key)}
          <div class="group" role="group" aria-label={g.name || undefined}>
            {#if g.name}<div class="heading" title={g.name}>{g.name}</div>{/if}
            {#each g.calendars as c (c.id)}
              <label class="row" class:indent={!!g.name}>
                <input
                  type="checkbox"
                  checked={!hidden.includes(c.id)}
                  onchange={(e) => choose(e.currentTarget, toggleHidden(hidden, c.id, ids), c.id)}
                />
                <span class="dot" style:background={colorOf(c.color, c.id)} aria-hidden="true"></span>
                <span class="name" title={c.name}>{c.name}</span>
              </label>
            {/each}
          </div>
        {/each}
      </div>
    {/if}
  </div>
{/if}

<style>
  .select {
    display: flex;
    align-items: center;
    min-width: 0;
    padding: var(--space-1) var(--space-2);
  }
  .trigger {
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
    margin: 0;
    min-height: 2.25rem;
    max-width: 100%;
    padding: var(--space-1) var(--space-3);
    border: 1px solid var(--color-border-subtle);
    border-radius: 999px;
    background: none;
    color: var(--color-text);
    font: inherit;
    cursor: pointer;
  }
  .trigger[aria-expanded='true'] {
    border-color: var(--color-accent);
    background: color-mix(in srgb, var(--color-accent) 12%, transparent);
  }
  .trigger:focus-visible,
  .row:focus-within {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
  }
  .pop {
    position: fixed;
    z-index: 50;
    box-sizing: border-box;
    width: 20rem;
    max-width: calc(100vw - 16px);
    overflow-y: auto;
    padding: var(--space-2);
    border: 1px solid var(--color-border-subtle);
    border-radius: var(--radius-2, 0.5rem);
    background: var(--color-surface, var(--color-bg, Canvas));
    color: var(--color-text);
    box-shadow: var(--shadow-2);
  }
  .heading {
    padding: var(--space-2) var(--space-2) var(--space-1);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: var(--color-text-muted);
    font-size: 0.85em;
    font-weight: 600;
  }
  .row {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    min-height: 2.25rem;
    margin: 0;
    padding: 0 var(--space-2);
    border-radius: var(--radius-1, 0.25rem);
    font-weight: 400;
    cursor: pointer;
  }
  .row.indent {
    padding-left: var(--space-4);
  }
  .row.all {
    font-weight: 600;
  }
  .row input {
    flex: none;
    margin: 0;
  }
  .name {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .dot {
    flex: none;
    width: 0.65rem;
    height: 0.65rem;
    border-radius: 50%;
  }
</style>
