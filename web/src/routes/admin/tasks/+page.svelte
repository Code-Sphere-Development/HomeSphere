<script lang="ts">
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { accessSummary, createTaskList, deleteTaskList, listAdminTaskLists, listPersons, type AdminTaskList } from '$lib/admin/tasks';
  import { listAreas, listRoles, listUsers, type AdminArea, type AdminUser, type Role } from '$lib/admin/types';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';

  /**
   * Verwaltung › Aufgaben: the task lists with room or person, number of
   * open tasks and who may use them. A list's page sets it up; the tasks
   * themselves are kept on the Aufgaben dashboard.
   */
  let lists = $state<AdminTaskList[]>([]);
  let users = $state<AdminUser[]>([]);
  let roles = $state<Role[]>([]);
  let areas = $state<AdminArea[]>([]);
  let persons = $state<{ id: string; name: string }[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let form = $state<null | { name: string }>(null);
  const act = new Act();
  const confirm = new Confirmer();

  async function load() {
    try {
      [lists, users, roles, areas, persons] = await Promise.all([listAdminTaskLists(), listUsers(), listRoles(), listAreas(), listPersons()]);
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  /** "Küche", "Anna" or "Küche · Anna"; "" with neither. */
  function owner(l: AdminTaskList): string {
    const area = areas.find((a) => a.id === l.area_id)?.name ?? '';
    const person = persons.find((p) => p.id === l.person_id)?.name ?? '';
    return [area, person].filter(Boolean).join(' · ');
  }
  const count = (l: AdminTaskList) => (l.overdue_count > 0 ? t('admin.tasks.count_overdue', { open: l.open_count, overdue: l.overdue_count }) : String(l.open_count));

  const columns = [
    { key: 'name', label: t('admin.tasks.name'), sortable: true },
    { key: 'owner', label: t('admin.tasks.owner'), sortable: true, value: owner },
    { key: 'open', label: t('admin.tasks.open'), sortable: true, value: count, sortValue: (l: AdminTaskList) => [l.open_count, l.overdue_count] },
    { key: 'access', label: t('admin.tasks.access'), value: (l: AdminTaskList) => accessSummary(l.access, users, roles) }
  ];
  const href = (l: AdminTaskList) => `/admin/tasks/${encodeURIComponent(l.id)}`;

  async function create(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
    let id = '';
    if (await act.run(async () => (id = (await createTaskList(f.name)).id))) {
      form = null;
      // Next: room, reminders and who may use it (without entries only admins see it).
      await goto(`/admin/tasks/${encodeURIComponent(id)}`);
    }
  }

  async function remove(l: AdminTaskList) {
    if (await act.run(() => deleteTaskList(l.id))) await load();
  }
</script>

<svelte:head><title>{t('admin.tasks.title')}</title></svelte:head>

<div class="page-head">
  <h1 class="page-title">{t('admin.tasks.title')}</h1>
  <div class="actions">
    <button type="button" onclick={() => ((act.error = ''), (form = { name: '' }))}>{t('admin.tasks.create')}</button>
  </div>
</div>
<p class="meta">{t('admin.tasks.intro')}</p>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error && !form}<p class="error" role="alert">{act.error}</p>{/if}

{#if loaded}
  <DataTable
    {columns}
    rows={lists}
    rowKey={(l) => l.id}
    defaultSort={{ key: 'name', dir: 'asc' }}
    caption={t('admin.tasks.title')}
    rowHref={href}
    empty={t('admin.tasks.none')}
  >
    {#snippet cell(l, col, text)}
      {#if col.key === 'name'}<a href={href(l)}>{text}</a>{:else}{text}{/if}
    {/snippet}
    {#snippet actions(l)}
      <button type="button" class="danger" onclick={() => confirm.ask(t('admin.tasks.confirm_delete', { name: l.name }), () => remove(l), t('admin.delete'))}>
        {t('admin.delete')}
      </button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if form}
  <Dialog title={t('admin.tasks.create')} oncancel={() => (form = null)}>
    <form onsubmit={create}>
      <label class="field"><span>{t('admin.tasks.name')}</span><input bind:value={form.name} required /></label>
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{t('admin.tasks.create')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />
