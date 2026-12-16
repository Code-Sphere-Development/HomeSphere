<script lang="ts">
  import { t } from '$lib/i18n';
  import { stringAttr } from '$lib/media';
  import { textBounds } from '$lib/text';
  import { valueLabel } from '$lib/widgets/builtin/describe';
  import {
    paramsFor,
    commandLabel,
    hasIssueIn,
    issuesAt,
    list,
    missingIds,
    newNode,
    num,
    str,
    strings,
    type Node
  } from '$lib/automations';
  import ActionList from './ActionList.svelte';
  import AutomationPicker from './AutomationPicker.svelte';
  import PlaceholderHelp from './PlaceholderHelp.svelte';
  import RoomPicker from './RoomPicker.svelte';
  import TimerPicker from './TimerPicker.svelte';
  import CapabilityPicker from './CapabilityPicker.svelte';
  import ConditionEditor from './ConditionEditor.svelte';
  import DurationInput from './DurationInput.svelte';
  import Field from './Field.svelte';
  import ScriptField from './ScriptField.svelte';
  import { getEnv } from './env.svelte';
  import { ACTION_TYPES, BRIGHTNESS_STEP_MAX, LIGHT_COMMANDS, MQTT_TOPIC_MAX, TIMER_ACTIONS, TASK_DUE_DAYS_MAX, TASK_NOTES_MAX, TASK_TITLE_MAX } from '$lib/automations';

  /**
   * One action. The type decides the fields; if/choose hold lists of actions of
   * their own. Edits go into the node in place, so fields the form does not show
   * (a notify action's recipients.all_users, trigger_capability …) are kept.
   */
  let {
    node = $bindable(),
    path,
    depth = 1,
    onremove,
    onmove,
    first = false,
    last = false,
    lockType = false
  }: {
    node: Node;
    path: string;
    depth?: number;
    onremove?: () => void;
    onmove?: (dir: -1 | 1) => void;
    first?: boolean;
    last?: boolean;
    /** A state rule's target: always a command, no type choice. */
    lockType?: boolean;
  } = $props();

  const env = getEnv();
  const at = (f: string) => issuesAt(env.issues, path, f);
  const cap = $derived(env.cap(node.capability_id));
  // A command on all lights of a room (area_id instead of capability_id).
  const room = $derived(typeof node.area_id === 'string');
  const commandChoices = $derived<string[]>(room ? [...LIGHT_COMMANDS] : (cap?.commands ?? []));
  const params = $derived(paramsFor(str(node, 'name'), room ? 'light' : cap?.type));
  const args = $derived((node.args && typeof node.args === 'object' ? node.args : {}) as Record<string, unknown>);
  const mode = $derived(env.modes.find((m) => m.id === node.mode_id));
  const recipients = $derived((node.recipients ?? {}) as Record<string, unknown>);
  const noRecipients = $derived(
    node.type === 'notify' &&
      !(
        recipients.admins === true ||
        recipients.all_users === true ||
        strings(recipients, 'user_ids').length ||
        strings(recipients, 'role_ids').length ||
        strings(recipients, 'group_ids').length
      )
  );

  const setType = (e: Event) => {
    dueMode = null;
    node = newNode('action', (e.currentTarget as HTMLSelectElement).value);
  };

  /** The values a parameter may take, when they are a known list (empty: free input). */
  function paramOptions(p: { name: string; enum?: string[] }, c: typeof cap): string[] {
    if (p.enum) return p.enum;
    if (p.name === 'option') return (c?.attributes.options as string[] | undefined) ?? [];
    if (p.name === 'mode') return (c?.attributes.modes as string[] | undefined) ?? [];
    if (c && p.name === 'source') return stringAttr(c, 'source_list');
    if (c && p.name === 'key') return stringAttr(c, 'keys');
    return [];
  }

  /** Switches a command or brightness step between one device (or group) and all lights of a room. */
  function setTargetKind(kind: string) {
    if (kind === 'room') {
      delete node.capability_id;
      node.area_id = '';
      if (node.type === 'command' && !(LIGHT_COMMANDS as readonly string[]).includes(str(node, 'name'))) {
        node.name = 'turn_on';
        delete node.args;
      }
    } else {
      delete node.area_id;
      node.capability_id = '';
      if (node.type === 'command') {
        node.name = '';
        delete node.args;
      }
    }
  }
  function setStep(raw: string) {
    const n = Math.trunc(Number(raw));
    if (raw.trim() === '' || !Number.isFinite(n)) return;
    node.step = Math.max(-BRIGHTNESS_STEP_MAX, Math.min(BRIGHTNESS_STEP_MAX, n));
  }
  function setCommand(e: Event) {
    node.name = (e.currentTarget as HTMLSelectElement).value;
    delete node.args;
  }
  function setCapability(id: string) {
    node.capability_id = id;
    const next = env.cap(id);
    if (!next?.commands.includes(str(node, 'name'))) {
      node.name = next?.commands[0] ?? '';
      delete node.args;
    }
  }
  function setArg(name: string, v: unknown) {
    const a = { ...args };
    if (v === undefined || v === '') delete a[name];
    else a[name] = v;
    if (Object.keys(a).length) node.args = a;
    else delete node.args;
  }
  function flag(k: string, on: boolean) {
    if (on) node[k] = true;
    else delete node[k];
  }
  function setRecipients(k: string, v: unknown) {
    const r = { ...recipients };
    if (v === false || (Array.isArray(v) && v.length === 0)) delete r[k];
    else r[k] = v;
    node.recipients = r;
  }
  const selected = (e: Event) => [...(e.currentTarget as HTMLSelectElement).selectedOptions].map((o) => o.value);
  const modeValueChoice = (e: Event) => {
    const v = (e.currentTarget as HTMLSelectElement).value;
    node.value = mode?.kind === 'select' ? v : v === 'true';
  };
  const options = $derived(list(node, 'options') as unknown as { condition: Node | null; actions: Node[] }[]);
  function addOption() {
    node.options = [...options, { condition: newNode('condition', 'state'), actions: [newNode('action', 'stop')] }];
  }
  const removeOption = (i: number) => (node.options = options.filter((_, k) => k !== i));
  const addElse = () => (node.else = [newNode('action', 'stop')]);
  const addDefault = () => (node.default = [newNode('action', 'stop')]);
  /** Appends a placeholder to a text of the node (the field has no cursor to speak of once the button is pressed). */
  function insertPlaceholder(field: string, p: string) {
    const text = str(node, field);
    node[field] = text && !text.endsWith(' ') ? `${text} ${p}` : `${text}${p}`;
  }
  const levelOf = (e: Event) => (node.level = (e.currentTarget as HTMLSelectElement).value);
  const awaitContinue = $derived(node.continue_on_timeout !== false);
  // task_create: due "none" (no due_in_days), "today" (0) or "in" N days. The
  // choice is kept locally once made, so editing the day count never flips it.
  let dueMode = $state<'none' | 'today' | 'in' | null>(null);
  const dueChoice = $derived(dueMode ?? (typeof node.due_in_days !== 'number' ? 'none' : node.due_in_days === 0 ? 'today' : 'in'));
  function setDue(choice: string) {
    dueMode = choice as 'none' | 'today' | 'in';
    if (choice === 'none') delete node.due_in_days;
    else node.due_in_days = choice === 'today' ? 0 : Math.max(1, num(node, 'due_in_days'));
  }
  /** The day count of "in N days": an empty or unreadable field writes nothing; at least 1, at most the maximum. */
  function setDueDays(raw: string) {
    const n = Math.trunc(Number(raw));
    if (raw.trim() === '' || !Number.isFinite(n)) return;
    node.due_in_days = Math.min(TASK_DUE_DAYS_MAX, Math.max(1, n));
  }
  function setTimerAction(a: string) {
    node.action = a;
    if (a !== 'start') delete node.seconds;
  }
  function setOptional(k: string, v: string) {
    if (v) node[k] = v;
    else delete node[k];
  }
</script>

<div class="ae-node" class:ae-bare={lockType} class:ae-bad={hasIssueIn(env.issues, path)} data-testid="action">
  {#if !lockType}<div class="ae-head">
    <select value={node.type} onchange={setType} aria-label={t('automations.type')}>
      {#each ACTION_TYPES as ty (ty)}<option value={ty}>{t(`automations.action_types.${ty}`)}</option>{/each}
    </select>
    {#each at('') as i (i.code)}<span class="error" role="alert">{t(`automations.errors.${i.code}`, { field: '' })}</span>{/each}
    <span class="ae-spacer"></span>
    <span class="ae-tools">
      {#if onmove}
        <button type="button" class="secondary" disabled={first} onclick={() => onmove(-1)} aria-label={t('automations.move_up')}>↑</button>
        <button type="button" class="secondary" disabled={last} onclick={() => onmove(1)} aria-label={t('automations.move_down')}>↓</button>
      {/if}
      {#if onremove}<button type="button" class="secondary" onclick={onremove} aria-label={t('automations.remove')}>✕</button>{/if}
    </span>
  </div>{/if}

  {#if node.type === 'command'}
    <div class="ae-grid">
      <Field label={t('automations.fields.target')}>
        <select value={room ? 'room' : 'device'} onchange={(e) => setTargetKind(e.currentTarget.value)}>
          <option value="device">{t('automations.target.device')}</option>
          <option value="room">{t('automations.target.room_lights')}</option>
        </select>
      </Field>
      {#if room}
        <RoomPicker bind:node {path} />
      {:else}
        <CapabilityPicker bind:value={() => str(node, 'capability_id'), setCapability} label={t('automations.fields.capability_id')} accept={(c) => c.commands.length > 0} issues={at('capability_id')} />
      {/if}
      <Field label={t('automations.fields.name')} issues={at('name')}>
        <select value={str(node, 'name')} onchange={setCommand}>
          {#if !str(node, 'name')}<option value="">{t('automations.choose')}</option>{/if}
          {#if str(node, 'name') && !commandChoices.includes(str(node, 'name'))}<option value={str(node, 'name')}>{commandLabel(str(node, 'name'), room ? undefined : cap)}</option>{/if}
          {#each commandChoices as c (c)}<option value={c}>{commandLabel(c, room ? undefined : cap)}</option>{/each}
        </select>
      </Field>
      {#each params as p (p.name)}
        {@const options = paramOptions(p, cap)}
        <Field label={t(`automations.params.${p.name}`)} issues={at(`args.${p.name}`)}>
          {#if options.length}
            <select value={String(args[p.name] ?? '')} onchange={(e) => setArg(p.name, e.currentTarget.value)}>
              <option value="">{t('automations.choose')}</option>
              {#each options as o (o)}<option value={o}>{(cap && valueLabel(cap, o, p.name === 'mode' ? 'mode_labels' : 'value_labels')) || o}</option>{/each}
            </select>
          {:else if p.kind === 'bool'}
            <select value={args[p.name] === undefined ? '' : String(args[p.name])} onchange={(e) => setArg(p.name, e.currentTarget.value === '' ? undefined : e.currentTarget.value === 'true')}>
              <option value="">{t('automations.choose')}</option>
              <option value="true">{t('automations.values.yes')}</option>
              <option value="false">{t('automations.values.no')}</option>
            </select>
          {:else if p.kind === 'text'}
            <input value={String(args[p.name] ?? '')} oninput={(e) => setArg(p.name, e.currentTarget.value)} maxlength={textBounds(cap?.attributes ?? {}).max} autocomplete="off" />
          {:else if p.kind === 'color'}
            <input type="color" value={String(args[p.name] ?? '#ffffff')} oninput={(e) => setArg(p.name, e.currentTarget.value)} />
          {:else if p.kind === 'number'}
            <input type="number" step="any" min={p.min} max={p.max} value={args[p.name] === undefined ? '' : Number(args[p.name])} oninput={(e) => setArg(p.name, e.currentTarget.value === '' ? undefined : Number(e.currentTarget.value))} />
          {:else}
            <input value={String(args[p.name] ?? '')} oninput={(e) => setArg(p.name, e.currentTarget.value)} autocomplete="off" />
          {/if}
        </Field>
      {/each}
    </div>
    {#if cap?.require_pin}
      <p class="error" role="note">{t('automations.pin_protected')}</p>
    {:else if cap?.security_relevant && !env.allowSecurity}
      <p class="meta warn" role="note">{t('automations.security_needed')}</p>
    {/if}
    <label class="field inline"><input type="checkbox" checked={node.continue_on_error === true} onchange={(e) => flag('continue_on_error', e.currentTarget.checked)} /> {t('automations.continue_on_error')}</label>
  {:else if node.type === 'set_mode'}
    <div class="ae-grid">
      <Field label={t('automations.fields.mode_id')} issues={at('mode_id')}>
        <select value={node.mode_id} onchange={(e) => (node.mode_id = e.currentTarget.value)}>
          <option value="">{t('automations.choose')}</option>
          {#each [...env.modes].sort((a, b) => a.name.localeCompare(b.name)) as m (m.id)}<option value={m.id}>{m.name}</option>{/each}
        </select>
      </Field>
      <Field label={t('automations.fields.value')} issues={at('value')}>
        {#if mode?.kind === 'select'}
          <select value={str(node, 'value')} onchange={modeValueChoice}>
            <option value="">{t('automations.choose')}</option>
            {#each mode.options as o (o)}<option value={o}>{o}</option>{/each}
          </select>
        {:else}
          <select value={node.value === undefined ? '' : String(node.value)} onchange={modeValueChoice}>
            {#if node.value === undefined}<option value="">{t('automations.choose')}</option>{/if}
            <option value="true">{t('state.on')}</option>
            <option value="false">{t('state.off')}</option>
          </select>
        {/if}
      </Field>
    </div>
    <label class="field inline"><input type="checkbox" checked={node.continue_on_error === true} onchange={(e) => flag('continue_on_error', e.currentTarget.checked)} /> {t('automations.continue_on_error')}</label>
  {:else if node.type === 'notify'}
    <div class="ae-grid">
      <Field label={t('automations.fields.level')}>
        <select value={str(node, 'level')} onchange={levelOf}>
          {#each ['info', 'warning', 'critical'] as l (l)}<option value={l}>{t(`notify.level.${l}`)}</option>{/each}
        </select>
      </Field>
      <Field label={t('automations.fields.title')} issues={at('title')}><input bind:value={node.title} autocomplete="off" /></Field>
    </div>
    <Field label={t('automations.fields.body')} hint={t('automations.notify_body_hint')} issues={at('body')}><textarea rows="2" bind:value={node.body}></textarea></Field>
    <PlaceholderHelp oninsert={(p) => insertPlaceholder('body', p)} />
    <fieldset class="choices">
      <legend>{t('automations.fields.recipients')}</legend>
      <label><input type="checkbox" checked={recipients.admins === true} onchange={(e) => setRecipients('admins', e.currentTarget.checked)} /> {t('automations.recipients_admins')}</label>
      <label><input type="checkbox" checked={recipients.all_users === true} onchange={(e) => setRecipients('all_users', e.currentTarget.checked)} /> {t('automations.recipients_all')}</label>
    </fieldset>
    <div class="ae-grid">
      <Field label={t('automations.recipients_users')}>
        <select multiple size="4" onchange={(e) => setRecipients('user_ids', selected(e))}>
          {#each [...env.users].sort((a, b) => a.display_name.localeCompare(b.display_name)) as u (u.id)}
            <option value={u.id} selected={strings(recipients, 'user_ids').includes(u.id)}>{u.display_name}</option>
          {/each}
          {#each missingIds(strings(recipients, 'user_ids'), env.users) as id (id)}
            <option value={id} selected>{t('automations.unknown_option', { id })}</option>
          {/each}
        </select>
      </Field>
      <Field label={t('automations.recipients_roles')}>
        <select multiple size="4" onchange={(e) => setRecipients('role_ids', selected(e))}>
          {#each [...env.roles].sort((a, b) => a.name.localeCompare(b.name)) as r (r.id)}
            <option value={r.id} selected={strings(recipients, 'role_ids').includes(r.id)}>{r.name}</option>
          {/each}
          {#each missingIds(strings(recipients, 'role_ids'), env.roles) as id (id)}
            <option value={id} selected>{t('automations.unknown_option', { id })}</option>
          {/each}
        </select>
      </Field>
    </div>
    <Field label={t('automations.recipients_groups')} hint={t('automations.recipients_groups_hint')}>
      <select multiple size="3" onchange={(e) => setRecipients('group_ids', selected(e))}>
        {#each env.notifyGroups as g (g.id)}
          <option value={g.id} selected={strings(recipients, 'group_ids').includes(g.id)}>{g.name}</option>
        {/each}
        {#each missingIds(strings(recipients, 'group_ids'), env.notifyGroups) as id (id)}
          <option value={id} selected>{t('automations.unknown_option', { id })}</option>
        {/each}
      </select>
    </Field>
    {#if noRecipients}<p class="meta warn" role="note">{t('automations.no_recipients')}</p>{/if}
    {#if env.notifyChannels.length > 0}
      <fieldset class="choices">
        <legend>{t('automations.fields.channels')}</legend>
        <p class="meta">{t('automations.channels_hint')}</p>
        {#each env.notifyChannels as c (c)}
          <label
            ><input
              type="checkbox"
              checked={strings(node, 'channels').includes(c)}
              onchange={(e) => {
                const next = e.currentTarget.checked ? [...strings(node, 'channels'), c].sort() : strings(node, 'channels').filter((x) => x !== c);
                if (next.length) node.channels = next;
                else delete node.channels;
              }}
            />
            {t(`automations.channel_names.${c}`) === `automations.channel_names.${c}` ? c : t(`automations.channel_names.${c}`)}</label
          >
        {/each}
      </fieldset>
    {/if}
    <details class="ae-adv" open={node.trigger_capability === true || list(node, 'capability_ids').length > 0 || !!node.key}>
      <summary>{t('automations.advanced')}</summary>
      <label class="field inline"><input type="checkbox" checked={node.trigger_capability === true} onchange={(e) => flag('trigger_capability', e.currentTarget.checked)} /> {t('automations.trigger_capability')}</label>
      <p class="meta">{t('automations.trigger_capability_hint')}</p>
      <Field label={t('automations.fields.capability_ids')} hint={t('automations.capability_ids_hint')}>
        <select multiple size="4" onchange={(e) => { const v = selected(e); if (v.length) node.capability_ids = v; else delete node.capability_ids; }}>
          {#each [...env.caps].sort((a, b) => a.label.localeCompare(b.label)) as c (c.id)}
            <option value={c.id} selected={strings(node, 'capability_ids').includes(c.id)}>{c.label}</option>
          {/each}
          {#each missingIds(strings(node, 'capability_ids'), env.caps) as id (id)}
            <option value={id} selected>{t('automations.unknown_option', { id })}</option>
          {/each}
        </select>
      </Field>
      <Field label={t('automations.fields.key')} hint={t('automations.notify_key_hint')}>
        <input value={str(node, 'key')} oninput={(e) => { if (e.currentTarget.value) node.key = e.currentTarget.value; else delete node.key; }} autocomplete="off" />
      </Field>
    </details>
  {:else if node.type === 'delay'}
    <DurationInput bind:seconds={() => num(node, 'seconds'), (v) => (node.seconds = v)} label={t('automations.fields.seconds')} issues={at('seconds')} />
  {:else if node.type === 'wait'}
    <div class="ae-sub">
      <h4>{t('automations.wait_for')}</h4>
      <ConditionEditor bind:node={node.until} path="{path}.until" depth={depth + 1} awaitTriggers />
    </div>
    <div class="ae-grid">
      <DurationInput bind:seconds={() => num(node, 'timeout_seconds'), (v) => (node.timeout_seconds = v)} label={t('automations.fields.timeout_seconds')} hint={t('automations.timeout_hint')} issues={at('timeout_seconds')} />
      <label class="field inline"><input type="checkbox" checked={awaitContinue} onchange={(e) => { if (e.currentTarget.checked) delete node.continue_on_timeout; else node.continue_on_timeout = false; }} /> {t('automations.continue_on_timeout')}</label>
    </div>
  {:else if node.type === 'if'}
    <div class="ae-sub">
      <h4>{t('automations.if_condition')}</h4>
      <ConditionEditor bind:node={node.condition} path="{path}.condition" depth={depth + 1} />
    </div>
    <div class="ae-sub">
      <h4>{t('automations.then')}</h4>
      <ActionList bind:actions={node.then} path="{path}.then" depth={depth + 1} />
      {#each at('then') as i (i.code)}<span class="error" role="alert">{t(`automations.errors.${i.code}`, { field: t('automations.then') })}</span>{/each}
    </div>
    <div class="ae-sub">
      <h4>{t('automations.else')}</h4>
      {#if Array.isArray(node.else) && node.else.length > 0}
        <ActionList bind:actions={node.else} path="{path}.else" depth={depth + 1} />
      {:else}
        <button type="button" class="secondary" onclick={addElse}>+ {t('automations.add_else')}</button>
      {/if}
    </div>
  {:else if node.type === 'choose'}
    {#each options as _, i (i)}
      <div class="ae-node">
        <div class="ae-head">
          <strong>{t('automations.case', { n: i + 1 })}</strong><span class="ae-spacer"></span>
          {#if options.length > 1}<button type="button" class="secondary" onclick={() => removeOption(i)} aria-label={t('automations.remove')}>✕</button>{/if}
        </div>
        <div class="ae-sub">
          <h4>{t('automations.if_condition')}</h4>
          <ConditionEditor bind:node={node.options[i].condition} path="{path}.options[{i}].condition" depth={depth + 2} />
        </div>
        <div class="ae-sub">
          <h4>{t('automations.then')}</h4>
          <ActionList bind:actions={node.options[i].actions} path="{path}.options[{i}].actions" depth={depth + 2} />
        </div>
      </div>
    {/each}
    <button type="button" class="secondary" onclick={addOption}>+ {t('automations.add_case')}</button>
    <div class="ae-sub">
      <h4>{t('automations.default_branch')}</h4>
      {#if Array.isArray(node.default) && node.default.length > 0}
        <ActionList bind:actions={node.default} path="{path}.default" depth={depth + 1} />
      {:else}
        <button type="button" class="secondary" onclick={addDefault}>+ {t('automations.add_default')}</button>
      {/if}
    </div>
  {:else if node.type === 'script'}
    <ScriptField bind:source={() => str(node, 'source'), (v) => (node.source = v)} label={t('automations.fields.source')} issues={at('source')} />
  {:else if node.type === 'stop'}
    <p class="meta">{t('automations.stop_hint')}</p>
  {:else if node.type === 'mqtt_publish'}
    <div class="ae-grid">
      <Field label={t('automations.fields.topic')} hint={t('automations.mqtt_topic_hint')} issues={at('topic')}>
        <input value={str(node, 'topic')} oninput={(e) => (node.topic = e.currentTarget.value)} maxlength={MQTT_TOPIC_MAX} autocomplete="off" placeholder="home/livingroom/light" />
      </Field>
      <Field label={t('automations.fields.qos')} issues={at('qos')}>
        <select value={String(num(node, 'qos'))} onchange={(e) => { const v = Number(e.currentTarget.value); if (v) node.qos = v; else delete node.qos; }}>
          {#each [0, 1, 2] as q (q)}<option value={String(q)}>{t(`automations.qos.${q}`)}</option>{/each}
        </select>
      </Field>
      <Field label={t('automations.fields.format')} issues={at('format')}>
        <select value={str(node, 'format') || 'text'} onchange={(e) => { if (e.currentTarget.value === 'json') node.format = 'json'; else delete node.format; }}>
          <option value="text">{t('automations.format.text')}</option>
          <option value="json">{t('automations.format.json')}</option>
        </select>
      </Field>
    </div>
    <Field label={t('automations.fields.payload')} hint={t(str(node, 'format') === 'json' ? 'automations.mqtt_payload_json_hint' : 'automations.mqtt_payload_hint')} issues={at('payload')}>
      <textarea rows="3" value={str(node, 'payload')} oninput={(e) => (node.payload = e.currentTarget.value)}></textarea>
    </Field>
    <PlaceholderHelp oninsert={(p) => insertPlaceholder('payload', p)} />
    <label class="field inline"><input type="checkbox" checked={node.retain === true} onchange={(e) => flag('retain', e.currentTarget.checked)} /> {t('automations.retain')}</label>
    <label class="field inline"><input type="checkbox" checked={node.continue_on_error === true} onchange={(e) => flag('continue_on_error', e.currentTarget.checked)} /> {t('automations.continue_on_error')}</label>
    {#if !env.allowSecurity}<p class="meta warn" role="note">{t('automations.security_needed')}</p>{/if}
    <p class="meta">{t('automations.mqtt_hint')}</p>
  {:else if node.type === 'brightness_step'}
    <div class="ae-grid">
      <Field label={t('automations.fields.target')}>
        <select value={room ? 'room' : 'device'} onchange={(e) => setTargetKind(e.currentTarget.value)}>
          <option value="device">{t('automations.target.lights')}</option>
          <option value="room">{t('automations.target.room_lights')}</option>
        </select>
      </Field>
      {#if room}
        <RoomPicker bind:node {path} />
      {:else}
        <CapabilityPicker bind:value={() => str(node, 'capability_id'), (v) => (node.capability_id = v)} label={t('automations.fields.capability_id')} types={['light']} issues={at('capability_id')} />
      {/if}
      <Field label={t('automations.fields.step')} hint={t('automations.step_hint')} issues={at('step')}>
        <input type="number" min={-BRIGHTNESS_STEP_MAX} max={BRIGHTNESS_STEP_MAX} step="1" value={num(node, 'step')} oninput={(e) => setStep(e.currentTarget.value)} />
      </Field>
    </div>
    {#if cap?.require_pin}
      <p class="error" role="note">{t('automations.pin_protected')}</p>
    {:else if cap?.security_relevant && !env.allowSecurity}
      <p class="meta warn" role="note">{t('automations.security_needed')}</p>
    {/if}
    <label class="field inline"><input type="checkbox" checked={node.continue_on_error === true} onchange={(e) => flag('continue_on_error', e.currentTarget.checked)} /> {t('automations.continue_on_error')}</label>
    <p class="meta">{t('automations.brightness_step_hint')}</p>
  {:else if node.type === 'timer'}
    <div class="ae-grid">
      <TimerPicker bind:node {path} />
      <Field label={t('automations.fields.action')} issues={at('action')}>
        <select value={str(node, 'action')} onchange={(e) => setTimerAction(e.currentTarget.value)}>
          {#each TIMER_ACTIONS as a (a)}<option value={a}>{t(`automations.timer_actions.${a}`)}</option>{/each}
        </select>
      </Field>
    </div>
    {#if str(node, 'action') === 'start'}
      <DurationInput bind:seconds={() => num(node, 'seconds'), (v) => (v > 0 ? (node.seconds = v) : delete node.seconds)} label={t('automations.fields.timer_duration')} parts hint={t('automations.timer_duration_hint')} issues={at('seconds')} />
    {/if}
    <label class="field inline"><input type="checkbox" checked={node.continue_on_error === true} onchange={(e) => flag('continue_on_error', e.currentTarget.checked)} /> {t('automations.continue_on_error')}</label>
    <p class="meta">{t('automations.timer_action_hint')}</p>
  {:else if node.type === 'automation'}
    <AutomationPicker bind:node {path} action />
    <label class="field inline"><input type="checkbox" checked={node.continue_on_error === true} onchange={(e) => flag('continue_on_error', e.currentTarget.checked)} /> {t('automations.continue_on_error')}</label>
    <p class="meta">{t('automations.switch_hint')}</p>
  {:else if node.type === 'task_create'}
    <div class="ae-grid">
      <Field label={t('automations.fields.list_id')} issues={at('list_id')}>
        <select value={str(node, 'list_id')} onchange={(e) => (node.list_id = e.currentTarget.value)}>
          <option value="">{t('automations.choose')}</option>
          {#each env.taskLists as l (l.id)}<option value={l.id}>{l.name}</option>{/each}
          {#each missingIds(str(node, 'list_id') ? [str(node, 'list_id')] : [], env.taskLists) as id (id)}<option value={id}>{t('automations.unknown_option', { id })}</option>{/each}
        </select>
      </Field>
      <Field label={t('automations.fields.task_title')} issues={at('title')}>
        <input value={str(node, 'title')} oninput={(e) => (node.title = e.currentTarget.value)} maxlength={TASK_TITLE_MAX} autocomplete="off" />
      </Field>
    </div>
    <Field label={t('automations.fields.notes')} issues={at('notes')}>
      <textarea rows="2" value={str(node, 'notes')} oninput={(e) => setOptional('notes', e.currentTarget.value)} maxlength={TASK_NOTES_MAX}></textarea>
    </Field>
    <div class="ae-grid">
      <Field label={t('automations.fields.due_in_days')} issues={at('due_in_days')}>
        <select value={dueChoice} onchange={(e) => setDue(e.currentTarget.value)}>
          <option value="none">{t('automations.task_due_none')}</option>
          <option value="today">{t('automations.task_due_today')}</option>
          <option value="in">{t('automations.task_due_in')}</option>
        </select>
      </Field>
      {#if dueChoice === 'in'}
        <Field label={t('automations.fields.due_days')}>
          <input type="number" min="1" max={TASK_DUE_DAYS_MAX} step="1" value={num(node, 'due_in_days')} oninput={(e) => setDueDays(e.currentTarget.value)} />
        </Field>
      {/if}
      <Field label={t('automations.fields.assignee')} issues={at('person_id')}>
        <select value={str(node, 'person_id')} onchange={(e) => setOptional('person_id', e.currentTarget.value)}>
          <option value="">{t('automations.task_nobody')}</option>
          {#each env.assignableUsers as u (u.id)}<option value={u.id}>{u.display_name}</option>{/each}
          {#each missingIds(str(node, 'person_id') ? [str(node, 'person_id')] : [], env.assignableUsers) as id (id)}<option value={id}>{t('automations.unknown_option', { id })}</option>{/each}
        </select>
      </Field>
    </div>
    <p class="meta">{t('automations.task_create_hint')}</p>
  {/if}
</div>
