<script lang="ts">
  import { onMount } from 'svelte';
  import { page } from '$app/state';
  import { goto } from '$app/navigation';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { isMobile, listAreasWithFloors, listDevices, listUsers, type AdminArea, type AdminDevice, type AdminUser, type ReducedAccess } from '$lib/admin/types';
  import AreaOptions from '$lib/components/AreaOptions.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import Badge from '$lib/components/market/Badge.svelte';
  import type { Floor } from '$lib/floors';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import CapabilityCard from '$lib/components/admin/CapabilityCard.svelte';
  import CapabilityDialog from '$lib/components/admin/CapabilityDialog.svelte';
  import StatisticsDialog from '$lib/components/admin/StatisticsDialog.svelte';
  import { STAT_TYPES } from '$lib/statistics';
  import { loadDevice, type Device } from '$lib/devices';
  import { createCapabilityWatcher } from '$lib/live';
  import { onAccessChanged, onDeviceChanged, onReconnected } from '$lib/ws';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import { orderBySize } from '$lib/admin/capOrder';
  import ReducedAccessView from '$lib/components/admin/ReducedAccess.svelte';

  const id = $derived(page.params.id ?? '');
  let devices = $state<AdminDevice[]>([]);
  let areas = $state<AdminArea[]>([]);
  let floors = $state<Floor[]>([]);
  let users = $state<AdminUser[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  // The edit dialog's fields while it is open (name, room, category are not edited inline).
  // Whether the disabled capabilities are unfolded: one choice per browser, for all devices.
  const DISABLED_KEY = 'homesphere.device.disabledOpen';
  let showDisabled = $state(readDisabled());
  function readDisabled(): boolean {
    try {
      return localStorage.getItem(DISABLED_KEY) === '1';
    } catch {
      return false;
    }
  }
  function rememberDisabled(open: boolean) {
    showDisabled = open;
    try {
      localStorage.setItem(DISABLED_KEY, open ? '1' : '0');
    } catch {
      // No storage (private window): the choice lasts for this page only.
    }
  }
  let form = $state<{ name: string; area_id: string; category: string; person_id: string; disabled: boolean } | null>(null);
  // Persons (presence helpers): a mobile device can belong to one; its presence
  // capabilities then count as that person's sources.
  type Person = { id: string; name: string; sources: string[] };
  let persons = $state<Person[]>([]);
  let mergeFrom = $state('');
  let before = $state<AdminDevice[]>([]);
  let reduced = $state<ReducedAccess[] | null>(null);
  // The viewer's form of the device: live states and the commands it offers.
  let view = $state<Device | null>(null);
  let viewError = $state('');
  // The capability whose „Einstellungen“ dialog is open.
  let settingsId = $state<string | null>(null);
  let statsId = $state<string | null>(null);
  const act = new Act();
  const confirm = new Confirmer();

  const device = $derived(devices.find((d) => d.id === id));
  const presenceCaps = $derived((device?.capabilities ?? []).filter((c) => c.type === 'binary_sensor' || c.type === 'generic').map((c) => c.id));
  const personOf = (list: Person[]) => list.find((p) => presenceCaps.some((c) => p.sources.includes(c)))?.id ?? '';
  // The IEEE address of the device's Zigbee source, if it has one.
  const zigbeeIeee = $derived(
    device?.sources?.find((s) => s.plugin_id === 'zigbee')?.identifiers.find((i) => i.kind === 'ieee')?.value
  );
  const others = $derived(devices.filter((d) => d.id !== id && !d.is_group));
  const areaName = $derived(areas.find((a) => a.id === device?.area_id)?.name ?? t('devices.no_area'));
  const viewCaps = $derived(new Map((view?.capabilities ?? []).map((c) => [c.id, c])));
  // "Steuerung": what the device lets us change (it offers commands); "Sensoren":
  // what it only reports. Without the live view the capability type decides.
  const readOnlyTypes = new Set(['sensor', 'binary_sensor', 'event', 'generic']);
  const isControl = (cap: { id: string; type: string }) => {
    const v = viewCaps.get(cap.id);
    return v ? (v.commands ?? []).length > 0 : !readOnlyTypes.has(cap.type);
  };
  const active = $derived((device?.capabilities ?? []).filter((c) => !c.disabled));
  // Cards of a similar height side by side (see orderBySize); sensors are all compact.
  const controls = $derived(orderBySize(active.filter(isControl)));
  const sensors = $derived(active.filter((c) => !isControl(c)));
  // Disabled capabilities: only here, below the others; everywhere else they are hidden.
  const disabled = $derived((device?.capabilities ?? []).filter((c) => c.disabled));
  const settingsCap = $derived(device?.capabilities.find((c) => c.id === settingsId));
  const statsCap = $derived(device?.capabilities.find((c) => c.id === statsId));
  const statsUnit = $derived.by(() => {
    const u = statsCap ? viewCaps.get(statsCap.id)?.attributes?.unit : undefined;
    return typeof u === 'string' ? u : '';
  });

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
  async function loadView() {
    // A disabled device is not offered to anybody (the viewer's form is a 404).
    if (device?.disabled) {
      view = null;
      viewError = '';
      return;
    }
    try {
      view = await loadDevice(id);
      viewError = '';
    } catch (e) {
      view = null;
      viewError = errorMessage(e);
    }
  }
  async function reload() {
    await Promise.all([load(), loadView()]);
    // The viewer's form of a disabled device is a 404: not an error on this page.
    if (device?.disabled) {
      view = null;
      viewError = '';
    }
  }
  onMount(() => {
    void reload();
    const offs = [onAccessChanged(loadView), onReconnected(loadView), onDeviceChanged((d) => {
        if (d === id) void reload();
      })];
    return () => offs.forEach((off) => off());
  });

  // Live states for exactly this device's capabilities.
  const watcher = createCapabilityWatcher();
  $effect(() => watcher.set((view?.capabilities ?? []).map((c) => c.id)));
  $effect(() => () => watcher.stop());

  function edit() {
    if (!device) return;
    act.error = '';
    form = { name: device.name, area_id: device.area_id ?? '', category: device.category, person_id: '', disabled: !!device.disabled };
    request<{ persons: Person[] }>('GET', '/admin/persons')
      .then((r) => {
        persons = [...r.persons].sort((a, b) => a.name.localeCompare(b.name));
        if (form) form.person_id = personOf(persons);
      })
      .catch(() => (persons = []));
  }

  /** Moves the device's presence capabilities to the chosen person (and off any other). */
  async function assignPerson(personId: string) {
    for (const p of persons) {
      const has = presenceCaps.filter((c) => p.sources.includes(c));
      const want = p.id === personId;
      if (want && has.length === presenceCaps.length) continue;
      if (!want && has.length === 0) continue;
      const rest = p.sources.filter((c) => !presenceCaps.includes(c));
      await request('PATCH', `/admin/persons/${encodeURIComponent(p.id)}`, { sources: want ? [...rest, ...presenceCaps] : rest });
    }
  }

  async function save(e: Event) {
    e.preventDefault();
    if (!form || !device) return;
    // Disabling takes the device out of dashboards, lists, commands and automations: ask first.
    if (form.disabled && !device.disabled) confirm.ask(t('admin.devices.confirm_disable', { name: device.name }), store, t('admin.devices.disable'));
    else await store();
  }

  async function store() {
    if (!form || !device) return;
    const f = form;
    const changed = f.disabled !== !!device.disabled;
    const ok = await act.run(async () => {
      await request('PATCH', `/admin/devices/${encodeURIComponent(id)}`, {
        name: f.name,
        area_id: f.area_id || null,
        category: f.category,
        ...(changed ? { disabled: f.disabled } : {})
      });
      if (isMobile(f) && presenceCaps.length > 0 && f.person_id !== personOf(persons)) await assignPerson(f.person_id);
    });
    if (ok) {
      form = null;
      await reload();
    }
  }

  // Deleting is only offered here (not in the device list): it removes the
  // device with its capabilities and history; a plugin may report it again.
  async function remove() {
    if (await act.run(() => request('DELETE', `/admin/devices/${encodeURIComponent(id)}`))) {
      form = null;
      await goto('/admin/devices');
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
      form = null;
      await reload();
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
  <div class="page-head">
    <h1 class="page-title">{device.name}{#if device.disabled} <Badge text={t('admin.devices.disabled_badge')} />{/if}</h1>
    <div class="actions">
      {#if zigbeeIeee}
        <a href={`/p/zigbee/device?ieee=${encodeURIComponent(zigbeeIeee)}`}>{t('admin.devices.manage_in_zigbee')}</a>
      {/if}
      <button type="button" class="secondary" onclick={edit}>{t('admin.edit')}</button>
    </div>
  </div>
  {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
  {#if device.disabled}<p class="meta" role="status">{t('admin.devices.disabled_device_hint')}</p>{/if}
  <div class="about">
    {#if device.manufacturer || device.model}
      <p class="meta">{[device.manufacturer, device.model].filter(Boolean).join(' · ')}</p>
    {/if}
    <dl class="facts">
      <!-- A mobile device without a room shows none: it moves with its person. -->
      {#if device.area_id || !isMobile(device)}<div><dt>{t('admin.devices.area')}</dt><dd>{areaName}</dd></div>{/if}
      <div><dt>{t('admin.devices.category')}</dt><dd>{device.category || '–'}</dd></div>
    </dl>
  </div>

  {#if reduced}
    {#if reduced.length === 0}
      <p role="status">{t('admin.merge.done_no_loss')}</p>
    {:else}
      <ReducedAccessView {reduced} {users} devices={before} />
    {/if}
  {/if}

  {#if viewError}<p class="error" role="alert">{viewError}</p>{/if}
  {#snippet capGrid(caps: typeof active)}
    <div class="caps">
      {#each caps as cap (cap.id)}
        <CapabilityCard
          {cap}
          view={viewCaps.get(cap.id)}
          isGroup={device.is_group}
          onsettings={() => (settingsId = cap.id)}
          onstats={!device.is_group && STAT_TYPES.has(cap.type) ? () => (statsId = cap.id) : undefined}
        />
      {/each}
    </div>
  {/snippet}
  {#each [{ key: 'controls', caps: controls }, { key: 'sensors', caps: sensors }] as part (part.key)}
    {#if part.caps.length > 0}
      <h2 class="caps-h">{t(`admin.devices.${part.key}`)}</h2>
      {@render capGrid(part.caps)}
    {/if}
  {/each}
  {#if disabled.length > 0}
    <!-- Disabled capabilities fold away; open or closed is remembered in this browser for every device. -->
    <details class="disabled-caps" open={showDisabled} ontoggle={(e) => rememberDisabled((e.currentTarget as HTMLDetailsElement).open)}>
      <summary><h2 class="caps-h">{t('admin.devices.disabled_section')} <span class="count">({disabled.length})</span></h2></summary>
      {#if showDisabled}{@render capGrid(disabled)}{/if}
    </details>
  {/if}

{/if}

{#if statsCap}
  {#key statsCap.id}
    <StatisticsDialog cap={statsCap} unit={statsUnit} onclose={() => (statsId = null)} />
  {/key}
{/if}

{#if device && settingsCap}
  {#key settingsCap.id}
    <CapabilityDialog cap={settingsCap} {device} {devices} {confirm} onchanged={reload} onclose={() => (settingsId = null)} />
  {/key}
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
      <label class="field">
        <span>{t('admin.devices.category')}</span>
        <input bind:value={form.category} list="device-categories" />
        <datalist id="device-categories">
          {#each ['phone', 'watch', 'tablet'] as c (c)}<option value={c}>{t(`admin.devices.categories.${c}`)}</option>{/each}
        </datalist>
      </label>
      {#if isMobile(form)}
        <label class="field">
          <span>{t('admin.devices.person')}</span>
          <select bind:value={form.person_id} disabled={presenceCaps.length === 0}>
            <option value="">{t('admin.devices.no_person')}</option>
            {#each persons as p (p.id)}<option value={p.id}>{p.name}</option>{/each}
          </select>
          <span class="meta">{presenceCaps.length === 0 ? t('admin.devices.person_no_source') : t('admin.devices.person_hint')}</span>
        </label>
      {/if}
      <label class="check">
        <input type="checkbox" bind:checked={form.disabled} />
        <span>{t('admin.devices.disabled_field')}</span>
      </label>
      <p class="meta">{t('admin.devices.disabled_field_hint')}</p>
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button
          type="button"
          class="danger delete"
          disabled={act.busy}
          onclick={() => confirm.ask(t('admin.devices.confirm_delete', { name: device?.name ?? '' }), remove, t('admin.delete'))}>{t('admin.devices.delete_device')}</button>
        <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{t('common.save')}</button>
      </div>
    </form>
      <!-- Merging is part of editing the device (rarely needed, so not on the page itself). -->
      <section class="merge" aria-labelledby="merge-h">
        <h2 id="merge-h">{t('admin.devices.merge_with')}</h2>
        <p class="meta">{t('admin.devices.merge_hint')}</p>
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
            onclick={() => confirm.ask(t('admin.devices.confirm_merge', { from: devices.find((d) => d.id === mergeFrom)?.name ?? '', into: device?.name ?? '' }), merge, t('admin.devices.merge'))}
          >
            {t('admin.devices.merge')}
          </button>
        </div>
      </section>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />

<style>
  /* Below the page head: manufacturer/model, room and category. */
  .about {
    margin-top: calc(-1 * var(--space-2));
  }
  .about .meta {
    margin: 0;
  }
  .merge {
    margin-top: var(--space-5);
    padding-top: var(--space-4);
    border-top: 1px solid var(--color-border);
  }
  h2 {
    font-size: 1.1rem;
    margin: 0 0 0.6rem;
  }
  .facts {
    display: flex;
    flex-wrap: wrap;
    gap: 0.2rem 1.5rem;
    margin: 0.4rem 0 0;
  }
  .facts div {
    display: flex;
    gap: 0.4rem;
  }
  dt {
    color: var(--color-text-muted);
  }
  dd {
    margin: 0;
  }
  .caps-h {
    margin-top: 1.5rem;
  }
  .disabled-caps > summary {
    cursor: pointer;
    list-style: revert;
  }
  .disabled-caps > summary .caps-h {
    display: inline;
  }
  .count {
    color: var(--color-text-muted);
    font-weight: 400;
    font-size: 0.9em;
  }
  .caps {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(100%, 17rem), 1fr));
    gap: var(--space-3);
    margin-bottom: 1rem;
    /* A card keeps its own height: next to a tall card (vacuum, select) a
       switch must not stretch to the height of the row. */
    align-items: start;
  }
  /* Deleting sits apart from cancel and save, at the start of the row. */
  .actions .delete {
    margin-right: auto;
  }
</style>
