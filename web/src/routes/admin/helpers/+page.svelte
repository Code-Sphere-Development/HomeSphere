<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import { listDevices, listUsers, type AdminDevice, type AdminUser } from '$lib/admin/types';
  import NumberHelpers from './NumberHelpers.svelte';
  import TimerHelpers from './TimerHelpers.svelte';
  import { displayName } from '$lib/text';

  interface Mode {
    id: string;
    name: string;
    kind: 'switch' | 'select';
    options: string[];
    on: boolean;
    option: string;
  }
  interface Form {
    id: string;
    name: string;
    kind: 'switch' | 'select';
    options: string; // one per line
    initial: string; // 'on' | 'off' for a switch, an option for a select ('' = first)
  }

  interface Person {
    id: string;
    name: string;
    user_id: string;
    debounce_seconds: number;
    sources: string[];
    present: boolean;
    uncertain: boolean;
  }
  let persons = $state<Person[]>([]);
  let users = $state<AdminUser[]>([]);
  let devices = $state<AdminDevice[]>([]);
  // Assigning a person without a user to a user (modal).
  let assign = $state<{ person: Person; user_id: string } | null>(null);
  let modes = $state<Mode[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let form = $state<Form | null>(null);
  const act = new Act();
  const confirm = new Confirmer();

  async function load() {
    try {
      modes = (await request<{ modes: Mode[] }>('GET', '/admin/modes')).modes;
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  async function loadPersons() {
    try {
      persons = (await request<{ persons: Person[] }>('GET', '/admin/persons')).persons;
    } catch (e) {
      loadError = errorMessage(e);
    }
  }
  onMount(async () => {
    await Promise.all([load(), loadPersons()]);
    try {
      [users, devices] = await Promise.all([listUsers(), listDevices()]);
    } catch (e) {
      loadError = errorMessage(e);
    }
  });

  // Persons without a user ("not assigned"): presence is set up per user,
  // these keep working until they are given to a user or deleted.
  const unassigned = $derived(persons.filter((p) => !p.user_id));
  // Users that have no presence yet can take one over (a user has one).
  const freeUsers = $derived(
    users
      .filter((u) => u.kind === 'person' && !persons.some((p) => p.user_id === u.id))
      .sort((a, b) => a.display_name.localeCompare(b.display_name) || a.id.localeCompare(b.id))
  );
  const deviceText = (id: string) => {
    for (const d of devices) {
      const c = d.capabilities.find((x) => x.id === id);
      if (c) return `${displayName(d.name)} / ${c.name}`;
    }
    return id;
  };
  const personState = (p: Person) =>
    (p.present ? t('admin.helpers.home') : t('admin.helpers.away')) + (p.uncertain ? ` (${t('admin.helpers.uncertain')})` : '');
  const personColumns = [
    { key: 'name', label: t('admin.helpers.name'), sortable: true, value: (p: Person) => p.name },
    { key: 'state', label: t('admin.helpers.value'), sortable: true, value: personState },
    { key: 'sources', label: t('admin.helpers.sources'), value: (p: Person) => p.sources.map(deviceText).join(', ') }
  ];

  // Users loaded after the dialog opened: preselect the first one visibly.
  $effect(() => {
    if (assign && !assign.user_id && freeUsers[0]) assign.user_id = freeUsers[0].id;
  });

  function openAssign(p: Person) {
    act.error = '';
    assign = { person: p, user_id: freeUsers[0]?.id ?? '' };
  }

  async function saveAssign(e: Event) {
    e.preventDefault();
    const f = assign;
    // Only the user shown in the select: never a silent fallback.
    const userId = f?.user_id;
    if (!f || !userId) return;
    const ok = await act.run(() => request('PATCH', `/admin/persons/${encodeURIComponent(f.person.id)}`, { user_id: userId }));
    if (ok) {
      assign = null;
      await loadPersons();
    }
  }

  async function removePerson(p: Person) {
    if (await act.run(() => request('DELETE', `/admin/persons/${encodeURIComponent(p.id)}`))) await loadPersons();
  }

  const optionList = (text: string) =>
    text
      .split('\n')
      .map((o) => o.trim())
      .filter((o) => o !== '');
  const valueText = (m: Mode) => (m.kind === 'switch' ? (m.on ? t('admin.helpers.on') : t('admin.helpers.off')) : m.option);
  const columns = [
    { key: 'name', label: t('admin.helpers.name'), sortable: true, value: (m: Mode) => m.name },
    { key: 'kind', label: t('admin.helpers.kind'), sortable: true, value: (m: Mode) => t(`admin.helpers.kind_${m.kind}`) },
    { key: 'value', label: t('admin.helpers.value'), value: valueText }
  ];

  function open(m?: Mode) {
    act.error = '';
    form = m
      ? { id: m.id, name: m.name, kind: m.kind, options: m.options.join('\n'), initial: '' }
      : { id: '', name: '', kind: 'switch', options: '', initial: 'off' };
  }

  async function save(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
    const ok = await act.run(() => {
      if (f.id) {
        const body: Record<string, unknown> = { name: f.name };
        if (f.kind === 'select') body.options = optionList(f.options);
        return request('PATCH', `/admin/modes/${encodeURIComponent(f.id)}`, body);
      }
      const body: Record<string, unknown> = { name: f.name, kind: f.kind };
      if (f.kind === 'switch') body.initial = f.initial === 'on';
      else {
        body.options = optionList(f.options);
        if (f.initial !== '') body.initial = f.initial;
      }
      return request('POST', '/admin/modes', body);
    });
    if (ok) {
      form = null;
      await load();
    }
  }

  async function remove(m: Mode) {
    if (await act.run(() => request('DELETE', `/admin/modes/${encodeURIComponent(m.id)}`))) await load();
  }
</script>

<svelte:head><title>{t('admin.helpers.title')}</title></svelte:head>

<h1 class="page-title">{t('admin.helpers.title')}</h1>
<p class="meta">{t('admin.helpers.intro')}</p>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}

<div class="head">
  <h2>{t('admin.helpers.modes')}</h2>
  <button type="button" onclick={() => open()}>{t('admin.helpers.create')}</button>
</div>
{#if act.error && !form}<p class="error" role="alert">{act.error}</p>{/if}

{#if loaded}
  <DataTable {columns} rows={modes} rowKey={(m) => m.id} defaultSort={{ key: 'name', dir: 'asc' }} caption={t('admin.helpers.modes')} empty={t('admin.helpers.none')}>
    {#snippet actions(m)}
      <button type="button" class="secondary" onclick={() => open(m)}>{t('admin.edit')}</button>
      <button type="button" class="danger" onclick={() => confirm.ask(t('admin.helpers.confirm_delete', { name: m.name }), () => remove(m), t('admin.delete'))}>{t('admin.delete')}</button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

<NumberHelpers />
<TimerHelpers />

{#if loaded && unassigned.length > 0}
  <div class="head">
    <h2>{t('admin.helpers.unassigned')}</h2>
  </div>
  <p class="meta intro">{t('admin.helpers.unassigned_intro')}</p>
  {#if act.error && !assign && !form}<p class="error" role="alert">{act.error}</p>{/if}
  <DataTable columns={personColumns} rows={unassigned} rowKey={(p) => p.id} defaultSort={{ key: 'name', dir: 'asc' }} caption={t('admin.helpers.unassigned')}>
    {#snippet actions(p)}
      <button type="button" class="secondary" onclick={() => openAssign(p)}>{t('admin.helpers.assign')}</button>
      <button type="button" class="danger" onclick={() => confirm.ask(t('admin.helpers.confirm_delete_person', { name: p.name }), () => removePerson(p), t('admin.delete'))}>{t('admin.delete')}</button>
    {/snippet}
  </DataTable>
{/if}

<div class="head">
  <h2>{t('admin.groups.title')}</h2>
  <a class="btn secondary" href="/admin/groups">{t('admin.helpers.groups_manage')}</a>
</div>
<p class="meta intro">{t('admin.helpers.groups_intro')}</p>

{#if assign}
  <Dialog title={t('admin.helpers.assign_title', { name: assign.person.name })} oncancel={() => (assign = null)}>
    <form onsubmit={saveAssign}>
      <p class="meta">{t('admin.helpers.assign_hint')}</p>
      {#if freeUsers.length === 0}
        <p class="meta">{t('admin.helpers.no_free_user')}</p>
      {:else}
        <label class="field">
          <span>{t('admin.helpers.user')}</span>
          <select bind:value={assign.user_id} required>
            {#each freeUsers as u (u.id)}<option value={u.id}>{u.display_name}</option>{/each}
          </select>
        </label>
      {/if}
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (assign = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy || !assign.user_id}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

{#if form}
  <Dialog title={form.id ? t('admin.helpers.edit') : t('admin.helpers.create')} oncancel={() => (form = null)}>
    <form onsubmit={save}>
      <label class="field"><span>{t('admin.helpers.name')}</span><input bind:value={form.name} required maxlength="80" autocomplete="off" /></label>
      <label class="field">
        <span>{t('admin.helpers.kind')}</span>
        <select bind:value={form.kind} disabled={!!form.id} onchange={() => form && (form.initial = form.kind === 'switch' ? 'off' : '')}>
          <option value="switch">{t('admin.helpers.kind_switch')}</option>
          <option value="select">{t('admin.helpers.kind_select')}</option>
        </select>
      </label>
      {#if form.kind === 'select'}
        <label class="field">
          <span>{t('admin.helpers.options')}</span>
          <textarea bind:value={form.options} rows="4" required></textarea>
        </label>
        <p class="meta">{t('admin.helpers.options_hint')}</p>
      {/if}
      {#if !form.id}
        <label class="field">
          <span>{t('admin.helpers.initial')}</span>
          {#if form.kind === 'switch'}
            <select bind:value={form.initial}>
              <option value="off">{t('admin.helpers.off')}</option>
              <option value="on">{t('admin.helpers.on')}</option>
            </select>
          {:else}
            <select bind:value={form.initial}>
              <option value="">{optionList(form.options)[0] ?? ''}</option>
              {#each optionList(form.options).slice(1) as o (o)}<option value={o}>{o}</option>{/each}
            </select>
          {/if}
        </label>
      {/if}
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />

<style>
  /* Section heading with its create button on the right, clearly apart from the table below. */
  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
    margin: var(--space-5) 0 var(--space-3);
  }
  .head h2 {
    margin: 0;
  }
  .intro {
    margin: calc(-1 * var(--space-1)) 0 var(--space-3);
  }
</style>
