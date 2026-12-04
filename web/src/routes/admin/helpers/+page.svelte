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
  interface PersonForm {
    id: string;
    name: string;
    user_id: string;
    minutes: number;
    sources: string[];
  }

  let persons = $state<Person[]>([]);
  let users = $state<AdminUser[]>([]);
  let devices = $state<AdminDevice[]>([]);
  let personForm = $state<PersonForm | null>(null);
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

  // Sources: presence-like capabilities (binary_sensor; generic for the
  // Home Assistant person/device_tracker states) of devices other than the
  // helpers themselves.
  const sourceOptions = $derived(
    devices
      .filter((d) => !d.is_group && !d.sources.some((s) => s.plugin_id === 'helpers'))
      .flatMap((d) => d.capabilities.filter((c) => c.type === 'binary_sensor' || c.type === 'generic').map((c) => ({ id: c.id, text: `${d.name} / ${c.name}` })))
      .sort((a, b) => a.text.localeCompare(b.text))
  );
  const sourceText = (id: string) => sourceOptions.find((o) => o.id === id)?.text ?? id;
  const personState = (p: Person) =>
    (p.present ? t('admin.helpers.home') : t('admin.helpers.away')) + (p.uncertain ? ` (${t('admin.helpers.uncertain')})` : '');
  const personColumns = [
    { key: 'name', label: t('admin.helpers.name'), sortable: true, value: (p: Person) => p.name },
    { key: 'state', label: t('admin.helpers.value'), sortable: true, value: personState },
    { key: 'sources', label: t('admin.helpers.sources'), value: (p: Person) => p.sources.map(sourceText).join(', ') },
    { key: 'debounce', label: t('admin.helpers.debounce'), sortable: true, value: (p: Person) => Math.round(p.debounce_seconds / 60) }
  ];

  function openPerson(p?: Person) {
    act.error = '';
    personForm = p
      ? { id: p.id, name: p.name, user_id: p.user_id, minutes: Math.round(p.debounce_seconds / 60), sources: [...p.sources] }
      : { id: '', name: '', user_id: '', minutes: 3, sources: [] };
  }

  async function savePerson(e: Event) {
    e.preventDefault();
    const f = personForm;
    if (!f) return;
    const body = { name: f.name, user_id: f.user_id, debounce_seconds: Math.round(f.minutes * 60), sources: f.sources };
    const ok = await act.run(() =>
      f.id ? request('PATCH', `/admin/persons/${encodeURIComponent(f.id)}`, body) : request('POST', '/admin/persons', body)
    );
    if (ok) {
      personForm = null;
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

<div class="head">
  <h2>{t('admin.helpers.persons')}</h2>
  <button type="button" onclick={() => openPerson()}>{t('admin.helpers.create_person')}</button>
</div>
<p class="meta intro">{t('admin.helpers.persons_intro')}</p>
{#if act.error && !personForm && !form}<p class="error" role="alert">{act.error}</p>{/if}
{#if loaded}
  <DataTable columns={personColumns} rows={persons} rowKey={(p) => p.id} defaultSort={{ key: 'name', dir: 'asc' }} caption={t('admin.helpers.persons')} empty={t('admin.helpers.no_persons')}>
    {#snippet actions(p)}
      <button type="button" class="secondary" onclick={() => openPerson(p)}>{t('admin.edit')}</button>
      <button type="button" class="danger" onclick={() => confirm.ask(t('admin.helpers.confirm_delete_person', { name: p.name }), () => removePerson(p), t('admin.delete'))}>{t('admin.delete')}</button>
    {/snippet}
  </DataTable>
{/if}

<div class="head">
  <h2>{t('admin.groups.title')}</h2>
  <a class="btn secondary" href="/admin/groups">{t('admin.helpers.groups_manage')}</a>
</div>
<p class="meta intro">{t('admin.helpers.groups_intro')}</p>

{#if personForm}
  <Dialog title={personForm.id ? t('admin.helpers.edit_person') : t('admin.helpers.create_person')} oncancel={() => (personForm = null)}>
    <form onsubmit={savePerson}>
      <label class="field"><span>{t('admin.helpers.name')}</span><input bind:value={personForm.name} required maxlength="80" autocomplete="off" /></label>
      <label class="field">
        <span>{t('admin.helpers.user')}</span>
        <select bind:value={personForm.user_id}>
          <option value="">{t('admin.helpers.no_user')}</option>
          {#each [...users].sort((a, b) => a.display_name.localeCompare(b.display_name)) as u (u.id)}<option value={u.id}>{u.display_name}</option>{/each}
        </select>
      </label>
      <label class="field">
        <span>{t('admin.helpers.sources')}</span>
        <select multiple size="6" bind:value={personForm.sources}>
          {#each sourceOptions as o (o.id)}<option value={o.id}>{o.text}</option>{/each}
        </select>
      </label>
      <p class="meta">{t('admin.helpers.sources_hint')}</p>
      <label class="field"><span>{t('admin.helpers.debounce')}</span><input type="number" min="0" max="1440" step="1" bind:value={personForm.minutes} required /></label>
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (personForm = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{t('common.save')}</button>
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
