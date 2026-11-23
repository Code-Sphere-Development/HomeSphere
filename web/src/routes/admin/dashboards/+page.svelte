<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { accessSubjectName, type AccessEntry } from '$lib/admin/access';
  import { listRoles, listUsers, type AdminUser, type Role } from '$lib/admin/types';
  import { locale, t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import { convertDashboard, type Dashboard } from '$lib/dashboards';
  import { loadDevices, type Area, type Device } from '$lib/devices';
  import { listAreasWithFloors } from '$lib/admin/types';
  import { missingSlots, slotAssignment, templateExportHref, type DashboardTemplate } from '$lib/market';
  import type { Floor } from '$lib/floors';
  import TemplateSlots from '$lib/components/market/TemplateSlots.svelte';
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

  const subjectName = (e: AccessEntry) => accessSubjectName(e, users, roles);
  const accessText = (d: Row) =>
    d.access.length === 0 ? t('admin.dashboards.admins_only') : d.access.map((e) => `${e.allowed ? '+' : '−'} ${subjectName(e)}`).join(', ');

  const columns = [
    { key: 'position', label: t('admin.dashboards.position'), sortable: true },
    { key: 'title', label: t('admin.dashboards.name'), sortable: true },
    { key: 'slug', label: t('admin.dashboards.slug'), sortable: true },
    {
      key: 'template',
      label: t('admin.dashboards.template'),
      sortable: true,
      value: (d: Row) => {
        const tpl = d.template ? templates.find((x) => x.id === d.template) : undefined;
        return tpl ? tplTitle(tpl) : (d.template ?? '');
      }
    },
    { key: 'sidebar', label: t('admin.dashboards.sidebar'), value: (d: Row) => (d.show_in_sidebar ? t('admin.yes') : t('admin.no')) },
    { key: 'access', label: t('admin.dashboards.access'), value: accessText }
  ];

  /** step 2: the slots of a marketplace template are assigned before the dashboard is created. */
  let form = $state<null | {
    id: string;
    title: string;
    slug: string;
    icon: string;
    nav_icon: string;
    position: number;
    show_in_sidebar: boolean;
    template: string;
    step: 1 | 2;
    slots: Record<string, string>;
  }>(null);
  let slotDevices = $state<Device[]>([]);
  let slotAreas = $state<Area[]>([]);
  let slotFloors = $state<Floor[]>([]);
  let accessForm = $state<null | { id: string; title: string; entries: AccessEntry[] }>(null);

  const openCreate = () => {
    act.error = '';
    const next = rows.reduce((m, d) => Math.max(m, d.position), 0) + 1;
    form = { id: '', title: '', slug: '', icon: '', nav_icon: '', position: next, show_in_sidebar: true, template: '', step: 1, slots: {} };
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
      template: d.template ?? '',
      step: 1,
      slots: {}
    };
  };

  async function save(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
    const tpl = chosen;
    if (!f.id && tpl?.slots?.length && f.step === 1) {
      // A marketplace template: assign its slots first.
      const ok = await act.run(async () => {
        const [devices, rooms] = await Promise.all([loadDevices(), listAreasWithFloors()]);
        slotDevices = devices;
        ({ areas: slotAreas, floors: slotFloors } = rooms);
      });
      if (ok && form) form.step = 2;
      return;
    }
    const ok = await act.run(() =>
      f.id
        ? request('PATCH', `/admin/dashboards/${encodeURIComponent(f.id)}`, {
            title: f.title,
            slug: f.slug,
            icon: f.icon,
            nav_icon: f.nav_icon,
            position: f.position,
            show_in_sidebar: f.show_in_sidebar
          })
        : request('POST', '/admin/dashboards', {
            title: f.title,
            slug: f.slug,
            icon: f.icon,
            nav_icon: f.nav_icon,
            position: f.position,
            show_in_sidebar: f.show_in_sidebar,
            template: f.template,
            ...(tpl?.slots?.length ? { slots: slotAssignment(tpl.slots, f.slots) } : {})
          })
    );
    if (ok) {
      form = null;
      await load();
    }
  }
  // A standard dashboard becomes an own one here (only here): afterwards
  // its edit button appears on the dashboard.
  async function convert(d: Row) {
    if (await act.run(() => convertDashboard(d.id))) await load();
  }
  async function remove(d: Row) {
    if (await act.run(() => request('DELETE', `/admin/dashboards/${encodeURIComponent(d.id)}`))) await load();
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
  const builtinTemplates = $derived(availableTemplates.filter((x) => x.source !== 'market'));
  const marketTemplates = $derived(availableTemplates.filter((x) => x.source === 'market'));
  const chosen = $derived(form?.template ? templates.find((x) => x.id === form?.template) : undefined);
  const tplTitle = (x: DashboardTemplate) => x.titles?.[$locale] || x.title;
  const slotsMissing = $derived(form?.step === 2 && chosen?.slots ? missingSlots(chosen.slots, form.slots).length > 0 : false);
  // Choosing a template suggests its title.
  function pickTemplate(id: string) {
    const tpl = templates.find((x) => x.id === id);
    if (form && !form.title && tpl) form.title = tplTitle(tpl);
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
  <DataTable {columns} {rows} rowKey={(d) => d.id} defaultSort={{ key: 'position', dir: 'asc' }} caption={t('admin.dashboards.title')}>
    {#snippet actions(d)}
      <button type="button" class="secondary" onclick={() => openEdit(d)}>{t('admin.edit')}</button>
      {#if d.template === 'todo'}
        <!-- The Aufgaben dashboard follows each viewer's task lists: it cannot be converted. -->
        <span class="meta" title={t('errors.not_convertible')}>{t('admin.dashboards.not_convertible')}</span>
      {:else if d.template}
        <button
          type="button"
          class="secondary"
          aria-label={t('admin.dashboards.convert')}
          title={t('admin.dashboards.convert')}
          onclick={() => confirm.ask(t('admin.dashboards.convert_confirm', { name: d.title }), () => convert(d), t('admin.dashboards.convert'))}
        >
          {t('admin.dashboards.convert_short')}
        </button>
      {:else}
        <a class="export" href={templateExportHref(d.id)} download title={t('market.template.export_hint')}>{t('market.template.export')}</a>
      {/if}
      <button type="button" class="secondary" onclick={() => ((act.error = ''), (accessForm = { id: d.id, title: d.title, entries: d.access.map((e) => ({ ...e })) }))}>{t('admin.dashboards.edit_access')}</button>
      <button type="button" class="danger" onclick={() => confirm.ask(t('admin.dashboards.confirm_delete', { name: d.title }), () => remove(d), t('admin.delete'))}>{t('admin.delete')}</button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if form}
  <Dialog title={form.id ? t('admin.dashboards.edit') : t('admin.dashboards.create')} oncancel={() => (form = null)}>
    <form onsubmit={save}>
      {#if form.step === 2 && chosen?.slots}
        <h3 class="section-label">{t('market.template.step_title')}</h3>
        <TemplateSlots name={tplTitle(chosen)} slots={chosen.slots} bind:assigned={form.slots} devices={slotDevices} areas={slotAreas} floors={slotFloors} />
        {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
        <div class="actions">
          <button type="button" class="secondary" onclick={() => form && (form.step = 1)}>{t('market.template.back')}</button>
          <button type="submit" disabled={act.busy || slotsMissing}>{t('admin.dashboards.create')}</button>
        </div>
      {:else}
        {#if form.id === '' && availableTemplates.length > 0}
          <label class="field">
            <span>{t('admin.dashboards.template')}</span>
            <select bind:value={form.template} onchange={(e) => pickTemplate(e.currentTarget.value)}>
              <option value="">{t('admin.dashboards.blank')}</option>
              {#if marketTemplates.length > 0}
                <optgroup label={t('market.template.builtin')}>
                  {#each builtinTemplates as tpl (tpl.id)}<option value={tpl.id}>{tplTitle(tpl)}</option>{/each}
                </optgroup>
                <optgroup label={t('market.template.market')}>
                  {#each marketTemplates as tpl (tpl.id)}<option value={tpl.id}>{tplTitle(tpl)}</option>{/each}
                </optgroup>
              {:else}
                {#each builtinTemplates as tpl (tpl.id)}<option value={tpl.id}>{tplTitle(tpl)}</option>{/each}
              {/if}
            </select>
          </label>
        {/if}
        <label class="field"><span>{t('admin.dashboards.name')}</span><input bind:value={form.title} required /></label>
        <label class="field"><span>{t('admin.dashboards.slug')}</span><input bind:value={form.slug} autocomplete="off" /></label>
        <label class="field"><span>{t('admin.dashboards.icon')}</span><input bind:value={form.icon} autocomplete="off" /></label>
        <label class="field"><span>{t('admin.dashboards.nav_icon')}</span><input bind:value={form.nav_icon} autocomplete="off" /></label>
        <label class="field"><span>{t('admin.dashboards.position')}</span><input type="number" bind:value={form.position} /></label>
        <label class="field inline"><input type="checkbox" bind:checked={form.show_in_sidebar} /> {t('admin.dashboards.sidebar')}</label>
        {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
        <div class="actions">
          <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
          <button type="submit" disabled={act.busy}>{!form.id && chosen?.slots?.length ? t('market.template.next') : t('common.save')}</button>
        </div>
      {/if}
    </form>
  </Dialog>
{/if}

{#if accessForm}
  <Dialog title={t('admin.dashboards.access_title', { name: accessForm.title })} oncancel={() => (accessForm = null)}>
    <AccessEditor entries={accessForm.entries} {users} {roles} onsave={saveAccess} oncancel={() => (accessForm = null)} busy={act.busy} error={act.error} />
  </Dialog>
{/if}

<ConfirmHost c={confirm} />

<style>
  .export {
    display: inline-flex;
    align-items: center;
    min-height: var(--control-height);
    padding: 0 var(--space-2);
    font-weight: 600;
  }
</style>
