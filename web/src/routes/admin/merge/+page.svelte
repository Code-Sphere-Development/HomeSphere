<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { label } from '$lib/admin/format';
  import { listDevices, listSuggestions, listUsers, type AdminDevice, type AdminUser, type ReducedAccess, type Suggestion } from '$lib/admin/types';
  import { formatDate, t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import ReducedAccessView from '$lib/components/admin/ReducedAccess.svelte';
  import { displayName } from '$lib/text';

  let suggestions = $state<Suggestion[]>([]);
  let devices = $state<AdminDevice[]>([]);
  let users = $state<AdminUser[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  // Devices as they were before the merge (names of capabilities that are gone).
  let before = $state<AdminDevice[]>([]);
  let reduced = $state<ReducedAccess[] | null>(null);
  const act = new Act();
  const confirm = new Confirmer();

  async function load() {
    try {
      const [s, d, u] = await Promise.all([listSuggestions(), listDevices(), listUsers()]);
      suggestions = s.filter((x) => x.status === 'open');
      devices = d;
      users = u;
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  const name = (id: string) => displayName(devices.find((d) => d.id === id)?.name) || id;
  const columns = [
    { key: 'created', label: t('admin.merge.created'), sortable: true, value: (s: Suggestion) => formatDate(new Date(s.created_at)), sortValue: (s: Suggestion) => Date.parse(s.created_at) },
    { key: 'a', label: t('admin.merge.device_a'), sortable: true, value: (s: Suggestion) => name(s.device_a) },
    { key: 'b', label: t('admin.merge.device_b'), sortable: true, value: (s: Suggestion) => name(s.device_b) },
    { key: 'reason', label: t('admin.merge.reason'), value: (s: Suggestion) => s.reason.split(',').map((k) => label('admin.merge.reasons', k.trim())).join(', ') }
  ];

  async function accept(s: Suggestion) {
    const snapshot = devices;
    let res: { reduced_access: ReducedAccess[] } | undefined;
    const ok = await act.run(async () => {
      res = await request<{ reduced_access: ReducedAccess[] }>('POST', `/admin/merge-suggestions/${encodeURIComponent(s.id)}/accept`);
    });
    if (ok) {
      before = snapshot;
      reduced = res?.reduced_access ?? [];
      await load();
    }
  }
  async function reject(s: Suggestion) {
    if (await act.run(() => request('POST', `/admin/merge-suggestions/${encodeURIComponent(s.id)}/reject`))) await load();
  }
</script>

<svelte:head><title>{t('admin.merge.title')}</title></svelte:head>

<h1 class="page-title">{t('admin.merge.title')}</h1>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error}<p class="error" role="alert">{act.error}</p>{/if}

{#if reduced}
  {#if reduced.length === 0}
    <p class="notice-ok" role="status">{t('admin.merge.done_no_loss')}</p>
  {:else}
    <ReducedAccessView {reduced} {users} devices={before} />
  {/if}
{/if}

{#if loaded}
  <DataTable {columns} rows={suggestions} rowKey={(s) => s.id} defaultSort={{ key: 'created', dir: 'desc' }} caption={t('admin.merge.title')} empty={t('admin.merge.none')}>
    {#snippet actions(s)}
      <button type="button" onclick={() => confirm.ask(t('admin.merge.confirm_accept', { a: name(s.device_a), b: name(s.device_b) }), () => accept(s), t('admin.merge.accept'))}>{t('admin.merge.accept')}</button>
      <button type="button" class="secondary" onclick={() => reject(s)}>{t('admin.merge.reject')}</button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

<ConfirmHost c={confirm} />
