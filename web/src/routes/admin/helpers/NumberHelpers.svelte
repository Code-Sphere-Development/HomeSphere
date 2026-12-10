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

  /** Numbers (like input_number): min, max, step, unit and a value that survives restarts. */
  interface NumberHelper {
    id: string;
    name: string;
    min: number;
    max: number;
    step: number;
    unit: string;
    value: number;
  }
  interface Form {
    id: string;
    name: string;
    // Number inputs bind numbers (null while empty).
    min: number | null;
    max: number | null;
    step: number | null;
    unit: string;
    initial: number | null; // null = the minimum
  }

  let numbers = $state<NumberHelper[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let form = $state<Form | null>(null);
  const act = new Act();
  const confirm = new Confirmer();

  async function load() {
    try {
      numbers = (await request<{ numbers: NumberHelper[] }>('GET', '/admin/numbers')).numbers;
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  const withUnit = (n: NumberHelper, v: number) => (n.unit ? `${v} ${n.unit}` : String(v));
  const columns = [
    { key: 'name', label: t('admin.helpers.name'), sortable: true, value: (n: NumberHelper) => n.name },
    { key: 'range', label: t('admin.helpers.range'), value: (n: NumberHelper) => `${withUnit(n, n.min)} – ${withUnit(n, n.max)}, ${t('admin.helpers.step')} ${n.step}`, sortValue: (n: NumberHelper) => n.min },
    { key: 'value', label: t('admin.helpers.value'), sortable: true, value: (n: NumberHelper) => withUnit(n, n.value), sortValue: (n: NumberHelper) => n.value }
  ];

  function open(n?: NumberHelper) {
    act.error = '';
    form = n
      ? { id: n.id, name: n.name, min: n.min, max: n.max, step: n.step, unit: n.unit, initial: null }
      : { id: '', name: '', min: 0, max: 100, step: 1, unit: '', initial: null };
  }

  async function save(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
    const ok = await act.run(() => {
      const body: Record<string, unknown> = { name: f.name, min: f.min, max: f.max, step: f.step, unit: f.unit };
      if (f.id) return request('PATCH', `/admin/numbers/${encodeURIComponent(f.id)}`, body);
      if (f.initial !== null) body.initial = f.initial;
      return request('POST', '/admin/numbers', body);
    });
    if (ok) {
      form = null;
      await load();
    }
  }

  async function remove(n: NumberHelper) {
    if (await act.run(() => request('DELETE', `/admin/numbers/${encodeURIComponent(n.id)}`))) await load();
  }
</script>

<div class="head">
  <h2>{t('admin.helpers.numbers')}</h2>
  <button type="button" onclick={() => open()}>{t('admin.helpers.number_create')}</button>
</div>
<p class="meta intro">{t('admin.helpers.numbers_intro')}</p>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error && !form}<p class="error" role="alert">{act.error}</p>{/if}

{#if loaded}
  <DataTable {columns} rows={numbers} rowKey={(n) => n.id} defaultSort={{ key: 'name', dir: 'asc' }} caption={t('admin.helpers.numbers')} empty={t('admin.helpers.number_none')}>
    {#snippet actions(n)}
      <button type="button" class="secondary" onclick={() => open(n)}>{t('admin.edit')}</button>
      <button type="button" class="danger" onclick={() => confirm.ask(t('admin.helpers.confirm_delete_number', { name: n.name }), () => remove(n), t('admin.delete'))}>{t('admin.delete')}</button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if form}
  <Dialog title={form.id ? t('admin.helpers.number_edit') : t('admin.helpers.number_create')} oncancel={() => (form = null)}>
    <form onsubmit={save}>
      <label class="field"><span>{t('admin.helpers.name')}</span><input bind:value={form.name} required maxlength="80" autocomplete="off" /></label>
      <div class="grid">
        <label class="field"><span>{t('admin.helpers.min')}</span><input type="number" step="any" bind:value={form.min} required /></label>
        <label class="field"><span>{t('admin.helpers.max')}</span><input type="number" step="any" bind:value={form.max} required /></label>
        <label class="field"><span>{t('admin.helpers.step')}</span><input type="number" step="any" min="0" bind:value={form.step} required /></label>
        <label class="field"><span>{t('admin.helpers.unit')}</span><input bind:value={form.unit} maxlength="16" autocomplete="off" /></label>
      </div>
      {#if !form.id}
        <label class="field">
          <span>{t('admin.helpers.initial')}</span>
          <input type="number" step="any" bind:value={form.initial} placeholder={String(form.min ?? '')} />
        </label>
      {/if}
      <p class="meta">{t('admin.helpers.number_hint')}</p>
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
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(8rem, 1fr));
    gap: var(--space-3);
  }
</style>
