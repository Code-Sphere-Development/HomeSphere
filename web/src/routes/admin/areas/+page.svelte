<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { listAreasWithFloors, type AdminArea } from '$lib/admin/types';
  import { floorLabel, groupByFloor, type Floor } from '$lib/floors';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import LinkButton from '$lib/components/LinkButton.svelte';

  // Rooms are not ordered by hand: by floor (level, name), then name.
  let areas = $state<AdminArea[]>([]);
  let floors = $state<Floor[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let saved = $state('');
  let form = $state<null | { id: string; name: string; floor_id: string }>(null);
  const act = new Act();
  const confirm = new Confirmer();

  async function load() {
    try {
      ({ areas, floors } = await listAreasWithFloors());
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  const groups = $derived(groupByFloor(areas, floors));
  const columns = [
    { key: 'name', label: t('admin.areas.name'), sortable: true },
    { key: 'floor', label: t('admin.areas.floor'), value: (a: AdminArea) => floors.find((f) => f.id === a.floor_id)?.name ?? '' }
  ];

  /** Moves a room to another floor right from the list. */
  async function setFloor(a: AdminArea, floorId: string) {
    saved = '';
    if (await act.run(() => request('PATCH', `/admin/areas/${encodeURIComponent(a.id)}`, { floor_id: floorId || null }))) {
      saved = t('admin.areas.floor_saved', { name: a.name });
      await load();
    }
  }

  async function save(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
    // The floor only when it changed: sending it marks the room's floor as
    // decided by the administrator (no more suggestions of integrations).
    const floor_id = f.floor_id || null;
    const before = areas.find((a) => a.id === f.id)?.floor_id ?? null;
    const ok = await act.run(() =>
      f.id
        ? request('PATCH', `/admin/areas/${encodeURIComponent(f.id)}`, floor_id === before ? { name: f.name } : { name: f.name, floor_id })
        : request('POST', '/admin/areas', { name: f.name, floor_id: f.floor_id })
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

<div class="page-head">
  <h1 class="page-title">{t('admin.areas.title')}</h1>
  <div class="actions">
    <LinkButton href="/admin/areas/floors">{t('admin.areas.manage_floors')}</LinkButton>
    <button type="button" onclick={() => ((act.error = ''), (form = { id: '', name: '', floor_id: '' }))}>{t('admin.areas.create')}</button>
  </div>
</div>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error && !form}<p class="error" role="alert">{act.error}</p>{/if}
<p class="meta" role="status">{saved}</p>

{#if !loaded}
  <p class="meta">{t('common.loading')}</p>
{:else if areas.length === 0}
  <p class="meta">{t('admin.areas.empty')}</p>
{:else}
  {#each groups as g (g.floor?.id ?? '')}
    <section class="floor" aria-labelledby={`floor-${g.floor?.id ?? 'none'}`}>
      <h2 class="floor-title" id={`floor-${g.floor?.id ?? 'none'}`}>{floorLabel(g.floor)}</h2>
      <DataTable {columns} rows={g.areas} rowKey={(a) => a.id} defaultSort={{ key: 'name', dir: 'asc' }} caption={floorLabel(g.floor)}>
        {#snippet cell(a, col, text)}
          {#if col.key === 'floor'}
            <select aria-label={t('admin.areas.floor') + ': ' + a.name} value={a.floor_id ?? ''} disabled={act.busy} onchange={(e) => setFloor(a, e.currentTarget.value)}>
              <option value="">{t('floors.none')}</option>
              {#each floors as f (f.id)}<option value={f.id}>{f.name}</option>{/each}
            </select>
          {:else}
            {text}
          {/if}
        {/snippet}
        {#snippet actions(a)}
          <button type="button" class="secondary" onclick={() => ((act.error = ''), (form = { id: a.id, name: a.name, floor_id: a.floor_id ?? '' }))}>{t('admin.edit')}</button>
          <button type="button" class="danger" onclick={() => confirm.ask(t('admin.areas.confirm_delete', { name: a.name }), () => remove(a), t('admin.delete'))}>{t('admin.delete')}</button>
        {/snippet}
      </DataTable>
    </section>
  {/each}
{/if}

{#if form}
  <Dialog title={form.id ? t('admin.areas.edit') : t('admin.areas.create')} oncancel={() => (form = null)}>
    <form onsubmit={save}>
      <label class="field"><span>{t('admin.areas.name')}</span><input bind:value={form.name} required /></label>
      <label class="field">
        <span>{t('admin.areas.floor')}</span>
        <select bind:value={form.floor_id}>
          <option value="">{t('floors.none')}</option>
          {#each floors as f (f.id)}<option value={f.id}>{f.name}</option>{/each}
        </select>
      </label>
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
  .floor + .floor {
    margin-block-start: var(--space-6);
  }
  .floor-title {
    font-size: var(--font-size-l);
    margin: 0 0 var(--space-3);
  }
</style>
