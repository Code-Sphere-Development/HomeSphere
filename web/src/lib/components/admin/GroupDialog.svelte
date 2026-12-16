<script lang="ts">
  import { tick } from 'svelte';
  import { label } from '$lib/admin/format';
  import { kindsKey, kindsOf, KIND_ORDER, optionKind, roomSummary, memberLabels, type GroupValues, type MemberDevice, type MemberKind } from '$lib/admin/groupmembers';
  import { displayTypesFor, type AdminArea } from '$lib/admin/types';
  import { t } from '$lib/i18n';
  import { iconPath } from '$lib/icons';
  import type { Floor } from '$lib/floors';
  import AreaOptions from '$lib/components/AreaOptions.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import Icon from '$lib/components/Icon.svelte';
  import GroupMemberPicker from '$lib/components/admin/GroupMemberPicker.svelte';

  /**
   * Create or edit a group. Creating takes two steps in the same dialog: what
   * is grouped (lights, switches & outlets, windows & doors), with name and
   * room; then the members. Editing opens the members step directly; the
   * kind of an existing group is only shown (a mixed group of lights and
   * switches keeps showing both).
   */
  let { initial, choices, areas, floors, busy, error, onsave, oncancel }: { initial: GroupValues; choices: MemberDevice[]; areas: AdminArea[]; floors: Floor[]; busy: boolean; error: string; onsave: (v: GroupValues) => void; oncancel: () => void } = $props();

  const KIND_ICON: Record<MemberKind, string> = { light: 'light', switch: 'outlet', contact: 'window' };
  const COLLAPSED = 8;
  // The dialog starts from the values it is given; later changes of the props do not reset the form (the page re-creates it per group).
  // svelte-ignore state_referenced_locally
  const init = initial;
  const editing = init.id !== '';
  // svelte-ignore state_referenced_locally
  const existing = kindsOf(choices, init.member_ids);

  let step = $state<'kind' | 'members'>(editing ? 'members' : 'kind');
  let kind = $state<MemberKind>(existing.length === 1 ? existing[0] : 'light');
  let name = $state(init.name);
  let area_id = $state(init.area_id);
  let display_type = $state(init.display_type);
  let member_ids = $state<string[]>([...init.member_ids]);
  let expanded = $state(false);
  let wrap = $state<HTMLElement>();
  let kindsEl = $state<HTMLElement>();

  // An existing group shows the kinds it has; a new one the chosen kind.
  const kinds = $derived<MemberKind[]>(editing ? (existing.length > 0 ? existing : ['light']) : [kind]);
  const key = $derived(kindsKey(kinds));
  const contact = $derived(kinds.includes('contact'));
  const types = $derived(contact ? ['window', 'door'] : displayTypesFor('switch'));
  $effect(() => {
    if (display_type && !types.includes(display_type)) display_type = '';
  });

  const noun = (count: number) => t(`admin.groups.noun.${key}_${count === 1 ? 'one' : 'other'}`);
  const labels = $derived(memberLabels(choices, member_ids).map((m) => ({ ...m, label: m.known ? m.label : t('admin.groups.unknown', { id: m.id }) })));
  const shownChips = $derived(expanded ? labels : labels.slice(0, COLLAPSED));
  const rooms = $derived(roomSummary(choices, member_ids));
  const roomLine = $derived(rooms.map((r) => t('admin.groups.in_room', { count: r.count, room: r.area_name || t('devices.no_area') })).join(' · '));
  const nameOk = $derived(name.trim() !== '');
  const valid = $derived(nameOk && member_ids.length > 0);
  const missing = $derived(!nameOk && member_ids.length === 0 ? 'missing_both' : !nameOk ? 'missing_name' : 'missing_members');

  function toKind(e: Event) {
    e.preventDefault();
    if (!nameOk) return;
    // Members of another kind than the one chosen (after going back) cannot stay.
    const ok = new Set(choices.flatMap((d) => d.options.filter((o) => optionKind(o) === kind).map((o) => o.id)));
    member_ids = member_ids.filter((id) => ok.has(id));
    step = 'members';
    void tick().then(() => wrap?.querySelector<HTMLElement>('input[type="search"]')?.focus());
  }
  function back() {
    step = 'kind';
    void tick().then(() => kindsEl?.querySelector<HTMLElement>('input:checked')?.focus());
  }
  function submit(e: Event) {
    e.preventDefault();
    if (!valid || busy) return;
    onsave({ id: init.id, name: name.trim(), area_id, display_type, member_ids });
  }
</script>

