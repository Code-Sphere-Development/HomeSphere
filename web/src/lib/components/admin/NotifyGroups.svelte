<script lang="ts">
  import { onMount } from 'svelte';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { listDevices, listUsers, type AdminDevice, type AdminUser } from '$lib/admin/types';
  import { compareNames } from '$lib/floors';
  import { errorMessage } from '$lib/errors';
  import { locale, t } from '$lib/i18n';
  import { deleteNotifyGroup, listNotifyGroups, saveNotifyGroup, type NotifyGroup } from '$lib/notify';
  import ConfirmHost from './ConfirmHost.svelte';
  import DataTable from './DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import { displayName } from '$lib/text';

  /**
   * Verwaltung › Benachrichtigungen › Empfängergruppen: named sets of users
   * and devices that automations address. Edited in a dialog.
   */
  let groups = $state<NotifyGroup[]>([]);
  let users = $state<AdminUser[]>([]);
  let devices = $state<AdminDevice[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  const act = new Act();
  const confirm = new Confirmer();

  let editing = $state<null | { id?: string; name: string; users: string[]; devices: string[] }>(null);
  let deviceQuery = $state('');

  async function load() {
    try {
      [groups, users, devices] = await Promise.all([listNotifyGroups(), listUsers(), listDevices()]);
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  const people = $derived(users.filter((u) => u.kind !== 'service').sort((a, b) => compareNames(a.display_name, b.display_name)));
  const realDevices = $derived(devices.filter((d) => !d.is_group).sort((a, b) => compareNames(a.name, b.name)));
  const shownDevices = $derived.by(() => {
    const q = deviceQuery.trim().toLocaleLowerCase($locale);
    return realDevices.filter((d) => !q || displayName(d.name).toLocaleLowerCase($locale).includes(q) || editing?.devices.includes(d.id));
  });

  const memberNames = (g: NotifyGroup) =>
    g.members
      .map((m) => (m.kind === 'user' ? users.find((u) => u.id === m.id)?.display_name : devices.find((d) => d.id === m.id)?.name) ?? t('admin.notify_groups.gone'))
      .sort(compareNames)
      .join(', ');
  const columns = $derived.by(() => {
    void $locale;
    return [
      { key: 'name', label: t('admin.notify_groups.name'), sortable: true, value: (g: NotifyGroup) => g.name },
      { key: 'members', label: t('admin.notify_groups.members'), value: (g: NotifyGroup) => memberNames(g) || '–' }
    ];
  });

  function open(g?: NotifyGroup) {
    act.error = '';
    deviceQuery = '';
    editing = g
      ? { id: g.id, name: g.name, users: g.members.filter((m) => m.kind === 'user').map((m) => m.id), devices: g.members.filter((m) => m.kind === 'device').map((m) => m.id) }
      : { name: '', users: [], devices: [] };
  }

  const toggle = (list: string[], id: string, on: boolean) => (on ? [...list, id] : list.filter((x) => x !== id));

  async function save(e: Event) {
    e.preventDefault();
    const d = editing;
    if (!d) return;
    const members = [...d.users.map((id) => ({ kind: 'user' as const, id })), ...d.devices.map((id) => ({ kind: 'device' as const, id }))];
    if (await act.run(() => saveNotifyGroup({ id: d.id, name: d.name.trim(), members }))) {
      editing = null;
      await load();
    }
  }

  async function remove(g: NotifyGroup) {
    if (await act.run(() => deleteNotifyGroup(g.id))) await load();
  }
</script>

<section class="card ae-section" aria-labelledby="h-groups">
  <div class="head">
    <h2 id="h-groups">{t('admin.notify_groups.title')}</h2>
    <button type="button" onclick={() => open()}>{t('admin.notify_groups.add')}</button>
  </div>
  <p class="meta">{t('admin.notify_groups.hint')}</p>
  {#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
  {#if act.error && !editing}<p class="error" role="alert">{act.error}</p>{/if}
  {#if loaded}
    <DataTable {columns} rows={groups} rowKey={(g) => g.id} defaultSort={{ key: 'name', dir: 'asc' }} caption={t('admin.notify_groups.title')} empty={t('admin.notify_groups.none')}>
      {#snippet actions(g)}
        <button type="button" class="secondary" onclick={() => open(g)}>{t('admin.edit')}</button>
        <button type="button" class="danger" onclick={() => confirm.ask(t('admin.notify_groups.confirm_delete', { name: g.name }), () => remove(g), t('admin.delete'))}>{t('admin.delete')}</button>
      {/snippet}
    </DataTable>
  {:else}
    <p class="meta">{t('common.loading')}</p>
  {/if}
</section>

{#if editing}
  <Dialog title={editing.id ? t('admin.notify_groups.edit') : t('admin.notify_groups.add')} oncancel={() => (editing = null)}>
    <form class="group-form" onsubmit={save}>
      <label class="field"><span>{t('admin.notify_groups.name')}</span><input bind:value={editing.name} required maxlength="60" autocomplete="off" /></label>
      <fieldset class="choices">
        <legend>{t('admin.notify_groups.people')}</legend>
        {#each people as u (u.id)}
          <label><input type="checkbox" checked={editing.users.includes(u.id)} onchange={(e) => editing && (editing.users = toggle(editing.users, u.id, e.currentTarget.checked))} /> {u.display_name}</label>
        {:else}<p class="meta">{t('admin.notify_groups.no_people')}</p>{/each}
      </fieldset>
      <fieldset class="choices">
        <legend>{t('admin.notify_groups.devices')}</legend>
        <p class="meta">{t('admin.notify_groups.devices_hint')}</p>
        <label class="field"><span>{t('common.search')}</span><input type="search" bind:value={deviceQuery} /></label>
        <div class="device-list">
          {#each shownDevices as d (d.id)}
            <label><input type="checkbox" checked={editing.devices.includes(d.id)} onchange={(e) => editing && (editing.devices = toggle(editing.devices, d.id, e.currentTarget.checked))} /> {displayName(d.name)}</label>
          {:else}<p class="meta">{t('admin.notify_groups.no_devices')}</p>{/each}
        </div>
      </fieldset>
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (editing = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy || !editing.name.trim()}>{t('common.save')}</button>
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
    gap: var(--space-3);
  }
  .head h2 {
    margin: 0;
  }
  .group-form {
    display: grid;
    gap: var(--space-3);
  }
  .device-list {
    display: grid;
    gap: var(--space-1);
    max-height: 16rem;
    overflow: auto;
  }
</style>
