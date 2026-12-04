<script lang="ts">
  import { mdiArrowDown, mdiArrowUp, mdiClose, mdiDragVertical } from '@mdi/js';
  import { ApiError } from '$lib/api';
  import { errorMessage } from '$lib/errors';
  import { t } from '$lib/i18n';
  import { normalizeRule, type Rule } from '$lib/recur';
  import { createTask, deleteTask, loadTaskList, sentAssignee, taskPersons, updateTask, type Task, type TaskInput } from '$lib/tasks';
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
   *
   * An edit sends only the fields changed against the task as opened,
   * with its updated_at: if the task changed meanwhile (ticked, edited
   * elsewhere) the core answers 409 conflict, nothing is overwritten, and
   * the dialog takes the current task as its base, keeping the changes
   * made here, and asks to check and save again.
   */
  let {
    listId,
    task,
    plugin = false,
    hasDueDates = true,
    onclose,
    onsaved,
    ondeleted
  }: {
    listId: string;
    /** The list mirrors a plugin's list: no rule, no rotation; title, note and due date are saved in the source. */
    plugin?: boolean;
    /** false: a plugin checklist without due dates. */
    hasDueDates?: boolean;
    /** null: a new task. */
    task: Task | null;
    onclose: () => void;
    onsaved: (task: Task) => void;
    ondeleted?: (id: string) => void;
  } = $props();

  const uid = `task-${Math.random().toString(36).slice(2)}`;
  // svelte-ignore state_referenced_locally
  const opened = task;
  /** The version the edit is based on (the current one after a conflict). */
  let orig = $state.raw(opened);
  let title = $state(opened?.title ?? '');
  let notes = $state(opened?.notes ?? '');
  let dueDate = $state(opened?.due_date ?? '');
  let dueTime = $state(opened?.due_time ?? '');
  let assignee = $state(opened?.assignee_id ?? '');
  let rotation = $state<string[]>([...(opened?.rotation ?? [])]);
  let rule = $state<Rule | null>(opened?.recurrence ?? null);
  let ruleValid = $state(true);
  let toAdd = $state('');
  let busy = $state(false);
  let error = $state('');
  /** Set after a conflict: the task was reloaded. */
  let notice = $state('');
  let ruleGen = $state(0);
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
    const input = currentInput();
    busy = true;
    try {
      if (!orig) onsaved(await createTask(listId, input));
      else {
        const patch = changedFields(orig, input);
        onsaved(Object.keys(patch).length === 0 ? orig : await updateTask(orig.id, patch, orig.updated_at));
      }
    } catch (err) {
      if (orig && err instanceof ApiError && err.code === 'conflict') await rebase(orig);
      else error = `${t('tasks.dialog.save_failed')} ${errorMessage(err)}`;
    } finally {
      busy = false;
    }
  }

  function currentInput(): TaskInput {
    return {
      title: title.trim(),
      notes,
      due_date: dueDate,
      due_time: dueDate ? dueTime : '',
      assignee_id: assignee,
      recurrence: rule,
      rotation
    };
  }

  function ruleKey(r: Rule | null): string {
    return JSON.stringify(r ? normalizeRule(r) : null);
  }

  /** The fields of input that differ from base (rule and rotation compared by value). */
  function changedFields(base: Task, input: TaskInput): Partial<TaskInput> {
    const patch: Partial<TaskInput> = {};
    if (input.title !== base.title) patch.title = input.title;
    if (input.notes !== base.notes) patch.notes = input.notes;
    if (input.due_date !== base.due_date) patch.due_date = input.due_date;
    if (input.due_time !== base.due_time) patch.due_time = input.due_time;
    if (input.assignee_id !== base.assignee_id) patch.assignee_id = input.assignee_id;
    if (ruleKey(input.recurrence) !== ruleKey(base.recurrence)) patch.recurrence = input.recurrence;
    if (JSON.stringify(input.rotation) !== JSON.stringify(base.rotation)) patch.rotation = input.rotation;
    return patch;
  }

  /**
   * After a conflict: loads the current task and makes it the base; the
   * fields not changed here take its values, the changed ones stay.
   */
  async function rebase(base: Task) {
    let fresh: Task | undefined;
    try {
      fresh = (await loadTaskList(base.list_id, true)).tasks.find((x) => x.id === base.id);
    } catch {
      fresh = undefined;
    }
    if (!fresh) {
      error = t('tasks.dialog.conflict_gone');
      return;
    }
    const changed = changedFields(base, currentInput());
    if (!('title' in changed)) title = fresh.title;
    if (!('notes' in changed)) notes = fresh.notes;
    if (!('due_date' in changed)) dueDate = fresh.due_date;
    if (!('due_time' in changed)) dueTime = fresh.due_time;
    if (!('assignee_id' in changed)) assignee = fresh.assignee_id;
    if (!('rotation' in changed)) rotation = [...fresh.rotation];
    if (!('recurrence' in changed) && ruleKey(fresh.recurrence) !== ruleKey(rule)) {
      rule = fresh.recurrence;
      ruleGen++; // the editor starts again from the current rule
    }
    orig = fresh;
    notice = t('tasks.dialog.conflict');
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
    {#if plugin}
      <p class="meta" role="note">{task?.recurring ? t('tasks.dialog.plugin_recurring_hint') : t('tasks.dialog.plugin_hint')}</p>
    {/if}
    <div class="row">
      {#if hasDueDates}
        <label class="field" for="{uid}-date">
          <span>{t('tasks.dialog.due_date')}</span>
          <input id="{uid}-date" type="date" bind:value={dueDate} />
        </label>
        <label class="field" for="{uid}-time">
          <span>{t('tasks.dialog.due_time')}</span>
          <input id="{uid}-time" type="time" bind:value={dueTime} disabled={!dueDate} />
        </label>
      {/if}
      <label class="field" for="{uid}-assignee">
        <span>{t('tasks.dialog.assignee')}</span>
        <select id="{uid}-assignee" value={assignee} onchange={(e) => (assignee = e.currentTarget.value)}>
          <option value="">{t('tasks.dialog.nobody')}</option>
          {#if assignee && !persons.some((p) => p.id === assignee)}<option value={assignee}>{nameOf(assignee)}</option>{/if}
          {#each persons as p (p.id)}<option value={p.id}>{p.name}</option>{/each}
        </select>
      </label>
      {#if orig?.needs_assignment && !assignee}
        <p class="meta needs-hint" role="status">
          {t(orig.external ? 'tasks.dialog.needs_hint' : 'tasks.dialog.needs_hint_former', { sent: sentAssignee(orig) })}
        </p>
      {/if}
    </div>

    {#if !plugin}
    {#key ruleGen}
      <RuleEditor
        value={rule}
        due={dueDate}
        onchange={(r, ok) => {
          rule = r;
          ruleValid = ok;
        }}
      />
    {/key}
    {/if}

    {#if !plugin}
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
    {/if}

    {#if notice}<p class="notice" role="status">{notice}</p>{/if}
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
  .notice,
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
