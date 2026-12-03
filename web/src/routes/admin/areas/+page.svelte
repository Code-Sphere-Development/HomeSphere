<script lang="ts">
  import { mdiDelete, mdiPencil } from '@mdi/js';
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { listAreasWithFloors, type AdminArea, type Zone } from '$lib/admin/types';
  import { floorLabel, groupByFloor, hasFloors, type Floor } from '$lib/floors';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import Icon from '$lib/components/Icon.svelte';
  import AdminTabs from '$lib/components/hub/AdminTabs.svelte';

  // Rooms are not ordered by hand: by floor (level, name), then name.
  let areas = $state<AdminArea[]>([]);
  let floors = $state<Floor[]>([]);
  let zones = $state<Zone[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let form = $state<null | { id: string; name: string; floor_id: string; zone_id: string }>(null);
  const act = new Act();
  const confirm = new Confirmer();

  async function load() {
    try {
      ({ areas, floors, zones } = await listAreasWithFloors());
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  const groups = $derived(groupByFloor(areas, floors));
  // Without any floor there is no floor column, heading or field.
  const floorsOn = $derived(hasFloors(floors));
  // Likewise without any zone (Bereich): no zone column or field.
  const zonesOn = $derived(zones.length > 0);
  const zoneName = (a: AdminArea) => zones.find((z) => z.id === a.zone_id)?.name ?? '';
  const columns = $derived([
    { key: 'name', label: t('admin.areas.name'), sortable: true },
    ...(floorsOn ? [{ key: 'floor', label: t('admin.areas.floor'), value: (a: AdminArea) => floors.find((f) => f.id === a.floor_id)?.name ?? '' }] : []),
    ...(zonesOn ? [{ key: 'zone', label: t('admin.areas.zone'), sortable: true, value: (a: AdminArea) => zoneName(a) }] : []),
    { key: 'devices', label: t('admin.areas.devices'), sortable: true, value: (a: AdminArea) => a.device_count ?? 0 }
  ]);

  async function save(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
    // The floor only when it changed: sending it marks the room's floor as
    // decided by the administrator (no more suggestions of integrations).
    const floor_id = f.floor_id || null;
    const zone_id = f.zone_id || null;
    const old = areas.find((a) => a.id === f.id);
    const body: Record<string, unknown> = { name: f.name };
    if (floor_id !== (old?.floor_id ?? null)) body.floor_id = floor_id;
    if (zone_id !== (old?.zone_id ?? null)) body.zone_id = zone_id;
    const ok = await act.run(() =>
      f.id
        ? request('PATCH', `/admin/areas/${encodeURIComponent(f.id)}`, body)
        : request('POST', '/admin/areas', { name: f.name, floor_id: f.floor_id, zone_id: f.zone_id })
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

<AdminTabs areaId="areas" />
<div class="page-head">
  <h1 class="page-title">{t('admin.areas.title')}</h1>
  <div class="actions">
    <button type="button" onclick={() => ((act.error = ''), (form = { id: '', name: '', floor_id: '', zone_id: '' }))}>{t('admin.areas.create')}</button>
  </div>
</div>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error && !form}<p class="error" role="alert">{act.error}</p>{/if}

{#if !loaded}
  <p class="meta">{t('common.loading')}</p>
{:else if areas.length === 0}
  <p class="meta">{t('admin.areas.empty')}</p>
{:else}
  {#each groups as g (g.floor?.id ?? '')}
    <section class="floor" aria-labelledby={floorsOn ? `floor-${g.floor?.id ?? 'none'}` : undefined}>
      {#if floorsOn}<h2 class="floor-title" id={`floor-${g.floor?.id ?? 'none'}`}>{floorLabel(g.floor)}</h2>{/if}
      <DataTable {columns} rows={g.areas} rowKey={(a) => a.id} defaultSort={{ key: 'name', dir: 'asc' }} caption={floorsOn ? floorLabel(g.floor) : t('admin.areas.title')}>
        {#snippet actions(a)}
          <button type="button" class="icon" aria-label={`${t('admin.edit')}: ${a.name}`} title={t('admin.edit')} onclick={() => ((act.error = ''), (form = { id: a.id, name: a.name, floor_id: a.floor_id ?? '', zone_id: a.zone_id ?? '' }))}><Icon path={mdiPencil} size="1.1em" /></button>
          <button type="button" class="danger icon" aria-label={`${t('admin.delete')}: ${a.name}`} title={t('admin.delete')} onclick={() => confirm.ask(t('admin.areas.confirm_delete', { name: a.name }), () => remove(a), t('admin.delete'))}><Icon path={mdiDelete} size="1.1em" /></button>
        {/snippet}
      </DataTable>
    </section>
  {/each}
{/if}

{#if form}
  <Dialog title={form.id ? t('admin.areas.edit') : t('admin.areas.create')} oncancel={() => (form = null)}>
    <form onsubmit={save}>
      <label class="field"><span>{t('admin.areas.name')}</span><input bind:value={form.name} required /></label>
      {#if floorsOn}
        <label class="field">
          <span>{t('admin.areas.floor')}</span>
          <select bind:value={form.floor_id}>
            <option value="">{t('floors.none')}</option>
            {#each floors as f (f.id)}<option value={f.id}>{f.name}</option>{/each}
          </select>
        </label>
      {/if}
      {#if zonesOn}
        <label class="field">
          <span>{t('admin.areas.zone')}</span>
          <select bind:value={form.zone_id}>
            <option value="">{t('admin.areas.zone_none')}</option>
            {#each zones as z (z.id)}<option value={z.id}>{z.name}</option>{/each}
          </select>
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
  .floor + .floor {
    margin-block-start: var(--space-6);
  }
  /* Edit and delete as filled icon buttons (white icon); the label is in aria-label and the tooltip. */
  .icon {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: 2.25rem;
    min-height: 2.25rem;
  }
  .floor-title {
    font-size: var(--font-size-l);
    margin: 0 0 var(--space-3);
  }
</style>
