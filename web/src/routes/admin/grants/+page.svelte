<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { fromLocalInput, label, toLocalInput } from '$lib/admin/format';
  import { listAreasWithFloors, listDevices, listRoles, listUsers, type AdminArea, type AdminDevice, type AdminUser, type Grant, type Role } from '$lib/admin/types';
  import { formatDate, t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import type { FilterChip } from '$lib/admin/table';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import FilterBar from '$lib/components/admin/FilterBar.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import AreaOptions from '$lib/components/AreaOptions.svelte';
  import type { Floor } from '$lib/floors';

  let grants = $state<Grant[]>([]);
  let users = $state<AdminUser[]>([]);
  let roles = $state<Role[]>([]);
  let areas = $state<AdminArea[]>([]);
  let floors = $state<Floor[]>([]);
  let devices = $state<AdminDevice[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let fUser = $state('');
  let fRole = $state('');
  let fTarget = $state('');
  const act = new Act();
  const confirm = new Confirmer();

  async function loadGrants() {
    const q = new URLSearchParams();
    if (fUser) q.set('user_id', fUser);
    if (fRole) q.set('role_id', fRole);
    if (fTarget) q.set('target_id', fTarget);
    const s = q.toString();
    try {
      grants = (await request<{ grants: Grant[] }>('GET', `/admin/grants${s ? `?${s}` : ''}`)).grants;
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
  }
  onMount(async () => {
    try {
      let rooms;
      [users, roles, rooms, devices] = await Promise.all([listUsers(), listRoles(), listAreasWithFloors(), listDevices()]);
      ({ areas, floors } = rooms);
    } catch (e) {
      loadError = errorMessage(e);
    }
    await loadGrants();
    loaded = true;
  });

  const nonGroups = $derived(devices.filter((d) => !d.is_group));
  const caps = $derived(nonGroups.flatMap((d) => d.capabilities.map((c) => ({ id: c.id, text: `${d.name} / ${c.name}` }))));

  function targetName(g: Grant): string {
    switch (g.target_kind) {
      case 'all':
        return t('admin.grants.targets.all');
      case 'area':
        return areas.find((a) => a.id === g.target_id)?.name ?? g.target_id;
      case 'device':
        return devices.find((d) => d.id === g.target_id)?.name ?? g.target_id;
      default:
        return caps.find((c) => c.id === g.target_id)?.text ?? g.target_id;
    }
  }
  const validity = (g: Grant) => {
    const f = (s: string | null) => (s ? formatDate(new Date(s)) : '…');
    return g.valid_from || g.valid_until ? `${f(g.valid_from)} – ${f(g.valid_until)}` : t('admin.grants.always');
  };
  const subject = (g: Grant) => (g.role_id ? t('admin.effective.role', { name: g.subject_name }) : g.subject_name);

  // The search filters what is loaded; user, role and target ask the core.
  let query = $state('');
  const shownGrants = $derived.by(() => {
    const q = query.trim().toLocaleLowerCase();
    return q ? grants.filter((g) => [subject(g), targetName(g)].some((x) => x.toLocaleLowerCase().includes(q))) : grants;
  });
  const targetLabel = (id: string) => {
    const a = areas.find((x) => x.id === id);
    return a ? `${t('admin.grants.targets.area')}: ${a.name}` : `${t('admin.grants.targets.device')}: ${devices.find((d) => d.id === id)?.name ?? id}`;
  };
  const chips = $derived.by((): FilterChip[] => {
    const out: FilterChip[] = [];
    const drop = (fn: () => void) => () => (fn(), void loadGrants());
    if (fUser) out.push({ key: 'user', label: `${t('admin.grants.filter_user')}: ${users.find((u) => u.id === fUser)?.display_name ?? fUser}`, remove: drop(() => (fUser = '')) });
    if (fRole) out.push({ key: 'role', label: `${t('admin.grants.filter_role')}: ${roles.find((r) => r.id === fRole)?.name ?? fRole}`, remove: drop(() => (fRole = '')) });
    if (fTarget) out.push({ key: 'target', label: `${t('admin.grants.filter_target')}: ${targetLabel(fTarget)}`, remove: drop(() => (fTarget = '')) });
    return out;
  });
  function resetFilters() {
    fUser = fRole = fTarget = '';
    void loadGrants();
  }

  const columns = [
    {
      key: 'subject',
      label: t('admin.grants.subject'),
      sortable: true,
      value: subject,
      // Subject, then kind of target, then its name (the default order).
      sortValue: (g: Grant) => [g.subject_name, g.role_id ? 1 : 0, g.target_kind, targetName(g)]
    },
    { key: 'kind', label: t('admin.grants.target_kind'), sortable: true, value: (g: Grant) => label('admin.grants.targets', g.target_kind) },
    { key: 'target', label: t('admin.grants.target'), sortable: true, value: targetName },
    { key: 'level', label: t('admin.grants.level'), sortable: true, value: (g: Grant) => label('admin.grants.levels', g.level) },
    { key: 'valid', label: t('admin.grants.validity'), value: validity }
  ];

  let form = $state<null | {
    id: string;
    subjectKind: 'user' | 'role';
    subjectId: string;
    targetKind: Grant['target_kind'];
    targetId: string;
    level: Grant['level'];
    from: string;
    until: string;
  }>(null);

  function openCreate() {
    act.error = '';
    form = { id: '', subjectKind: 'user', subjectId: '', targetKind: 'all', targetId: '', level: 'view', from: '', until: '' };
  }
  function openEdit(g: Grant) {
    act.error = '';
    form = {
      id: g.id,
      subjectKind: g.role_id ? 'role' : 'user',
      subjectId: g.role_id ?? g.user_id ?? '',
      targetKind: g.target_kind,
      targetId: g.target_id,
      level: g.level,
      from: toLocalInput(g.valid_from),
      until: toLocalInput(g.valid_until)
    };
  }

  async function save(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
    const from = fromLocalInput(f.from);
    const until = fromLocalInput(f.until);
    if (from && until && new Date(until) <= new Date(from)) {
      act.error = t('admin.grants.bad_period');
      return;
    }
    const ok = await act.run(() =>
      f.id
        ? request('PATCH', `/admin/grants/${encodeURIComponent(f.id)}`, { level: f.level, valid_from: from, valid_until: until })
        : request('POST', '/admin/grants', {
            ...(f.subjectKind === 'user' ? { user_id: f.subjectId } : { role_id: f.subjectId }),
            target_kind: f.targetKind,
            target_id: f.targetKind === 'all' ? '' : f.targetId,
            level: f.level,
            valid_from: from,
            valid_until: until
          })
    );
    if (ok) {
      form = null;
      await loadGrants();
    }
  }

  async function remove(g: Grant) {
    if (await act.run(() => request('DELETE', `/admin/grants/${encodeURIComponent(g.id)}`))) await loadGrants();
  }
</script>

<svelte:head><title>{t('admin.grants.title')}</title></svelte:head>

<div class="page-head">
  <h1 class="page-title">{t('admin.grants.title')}</h1>
  <div class="actions"><button type="button" onclick={openCreate}>{t('admin.grants.create')}</button></div>
</div>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error && !form}<p class="error" role="alert">{act.error}</p>{/if}

<FilterBar {chips} onreset={resetFilters} id="grant-filters">
  {#snippet search()}
    <label class="field"><span>{t('common.search')}</span><input type="search" bind:value={query} /></label>
  {/snippet}
  <label class="field">
    <span>{t('admin.grants.filter_user')}</span>
    <select bind:value={fUser} onchange={loadGrants}>
      <option value="">{t('admin.all')}</option>
      {#each users as u (u.id)}<option value={u.id}>{u.display_name}</option>{/each}
    </select>
  </label>
  <label class="field">
    <span>{t('admin.grants.filter_role')}</span>
    <select bind:value={fRole} onchange={loadGrants}>
      <option value="">{t('admin.all')}</option>
      {#each roles as r (r.id)}<option value={r.id}>{r.name}</option>{/each}
    </select>
  </label>
  <label class="field">
    <span>{t('admin.grants.filter_target')}</span>
    <select bind:value={fTarget} onchange={loadGrants}>
      <option value="">{t('admin.all')}</option>
      <AreaOptions {areas} {floors} label={t('admin.grants.targets.area') + ': '} />
      {#each nonGroups as d (d.id)}<option value={d.id}>{t('admin.grants.targets.device')}: {d.name}</option>{/each}
    </select>
  </label>
</FilterBar>

{#if loaded}
  <DataTable {columns} rows={shownGrants} rowKey={(g) => g.id} defaultSort={{ key: 'subject', dir: 'asc' }} caption={t('admin.grants.title')}>
    {#snippet actions(g)}
      <button type="button" class="secondary" onclick={() => openEdit(g)}>{t('admin.edit')}</button>
      <button type="button" class="danger" onclick={() => confirm.ask(t('admin.grants.confirm_delete', { subject: subject(g), target: targetName(g) }), () => remove(g), t('admin.delete'))}>
        {t('admin.delete')}
      </button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if form}
  <Dialog title={form.id ? t('admin.grants.edit') : t('admin.grants.create')} oncancel={() => (form = null)}>
    <form onsubmit={save}>
      {#if form.id === ''}
        <fieldset class="choices">
          <legend>{t('admin.grants.subject')}</legend>
          <label><input type="radio" bind:group={form.subjectKind} value="user" onchange={() => form && (form.subjectId = '')} /> {t('admin.grants.subject_user')}</label>
          <label><input type="radio" bind:group={form.subjectKind} value="role" onchange={() => form && (form.subjectId = '')} /> {t('admin.grants.subject_role')}</label>
        </fieldset>
        <label class="field">
          <span>{form.subjectKind === 'user' ? t('admin.grants.subject_user') : t('admin.grants.subject_role')}</span>
          <select bind:value={form.subjectId} required>
            <option value="" disabled></option>
            {#if form.subjectKind === 'user'}
              {#each users as u (u.id)}<option value={u.id}>{u.display_name}</option>{/each}
            {:else}
              {#each roles as r (r.id)}<option value={r.id}>{r.name}</option>{/each}
            {/if}
          </select>
        </label>
        <label class="field">
          <span>{t('admin.grants.target_kind')}</span>
          <select bind:value={form.targetKind} onchange={() => form && (form.targetId = '')}>
            {#each ['all', 'area', 'device', 'capability'] as k (k)}<option value={k}>{label('admin.grants.targets', k)}</option>{/each}
          </select>
        </label>
        {#if form.targetKind !== 'all'}
          <label class="field">
            <span>{t('admin.grants.target')}</span>
            <select bind:value={form.targetId} required>
              <option value="" disabled></option>
              {#if form.targetKind === 'area'}
                <AreaOptions {areas} {floors} />
              {:else if form.targetKind === 'device'}
                {#each nonGroups as d (d.id)}<option value={d.id}>{d.name}</option>{/each}
              {:else}
                {#each caps as c (c.id)}<option value={c.id}>{c.text}</option>{/each}
              {/if}
            </select>
          </label>
        {/if}
      {/if}
      <label class="field">
        <span>{t('admin.grants.level')}</span>
        <select bind:value={form.level}>
          {#each ['none', 'view', 'control'] as l (l)}<option value={l}>{label('admin.grants.levels', l)}</option>{/each}
        </select>
      </label>
      <label class="field"><span>{t('admin.grants.valid_from')}</span><input type="datetime-local" bind:value={form.from} /></label>
      <label class="field"><span>{t('admin.grants.valid_until')}</span><input type="datetime-local" bind:value={form.until} /></label>
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />
