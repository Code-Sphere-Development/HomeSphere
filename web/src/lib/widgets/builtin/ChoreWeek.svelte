<script lang="ts">
  import { onDestroy } from 'svelte';
  import { mdiCheck, mdiChevronLeft, mdiChevronRight } from '@mdi/js';
  import { ApiError } from '$lib/api';
  import Icon from '$lib/components/Icon.svelte';
  import UndoBar from '$lib/components/tasks/UndoBar.svelte';
  import { addDays, daysBetween } from '$lib/recur';
  import { atLeast, completeTask, createFeed, loadWeek, mondayOf, shortName, taskLists, undoTask, type WeekCell, type WeekRow } from '$lib/tasks';
  import type { WidgetProps } from '../contract';

  /**
   * `chore_week` (Putzplan): the recurring tasks of the lists (config
   * list_ids; none: all the viewer sees) as a grid, weekdays as columns
   * and tasks as rows. A cell says who is on duty and whether it is done
   * (check mark and word). Weeks page back and forth; today's open cell
   * ticks the task off (with `complete`). On phones the grid becomes a list
   * per day.
   */
  let { config, formFactor, host }: WidgetProps = $props();

  const UNDO_MS = 10000;

  const listIds = $derived(Array.isArray(config.list_ids) ? config.list_ids.filter((x): x is string => typeof x === 'string') : []);
  /** The week shown: its Monday, or "" for the platform's current week. */
  let start = $state('');
  const feed = $derived.by(() => {
    const ids = listIds;
    const from = start;
    return createFeed(
      () => loadWeek(ids, from),
      (changed) => ids.length === 0 || changed.some((id) => ids.includes(id))
    );
  });
  const week = $derived($feed.data);
  // The platform's date (its time zone), from the answer.
  const today = $derived(week?.today ?? '');
  const thisWeek = $derived(today ? mondayOf(today) : '');
  const shownMonday = $derived(week?.days[0] ?? start);
  const levels = $derived(new Map(($taskLists.data ?? []).map((l) => [l.id, l.level])));

  let busy = $state(false);
  let bar = $state<{ text: string; undoId?: string } | null>(null);
  let barTimer: ReturnType<typeof setTimeout> | undefined;
  function showBar(text: string, undoId?: string) {
    clearTimeout(barTimer);
    bar = { text, undoId };
    barTimer = setTimeout(() => (bar = null), UNDO_MS);
  }
  onDestroy(() => clearTimeout(barTimer));

  const dayHead = $derived(new Intl.DateTimeFormat(host.locale, { weekday: 'short', day: 'numeric', month: 'numeric', timeZone: 'UTC' }));
  const dayLong = $derived(new Intl.DateTimeFormat(host.locale, { weekday: 'long', day: 'numeric', month: 'long', timeZone: 'UTC' }));
  const rangeFormat = $derived(new Intl.DateTimeFormat(host.locale, { day: 'numeric', month: 'short', year: 'numeric', timeZone: 'UTC' }));
  const fmt = (f: Intl.DateTimeFormat, d: string) => f.format(new Date(`${d}T00:00:00Z`));

  const cellOf = (row: WeekRow, day: string) => row.cells.find((c) => c.date === day);
  const canTick = (row: WeekRow, cell: WeekCell) => cell.date === today && !cell.done && atLeast(levels.get(row.list_id), 'complete');

  /** The state of a cell as a word (never only colour). */
  function stateText(row: WeekRow, cell: WeekCell): string {
    if (cell.done) return host.t('tasks.week.done');
    if (row.overdue && cell.date === row.overdue_since) return host.t('tasks.week.overdue');
    if (cell.date < today) return host.t('tasks.week.skipped');
    return host.t('tasks.week.open');
  }

  function overdueText(row: WeekRow): string {
    const n = Math.max(1, daysBetween(row.overdue_since, today));
    return n === 1 ? host.t('tasks.due.overdue_one') : host.t('tasks.due.overdue_other', { n });
  }

  async function act(fn: () => Promise<void>) {
    busy = true;
    try {
      await fn();
    } catch (e) {
      if (e instanceof ApiError && e.code === 'already_done') showBar(host.t('tasks.list.already_done'));
      else if (e instanceof ApiError && e.code === 'undo_expired') showBar(host.t('tasks.list.undo_expired'));
      else if (e instanceof ApiError && e.code === 'source_unavailable') showBar(host.t('tasks.list.source_unavailable'));
      else if (e instanceof ApiError && e.code === 'source_error') showBar(host.t('tasks.list.source_error'));
      else showBar(host.t('tasks.list.action_failed'));
    } finally {
      busy = false;
      feed.reload();
    }
  }

  // The open occurrence is the current due date: the overdue one, else today's.
  const tick = (row: WeekRow, cell: WeekCell) =>
    act(async () => {
      await completeTask(row.task_id, row.overdue ? row.overdue_since : cell.date);
      showBar(host.t('tasks.list.completed', { title: row.title }), row.task_id);
    });

  const tickOverdue = (row: WeekRow) =>
    act(async () => {
      await completeTask(row.task_id, row.overdue_since);
      showBar(host.t('tasks.list.completed', { title: row.title }), row.task_id);
    });

  const undo = (id: string) =>
    act(async () => {
      clearTimeout(barTimer);
      bar = null;
      await undoTask(id);
    });

  const phone = $derived(formFactor === 'phone');
