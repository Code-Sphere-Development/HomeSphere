<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { formatDate, t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import DataTable from '$lib/components/admin/DataTable.svelte';

  interface Coordinator {
    path: string;
    adapter: string;
    name: string;
    kind: 'serial' | 'network';
  }
  interface Report {
    coordinators: Coordinator[];
    matter: { ipv6: boolean; multicast: boolean; thread_route: boolean; border_routers: string[]; notes: string[] };
    checked_at: string;
  }

  const ADAPTERS = ['zstack', 'ember', 'deconz', 'zigate'];

  let report = $state<Report | null>(null);
  let loadError = $state('');
  // The adapter chosen for sticks the core does not know, by path.
  let chosen = $state<Record<string, string>>({});
  let activated = $state(false);
  const refreshAct = new Act();
  const activateAct = new Act();

  function show(r: Report) {
    report = r;
    loadError = '';
  }
  onMount(async () => {
    try {
      show(await request<Report>('GET', '/admin/hardware'));
    } catch (e) {
      loadError = errorMessage(e);
    }
  });

  async function refresh() {
    await refreshAct.run(async () => show(await request<Report>('POST', '/admin/hardware/refresh')));
  }

  const adapterOf = (c: Coordinator) => c.adapter || chosen[c.path] || '';

  async function activate(c: Coordinator) {
    activated = false;
    const adapter = adapterOf(c);
    if (!adapter) return;
    activated = await activateAct.run(() => request('POST', '/admin/hardware/activate-zigbee', { path: c.path, adapter }));
  }

  const columns = [
    { key: 'name', label: t('admin.hardware.name'), sortable: true },
    { key: 'kind', label: t('admin.hardware.path'), value: (c: Coordinator) => `${t(`admin.hardware.kind_${c.kind}`)}: ${c.path}`, sortable: true, sortValue: (c: Coordinator) => c.path },
    { key: 'adapter', label: t('admin.hardware.adapter'), sortable: true, value: (c: Coordinator) => c.adapter || '–' }
  ];

  // The same address can be reported more than once (one host announcing
  // several services): the key gets the position in the report.
  const rows = $derived((report?.coordinators ?? []).map((c, i) => ({ ...c, key: `${c.kind}|${c.path}|${c.name}|${i}` })));

  const checks = $derived(
    report
      ? [
          { key: 'ipv6', ok: report.matter.ipv6 },
          { key: 'multicast', ok: report.matter.multicast },
          { key: 'thread_route', ok: report.matter.thread_route }
        ]
      : []
  );
</script>

<svelte:head><title>{t('admin.hardware.title')}</title></svelte:head>

<h1 class="page-title">{t('admin.hardware.title')}</h1>
<p class="meta">{t('admin.hardware.intro')}</p>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}

<div class="toolbar">
  {#if report && report.checked_at}
    <span class="meta">{t('admin.hardware.checked_at', { time: formatDate(new Date(report.checked_at), { dateStyle: 'short', timeStyle: 'medium' }) })}</span>
  {/if}
  <button type="button" class="secondary" onclick={refresh} disabled={refreshAct.busy}>{t('admin.hardware.refresh')}</button>
</div>
{#if refreshAct.error}<p class="error" role="alert">{refreshAct.error}</p>{/if}

{#if report}
  <section>
    <h2>{t('admin.hardware.zigbee')}</h2>
    {#if report.coordinators.length === 0}
      <p>{t('admin.hardware.none')}</p>
      <p class="meta">{t('admin.hardware.none_hint')}</p>
      <p><a href="/admin/plugins/zigbee">{t('admin.hardware.use_existing')}</a></p>
    {:else}
      <DataTable {columns} {rows} rowKey={(c) => c.key} defaultSort={{ key: 'kind', dir: 'asc' }} caption={t('admin.hardware.zigbee')} empty={t('admin.hardware.none')}>
        {#snippet actions(c)}
          {#if !c.adapter}
            <select aria-label={t('admin.hardware.adapter')} bind:value={chosen[c.path]}>
              <option value="">{t('admin.hardware.adapter_unknown')}</option>
              {#each ADAPTERS as a (a)}<option value={a}>{a}</option>{/each}
            </select>
          {/if}
          <button type="button" onclick={() => activate(c)} disabled={activateAct.busy || !adapterOf(c)}>{t('admin.hardware.activate')}</button>
        {/snippet}
      </DataTable>
      {#if activateAct.error}<p class="error" role="alert">{activateAct.error}</p>{/if}
      {#if activated}<p class="meta" role="status">{t('admin.hardware.activated')}</p>{/if}
      <p><a href="/admin/plugins/zigbee">{t('admin.hardware.use_existing')}</a></p>
    {/if}
  </section>

  <section>
    <h2>{t('admin.hardware.matter')}</h2>
    <p class="meta">{t('admin.hardware.matter_intro')}</p>
    <ul class="checks">
      {#each checks as c (c.key)}
        <li>
          <strong>{t(`admin.hardware.${c.key}`)}:</strong>
          {c.ok ? t('admin.hardware.ok') : t('admin.hardware.problem')}
        </li>
      {/each}
    </ul>
    {#if report.matter.border_routers.length > 0}
      <p class="meta">{t('admin.hardware.border_routers', { list: report.matter.border_routers.join(', ') })}</p>
    {/if}
    {#each report.matter.notes as note (note)}
      <p class="meta">{t(note)}</p>
    {/each}
  </section>
{:else if !loadError}
  <p class="meta">{t('common.loading')}</p>
{/if}

<style>
  .toolbar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2) var(--space-3);
    margin-block: var(--space-3);
  }
  .checks {
    list-style: none;
    padding: 0;
    margin: 0 0 1rem;
  }
</style>
