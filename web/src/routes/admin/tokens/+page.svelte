<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { fromLocalInput, label } from '$lib/admin/format';
  import { listAreasWithFloors, listDevices, listUsers, type AdminArea, type AdminDevice, type AdminUser } from '$lib/admin/types';
  import { formatDate, t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import AreaOptions from '$lib/components/AreaOptions.svelte';
  import type { Floor } from '$lib/floors';
  import OneTimeSecret from '$lib/components/admin/OneTimeSecret.svelte';
  import { displayName } from '$lib/text';
  import { session } from '$lib/stores/session';

  interface Target {
    kind: 'area' | 'device' | 'capability';
    id: string;
  }
  interface TokenRow {
    id: string;
    user_id: string;
    name: string;
    scope: { read_only: boolean; targets: Target[]; metrics: boolean; admin?: boolean };
    scope_invalid: boolean;
    expires_at: string | null;
    created_at: string;
    last_used_at: string | null;
  }

  let tokens = $state<TokenRow[]>([]);
  let users = $state<AdminUser[]>([]);
  let areas = $state<AdminArea[]>([]);
  let floors = $state<Floor[]>([]);
  let devices = $state<AdminDevice[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let secret = $state<string | null>(null); // shown once, never persisted
  const act = new Act();
  const confirm = new Confirmer();

  onDestroy(() => (secret = null));

  async function load() {
    try {
      const [tk, u, a, d] = await Promise.all([request<{ tokens: TokenRow[] }>('GET', '/admin/tokens'), listUsers(), listAreasWithFloors(), listDevices()]);
      tokens = tk.tokens;
      users = u;
      ({ areas, floors } = a);
      devices = d;
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  const caps = $derived(devices.flatMap((d) => d.capabilities.map((c) => ({ id: c.id, text: `${displayName(d.name)} / ${c.name}` }))));
  const userName = (id: string) => users.find((u) => u.id === id)?.display_name ?? id;
  const targetName = (x: Target) =>
    x.kind === 'area' ? (areas.find((a) => a.id === x.id)?.name ?? x.id) : x.kind === 'device' ? (devices.find((d) => d.id === x.id)?.name ?? x.id) : (caps.find((c) => c.id === x.id)?.text ?? x.id);
  function scopeText(tk: TokenRow): string {
    if (tk.scope_invalid) return t('admin.tokens.scope_invalid');
    const parts: string[] = [tk.scope.read_only ? t('admin.tokens.read_only') : t('admin.tokens.read_write')];
    if (tk.scope.metrics) parts.push(t('admin.tokens.metrics'));
    if (tk.scope.admin) parts.push(t('admin.tokens.admin_badge'));
    parts.push(tk.scope.targets.length === 0 ? t('admin.tokens.all_targets') : tk.scope.targets.map((x) => `${label('admin.grants.targets', x.kind)}: ${targetName(x)}`).join(', '));
    return parts.join(' · ');
  }
  const fmt = (s: string | null) => (s ? formatDate(new Date(s)) : '');

  const columns = [
    { key: 'created', label: t('admin.tokens.created'), sortable: true, value: (x: TokenRow) => fmt(x.created_at), sortValue: (x: TokenRow) => Date.parse(x.created_at) },
    { key: 'name', label: t('admin.tokens.name'), sortable: true },
    { key: 'user', label: t('admin.tokens.user'), sortable: true, value: (x: TokenRow) => userName(x.user_id) },
    { key: 'scope', label: t('admin.tokens.scope'), value: scopeText },
    { key: 'expires', label: t('admin.tokens.expires'), sortable: true, value: (x: TokenRow) => (x.expires_at ? fmt(x.expires_at) : t('admin.tokens.never')), sortValue: (x: TokenRow) => [x.expires_at ? 0 : 1, x.expires_at ? Date.parse(x.expires_at) : 0] },
    { key: 'used', label: t('admin.tokens.last_used'), value: (x: TokenRow) => fmt(x.last_used_at) }
  ];

  let form = $state<null | { name: string; user_id: string; read_only: boolean; metrics: boolean; admin: boolean; targets: Target[]; add: string; expires: string }>(null);

  // Administration access is for administrators to grant, needs an
  // administrator as the token's user and cannot be limited to targets.
  const canGrantAdmin = $derived(!!$session.state?.user?.is_admin);
  const adminUser = (id: string) => users.find((u) => u.id === id)?.is_admin === true;

  function addTarget() {
    const f = form;
    if (!f || !f.add) return;
    const [kind, ...rest] = f.add.split(':');
    const target = { kind: kind as Target['kind'], id: rest.join(':') };
    if (!f.targets.some((x) => x.kind === target.kind && x.id === target.id)) f.targets = [...f.targets, target];
    f.add = '';
  }

  async function create(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
    const expires = fromLocalInput(f.expires);
    let token = '';
    const ok = await act.run(async () => {
      const res = await request<{ token: string }>('POST', '/admin/tokens', {
        name: f.name,
        user_id: f.user_id,
        scope: { read_only: f.read_only, metrics: f.metrics, admin: f.admin, targets: f.targets },
        expires_at: expires
      });
      token = res.token;
    });
    if (ok) {
      form = null;
      secret = token;
      await load();
    }
  }

  async function remove(tk: TokenRow) {
    if (await act.run(() => request('DELETE', `/admin/tokens/${encodeURIComponent(tk.id)}`))) await load();
  }
</script>

<svelte:head><title>{t('admin.tokens.title')}</title></svelte:head>

<div class="page-head">
  <h1 class="page-title">{t('admin.tokens.title')}</h1>
  <div class="actions">
    <button type="button" onclick={() => ((act.error = ''), (form = { name: '', user_id: '', read_only: true, metrics: false, admin: false, targets: [], add: '', expires: '' }))}>{t('admin.tokens.create')}</button>
  </div>
</div>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error && !form}<p class="error" role="alert">{act.error}</p>{/if}

{#if loaded}
  <DataTable {columns} rows={tokens} rowKey={(x) => x.id} defaultSort={{ key: 'created', dir: 'desc' }} caption={t('admin.tokens.title')} emptyTitle={t('admin.tokens.empty_title')} empty={t('admin.tokens.empty')}>
    {#snippet actions(x)}
      <button type="button" class="danger" onclick={() => confirm.ask(t('admin.tokens.confirm_delete', { name: x.name }), () => remove(x), t('admin.delete'))}>{t('admin.delete')}</button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if form}
  <Dialog title={t('admin.tokens.create')} oncancel={() => (form = null)}>
    <form onsubmit={create}>
      <label class="field"><span>{t('admin.tokens.name')}</span><input bind:value={form.name} required /></label>
      <label class="field">
        <span>{t('admin.tokens.user')}</span>
        <select bind:value={form.user_id} required>
          <option value="" disabled></option>
          {#each users as u (u.id)}<option value={u.id}>{u.display_name}{u.kind === 'service' ? ` (${t('admin.users.kinds.service')})` : ''}</option>{/each}
        </select>
      </label>
      <label class="field inline"><input type="checkbox" bind:checked={form.read_only} /> {t('admin.tokens.read_only')}</label>
      <label class="field inline"><input type="checkbox" bind:checked={form.metrics} /> {t('admin.tokens.metrics')}</label>
      {#if canGrantAdmin}
        <label class="field inline">
          <input type="checkbox" bind:checked={form.admin} disabled={form.targets.length > 0 || !adminUser(form.user_id)} />
          {t('admin.tokens.admin')}
        </label>
        {#if form.admin}<p class="warnbox" role="note">{t('admin.tokens.admin_warning')}</p>{/if}
        {#if form.targets.length > 0 || (form.user_id && !adminUser(form.user_id))}<p class="meta">{t('admin.tokens.admin_requires')}</p>{/if}
      {/if}
      <fieldset class="choices">
        <legend>{t('admin.tokens.targets')}</legend>
        {#each form.targets as x, i (`${x.kind}:${x.id}`)}
          <span class="row">
            {label('admin.grants.targets', x.kind)}: {targetName(x)}
            <button type="button" class="link" onclick={() => form && (form.targets = form.targets.filter((_, j) => j !== i))}>{t('admin.delete')}</button>
          </span>
        {:else}
          <span class="meta">{t('admin.tokens.all_targets')}</span>
        {/each}
        <div class="row">
          <select bind:value={form.add} disabled={form.admin} aria-label={t('admin.tokens.add_target')}>
            <option value=""></option>
            <AreaOptions {areas} {floors} prefix="area:" label={t('admin.grants.targets.area') + ': '} />
            {#each devices.filter((d) => !d.is_group) as d (d.id)}<option value={`device:${d.id}`}>{t('admin.grants.targets.device')}: {displayName(d.name)}</option>{/each}
            {#each caps as c (c.id)}<option value={`capability:${c.id}`}>{t('admin.grants.targets.capability')}: {c.text}</option>{/each}
          </select>
          <button type="button" class="secondary" onclick={addTarget} disabled={form.admin}>{t('admin.add')}</button>
        </div>
      </fieldset>
      <label class="field"><span>{t('admin.tokens.expires')}</span><input type="datetime-local" bind:value={form.expires} /></label>
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{t('admin.tokens.create_submit')}</button>
      </div>
    </form>
  </Dialog>
{/if}

{#if secret !== null}
  <OneTimeSecret title={t('admin.tokens.secret_title')} hint={t('admin.tokens.secret_hint')} {secret} onclose={() => (secret = null)} />
{/if}

<ConfirmHost c={confirm} />

<style>
  .warnbox {
    border: 2px solid var(--color-warn);
    border-radius: 0.6rem;
    padding: 0.5rem 0.9rem;
    margin: 0.6rem 0;
  }
</style>
