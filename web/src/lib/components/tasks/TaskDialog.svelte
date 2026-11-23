<script lang="ts">
  import { mdiArrowDown, mdiArrowUp, mdiClose, mdiDragVertical } from '@mdi/js';
  import { errorMessage } from '$lib/errors';
  import { t } from '$lib/i18n';
  import type { Rule } from '$lib/recur';
  import { createTask, deleteTask, taskPersons, updateTask, type Task, type TaskInput } from '$lib/tasks';
  import Dialog from '../Dialog.svelte';
  import Icon from '../Icon.svelte';
  import RuleEditor from './RuleEditor.svelte';

  /**
   * Edits a task (or creates one in listId): title, note, due date and
   * time, assignee, recurrence (RuleEditor with preview) and rotation
   * (persons in order, sortable by dragging or with the arrow buttons).
   * Saved only on "Speichern"; onsaved / ondeleted tell the widget to
   * reload. The persons to choose from come from GET /tasks/persons (all
   * of them for an editor).
   */
  let {
    listId,
    task,
    onclose,
    onsaved,
    ondeleted
  }: {
    listId: string;
    /** null: a new task. */
    task: Task | null;
    onclose: () => void;
    onsaved: (task: Task) => void;
    ondeleted?: (id: string) => void;
  } = $props();

  const uid = `task-${Math.random().toString(36).slice(2)}`;
  // svelte-ignore state_referenced_locally
  const orig = task;
  let title = $state(orig?.title ?? '');
  let notes = $state(orig?.notes ?? '');
  let dueDate = $state(orig?.due_date ?? '');
  let dueTime = $state(orig?.due_time ?? '');
  let assignee = $state(orig?.assignee_id ?? '');
  let rotation = $state<string[]>([...(orig?.rotation ?? [])]);
  let rule = $state<Rule | null>(orig?.recurrence ?? null);
  let ruleValid = $state(true);
  let toAdd = $state('');
  let busy = $state(false);
  let error = $state('');
  let confirmDelete = $state(false);
  let dragFrom = $state<number | null>(null);

  const persons = $derived($taskPersons.data ?? []);
  /** A person no longer known (deleted) is marked as removed, never shown by id. */
  const nameOf = (id: string) => persons.find((p) => p.id === id)?.name ?? ($taskPersons.status === 'loading' ? '…' : t('tasks.dialog.removed_person'));
  const addable = $derived(persons.filter((p) => !rotation.includes(p.id)));

  function move(from: number, to: number) {
    if (to < 0 || to >= rotation.length || from === to) return;
    const next = [...rotation];
    const [x] = next.splice(from, 1);
    next.splice(to, 0, x);
    rotation = next;
  }

  function addPerson() {
    if (toAdd && !rotation.includes(toAdd)) rotation = [...rotation, toAdd];
    toAdd = '';
  }

  async function save(e: Event) {
    e.preventDefault();
    error = '';
    if (!title.trim()) {
      error = t('tasks.dialog.title_required');
      return;
    }
    if (rule && !ruleValid) {
      error = t('tasks.dialog.rule_invalid');
      return;
    }
    if (rule && !dueDate) {
      error = t('tasks.dialog.due_required');
      return;
    }
    const input: TaskInput = {
      title: title.trim(),
      notes,
      due_date: dueDate,
      due_time: dueDate ? dueTime : '',
      assignee_id: assignee,
      recurrence: rule,
      rotation
    };
    busy = true;
    try {
      onsaved(orig ? await updateTask(orig.id, input) : await createTask(listId, input));
    } catch (err) {
      error = `${t('tasks.dialog.save_failed')} ${errorMessage(err)}`;
    } finally {
      busy = false;
    }
  }

  async function remove() {
    if (!orig) return;
    if (!confirmDelete) {
      confirmDelete = true;
      return;
    }
    busy = true;
    error = '';
    try {
      await deleteTask(orig.id);
      ondeleted?.(orig.id);
    } catch (err) {
      error = `${t('tasks.dialog.delete_failed')} ${errorMessage(err)}`;
    } finally {
      busy = false;
    }
  }
</script>

