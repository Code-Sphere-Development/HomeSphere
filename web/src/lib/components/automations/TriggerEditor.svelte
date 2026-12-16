<script lang="ts">
  import { t } from '$lib/i18n';
  import {
    healthKindChoices,
    healthKindLabel,
    isPlatformHealthKind,
    issuesAt,
    newNode,
    num,
    str,
    strings,
    TRIGGER_TYPES,
    WEEKDAYS,
    hasIssueIn,
    calendarEventPreview,
    missingIds,
    triggerTimes,
    setTriggerTimes,
    nextFreeTime,
    MAX_TIMES,
    CALENDAR_OFFSET_MAX,
    TRIGGER_ID_MAX,
    type Node
  } from '$lib/automations';
  import CalendarFilter from './CalendarFilter.svelte';
  import CapabilityPicker from './CapabilityPicker.svelte';
  import DurationInput from './DurationInput.svelte';
  import Field from './Field.svelte';
  import StateFields from './StateFields.svelte';
  import TimerPicker from './TimerPicker.svelte';
  import ValueInput from './ValueInput.svelte';
  import { getEnv } from './env.svelte';

  /**
   * One trigger (or, with `types`, one awaited thing of a wait action): the type
   * decides the fields. Changing the type starts a fresh node; everything else
   * edits the node in place so fields this form does not know are kept.
   */
  let {
    node = $bindable(),
    path,
    types = TRIGGER_TYPES as readonly string[],
    onremove,
    removable = true,
    bare = false
  }: { node: Node; path: string; types?: readonly string[]; onremove?: () => void; removable?: boolean; bare?: boolean } = $props();

  const env = getEnv();
  // Several triggers are on one page: each datalist needs its own id.
  const uid = $props.id();
  const listId = `ev-names-${uid}`;
  const at = (f: string) => issuesAt(env.issues, path, f);
  const mode = $derived(env.modes.find((m) => m.id === node.mode_id));
  const kinds = $derived(healthKindChoices(env.ownerIsAdmin));
  const kind = $derived(str(node, 'kind'));
  const events = $derived(strings(node, 'events').join(', '));
  const knownEvents = ['press', 'double_press', 'triple_press', 'long_press', 'long_release'];

  const isTask = $derived(node.type === 'task_due' || node.type === 'task_completed');
  const taskList = $derived(str(node, 'list_id'));
  const taskChoices = $derived(env.tasks[taskList] ?? []);
  // The task filter offers the open tasks of the chosen list.
  $effect(() => {
    if (isTask && taskList) void env.loadTasks(taskList);
  });
  /** Sets an optional filter field ('' removes it). */
  function setFilter(k: string, v: string) {
    if (v) node[k] = v;
    else delete node[k];
  }
  /** The duration a trigger waits (0 removes it). */
  function setFor(v: number) {
    if (v > 0) node.for_seconds = v;
    else delete node.for_seconds;
  }
  function setTaskList(v: string) {
    setFilter('list_id', v);
    delete node.task_id;
  }

  const setType = (e: Event) => (node = newNode('trigger', (e.currentTarget as HTMLSelectElement).value));
  function toggleDay(d: string, on: boolean) {
    const days = strings(node, 'weekdays').filter((x) => x !== d);
    if (on) days.push(d);
    const sorted = WEEKDAYS.filter((x) => days.includes(x));
    if (sorted.length) node.weekdays = sorted;
    else delete node.weekdays;
  }
  const times = $derived(triggerTimes(node));
  const editTime = (i: number, v: string) => setTriggerTimes(node, times.map((x, j) => (j === i ? v : x)));
  const addTime = () => setTriggerTimes(node, [...times, nextFreeTime(times)]);
  const removeTime = (i: number) => setTriggerTimes(node, times.filter((_, j) => j !== i));
  function setEvents(e: Event) {
    node.events = (e.currentTarget as HTMLInputElement).value
      .split(',')
      .map((x) => x.trim())
      .filter(Boolean);
  }
</script>