</script>

{#snippet cellContent(row: WeekRow, cell: WeekCell, short: boolean)}
  {@const name = cell.person_name}
  <span class="who">{name ? (short ? shortName(name) : name) : host.t('tasks.week.nobody')}</span>
  <span class="state" class:done={cell.done}>
    {#if cell.done}<Icon path={mdiCheck} size="1rem" />{/if}{stateText(row, cell)}
  </span>
  {#if canTick(row, cell)}
    <button type="button" class="secondary small" disabled={busy} aria-label={host.t('tasks.week.complete', { title: row.title })} onclick={() => tick(row, cell)}>
      {host.t('tasks.week.tick')}
    </button>
  {/if}
{/snippet}

<!-- An overdue task without a cell today is ticked off at its row (with its overdue due date). -->
{#snippet overdueTick(row: WeekRow)}
  {#if !cellOf(row, today) && atLeast(levels.get(row.list_id), 'complete')}
    <button type="button" class="secondary small" disabled={busy} aria-label={host.t('tasks.list.complete', { title: row.title })} onclick={() => tickOverdue(row)}>
      {host.t('tasks.week.tick')}
    </button>
  {/if}
{/snippet}

<div class="chores">
  <header>
    <h3>{host.t('tasks.week.title')}</h3>
    <div class="paging">
      <button type="button" class="secondary icon" aria-label={host.t('tasks.week.prev')} disabled={!shownMonday} onclick={() => (start = addDays(shownMonday, -7))}>
        <Icon path={mdiChevronLeft} size="1.2rem" />
      </button>
      {#if shownMonday}
        <span class="range" aria-live="polite">{host.t('tasks.week.range', { from: fmt(rangeFormat, shownMonday), to: fmt(rangeFormat, addDays(shownMonday, 6)) })}</span>
      {/if}
      <button type="button" class="secondary icon" aria-label={host.t('tasks.week.next')} disabled={!shownMonday} onclick={() => (start = addDays(shownMonday, 7))}>
        <Icon path={mdiChevronRight} size="1.2rem" />
      </button>
      {#if start !== '' && shownMonday !== thisWeek}
        <button type="button" class="link" onclick={() => (start = '')}>{host.t('tasks.week.this_week')}</button>
      {/if}
    </div>
  </header>

  {#if $feed.status === 'failed' || $feed.status === 'denied'}
    <p class="meta" role="status">{host.t('tasks.week.failed')}</p>
  {:else if !week}
    <p class="meta" role="status">{host.t('common.loading')}</p>
  {:else if week.rows.length === 0}
    <p class="meta">{host.t('tasks.week.empty')}</p>
  {:else if phone}
    <ol class="days">
      {#each week.days as day (day)}
        {@const items = week.rows.flatMap((row) => {
          const cell = cellOf(row, day);
          return cell ? [{ row, cell }] : [];
        })}
        {@const overdue = day === today ? week.rows.filter((row) => row.overdue && !cellOf(row, day)) : []}
        <li class:today={day === today}>
          <h4>{fmt(dayLong, day)}{#if day === today}{' '}<span class="badge">({host.t('tasks.week.today')})</span>{/if}</h4>
          {#if overdue.length > 0}
            <ul>
              {#each overdue as row (row.task_id)}
                <li>
                  <span class="title">{row.title}</span>
                  <span class="overdue">{overdueText(row)}</span>
                  {@render overdueTick(row)}
                </li>
              {/each}
            </ul>
          {/if}
          {#if items.length === 0 && overdue.length === 0}
            <p class="meta">{host.t('tasks.week.nothing')}</p>
          {:else}
            <ul>
              {#each items as { row, cell } (row.task_id)}
                <li>
                  <span class="title">{row.title}</span>
                  <!-- As the row head of the grid: overdue in words, on the day it is ticked and on its due day. -->
                  {#if row.overdue && (day === today || day === row.overdue_since)}<span class="overdue">{overdueText(row)}</span>{/if}
                  {@render cellContent(row, cell, false)}
                </li>
              {/each}
            </ul>
          {/if}
        </li>
      {/each}
    </ol>
  {:else}
    <div class="scroll">
      <table>
        <thead>
          <tr>
            <th scope="col">{host.t('tasks.week.task')}</th>
            {#each week.days as day (day)}
              <th scope="col" class:today={day === today}>
                {fmt(dayHead, day)}{#if day === today}<br /><span class="badge">{host.t('tasks.week.today')}</span>{/if}
              </th>
            {/each}
          </tr>
        </thead>
        <tbody>
          {#each week.rows as row (row.task_id)}
            <tr>
              <th scope="row">
                {row.title}
                {#if row.overdue}
                  <span class="overdue">{overdueText(row)}</span>
                  {@render overdueTick(row)}
                {/if}
              </th>
              {#each week.days as day (day)}
                {@const cell = cellOf(row, day)}
                <td class:today={day === today}>
                  {#if cell}<div class="cell">{@render cellContent(row, cell, true)}</div>{/if}
                </td>
              {/each}
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}

  <!-- Always there: the live region announces what is put in. -->
  <UndoBar text={bar?.text ?? ''} {busy} onundo={bar?.undoId ? () => undo(bar?.undoId ?? '') : undefined} />
</div>

<style>
  .chores {
    height: 100%;
    box-sizing: border-box;
    padding: var(--space-3);
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    overflow: auto;
  }
  .chores > p {
    margin: 0;
  }
  header {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
  }
  h3 {
    margin: 0;
    font-size: var(--font-size-m);
  }
  .paging {
    display: flex;
    align-items: center;
    gap: var(--space-1);
  }
  .range {
    font-size: var(--font-size-s);
  }
  .icon {
    display: inline-flex;
    padding: var(--space-1);
  }
  .scroll {
    overflow-x: auto;
  }
  table {
    width: 100%;
    border-collapse: collapse;
    font-size: var(--font-size-s);
  }
  th,
  td {
    border-bottom: 1px solid var(--color-border-subtle);
    padding: var(--space-1) var(--space-2);
    text-align: start;
    vertical-align: top;
  }
  thead th {
    font-weight: 600;
    white-space: nowrap;
  }
  tbody th {
    font-weight: 600;
    min-width: 7rem;
  }
  .today {
    background: var(--color-accent-soft);
  }
  .badge {
    font-size: var(--font-size-xs);
    font-weight: 600;
  }
  .cell,
  .days li li {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 2px var(--space-2);
  }
  .cell {
    flex-direction: column;
    align-items: flex-start;
  }
  .state {
    display: inline-flex;
    align-items: center;
    color: var(--color-text-muted);
  }
  .state.done {
    color: var(--color-ok);
    font-weight: 600;
  }
  .overdue {
    display: block;
    color: var(--color-problem);
    font-weight: 400;
  }
  .small {
    padding: 2px var(--space-2);
    font-size: var(--font-size-s);
  }
  .days,
  .days ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--space-2);
  }
  .days ul {
    gap: var(--space-1);
  }
  .days > li {
    padding: var(--space-2);
    border-radius: var(--radius-s);
  }
  h4 {
    margin: 0 0 var(--space-1);
    font-size: var(--font-size-s);
  }
  .days p {
    margin: 0;
  }
  .title {
    font-weight: 600;
    flex: 1 1 100%;
  }
</style>