<Dialog title={t(orig ? 'tasks.dialog.edit_title' : 'tasks.dialog.new_title')} oncancel={onclose} wide closable>
  <form id="{uid}-form" class="form" onsubmit={save} novalidate>
    <label class="field" for="{uid}-title">
      <span>{t('tasks.dialog.title')}</span>
      <input id="{uid}-title" type="text" maxlength="200" required bind:value={title} />
    </label>
    <label class="field" for="{uid}-notes">
      <span>{t('tasks.dialog.notes')}</span>
      <textarea id="{uid}-notes" rows="3" maxlength="4000" bind:value={notes}></textarea>
    </label>
    <div class="row">
      <label class="field" for="{uid}-date">
        <span>{t('tasks.dialog.due_date')}</span>
        <input id="{uid}-date" type="date" bind:value={dueDate} />
      </label>
      <label class="field" for="{uid}-time">
        <span>{t('tasks.dialog.due_time')}</span>
        <input id="{uid}-time" type="time" bind:value={dueTime} disabled={!dueDate} />
      </label>
      <label class="field" for="{uid}-assignee">
        <span>{t('tasks.dialog.assignee')}</span>
        <select id="{uid}-assignee" value={assignee} onchange={(e) => (assignee = e.currentTarget.value)}>
          <option value="">{t('tasks.dialog.nobody')}</option>
          {#if assignee && !persons.some((p) => p.id === assignee)}<option value={assignee}>{nameOf(assignee)}</option>{/if}
          {#each persons as p (p.id)}<option value={p.id}>{p.name}</option>{/each}
        </select>
      </label>
    </div>

    <RuleEditor
      value={rule}
      due={dueDate}
      onchange={(r, ok) => {
        rule = r;
        ruleValid = ok;
      }}
    />

    <fieldset class="rotation">
      <legend>{t('tasks.dialog.rotation')}</legend>
      <p class="meta">{t('tasks.dialog.rotation_hint')}</p>
      {#if rotation.length === 0}
        <p class="meta">{t('tasks.dialog.rotation_empty')}</p>
      {:else}
        <ol>
          {#each rotation as id, i (id)}
            <li
              draggable="true"
              class:dragging={dragFrom === i}
              ondragstart={(e) => {
                dragFrom = i;
                e.dataTransfer?.setData('text/plain', String(i));
              }}
              ondragover={(e) => e.preventDefault()}
              ondrop={(e) => {
                e.preventDefault();
                if (dragFrom !== null) move(dragFrom, i);
                dragFrom = null;
              }}
              ondragend={() => (dragFrom = null)}>
              <span class="handle"><Icon path={mdiDragVertical} size="1.1rem" /></span>
              <span class="name">{i + 1}. {nameOf(id)}</span>
              <button type="button" class="icon secondary" disabled={i === 0} aria-label={t('tasks.dialog.move_up', { name: nameOf(id) })} onclick={() => move(i, i - 1)}>
                <Icon path={mdiArrowUp} size="1.1rem" />
              </button>
              <button
                type="button"
                class="icon secondary"
                disabled={i === rotation.length - 1}
                aria-label={t('tasks.dialog.move_down', { name: nameOf(id) })}
                onclick={() => move(i, i + 1)}>
                <Icon path={mdiArrowDown} size="1.1rem" />
              </button>
              <button type="button" class="icon secondary" aria-label={t('tasks.dialog.remove', { name: nameOf(id) })} onclick={() => (rotation = rotation.filter((x) => x !== id))}>
                <Icon path={mdiClose} size="1.1rem" />
              </button>
            </li>
          {/each}
        </ol>
      {/if}
      {#if addable.length > 0}
        <div class="add">
          <select aria-label={t('tasks.dialog.rotation_choose')} value={toAdd} onchange={(e) => (toAdd = e.currentTarget.value)}>
            <option value="">{t('tasks.dialog.rotation_choose')}</option>
            {#each addable as p (p.id)}<option value={p.id}>{p.name}</option>{/each}
          </select>
          <button type="button" class="secondary" disabled={!toAdd} onclick={addPerson}>{t('tasks.dialog.rotation_add')}</button>
        </div>
      {/if}
    </fieldset>

    {#if error}<p class="error" role="alert">{error}</p>{/if}
  </form>

  {#snippet footer()}
    {#if orig}
      <button type="button" class="danger remove" disabled={busy} onclick={remove}>
        {confirmDelete ? t('tasks.dialog.delete_confirm') : t('tasks.dialog.delete')}
      </button>
    {/if}
    <button type="button" class="secondary act" onclick={onclose}>{t('common.cancel')}</button>
    <button type="submit" class="act" form="{uid}-form" disabled={busy}>{t('tasks.dialog.save')}</button>
  {/snippet}
</Dialog>

<style>
  .form {
    display: grid;
    gap: var(--space-3);
  }
  .field {
    display: grid;
    gap: var(--space-1);
    font-size: var(--font-size-s);
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-3);
  }
  .row .field {
    flex: 1 1 10rem;
  }
  .rotation {
    display: grid;
    gap: var(--space-2);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    padding: var(--space-3);
    margin: 0;
    min-width: 0;
  }
  legend {
    padding: 0 var(--space-1);
    font-weight: 600;
  }
  .rotation p,
  .error {
    margin: 0;
  }
  ol {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--space-1);
  }
  li {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    padding: var(--space-1) var(--space-2);
    background: var(--color-surface-raised);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-s);
  }
  li.dragging {
    opacity: 0.5;
  }
  .handle {
    cursor: grab;
    color: var(--color-text-muted);
    display: inline-flex;
  }
  .name {
    flex: 1;
    min-width: 0;
  }
  .icon {
    display: inline-flex;
    padding: var(--space-1);
  }
  .add {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
  .remove {
    margin-inline-end: auto;
  }
  @media (max-width: 600px) {
    .remove {
      flex: 1 0 100%;
      margin: 0;
    }
    .act {
      flex: 1 1 0;
    }
  }
</style>
