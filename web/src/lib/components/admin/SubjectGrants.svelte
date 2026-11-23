<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { label } from '$lib/admin/format';
  import { grantTargetName, grantValidity, TARGET_ORDER } from '$lib/admin/grants';
  import type { AdminArea, AdminDevice, AdminUser, Grant, Role } from '$lib/admin/types';
  import type { Floor } from '$lib/floors';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import GrantDialog from '$lib/components/admin/GrantDialog.svelte';

  /**
   * The grants of one role or user, with "Recht hinzufügen" (the grant
   * dialog of the Freigaben page, subject fixed), edit and delete. Ordered
   * by kind of target (all, room, device, capability), then its name.
   */
  let {
    subject,
    name,
    users,
    roles,
    areas,
    floors,
    devices,
    onchanged
  }: {
    subject: { kind: 'user' | 'role'; id: string };
    /** The role's or user's name, for the delete question. */
    name: string;
    users: AdminUser[];
    roles: Role[];
    areas: AdminArea[];
    floors: Floor[];
    devices: AdminDevice[];
    /** Grants changed (e.g. the effective rights reload). */
    onchanged?: () => void | Promise<void>;
  } = $props();

  let grants = $state<Grant[]>([]);
  let loaded = $state(false);
  let error = $state('');
  let editing = $state<Grant | null | undefined>(undefined);
  const act = new Act();
  const confirm = new Confirmer();

  async function load() {
    try {
      const q = `${subject.kind === 'user' ? 'user_id' : 'role_id'}=${encodeURIComponent(subject.id)}`;
      // Only grants of exactly this subject (the core filters the same way).
      const all = (await request<{ grants: Grant[] }>('GET', `/admin/grants?${q}`)).grants;
      grants = all.filter((g) => (subject.kind === 'user' ? g.user_id === subject.id : g.role_id === subject.id));
      error = '';
    } catch (e) {
      error = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  async function changed() {
    await load();
    await onchanged?.();
  }

  const ctx = $derived({ areas, floors, devices });
  const targetName = (g: Grant) => grantTargetName(g, ctx);
  const columns = [
    {
      key: 'kind',
      label: t('admin.grants.target_kind'),
      sortable: true,
      value: (g: Grant) => label('admin.grants.targets', g.target_kind),
      sortValue: (g: Grant) => [TARGET_ORDER.indexOf(g.target_kind), targetName(g)]
    },
    { key: 'target', label: t('admin.grants.target'), sortable: true, value: targetName },
    { key: 'level', label: t('admin.grants.level'), sortable: true, value: (g: Grant) => label('admin.grants.levels', g.level) },
    { key: 'valid', label: t('admin.grants.validity'), value: grantValidity }
  ];

  async function remove(g: Grant) {
    if (await act.run(() => request('DELETE', `/admin/grants/${encodeURIComponent(g.id)}`))) await changed();
  }
</script>

<div class="head">
  <h2 class="title">{subject.kind === 'role' ? t('admin.roles.rights') : t('admin.effective.direct')}</h2>
  <button type="button" onclick={() => ((act.error = ''), (editing = null))}>{t('admin.roles.add_right')}</button>
</div>
{#if error}<p class="error" role="alert">{error}</p>{/if}
{#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
{#if loaded}
  <DataTable {columns} rows={grants} rowKey={(g) => g.id} defaultSort={{ key: 'kind', dir: 'asc' }} caption={t('admin.roles.rights')} empty={t('admin.roles.no_rights')}>
    {#snippet actions(g)}
      <button type="button" class="secondary" onclick={() => (editing = g)}>{t('admin.edit')}</button>
      <button type="button" class="danger" onclick={() => confirm.ask(t('admin.grants.confirm_delete', { subject: name, target: targetName(g) }), () => remove(g), t('admin.delete'))}>
        {t('admin.delete')}
      </button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if editing !== undefined}
  <GrantDialog
    grant={editing}
    {subject}
    {users}
    {roles}
    {areas}
    {floors}
    {devices}
    oncancel={() => (editing = undefined)}
    onsaved={async () => {
      editing = undefined;
      await changed();
    }}
  />
{/if}

<ConfirmHost c={confirm} />

<style>
  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-3);
    margin: var(--space-5) 0 var(--space-3);
  }
  .title {
    font-size: var(--font-size-l);
    margin: 0;
  }
</style>
