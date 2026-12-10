<script lang="ts">
  import { t } from '$lib/i18n';
  import {
    AWAIT_TRIGGER_TYPES,
    CONDITION_TYPES,
    hasIssueIn,
    issuesAt,
    list,
    MAX_DEPTH,
    newNode,
    num,
    str,
    strings,
    TIMER_STATES,
    WEEKDAYS,
    type Node
  } from '$lib/automations';
  import AutomationPicker from './AutomationPicker.svelte';
  import TimerPicker from './TimerPicker.svelte';
  import CalendarFilter from './CalendarFilter.svelte';
  import Field from './Field.svelte';
  import ScriptField from './ScriptField.svelte';
  import StateFields from './StateFields.svelte';
  import TriggerEditor from './TriggerEditor.svelte';
  import ConditionEditor from './ConditionEditor.svelte';
  import { getEnv } from './env.svelte';

  /**
   * One condition: a leaf (state, mode, presence, time window, weekday, sun,
   * script) or and/or/not over more conditions. With `awaitTriggers` it also
   * offers the events a wait action can wait for.
   */
  let {
    node = $bindable(),
    path,
    depth = 1,
    awaitTriggers = false,
    onremove
  }: { node: Node; path: string; depth?: number; awaitTriggers?: boolean; onremove?: () => void } = $props();

  const env = getEnv();
  const at = (f: string) => issuesAt(env.issues, path, f);
  const compound = $derived(['and', 'or', 'not'].includes(node.type));
  const isTrigger = $derived((AWAIT_TRIGGER_TYPES as readonly string[]).includes(node.type) && !CONDITION_TYPES.includes(node.type as never));
  const items = $derived(list(node, 'items'));
  const mode = $derived(env.modes.find((m) => m.id === node.mode_id));
  const undetermined = $derived(node.on_undetermined === true ? 'true' : node.on_undetermined === false ? 'false' : '');
  const typeChoices = $derived(
    CONDITION_TYPES.filter((ty) => (depth < MAX_DEPTH || !['and', 'or', 'not'].includes(ty)) && (ty !== 'trigger' || env.ruleKind === 'event' || node.type === 'trigger'))
  );
  const pickedIds = $derived(strings(node, 'ids'));
  function toggleTriggerId(id: string, on: boolean) {
    const ids = pickedIds.filter((x) => x !== id);
    if (on) ids.push(id);
    // Keep the order the triggers have in the rule.
    node.ids = [...env.triggerIds.filter((x) => ids.includes(x)), ...ids.filter((x) => !env.triggerIds.includes(x))];
  }

  const setType = (e: Event) => {
    const ty = (e.currentTarget as HTMLSelectElement).value;
    node = newNode((AWAIT_TRIGGER_TYPES as readonly string[]).includes(ty) ? 'trigger' : 'condition', ty);
  };
  function toggleDay(d: string, on: boolean) {
    const days = strings(node, 'weekdays').filter((x) => x !== d);
    if (on) days.push(d);
    node.weekdays = WEEKDAYS.filter((x) => days.includes(x));
  }
  function setUndetermined(e: Event) {
    const v = (e.currentTarget as HTMLSelectElement).value;
    if (v === '') delete node.on_undetermined;
    else node.on_undetermined = v === 'true';
  }
  function addItem() {
    node.items = [...items, newNode('condition', 'state')];
  }
  function removeItem(i: number) {
    node.items = items.filter((_, k) => k !== i);
  }
</script>

<div class="ae-node" class:ae-bad={hasIssueIn(env.issues, path)} data-testid="condition">
  <div class="ae-head">
    <select value={node.type} onchange={setType} aria-label={t('automations.type')}>
      {#each typeChoices as ty (ty)}<option value={ty}>{t(`automations.condition_types.${ty}`)}</option>{/each}
      {#if awaitTriggers}
        <optgroup label={t('automations.await_events')}>
          {#each AWAIT_TRIGGER_TYPES as ty (ty)}<option value={ty}>{t(`automations.trigger_types.${ty}`)}</option>{/each}
        </optgroup>
      {/if}
    </select>
    {#each at('') as i (i.code)}<span class="error" role="alert">{t(`automations.errors.${i.code}`, { field: '' })}</span>{/each}
    <span class="ae-spacer"></span>
    {#if onremove}<button type="button" class="secondary" onclick={onremove} aria-label={t('automations.remove')}>✕</button>{/if}
  </div>

  {#if isTrigger}
    <TriggerEditor bind:node {path} types={[node.type]} bare />
  {:else if node.type === 'state'}
    <StateFields bind:node {path} trigger={false} />
  {:else if node.type === 'mode'}
    <div class="ae-grid">
      <Field label={t('automations.fields.mode_id')} issues={at('mode_id')}>
        <select value={node.mode_id} onchange={(e) => (node.mode_id = e.currentTarget.value)}>
          <option value="">{t('automations.choose')}</option>
          {#each [...env.modes].sort((a, b) => a.name.localeCompare(b.name)) as m (m.id)}<option value={m.id}>{m.name}</option>{/each}
        </select>
      </Field>
      {#if mode?.kind === 'select'}
        <Field label={t('automations.fields.to_cond')}>
          <select value={str(node, 'to')} onchange={(e) => { const v = e.currentTarget.value; if (v === '') delete node.to; else node.to = v; }}>
            <option value="">{t('automations.any')}</option>
            {#each mode.options as o (o)}<option value={o}>{o}</option>{/each}
          </select>
        </Field>
      {:else}
        <Field label={t('automations.fields.to_cond')}>
          <select value={node.to === undefined ? '' : String(node.to)} onchange={(e) => { const v = e.currentTarget.value; if (v === '') delete node.to; else node.to = v === 'true'; }}>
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
  {:else if node.type === 'time_window'}
    <div class="ae-grid">
      <Field label={t('automations.fields.from')} issues={at('')}><input type="time" bind:value={node.from} /></Field>
      <Field label={t('automations.fields.to_window')}><input type="time" bind:value={node.to} /></Field>
    </div>
    <p class="meta">{t('automations.window_hint')}</p>
  {:else if node.type === 'weekday'}
    <fieldset class="choices">
      <legend>{t('automations.fields.weekdays')}</legend>
      {#each WEEKDAYS as d (d)}
        <label><input type="checkbox" checked={strings(node, 'weekdays').includes(d)} onchange={(e) => toggleDay(d, e.currentTarget.checked)} /> {t(`automations.days_short.${d}`)}</label>
      {/each}
    </fieldset>
    {#each at('weekdays') as i (i.code)}<span class="error" role="alert">{t(`automations.errors.${i.code}`, { field: t('automations.fields.weekdays') })}</span>{/each}
  {:else if node.type === 'sun'}
    <div class="ae-grid">
      <Field label={t('automations.fields.event')} issues={at('event')}>
        <select value={node.event} onchange={(e) => (node.event = e.currentTarget.value)}>
          <option value="sunrise">{t('automations.sun.sunrise')}</option>
          <option value="sunset">{t('automations.sun.sunset')}</option>
        </select>
      </Field>
      <Field label={t('automations.fields.when')} issues={at('when')}>
        <select value={node.when} onchange={(e) => (node.when = e.currentTarget.value)}>
          <option value="before">{t('automations.before')}</option>
          <option value="after">{t('automations.after')}</option>
        </select>
      </Field>
      <Field label={t('automations.fields.offset_minutes')} hint={t('automations.offset_hint')} issues={at('offset_minutes')}>
        <input type="number" min="-720" max="720" step="1" value={num(node, 'offset_minutes')} oninput={(e) => (node.offset_minutes = Number(e.currentTarget.value) || 0)} />
      </Field>
    </div>
  {:else if node.type === 'script'}
    <ScriptField bind:source={() => str(node, 'source'), (v) => (node.source = v)} label={t('automations.fields.source_condition')} issues={at('source')} />
  {:else if node.type === 'timer'}
    <div class="ae-grid">
      <TimerPicker bind:node {path} />
      <Field label={t('automations.fields.to_cond')} issues={at('to')}>
        <select value={str(node, 'to')} onchange={(e) => (node.to = e.currentTarget.value)}>
          {#each TIMER_STATES as s (s)}<option value={s}>{t(`automations.timer_states.${s}`)}</option>{/each}
        </select>
      </Field>
    </div>
  {:else if node.type === 'automation_active'}
    <AutomationPicker bind:node {path} />
    <p class="meta">{t('automations.automation_active_hint')}</p>
  {:else if node.type === 'trigger'}
    <fieldset class="choices">
      <legend>{t('automations.fields.ids')}</legend>
      {#each env.triggerIds as id (id)}
        <label><input type="checkbox" checked={pickedIds.includes(id)} onchange={(e) => toggleTriggerId(id, e.currentTarget.checked)} /> {id}</label>
      {/each}
      {#each pickedIds.filter((id) => !env.triggerIds.includes(id)) as id (id)}
        <label><input type="checkbox" checked onchange={(e) => toggleTriggerId(id, e.currentTarget.checked)} /> {t('automations.unknown_option', { id })}</label>
      {/each}
    </fieldset>
    {#each at('ids') as i (i.code)}<span class="error" role="alert">{t(`automations.errors.${i.code}`, { field: t('automations.fields.ids') })}</span>{/each}
    {#if env.triggerIds.length === 0}<p class="meta">{t('automations.trigger_condition_empty')}</p>{/if}
    <p class="meta">{t('automations.trigger_condition_hint')}</p>
  {:else if node.type === 'calendar_active'}
    <CalendarFilter bind:node {path} />
    <p class="meta">{t('automations.calendar_active_hint')}</p>
  {:else if compound}
    <p class="meta">{t(`automations.compound_hint.${node.type}`)}</p>
    <div class="ae-list">
      {#each items as _, i (i)}
        <ConditionEditor bind:node={node.items[i]} path="{path}.items[{i}]" depth={depth + 1} onremove={node.type === 'not' || items.length > 1 ? () => removeItem(i) : undefined} />
      {/each}
    </div>
    {#if node.type !== 'not' && depth < MAX_DEPTH}<button type="button" class="secondary" onclick={addItem}>+ {t('automations.add_condition')}</button>{/if}
    {#each at('items') as i (i.code)}<span class="error" role="alert">{t(`automations.errors.${i.code}`, { field: t('automations.fields.items') })}</span>{/each}
  {/if}

  {#if ['state', 'mode', 'presence', 'timer'].includes(node.type)}
    <details class="ae-adv" open={node.on_undetermined !== undefined}>
      <summary>{t('automations.advanced')}</summary>
      <Field label={t('automations.fields.on_undetermined')} hint={t('automations.on_undetermined_hint')}>
        <select value={undetermined} onchange={setUndetermined}>
          <option value="">{t('automations.undetermined_default')}</option>
          <option value="true">{t('automations.undetermined_true')}</option>
          <option value="false">{t('automations.undetermined_false')}</option>
        </select>
      </Field>
    </details>
  {/if}
</div>
