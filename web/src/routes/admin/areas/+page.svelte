<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { listAreas, type AdminArea } from '$lib/admin/types';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';

  let areas = $state<AdminArea[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let form = $state<null | { id: string; name: string }>(null);
  const act = new Act();
  const confirm = new Confirmer();

  // Position, then name: what the core lists; the table keeps this order.
  const ordered = $derived([...areas].sort((a, b) => a.position - b.position || a.name.localeCompare(b.name)));

  async function load() {
    try {
      areas = await listAreas();
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  const columns = [
    { key: 'position', label: t('admin.areas.position'), sortable: true },
    { key: 'name', label: t('admin.areas.name'), sortable: true }
  ];

  /** Moves the area fromId to the place of toId and stores the new positions. */
  async function move(fromId: string, toId: string) {
    const list = ordered.map((a) => a.id);
    const from = list.indexOf(fromId);
    const to = list.indexOf(toId);
    if (from < 0 || to < 0 || from === to) return;
    list.splice(to, 0, ...list.splice(from, 1));
    await act.run(async () => {
      for (const [i, id] of list.entries()) {
        const cur = areas.find((a) => a.id === id);
        if (cur && cur.position !== i + 1) await request('PATCH', `/admin/areas/${encodeURIComponent(id)}`, { position: i + 1 });
      }
    });
    await load();
  }
  const step = (a: AdminArea, d: -1 | 1) => {
    const i = ordered.findIndex((x) => x.id === a.id);
    const other = ordered[i + d];
    if (other) void move(a.id, other.id);
  };

  async function save(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
    const ok = await act.run(() =>
      f.id ? request('PATCH', `/admin/areas/${encodeURIComponent(f.id)}`, { name: f.name }) : request('POST', '/admin/areas', { name: f.name })
    );
    if (ok) {
      form = null;
      await load();
    }
  }
  async function remove(a: AdminArea) {
    if (await act.run(() => request('DELETE', `/admin/areas/${encodeURIComponent(a.id)}`))) await load();
  }
</script>

<svelte:head><title>{t('admin.areas.title')}</title></svelte:head>

<h1 class="page-title">{t('admin.areas.title')}</h1>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error && !form}<p class="error" role="alert">{act.error}</p>{/if}
<p class="meta">{t('admin.areas.drag_hint')}</p>
<div class="actions"><button type="button" onclick={() => ((act.error = ''), (form = { id: '', name: '' }))}>{t('admin.areas.create')}</button></div>

{#if loaded}
  <DataTable {columns} rows={ordered} rowKey={(a) => a.id} defaultSort={{ key: 'position', dir: 'asc' }} caption={t('admin.areas.title')} onreorder={move}>
    {#snippet actions(a)}
      <button type="button" class="secondary" aria-label={t('admin.areas.up', { name: a.name })} onclick={() => step(a, -1)}>↑</button>
      <button type="button" class="secondary" aria-label={t('admin.areas.down', { name: a.name })} onclick={() => step(a, 1)}>↓</button>
      <button type="button" class="secondary" onclick={() => ((act.error = ''), (form = { id: a.id, name: a.name }))}>{t('admin.edit')}</button>
      <button type="button" class="danger" onclick={() => confirm.ask(t('admin.areas.confirm_delete', { name: a.name }), () => remove(a), t('admin.delete'))}>{t('admin.delete')}</button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if form}
  <Dialog title={form.id ? t('admin.areas.edit') : t('admin.areas.create')} oncancel={() => (form = null)}>
    <form onsubmit={save}>
      <label class="field"><span>{t('admin.areas.name')}</span><input bind:value={form.name} required /></label>
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />
