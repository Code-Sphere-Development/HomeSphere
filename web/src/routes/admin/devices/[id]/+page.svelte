<script lang="ts">
  import { onMount } from 'svelte';
  import { page } from '$app/state';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { listAreasWithFloors, listDevices, listUsers, type AdminArea, type AdminDevice, type AdminUser, type ReducedAccess } from '$lib/admin/types';
  import AreaOptions from '$lib/components/AreaOptions.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import type { Floor } from '$lib/floors';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import CapabilityEditor from '$lib/components/admin/CapabilityEditor.svelte';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import ReducedAccessView from '$lib/components/admin/ReducedAccess.svelte';

  const id = $derived(page.params.id ?? '');
  let devices = $state<AdminDevice[]>([]);
  let areas = $state<AdminArea[]>([]);
  let floors = $state<Floor[]>([]);
  let users = $state<AdminUser[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  // The edit dialog's fields while it is open (name, room, category are not edited inline).
  let form = $state<{ name: string; area_id: string; category: string } | null>(null);
  let mergeFrom = $state('');
  let before = $state<AdminDevice[]>([]);
  let reduced = $state<ReducedAccess[] | null>(null);
  const act = new Act();
  const confirm = new Confirmer();

  const device = $derived(devices.find((d) => d.id === id));
  // The IEEE address of the device's Zigbee source, if it has one.
  const zigbeeIeee = $derived(
    device?.sources?.find((s) => s.plugin_id === 'zigbee')?.identifiers.find((i) => i.kind === 'ieee')?.value
  );
  const others = $derived(devices.filter((d) => d.id !== id && !d.is_group));
  const areaName = $derived(areas.find((a) => a.id === device?.area_id)?.name ?? t('devices.no_area'));

  async function load() {
    try {
      let rooms;
      [devices, rooms, users] = await Promise.all([listDevices(), listAreasWithFloors(), listUsers()]);
      ({ areas, floors } = rooms);
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(() => load());

  function edit() {
    if (!device) return;
    act.error = '';
    form = { name: device.name, area_id: device.area_id ?? '', category: device.category };
  }

  async function save(e: Event) {
    e.preventDefault();
    if (!form) return;
    const f = form;
    if (await act.run(() => request('PATCH', `/admin/devices/${encodeURIComponent(id)}`, { name: f.name, area_id: f.area_id || null, category: f.category }))) {
      form = null;
      await load();
    }
  }

  async function merge() {
    const snapshot = devices;
    let res: { reduced_access: ReducedAccess[] } | undefined;
    const ok = await act.run(async () => {
      res = await request<{ reduced_access: ReducedAccess[] }>('POST', `/admin/devices/${encodeURIComponent(id)}/merge`, { from_id: mergeFrom });
    });
    if (ok) {
      before = snapshot;
      reduced = res?.reduced_access ?? [];
      mergeFrom = '';
      await load();
    }
  }
</script>

<svelte:head><title>{device?.name ?? t('admin.devices.title')}</title></svelte:head>

{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if !loaded}
  <p class="meta">{t('common.loading')}</p>
{:else if !device}
  <p class="meta">{t('common.not_found')}</p>
{:else}
  <h1 class="page-title">{device.name}</h1>
  <p class="meta">{[device.manufacturer, device.model].filter(Boolean).join(' · ')}</p>
  {#if zigbeeIeee}
    <p><a href={`/p/zigbee/device?ieee=${encodeURIComponent(zigbeeIeee)}`}>{t('admin.devices.manage_in_zigbee')}</a></p>
  {/if}

  {#if reduced}
    {#if reduced.length === 0}
      <p role="status">{t('admin.merge.done_no_loss')}</p>
    {:else}
      <ReducedAccessView {reduced} {users} devices={before} />
    {/if}
  {/if}

  <section class="card block" aria-labelledby="dev-h">
    <div class="head">
      <h2 id="dev-h">{t('admin.devices.device')}</h2>
      <button type="button" class="secondary" onclick={edit}>{t('admin.edit')}</button>
    </div>
    <dl class="facts">
      <dt>{t('common.display_name')}</dt>
      <dd>{device.name}</dd>
      <dt>{t('admin.devices.area')}</dt>
      <dd>{areaName}</dd>
      <dt>{t('admin.devices.category')}</dt>
      <dd>{device.category || '–'}</dd>
    </dl>
  </section>

  <h2>{t('admin.devices.capabilities')}</h2>
  <div class="caps">
    {#each device.capabilities as cap (cap.id)}
      <CapabilityEditor {cap} {device} {devices} {confirm} onchanged={() => load()} />
    {/each}
  </div>

  <section class="card block" aria-labelledby="merge-h">
    <h2 id="merge-h">{t('admin.devices.merge_with')}</h2>
    <p class="meta">{t('admin.devices.merge_hint')}</p>
    {#if act.error && !form}<p class="error" role="alert">{act.error}</p>{/if}
    <div class="row">
      <label class="field">
        <span>{t('admin.devices.merge_from')}</span>
        <select bind:value={mergeFrom}>
          <option value="" disabled></option>
          {#each others as d (d.id)}<option value={d.id}>{d.name}</option>{/each}
        </select>
      </label>
      <button
        type="button"
        class="secondary"
        disabled={!mergeFrom || act.busy}
        onclick={() => confirm.ask(t('admin.devices.confirm_merge', { from: devices.find((d) => d.id === mergeFrom)?.name ?? '', into: device.name }), merge, t('admin.devices.merge'))}
      >
        {t('admin.devices.merge')}
      </button>
    </div>
  </section>
{/if}

{#if form}
  <Dialog title={t('admin.devices.edit')} oncancel={() => (form = null)}>
    <form onsubmit={save}>
      <label class="field"><span>{t('common.display_name')}</span><input bind:value={form.name} required /></label>
      <label class="field">
        <span>{t('admin.devices.area')}</span>
        <select bind:value={form.area_id}>
          <option value="">{t('devices.no_area')}</option>
          <AreaOptions {areas} {floors} />
        </select>
      </label>
      <label class="field"><span>{t('admin.devices.category')}</span><input bind:value={form.category} /></label>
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
  .block {
    margin: 1rem 0;
    max-width: 36rem;
  }
  h2 {
    font-size: 1.1rem;
    margin: 0 0 0.6rem;
  }
  .head {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: var(--space-3);
  }
  .facts {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: 0.2rem 1rem;
    margin: 0;
  }
  dt {
    color: var(--color-text-muted);
  }
  dd {
    margin: 0;
  }
  .caps {
    display: grid;
    gap: 0.8rem;
    max-width: 36rem;
  }
</style>