<div class="ae-node" class:ae-bare={bare} class:ae-bad={hasIssueIn(env.issues, path)} data-testid="trigger">
  {#if !bare}<div class="ae-head">
    <select value={node.type} onchange={setType} aria-label={t('automations.type')}>
      {#each types as ty (ty)}<option value={ty}>{t(`automations.trigger_types.${ty}`)}</option>{/each}
    </select>
    {#each at('') as i (i.code)}<span class="error" role="alert">{t(`automations.errors.${i.code}`, { field: '' })}</span>{/each}
    <span class="ae-spacer"></span>
    {#if onremove && removable}<button type="button" class="secondary" onclick={onremove} aria-label={t('automations.remove')}>✕</button>{/if}
  </div>{/if}

  {#if node.type === 'state'}
    <StateFields bind:node {path} trigger />
  {:else if node.type === 'event'}
    <CapabilityPicker bind:value={() => str(node, 'capability_id'), (v) => (node.capability_id = v)} label={t('automations.fields.capability_id')} types={['event']} issues={at('capability_id')} />
    <Field label={t('automations.fields.events')} hint={t('automations.events_hint')} issues={at('events')}>
      <input value={events} onchange={setEvents} list={listId} autocomplete="off" placeholder="press, double_press" />
    </Field>
    <datalist id={listId}>{#each knownEvents as e (e)}<option value={e}>{t(`events.names.${e}`)}</option>{/each}</datalist>
  {:else if node.type === 'time'}
    <fieldset class="choices times">
      <legend>{t('automations.fields.at')}</legend>
      {#each times as time, i (i)}
        <div class="time-row">
          <input type="time" value={time} aria-label={times.length > 1 ? t('automations.time_n', { n: i + 1 }) : t('automations.fields.at')} onchange={(e) => editTime(i, e.currentTarget.value)} />
          {#if times.length > 1}
            <button type="button" class="secondary" onclick={() => removeTime(i)} aria-label={t('automations.remove_time', { n: i + 1 })}>✕</button>
          {/if}
        </div>
      {/each}
      {#each [...at('at'), ...at('times')] as i (i.path + i.code)}<span class="error" role="alert">{t(`automations.errors.${i.code}`, { field: '' })}</span>{/each}
      {#each times as _, i (i)}{#each at(`times[${i}]`) as is (is.code)}<span class="error" role="alert">{t(`automations.errors.${is.code}`, { field: '' })}</span>{/each}{/each}
      {#if times.length < MAX_TIMES}
        <button type="button" class="secondary add-time" onclick={addTime}>{t('automations.add_time')}</button>
      {/if}
    </fieldset>
    <fieldset class="choices">
      <legend>{t('automations.fields.weekdays')} ({t('automations.weekdays_hint')})</legend>
      {#each WEEKDAYS as d (d)}
        <label><input type="checkbox" checked={strings(node, 'weekdays').includes(d)} onchange={(e) => toggleDay(d, e.currentTarget.checked)} /> {t(`automations.days_short.${d}`)}</label>
      {/each}
    </fieldset>
  {:else if node.type === 'sun'}
    <div class="ae-grid">
      <Field label={t('automations.fields.event')} issues={at('event')}>
        <select value={node.event} onchange={(e) => (node.event = e.currentTarget.value)}>
          <option value="sunrise">{t('automations.sun.sunrise')}</option>
          <option value="sunset">{t('automations.sun.sunset')}</option>
        </select>
      </Field>
      <Field label={t('automations.fields.offset_minutes')} hint={t('automations.offset_hint')} issues={at('offset_minutes')}>
        <input type="number" min="-720" max="720" step="1" value={num(node, 'offset_minutes')} oninput={(e) => (node.offset_minutes = Number(e.currentTarget.value) || 0)} />
      </Field>
    </div>
  {:else if node.type === 'interval'}
    <Field label={t('automations.fields.minutes')} issues={at('minutes')}>
      <input type="number" min="1" step="1" value={num(node, 'minutes')} oninput={(e) => (node.minutes = Number(e.currentTarget.value) || 0)} />
    </Field>
  {:else if node.type === 'mode'}
    <div class="ae-grid">
      <Field label={t('automations.fields.mode_id')} issues={at('mode_id')}>
        <select value={node.mode_id} onchange={(e) => (node.mode_id = e.currentTarget.value)}>
          <option value="">{t('automations.choose')}</option>
          {#each [...env.modes].sort((a, b) => a.name.localeCompare(b.name)) as m (m.id)}<option value={m.id}>{m.name}</option>{/each}
        </select>
      </Field>
      {#if mode?.kind === 'select'}
        <Field label={t('automations.fields.to_trigger')}>
          <select value={str(node, 'to')} onchange={(e) => { const v = e.currentTarget.value; if (v === '') delete node.to; else node.to = v; }}>
            <option value="">{t('automations.any')}</option>
            {#each mode.options as o (o)}<option value={o}>{o}</option>{/each}
          </select>
        </Field>
      {:else}
        <Field label={t('automations.fields.to_trigger')}>
          <select value={node.to === undefined ? '' : String(node.to)} onchange={(e) => { const v = e.currentTarget.value; if (v === '') delete node.to; else node.to = v === 'true'; }}>
            <option value="">{t('automations.any')}</option>
            <option value="true">{t('state.on')}</option>
            <option value="false">{t('state.off')}</option>
          </select>
        </Field>
      {/if}
    </div>
  {:else if node.type === 'presence'}
    <div class="ae-grid">
      <Field label={t('automations.fields.person_id')} issues={at('person_id')}>
        <select value={node.person_id} onchange={(e) => (node.person_id = e.currentTarget.value)}>
          <option value="anyone">{t('automations.anyone')}</option>
          {#each env.persons as p (p.id)}<option value={p.id}>{p.name}</option>{/each}
        </select>
      </Field>
      <Field label={t('automations.fields.to_presence')} issues={at('to')}>
        <select value={node.to} onchange={(e) => (node.to = e.currentTarget.value)}>
          <option value="present">{t('automations.present')}</option>
          <option value="absent">{t('automations.absent')}</option>
        </select>
      </Field>
    </div>
  {:else if node.type === 'availability'}
    <CapabilityPicker bind:value={() => str(node, 'capability_id'), (v) => (node.capability_id = v)} label={t('automations.fields.capability_id')} issues={at('capability_id')} />
    <Field label={t('automations.fields.to_availability')} issues={at('to')}>
      <select value={node.to} onchange={(e) => (node.to = e.currentTarget.value)}>
        <option value="unavailable">{t('automations.unavailable')}</option>
        <option value="available">{t('automations.available')}</option>
      </select>
    </Field>
    <DurationInput bind:seconds={() => num(node, 'for_seconds'), setFor} label={t('automations.fields.for_trigger')} hint={t('automations.availability_for_hint')} issues={at('for_seconds')} />
  {:else if node.type === 'timer_finished'}
    <TimerPicker bind:node {path} />
    <p class="meta">{t('automations.timer_finished_hint')}</p>
  {:else if node.type === 'health'}
    <Field label={t('automations.fields.kind')} issues={at('kind')}>
      <select value={node.kind} onchange={(e) => (node.kind = e.currentTarget.value)}>
        {#if !kind}<option value="">{t('automations.choose')}</option>{/if}
        <optgroup label={t('automations.health_device')}>
          {#each kinds.filter((k) => !isPlatformHealthKind(k)) as k (k)}<option value={k}>{healthKindLabel(k)}</option>{/each}
        </optgroup>
        {#if env.ownerIsAdmin}
          <optgroup label={t('automations.health_platform')}>
            {#each kinds.filter(isPlatformHealthKind) as k (k)}<option value={k}>{healthKindLabel(k)}</option>{/each}
          </optgroup>
        {:else if kind && isPlatformHealthKind(kind)}
          <option value={kind}>{healthKindLabel(kind)}</option>
        {/if}
      </select>
    </Field>
    {#if !env.ownerIsAdmin}<p class="meta">{t('automations.health_admin_only')}</p>{/if}
    <DurationInput bind:seconds={() => num(node, 'for_seconds'), setFor} label={t('automations.fields.for_trigger')} hint={t('automations.health_for_hint')} issues={at('for_seconds')} />
    <details class="ae-adv" open={!!node.capability_id || !!node.plugin_id}>
      <summary>{t('automations.health_filter')}</summary>
      <div class="ae-grid">
        <CapabilityPicker bind:value={() => str(node, 'capability_id'), (v) => { if (v) node.capability_id = v; else delete node.capability_id; }} optional label={t('automations.fields.capability_id')} issues={at('capability_id')} />
        {#if env.ownerIsAdmin}
          <Field label={t('automations.fields.plugin_id')} issues={at('plugin_id')}>
            <input value={str(node, 'plugin_id')} oninput={(e) => { const v = e.currentTarget.value.trim(); if (v) node.plugin_id = v; else delete node.plugin_id; }} autocomplete="off" />
          </Field>
        {/if}
      </div>
    </details>
  {:else if isTask}
    <div class="ae-grid">
      <Field label={t('automations.fields.list_id')} issues={at('list_id')}>
        <select value={taskList} onchange={(e) => setTaskList(e.currentTarget.value)}>
          <option value="">{t('automations.task_any_list')}</option>
          {#each env.taskLists as l (l.id)}<option value={l.id}>{l.name}</option>{/each}
          {#each missingIds(taskList ? [taskList] : [], env.taskLists) as id (id)}<option value={id}>{t('automations.unknown_option', { id })}</option>{/each}
        </select>
      </Field>
      {#if taskList || str(node, 'task_id')}
        <Field label={t('automations.fields.task_id')} issues={at('task_id')}>
          <select value={str(node, 'task_id')} onchange={(e) => setFilter('task_id', e.currentTarget.value)}>
            <option value="">{t('automations.task_any_task')}</option>
            {#each taskChoices as x (x.id)}<option value={x.id}>{x.title}</option>{/each}
            {#each missingIds(str(node, 'task_id') ? [str(node, 'task_id')] : [], taskChoices) as id (id)}<option value={id}>{t('automations.unknown_option', { id })}</option>{/each}
          </select>
        </Field>
      {/if}
      <Field label={t('automations.fields.person_on_duty')} issues={at('person_id')}>
        <select value={str(node, 'person_id')} onchange={(e) => setFilter('person_id', e.currentTarget.value)}>
          <option value="">{t('automations.task_any_person')}</option>
          {#each env.assignableUsers as u (u.id)}<option value={u.id}>{u.display_name}</option>{/each}
          {#each missingIds(str(node, 'person_id') ? [str(node, 'person_id')] : [], env.assignableUsers) as id (id)}<option value={id}>{t('automations.unknown_option', { id })}</option>{/each}
        </select>
      </Field>
    </div>
    <p class="meta">{t(node.type === 'task_due' ? 'automations.task_due_hint' : 'automations.task_completed_hint')}</p>
  {:else if node.type === 'calendar_event'}
    <div class="ae-grid">
      <Field label={t('automations.fields.edge')} issues={at('edge')}>
        <select value={str(node, 'edge') || 'start'} onchange={(e) => (node.edge = e.currentTarget.value)}>
          <option value="start">{t('automations.calendar_edge.start')}</option>
          <option value="end">{t('automations.calendar_edge.end')}</option>
        </select>
      </Field>
      <Field label={t('automations.fields.offset_min')} hint={t('automations.calendar_offset_hint')} issues={at('offset_min')}>
        <input type="number" min={-CALENDAR_OFFSET_MAX} max={CALENDAR_OFFSET_MAX} step="1" value={num(node, 'offset_min')} oninput={(e) => (node.offset_min = Math.trunc(Number(e.currentTarget.value)) || 0)} />
      </Field>
    </div>
    <CalendarFilter bind:node {path} />
    <p class="meta" data-testid="calendar-preview">{calendarEventPreview(env.refs, node)}</p>
    <p class="meta">{t('automations.calendar_event_hint')}</p>
  {/if}

  {#if !bare}
    <details class="ae-adv" open={!!str(node, 'id')}>
      <summary>{t('automations.advanced')}</summary>
      <Field label={t('automations.fields.id')} hint={t('automations.trigger_id_hint')} issues={at('id')}>
        <input
          value={str(node, 'id')}
          maxlength={TRIGGER_ID_MAX}
          autocomplete="off"
          oninput={(e) => {
            const v = e.currentTarget.value;
            if (v) node.id = v;
            else delete node.id;
          }}
        />
      </Field>
    </details>
  {/if}
</div>

<style>
  .times {
    align-items: center;
  }
  .time-row {
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
  }
  .times .error {
    flex-basis: 100%;
  }
</style>