<Dialog title={editing ? t('admin.groups.edit') : t('admin.groups.create')} {oncancel} wide={false} xwide={step === 'members'} fill={step === 'members'}>
  {#if step === 'kind'}
    <form id="group-kind-form" class="step" onsubmit={toKind}>
      <fieldset class="kinds" role="radiogroup" bind:this={kindsEl}>
        <legend>{t('admin.groups.step_kind')}</legend>
        <div class="tiles">
          {#each KIND_ORDER as k (k)}
            <label class="tile" class:on={kind === k}>
              <input type="radio" name="group-kind" class="sr" value={k} bind:group={kind} />
              <Icon path={iconPath(null, KIND_ICON[k])} size="1.75rem" />
              <span>{t(`admin.groups.kinds.${k}`)}</span>
            </label>
          {/each}
        </div>
      </fieldset>
      <p class="meta">{t('admin.groups.kind_help')}</p>
      <label class="field"><span>{t('admin.groups.name')}</span><input bind:value={name} required placeholder={t('admin.groups.name_placeholder')} aria-describedby={nameOk ? undefined : 'group-name-hint'} /></label>
      <label class="field">
        <span>{t('admin.groups.area_optional')}</span>
        <select bind:value={area_id}>
          <option value="">{t('devices.no_area')}</option>
          <AreaOptions {areas} {floors} />
        </select>
      </label>
      {#if !nameOk}<p class="meta" id="group-name-hint">{t('admin.groups.next_needs_name')}</p>{/if}
    </form>
  {:else}
    <div class="wrap" bind:this={wrap}>
      <form id="group-form" class="cols" onsubmit={submit}>
        <div class="side">
          <label class="field"><span>{t('admin.groups.name')}</span><input bind:value={name} required /></label>
          <label class="field">
            <span>{t('admin.devices.area')}</span>
            <select bind:value={area_id}>
              <option value="">{t('devices.no_area')}</option>
              <AreaOptions {areas} {floors} />
            </select>
          </label>
          <div class="art">
            <span class="meta">{t('admin.groups.kind')}</span>
            <span class="badge">
              {#each kinds as k (k)}<Icon path={iconPath(null, KIND_ICON[k])} size="1.1rem" />{/each}
              {t(`admin.groups.kinds.${key}`)}
            </span>
            {#if editing}<span class="meta">{t('admin.groups.kind_fixed')}</span>{/if}
          </div>
          <details class="adv">
            <summary>{t('admin.groups.advanced')}</summary>
            <label class="field">
              <span>{t('admin.groups.display_as')}</span>
              <select bind:value={display_type}>
                <option value="">{t('admin.groups.display_auto')}</option>
                {#each types as d (d)}<option value={d}>{label('display_types', d)}</option>{/each}
              </select>
            </label>
            {#if contact}<p class="meta">{t('admin.groups.display_contact_hint')}</p>{/if}
          </details>
          <section class="chosen" aria-label={t('admin.groups.members')}>
            <div class="chosen-head">
              <strong aria-live="polite">{t('admin.groups.selected', { count: member_ids.length })}</strong>
              {#if member_ids.length > 0}
                <button type="button" class="link" onclick={() => (member_ids = [])}>{t('admin.groups.clear_all')}</button>
              {/if}
            </div>
            {#if member_ids.length === 0}
              <p class="meta" id="group-members-hint">{t('admin.groups.members_required')}</p>
            {:else}
              <div class="chips">
                {#each shownChips as m (m.id)}
                  <button type="button" class="chip" class:unknown={!m.known} aria-label={t('admin.groups.remove', { name: m.label })} title={m.label} onclick={() => (member_ids = member_ids.filter((x) => x !== m.id))}>
                    <span class="chip-text">{m.label}</span> <span aria-hidden="true">×</span>
                  </button>
                {/each}
                {#if labels.length > COLLAPSED}
                  <button type="button" class="link" aria-expanded={expanded} onclick={() => (expanded = !expanded)}>
                    {expanded ? t('admin.groups.less') : t('admin.groups.more', { count: labels.length - COLLAPSED })}
                  </button>
                {/if}
              </div>
              {#if roomLine}<p class="meta">{roomLine}</p>{/if}
            {/if}
          </section>
        </div>
        <div class="main">
          <GroupMemberPicker {choices} {kinds} bind:selected={member_ids} />
        </div>
      </form>
    </div>
  {/if}
  {#snippet footer()}
    {#if step === 'kind'}
      <button type="button" class="secondary" onclick={oncancel}>{t('common.cancel')}</button>
      <button type="submit" form="group-kind-form" disabled={!nameOk}>{t('admin.groups.next')}</button>
    {:else}
      <p class="foot-info" class:bad={!!error} role={error ? 'alert' : undefined} id="group-save-hint">
        {#if error}{error}{:else if !valid}{t(`admin.groups.${missing}`)}{:else}{t('admin.groups.summary', { name: name.trim(), count: member_ids.length, what: noun(member_ids.length) })}{/if}
      </p>
      {#if !editing}<button type="button" class="secondary" onclick={back}>{t('admin.groups.back')}</button>{/if}
      <button type="button" class="secondary" onclick={oncancel}>{t('common.cancel')}</button>
      <button type="submit" form="group-form" disabled={busy || !valid} aria-describedby={valid ? undefined : 'group-save-hint'}>{t('common.save')}</button>
    {/if}
  {/snippet}
</Dialog>

<style>
  .step {
    display: grid;
    gap: var(--space-3);
  }
  .kinds {
    border: 0;
    margin: 0;
    padding: 0;
    min-width: 0;
  }
  .kinds legend {
    padding: 0;
    margin-block-end: var(--space-2);
    font-weight: 700;
  }
  .tiles {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: var(--space-2);
  }
  .tile {
    position: relative;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: var(--space-1);
    min-height: 5.5rem;
    padding: var(--space-3) var(--space-2);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    background: var(--color-surface-raised);
    text-align: center;
    font-size: var(--font-size-s);
    font-weight: 600;
    cursor: pointer;
    overflow-wrap: anywhere;
  }
  .tile:hover {
    border-color: color-mix(in srgb, var(--color-text) 30%, var(--color-border));
  }
  .tile.on {
    border-color: var(--color-accent);
    background: var(--color-accent-soft);
    color: var(--color-accent);
  }
  .tile:has(:focus-visible) {
    outline: 2px solid var(--color-focus);
    outline-offset: 2px;
  }
  .sr {
    position: absolute;
    opacity: 0;
    width: 1px;
    height: 1px;
    pointer-events: none;
  }
  @media (max-width: 380px) {
    .tile {
      min-height: 6.5rem;
      padding-inline: var(--space-1);
    }
  }

  /* Members step: the dialog body is a fixed frame; side and list scroll on their own. */
  .wrap {
    container: gdlg / inline-size;
    flex: 1 1 auto;
    min-height: 0;
    display: flex;
  }
  .cols {
    flex: 1 1 auto;
    min-width: 0;
    min-height: 0;
    display: grid;
    grid-template-columns: minmax(15rem, 1fr) minmax(18rem, 1.5fr);
    grid-template-rows: minmax(0, 1fr);
  }
  .side,
  .main {
    min-width: 0;
    min-height: 0;
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
    padding: var(--space-4) var(--space-5);
  }
  .side {
    overflow-y: auto;
    overscroll-behavior: contain;
    border-inline-end: 1px solid var(--color-border-subtle);
  }
  .art {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2);
  }
  .badge {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
    padding: 0.15rem 0.7rem;
    border-radius: 999px;
    background: var(--color-accent-soft);
    color: var(--color-accent);
    font-size: var(--font-size-s);
    font-weight: 600;
  }
  .adv summary {
    color: var(--color-accent);
    font-size: var(--font-size-s);
    font-weight: 600;
    cursor: pointer;
  }
  .adv .field {
    margin-block-start: var(--space-2);
  }
  .chosen-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-1);
    margin-block: var(--space-2);
  }
  .chip {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
    min-height: 1.75rem;
    padding: 0.15rem 0.7rem;
    border-radius: 999px;
    font-size: var(--font-size-s);
    max-width: 100%;
    text-align: start;
  }
  .chip-text {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .chip.unknown {
    font-style: italic;
  }
  .link {
    background: none;
    border: 0;
    padding: 0 var(--space-1);
    min-height: 2.75rem;
    color: var(--color-accent);
    text-decoration: underline;
    font-size: var(--font-size-s);
    font-weight: 600;
  }
  .foot-info {
    flex: 1 1 12rem;
    margin: 0;
    min-width: 0;
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
    overflow-wrap: anywhere;
  }
  /* Phone: the sum-up (or what is missing) on its own line, the three buttons in one row below. */
  @media (max-width: 600px) {
    .foot-info {
      flex-basis: 100%;
    }
  }
  .foot-info.bad {
    color: var(--color-problem);
    font-weight: 600;
  }

  /* One column (phone, narrow dialog): everything scrolls as a whole, the footer stays. */
  @container gdlg (max-width: 42rem) {
    .cols {
      display: block;
      overflow-y: auto;
      overscroll-behavior: contain;
    }
    .side {
      overflow: visible;
      border-inline-end: 0;
      padding-block-end: var(--space-2);
    }
    .main {
      padding-block-start: 0;
    }
    .side,
    .main {
      padding-inline: var(--space-4);
    }
    .chip {
      min-height: 2.75rem;
    }
  }
</style>
