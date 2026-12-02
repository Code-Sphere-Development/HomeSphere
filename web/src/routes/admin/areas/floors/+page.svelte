<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { listAreasWithFloors, type AdminArea } from '$lib/admin/types';
  import { compareNames, type Floor } from '$lib/floors';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import AdminTabs from '$lib/components/hub/AdminTabs.svelte';

  /** Verwaltung › Räume › Etagen: the floors; their level orders them (and their rooms). */
  let floors = $state<Floor[]>([]);
  let areas = $state<AdminArea[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let form = $state<null | { id: string; name: string; level: number }>(null);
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

  const roomsOf = (f: Floor) =>
    areas
      .filter((a) => a.floor_id === f.id)
      .map((a) => a.name)
      .sort(compareNames);
  const columns = [
    { key: 'level', label: t('admin.floors.level'), sortable: true, sortValue: (f: Floor) => [f.level, f.name] },
    { key: 'name', label: t('admin.floors.name'), sortable: true },
    { key: 'rooms', label: t('admin.floors.rooms'), value: (f: Floor) => roomsOf(f).join(', '), sortValue: (f: Floor) => roomsOf(f).length }
  ];

  async function save(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
    const body = { name: f.name, level: Number(f.level) || 0 };
    const ok = await act.run(() => (f.id ? request('PATCH', `/admin/floors/${encodeURIComponent(f.id)}`, body) : request('POST', '/admin/floors', body)));
    if (ok) {
      form = null;
      await load();
    }
  }
  async function remove(f: Floor) {
    if (await act.run(() => request('DELETE', `/admin/floors/${encodeURIComponent(f.id)}`))) await load();
  }
  // A new floor goes above the highest one by default.
  const nextLevel = () => (floors.length ? Math.max(...floors.map((f) => f.level)) + 1 : 0);
</script>

<svelte:head><title>{t('admin.floors.title')}</title></svelte:head>

<AdminTabs areaId="areas" />
<div class="page-head">
  <h1 class="page-title">{t('admin.floors.title')}</h1>
  <div class="actions">
    <button type="button" onclick={() => ((act.error = ''), (form = { id: '', name: '', level: nextLevel() }))}>{t('admin.floors.create')}</button>
  </div>
</div>
<p class="meta">{t('admin.floors.intro')}</p>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error && !form}<p class="error" role="alert">{act.error}</p>{/if}

{#if loaded}
  <DataTable {columns} rows={floors} rowKey={(f) => f.id} defaultSort={{ key: 'level', dir: 'asc' }} caption={t('admin.floors.title')} empty={t('admin.floors.empty')}>
    {#snippet actions(f)}
      <button type="button" class="secondary" onclick={() => ((act.error = ''), (form = { id: f.id, name: f.name, level: f.level }))}>{t('admin.edit')}</button>
      <button type="button" class="danger" onclick={() => confirm.ask(t('admin.floors.confirm_delete', { name: f.name }), () => remove(f), t('admin.delete'))}>{t('admin.delete')}</button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if form}
  <Dialog title={form.id ? t('admin.floors.edit') : t('admin.floors.create')} oncancel={() => (form = null)}>
    <form onsubmit={save}>
      <label class="field"><span>{t('admin.floors.name')}</span><input bind:value={form.name} required maxlength="100" /></label>
      <label class="field">
        <span>{t('admin.floors.level')}</span>
        <input type="number" step="1" min="-20" max="200" bind:value={form.level} required aria-describedby="floor-level-hint" />
      </label>
      <p class="meta" id="floor-level-hint">{t('admin.floors.level_hint')}</p>
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />
