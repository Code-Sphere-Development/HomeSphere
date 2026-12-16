<script lang="ts">
  import { onMount } from 'svelte';
  import { page } from '$app/state';
  import { goto } from '$app/navigation';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { label } from '$lib/admin/format';
  import { autoDeviceType, DEVICE_CATEGORIES, isMobile, listAreasWithFloors, listDevices, listUsers, type AdminArea, type AdminDevice, type AdminUser, type ReducedAccess } from '$lib/admin/types';
  import AreaOptions from '$lib/components/AreaOptions.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import Badge from '$lib/components/market/Badge.svelte';
  import type { Floor } from '$lib/floors';
  import { locale, t } from '$lib/i18n';
  import { app } from '$lib/stores/app';
  import { integrationResolver } from '$lib/integrations';
  import { errorMessage } from '$lib/errors';
  import CapabilityChip from '$lib/components/admin/CapabilityChip.svelte';
  import CapabilityHero from '$lib/components/admin/CapabilityHero.svelte';
  import CapabilityParts from '$lib/components/admin/CapabilityParts.svelte';
  import CapabilityRow from '$lib/components/admin/CapabilityRow.svelte';
  import CapabilityDialog from '$lib/components/admin/CapabilityDialog.svelte';
  import StatisticsDialog from '$lib/components/admin/StatisticsDialog.svelte';
  import { STAT_TYPES } from '$lib/statistics';
  import { loadDevice, type Device } from '$lib/devices';
  import { createCapabilityWatcher } from '$lib/live';
  import { onAccessChanged, onDeviceChanged, onReconnected } from '$lib/ws';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import { capParts } from '$lib/admin/capParts';
  import { groupCapabilities, PART_TYPES } from '$lib/admin/capGroups';
  import { orderByKind } from '$lib/admin/capOrder';
  import ReducedAccessView from '$lib/components/admin/ReducedAccess.svelte';
  import { displayName } from '$lib/text';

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
  // The integrations behind the device by their names (the plugin list the web already holds), the ID as a last resort.
  const integrations = $derived.by(() => {
    const info = integrationResolver($app.plugins, [], $locale);
    return [...new Set((device?.sources ?? []).map((s) => s.plugin_id))].map((id) => info(id).name).join(', ');
  });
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
  // Main functions on top, everything else as rows in groups (a plugin's "group" attribute, else by kind);
  // the groups' attributes come from the viewer's form.
  const grouped = $derived(groupCapabilities(active, isControl, (c) => viewCaps.get(c.id)?.attributes));
  // Chips (battery, "featured") sit in the first main bar, or in a plain bar without one.
  // The rows a box shows: a capability with parts counts each of its parts.
  const rowCount = (caps: { id: string; type: string }[]) =>
    caps.reduce((n, c) => n + (PART_TYPES.has(c.type) ? Math.max(1, capParts(c.type, viewCaps.get(c.id)?.commands ?? [], viewCaps.get(c.id)?.attributes).length) : 1), 0);
  const groupTitle = (g: { name?: string; builtin?: string; main?: { name: string } }) =>
    g.name ?? g.main?.name ?? t(`admin.devices.group_${g.builtin}`);
  // Disabled capabilities: only here, below the others; everywhere else they are hidden.
  const disabled = $derived(orderByKind((device?.capabilities ?? []).filter((c) => c.disabled), isControl));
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

  /** What the device is while its type is on "automatic" (from its main capability), translated; '' if it has none. */
  const autoType = $derived.by(() => {
    const dt = device ? autoDeviceType(device.capabilities) : '';
    return dt ? label('display_types', dt) : '';
  });

  /** The translated device type; a value we do not know shows raw. None: "Automatisch · Steckdose" (what the device reports), a dash only without capabilities. */
  function categoryLabel(c: string | null | undefined): string {
    if (!c) return autoType ? t('admin.devices.category_auto_is', { type: autoType }) : '–';
    return (DEVICE_CATEGORIES as readonly string[]).includes(c) ? t(`admin.devices.categories.${c}`) : c;
  }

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
    if (form.disabled && !device.disabled) confirm.ask(t('admin.devices.confirm_disable', { name: displayName(device.name) }), store, t('admin.devices.disable'));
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

<svelte:head><title>{device ? displayName(device.name) : t('admin.devices.title')}</title></svelte:head>

{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if !loaded}
  <p class="meta">{t('common.loading')}</p>
{:else if !device}
  <p class="meta">{t('common.not_found')}</p>
{:else}
  <div class="page-head">
    <h1 class="page-title">{displayName(device.name)}{#if device.disabled} <Badge text={t('admin.devices.disabled_badge')} />{/if}</h1>
    <div class="actions">
      {#if zigbeeIeee}
        <a href={`/p/zigbee/device?ieee=${encodeURIComponent(zigbeeIeee)}`}>{t('admin.devices.manage_in_zigbee')}</a>
      {/if}
      <button type="button" class="secondary" onclick={edit}>{t('admin.edit')}</button>
    </div>
  </div>
  {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
  {#if device.disabled}<p class="meta" role="status">{t('admin.devices.disabled_device_hint')}</p>{/if}
  <!-- One meta line under the title: manufacturer · model, room, category. A mobile device without a room shows none: it moves with its person. -->
  <p class="meta about">
    {#if device.manufacturer || device.model}<span>{[device.manufacturer, device.model].filter(Boolean).join(' · ')}</span>{/if}
    {#if integrations}<span>{t('admin.devices.integration')} <b>{integrations}</b></span>{/if}
    {#if device.area_id || !isMobile(device)}<span>{t('admin.devices.area')} <b>{areaName}</b></span>{/if}
    <span>{t('admin.devices.category')} <b>{categoryLabel(device.category)}</b></span>
  </p>

  {#if reduced}
    {#if reduced.length === 0}
      <p role="status">{t('admin.merge.done_no_loss')}</p>
    {:else}
      <ReducedAccessView {reduced} {users} devices={before} />
    {/if}
  {/if}

  {#if viewError}<p class="error" role="alert">{viewError}</p>{/if}
  {#snippet chipList()}
    {#each grouped.chips as c (c.id)}<CapabilityChip cap={c} view={viewCaps.get(c.id)} isGroup={device.is_group} />{/each}
  {/snippet}
  {#snippet capRow(cap: typeof active[number])}
    <CapabilityRow
      {cap}
      view={viewCaps.get(cap.id)}
      isGroup={device.is_group}
      onsettings={() => (settingsId = cap.id)}
      onstats={!device.is_group && STAT_TYPES.has(cap.type) ? () => (statsId = cap.id) : undefined}
    />
  {/snippet}
  {#snippet partRows(cap: typeof active[number], named: boolean)}
    <CapabilityParts
      {cap}
      prefix={named ? cap.name : undefined}
      view={viewCaps.get(cap.id)}
      isGroup={device.is_group}
      onsettings={() => (settingsId = cap.id)}
      onstats={!device.is_group && STAT_TYPES.has(cap.type) ? () => (statsId = cap.id) : undefined}
    />
  {/snippet}
  {#each grouped.heroes as cap, i (cap.id)}
    <CapabilityHero
      {cap}
      view={viewCaps.get(cap.id)}
      isGroup={device.is_group}
      onsettings={() => (settingsId = cap.id)}
      onstats={!device.is_group && STAT_TYPES.has(cap.type) ? () => (statsId = cap.id) : undefined}
    >
      {#if i === 0 && grouped.chips.length > 0}{@render chipList()}{/if}
    </CapabilityHero>
  {/each}
  {#if grouped.heroes.length === 0 && grouped.chips.length > 0}
    <div class="chipbar">{@render chipList()}</div>
  {/if}
  {#if grouped.groups.length > 0}
    <div class="groups">
      {#each grouped.groups as g, i (g.key)}
        <section class="panel" aria-labelledby={`grp-${i}`}>
          <h2 id={`grp-${i}`} class="panel-h">{groupTitle(g)} <span class="count">{rowCount(g.caps)}</span></h2>
          {#if g.main}
            {@render partRows(g.main, false)}
          {:else}
            {#each g.caps as cap (cap.id)}
              {#if PART_TYPES.has(cap.type)}{@render partRows(cap, g.caps.filter((c) => PART_TYPES.has(c.type)).length > 1)}{:else}{@render capRow(cap)}{/if}
            {/each}
          {/if}
        </section>
      {/each}
    </div>
  {/if}
  {#if disabled.length > 0}
    <!-- Disabled capabilities fold away; open or closed is remembered in this browser for every device. -->
    <details class="panel disabled-caps" open={showDisabled} ontoggle={(e) => rememberDisabled((e.currentTarget as HTMLDetailsElement).open)}>
      <summary><h2 class="panel-h">{t('admin.devices.disabled_section')} <span class="count">{disabled.length}</span></h2></summary>
      {#if showDisabled}{#each disabled as cap (cap.id)}{@render capRow(cap)}{/each}{/if}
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
        <select bind:value={form.category}>
          <option value="">{autoType ? t('admin.devices.category_auto_option', { type: autoType }) : t('admin.devices.category_auto')}</option>
          {#each DEVICE_CATEGORIES as c (c)}<option value={c}>{t(`admin.devices.categories.${c}`)}</option>{/each}
          <!-- A value set by an earlier version, a plugin or an import stays selectable, so saving keeps it. -->
          {#if form.category && !(DEVICE_CATEGORIES as readonly string[]).includes(form.category)}
            <option value={form.category}>{form.category}</option>
          {/if}
        </select>
        <span class="meta">{t('admin.devices.category_hint')}</span>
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
          onclick={() => confirm.ask(t('admin.devices.confirm_delete', { name: displayName(device?.name) }), remove, t('admin.delete'))}>{t('admin.devices.delete_device')}</button>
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
              {#each others as d (d.id)}<option value={d.id}>{displayName(d.name)}</option>{/each}
            </select>
          </label>
          <button
            type="button"
            class="secondary"
            disabled={!mergeFrom || act.busy}
            onclick={() => confirm.ask(t('admin.devices.confirm_merge', { from: displayName(devices.find((d) => d.id === mergeFrom)?.name), into: displayName(device?.name) }), merge, t('admin.devices.merge'))}
          >
            {t('admin.devices.merge')}
          </button>
        </div>
      </section>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />

<style>
  /* Below the page head: manufacturer/model, room and category in one line. */
  .about {
    display: flex;
    flex-wrap: wrap;
    gap: 0.2rem 0.6rem;
    margin: calc(-1 * var(--space-2)) 0 var(--space-4);
  }
  .about span + span::before {
    content: '·';
    margin-right: 0.6rem;
  }
  .about b {
    color: var(--color-text);
    font-weight: 500;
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
  /* Without a main function the chips stand in a plain bar above the groups. */
  .chipbar {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    margin-bottom: var(--space-4);
  }
  /* Group boxes: two columns on wide screens (a box is never split), one on a phone. */
  .groups {
    columns: 2 30rem;
    column-gap: var(--space-4);
    /* The last box's bottom margin is lost at the end of the columns, so the gap to what follows (the folded "disabled" box) is set here. */
    margin-bottom: var(--space-4);
  }
  .panel {
    break-inside: avoid;
    background: var(--color-surface-raised);
    border: 1px solid var(--color-border-subtle);
    border-radius: var(--radius-l);
    margin: 0 0 var(--space-4);
    overflow: hidden;
  }
  .panel-h {
    display: flex;
    justify-content: space-between;
    gap: var(--space-2);
    margin: 0;
    padding: 0.7rem var(--space-4) 0.35rem;
    font-size: 0.8rem;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    color: var(--color-text-muted);
  }
  .count {
    text-transform: none;
    letter-spacing: 0;
    font-weight: 400;
  }
  .disabled-caps > summary {
    cursor: pointer;
    list-style: none;
    display: block;
  }
  .disabled-caps > summary::-webkit-details-marker {
    display: none;
  }
  .disabled-caps > summary .panel-h::before {
    content: '▸';
    margin-right: var(--space-2);
  }
  .disabled-caps[open] > summary .panel-h::before {
    content: '▾';
  }
  .disabled-caps > summary .panel-h {
    justify-content: flex-start;
  }
  .disabled-caps > summary .count {
    margin-left: auto;
  }
  /* Deleting sits apart from cancel and save, at the start of the row. */
  .actions .delete {
    margin-right: auto;
  }
</style>
