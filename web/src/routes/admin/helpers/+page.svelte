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
  onMount(load);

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

<h2>{t('admin.helpers.modes')}</h2>
{#if act.error && !form}<p class="error" role="alert">{act.error}</p>{/if}
<div class="actions">
  <button type="button" onclick={() => open()}>{t('admin.helpers.create')}</button>
</div>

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
