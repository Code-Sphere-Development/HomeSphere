<script lang="ts">
  import { onMount } from 'svelte';
  import { PHONE_MAX } from '$lib/formfactor';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { accessSubjectName, dashboardOpenToAll, type AccessEntry } from '$lib/admin/access';
  import { listRoles, listUsers, type AdminUser, type Role } from '$lib/admin/types';
  import { locale, t } from '$lib/i18n';
  import { reloadNavigation } from '$lib/stores/app';
  import { errorMessage } from '$lib/errors';
  import { convertDashboard, type Dashboard } from '$lib/dashboards';
  import type { DashboardTemplate } from '$lib/market';
  import AccessEditor from '$lib/components/admin/AccessEditor.svelte';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';

  type Row = Dashboard & { access: AccessEntry[] };

  let rows = $state<Row[]>([]);
  let templates = $state<DashboardTemplate[]>([]);
  let users = $state<AdminUser[]>([]);
  let roles = $state<Role[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  const act = new Act();
  const confirm = new Confirmer();

  async function load() {
    try {
      const [d, tpl, u, r] = await Promise.all([
        request<{ dashboards: Row[] }>('GET', '/admin/dashboards'),
        request<{ templates: DashboardTemplate[] }>('GET', '/dashboards/templates'),
        listUsers(),
        listRoles()
      ]);
      rows = d.dashboards;
      templates = tpl.templates;
      users = u;
      roles = r;
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  // Order, titles, icons and sidebar visibility are the sidebar's, too: a
  // dashboard change emits no access_changed, so the navigation is reloaded
  // here (a failure only leaves the sidebar stale until the next reload).
  async function reload() {
    await load();
    await reloadNavigation().catch(() => {});
  }

  const subjectName = (e: AccessEntry) => accessSubjectName(e, users, roles);
  const accessText = (d: Row) =>
    d.access.length === 0 ? t('admin.dashboards.admins_only') : d.access.map((e) => `${e.allowed ? '+' : '−'} ${subjectName(e)}`).join(', ');

  // The list is always in dashboard order (the order of the sidebar): no
  // column sorts, the name column carries the position. On a phone the order
  // is changed with the arrow buttons; on larger screens by dragging rows
  // (the arrows stay for the keyboard, visible when focused).
  let phone = $state(false);
  onMount(() => {
    if (typeof matchMedia !== 'function') return;
    const mq = matchMedia(`(max-width: ${PHONE_MAX}px)`);
    const set = () => (phone = mq.matches);
    set();
    mq.addEventListener('change', set);
    return () => mq.removeEventListener('change', set);
  });
  const columns = [
    { key: 'order', label: t('admin.dashboards.order'), sortable: false, value: (d: Row) => d.position },
    { key: 'title', label: t('admin.dashboards.name'), sortValue: (d: Row) => d.position },
    { key: 'slug', label: t('admin.dashboards.slug') },
    {
      key: 'template',
      label: t('admin.dashboards.template'),
      value: (d: Row) => {
        const tpl = d.template ? templates.find((x) => x.id === d.template) : undefined;
        return tpl ? tplTitle(tpl) : (d.template ?? '');
      }
    },
    { key: 'sidebar', label: t('admin.dashboards.sidebar'), value: (d: Row) => (d.show_in_sidebar ? t('admin.yes') : t('admin.no')) },
    { key: 'access', label: t('admin.dashboards.access'), value: accessText }
  ];

  let form = $state<null | {
    id: string;
    title: string;
    slug: string;
    icon: string;
    nav_icon: string;
    position: number; // kept for a new dashboard (last place), never shown
    show_in_sidebar: boolean;
    fill_gaps: boolean;
    template: string;
  }>(null);
  let accessForm = $state<null | { id: string; title: string; entries: AccessEntry[]; template: string }>(null);

  const openCreate = () => {
    act.error = '';
    const next = rows.reduce((m, d) => Math.max(m, d.position), 0) + 1;
    form = { id: '', title: '', slug: '', icon: '', nav_icon: '', position: next, show_in_sidebar: true, fill_gaps: true, template: '' };
  };
  const openEdit = (d: Row) => {
    act.error = '';
    form = {
      id: d.id,
      title: d.title,
      slug: d.slug,
      icon: d.icon,
      nav_icon: d.nav_icon ?? '',
      position: d.position,
      show_in_sidebar: d.show_in_sidebar,
      fill_gaps: d.fill_gaps !== false,
      template: d.template ?? ''
    };
  };

  async function save(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
    const ok = await act.run(() =>
      f.id
        ? request('PATCH', `/admin/dashboards/${encodeURIComponent(f.id)}`, {
            title: f.title,
            slug: f.slug,
            icon: f.icon,
            nav_icon: f.nav_icon,
            show_in_sidebar: f.show_in_sidebar,
            fill_gaps: f.fill_gaps
          })
        : request('POST', '/admin/dashboards', {
            title: f.title,
            slug: f.slug,
            icon: f.icon,
            nav_icon: f.nav_icon,
            position: f.position,
            show_in_sidebar: f.show_in_sidebar,
            template: f.template
          })
    );
    if (ok) {
      form = null;
      await reload();
    }
  }
  // A standard dashboard becomes an own one here (only here): afterwards
  // its edit button appears on the dashboard.
  async function convert(d: Row) {
    if (await act.run(() => convertDashboard(d.id))) {
      form = null;
      await reload();
    }
  }
  const convertible = (d: Row) => !!d.template && d.template !== 'todo' && d.template !== 'calendar';
  function openAccess(d: Row) {
    act.error = '';
    form = null;
    accessForm = { id: d.id, title: d.title, entries: d.access.map((e) => ({ ...e })), template: d.template ?? '' };
  }
  const editedRow = $derived(form?.id ? rows.find((d) => d.id === form?.id) : undefined);
  async function remove(d: Row) {
    if (await act.run(() => request('DELETE', `/admin/dashboards/${encodeURIComponent(d.id)}`))) await reload();
  }

  async function saveAccess(entries: AccessEntry[]) {
    const f = accessForm;
    if (!f) return;
    if (await act.run(() => request('PUT', `/admin/dashboards/${encodeURIComponent(f.id)}/access`, entries))) {
      accessForm = null;
      await load();
    }
  }
  const availableTemplates = $derived(templates.filter((x) => x.available && !x.exists));
  const tplTitle = (x: DashboardTemplate) => x.title;
  // Choosing a template suggests its title.
  function pickTemplate(id: string) {
    const tpl = templates.find((x) => x.id === id);
    if (form && !form.title && tpl) form.title = tplTitle(tpl);
  }

  // Dashboard order: the neighbours swap places. Equal positions (old data)
  // cannot be swapped, so the whole list is numbered 1..n in the new order.
  const ordered = $derived([...rows].sort((a, b) => a.position - b.position));
  /** Drag and drop (larger screens): `fromId` takes the place of `toId`, the list is renumbered 1..n. */
  async function reorder(fromId: string, toId: string) {
    const list = [...ordered];
    const i = list.findIndex((x) => x.id === fromId);
    const j = list.findIndex((x) => x.id === toId);
    if (i < 0 || j < 0 || i === j) return;
    const [moved] = list.splice(i, 1);
    list.splice(j, 0, moved);
    const changes = list.map((x, k) => ({ id: x.id, position: k + 1 })).filter((c) => c.position !== rows.find((r) => r.id === c.id)?.position);
    const ok = await act.run(async () => {
      for (const c of changes) await request('PATCH', `/admin/dashboards/${encodeURIComponent(c.id)}`, { position: c.position });
    });
    if (ok) await reload();
  }

  async function move(d: Row, delta: -1 | 1) {
    const list = [...ordered];
    const i = list.findIndex((x) => x.id === d.id);
    const j = i + delta;
    if (i < 0 || j < 0 || j >= list.length) return;
    const [a, b] = [list[i], list[j]];
    let changes: { id: string; position: number }[];
    if (a.position !== b.position) {
      changes = [
        { id: a.id, position: b.position },
        { id: b.id, position: a.position }
      ];
    } else {
      [list[i], list[j]] = [b, a];
      changes = list.map((x, k) => ({ id: x.id, position: k + 1 })).filter((c) => c.position !== rows.find((r) => r.id === c.id)?.position);
    }
    const ok = await act.run(async () => {
      for (const c of changes) await request('PATCH', `/admin/dashboards/${encodeURIComponent(c.id)}`, { position: c.position });
    });
    if (ok) await reload();
  }
</script>

<svelte:head><title>{t('admin.dashboards.title')}</title></svelte:head>

<div class="page-head">
  <h1 class="page-title">{t('admin.dashboards.title')}</h1>
  <div class="actions"><button type="button" onclick={openCreate}>{t('admin.dashboards.create')}</button></div>
</div>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error && !form && !accessForm}<p class="error" role="alert">{act.error}</p>{/if}

{#if loaded}
  <DataTable
    {columns}
    {rows}
    rowKey={(d) => d.id}
    defaultSort={{ key: 'title', dir: 'asc' }}
    caption={t('admin.dashboards.title')}
    emptyTitle={t('admin.dashboards.empty_title')}
    empty={t('admin.dashboards.empty')}
    onreorder={phone || act.busy ? undefined : reorder}
  >
    {#snippet cell(d, col, text)}
      {#if col.key === 'order'}
        <!-- Own column so the arrows line up from row to row; on larger screens a drag grip, arrows only when focused. -->
        {#if !phone}<span class="grip" aria-hidden="true" title={t('admin.dashboards.drag_hint')}>⠿</span>{/if}
        <span class="order" class:kbd-only={!phone}>
          <button
            type="button"
            class="secondary small"
            aria-label={t('admin.dashboards.move_up', { title: d.title })}
            title={t('admin.dashboards.move_up', { title: d.title })}
            disabled={act.busy || ordered[0]?.id === d.id}
            onclick={() => move(d, -1)}>↑</button
          >
          <button
            type="button"
            class="secondary small"
            aria-label={t('admin.dashboards.move_down', { title: d.title })}
            title={t('admin.dashboards.move_down', { title: d.title })}
            disabled={act.busy || ordered[ordered.length - 1]?.id === d.id}
            onclick={() => move(d, 1)}>↓</button
          >
        </span>
      {:else}{text}{/if}
    {/snippet}
    {#snippet actions(d)}
      <button type="button" class="secondary" onclick={() => openEdit(d)}>{t('admin.edit')}</button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if form}
  <Dialog title={form.id ? t('admin.dashboards.edit') : t('admin.dashboards.create')} oncancel={() => (form = null)}>
    <form onsubmit={save}>
      {#if form.id === '' && availableTemplates.length > 0}
        <label class="field">
          <span>{t('admin.dashboards.template')}</span>
          <select bind:value={form.template} onchange={(e) => pickTemplate(e.currentTarget.value)}>
            <option value="">{t('admin.dashboards.blank')}</option>
            {#each availableTemplates as tpl (tpl.id)}<option value={tpl.id}>{tplTitle(tpl)}</option>{/each}
          </select>
        </label>
      {/if}
      <label class="field"><span>{t('admin.dashboards.name')}</span><input bind:value={form.title} required /></label>
      <label class="field"><span>{t('admin.dashboards.slug')}</span><input bind:value={form.slug} autocomplete="off" /></label>
      <label class="field"><span>{t('admin.dashboards.icon')}</span><input bind:value={form.icon} autocomplete="off" /></label>
      <label class="field"><span>{t('admin.dashboards.nav_icon')}</span><input bind:value={form.nav_icon} autocomplete="off" /></label>
      <label class="field inline"><input type="checkbox" bind:checked={form.show_in_sidebar} /> {t('admin.dashboards.sidebar')}</label>
      {#if form.id}
        <label class="field inline"><input type="checkbox" bind:checked={form.fill_gaps} aria-describedby="fill-gaps-hint" /> {t('admin.dashboards.fill_gaps')}</label>
        <p class="meta hint" id="fill-gaps-hint">{t('admin.dashboards.fill_gaps_hint')}</p>
      {/if}
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{t('common.save')}</button>
      </div>
    </form>
    {#if editedRow}
      {@const d = editedRow}
      <!-- Rarely needed actions of an existing dashboard live in its edit dialog. -->
      <div class="more">
        <button type="button" class="secondary" onclick={() => openAccess(d)}>{t('admin.dashboards.edit_access')}</button>
        <!-- The Aufgaben and Kalender dashboards follow each viewer's rights: they cannot be converted. -->
        {#if convertible(d)}
          <button
            type="button"
            class="secondary"
            title={t('admin.dashboards.convert')}
            onclick={() => confirm.ask(t('admin.dashboards.convert_confirm', { name: d.title }), () => convert(d), t('admin.dashboards.convert'))}
          >
            {t('admin.dashboards.convert')}
          </button>
        {/if}
        <!-- Deleting lives here too: a row then needs only one button and the table fits. -->
        <button
          type="button"
          class="danger"
          onclick={() => {
            // The row now: `d` follows the form, and closing the dialog (form = null) would leave nothing to delete.
            const row = d;
            confirm.ask(t('admin.dashboards.confirm_delete', { name: row.title }), async () => ((form = null), await remove(row)), t('admin.delete'));
          }}
        >
          {t('admin.delete')}
        </button>
      </div>
    {/if}
  </Dialog>
{/if}

{#if accessForm}
  <Dialog title={t('admin.dashboards.access_title', { name: accessForm.title })} oncancel={() => (accessForm = null)}>
    <AccessEditor openToAll={dashboardOpenToAll(accessForm.template)} entries={accessForm.entries} {users} {roles} onsave={saveAccess} oncancel={() => (accessForm = null)} busy={act.busy} error={act.error} />
  </Dialog>
{/if}

<ConfirmHost c={confirm} />

<style>
  /* As in the editor's dashboard settings: the hint sits right under its switch. */
  .hint {
    margin: calc(-1 * var(--space-2)) 0 0;
  }
  .more {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    margin-top: var(--space-5);
    padding-top: var(--space-4);
    border-top: 1px solid var(--color-border);
  }
  .order {
    display: inline-flex;
    gap: var(--space-1);
    white-space: nowrap;
  }
  /* Larger screens: rows are dragged; the arrows stay reachable by keyboard and appear when focused. */
  .order.kbd-only:not(:focus-within) {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
  .grip {
    color: var(--color-text-muted);
    cursor: grab;
    font-size: 1.1rem;
    user-select: none;
  }
</style>
