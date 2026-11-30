<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { formatDate, t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';

  interface Rule {
    pattern: string;
    read: boolean;
    write: boolean;
  }
  interface Account {
    id: string;
    username: string;
    acl: Rule[];
    created_at: string;
  }
  interface Status {
    enabled: boolean;
    local_url: string;
    lan_enabled: boolean;
    lan_port: number;
    connections: number;
  }

  let accounts = $state<Account[]>([]);
  let status = $state<Status | null>(null);
  let loaded = $state(false);
  let loadError = $state('');
  let form = $state<null | { id: string; username: string; password: string; acl: Rule[] }>(null);
  // Broker settings (applied at the next start).
  let enabled = $state(true);
  let lanEnabled = $state(false);
  let lanPort = $state('1883');
  let saved = $state(false);
  let settingsOpen = $state(false);
  const act = new Act();
  const settingsAct = new Act();
  const confirm = new Confirmer();

  async function load() {
    try {
      const [a, s] = await Promise.all([
        request<{ accounts: Account[] }>('GET', '/admin/mqtt/accounts'),
        request<Status>('GET', '/admin/mqtt/status')
      ]);
      accounts = a.accounts;
      status = s;
      enabled = s.enabled;
      lanEnabled = s.lan_enabled;
      lanPort = String(s.lan_port);
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  const rulesText = (a: Account) =>
    a.acl.length === 0
      ? t('admin.mqtt.acl_none')
      : a.acl.map((r) => `${r.pattern} (${[r.read ? 'R' : '', r.write ? 'W' : ''].join('')})`).join(', ');
  const columns = [
    { key: 'username', label: t('admin.mqtt.username'), sortable: true },
    { key: 'acl', label: t('admin.mqtt.acl'), value: rulesText },
    { key: 'created', label: t('admin.mqtt.created'), sortable: true, value: (a: Account) => formatDate(new Date(a.created_at)), sortValue: (a: Account) => Date.parse(a.created_at) }
  ];

  async function saveSettings(e: Event) {
    e.preventDefault();
    saved = false;
    const port = Number(lanPort.trim());
    const ok = await settingsAct.run(() =>
      request('PATCH', '/admin/settings', { 'mqtt.enabled': enabled, 'mqtt.lan_enabled': lanEnabled, 'mqtt.lan_port': port })
    );
    if (ok) {
      saved = true;
      settingsOpen = false;
      await load();
    }
  }

  function openSettings() {
    if (status) (enabled = status.enabled), (lanEnabled = status.lan_enabled), (lanPort = String(status.lan_port));
    settingsAct.error = '';
    saved = false;
    settingsOpen = true;
  }

  async function save(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
    const acl = f.acl.filter((r) => r.pattern.trim() !== '').map((r) => ({ ...r, pattern: r.pattern.trim() }));
    const ok = await act.run(() => {
      if (!f.id) return request('POST', '/admin/mqtt/accounts', { username: f.username, password: f.password, acl });
      const body: Record<string, unknown> = { acl };
      if (f.password !== '') body.password = f.password;
      return request('PATCH', `/admin/mqtt/accounts/${encodeURIComponent(f.id)}`, body);
    });
    if (f) f.password = ''; // never kept in the page
    if (ok) {
      form = null;
      await load();
    }
  }

  async function remove(a: Account) {
    if (await act.run(() => request('DELETE', `/admin/mqtt/accounts/${encodeURIComponent(a.id)}`))) await load();
  }
</script>

<svelte:head><title>{t('admin.mqtt.title')}</title></svelte:head>

<h1 class="page-title">{t('admin.mqtt.title')}</h1>
<p class="meta">{t('admin.mqtt.intro')}</p>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}

{#if loaded && status}
  <h2>{t('admin.mqtt.status')}</h2>
  <dl class="facts">
    <dt>{t('admin.mqtt.local_url')}</dt>
    <dd>{status.local_url}</dd>
    <dt>{t('admin.mqtt.connections')}</dt>
    <dd>{status.connections}</dd>
    <dt>{t('admin.mqtt.enabled')}</dt>
    <dd>{status.enabled ? t('admin.yes') : t('admin.no')}</dd>
    <dt>{t('admin.mqtt.lan_enabled')}</dt>
    <dd>{status.lan_enabled ? t('admin.mqtt.lan_on', { port: status.lan_port }) : t('admin.no')}</dd>
  </dl>
  {#if saved}<p class="meta" role="status">{t('admin.mqtt.saved')}</p>{/if}
  <div class="actions"><button type="button" class="secondary" onclick={openSettings}>{t('admin.edit')}</button></div>
  {#if settingsOpen}
    <Dialog title={t('admin.mqtt.settings_title')} oncancel={() => (settingsOpen = false)}>
      <form class="settings-form" onsubmit={saveSettings}>
        <label class="field inline"><input type="checkbox" bind:checked={enabled} /> {t('admin.mqtt.enabled')}</label>
        <label class="field inline"><input type="checkbox" bind:checked={lanEnabled} /> {t('admin.mqtt.lan_enabled')}</label>
        {#if lanEnabled}
          <label class="field"><span>{t('admin.mqtt.lan_port')}</span><input bind:value={lanPort} inputmode="numeric" required /></label>
          <p class="meta">{t('admin.mqtt.lan_warning')}</p>
        {/if}
        <p class="meta">{t('admin.mqtt.restart_note')}</p>
        {#if settingsAct.error}<p class="error" role="alert">{settingsAct.error}</p>{/if}
        <div class="actions">
          <button type="button" class="secondary" onclick={() => (settingsOpen = false)}>{t('common.cancel')}</button>
          <button type="submit" disabled={settingsAct.busy}>{t('admin.mqtt.save')}</button>
        </div>
      </form>
    </Dialog>
  {/if}
{/if}

<h2>{t('admin.mqtt.accounts')}</h2>
{#if act.error && !form}<p class="error" role="alert">{act.error}</p>{/if}
<div class="actions">
  <button type="button" onclick={() => ((act.error = ''), (form = { id: '', username: '', password: '', acl: [{ pattern: '', read: true, write: false }] }))}>{t('admin.mqtt.create')}</button>
</div>

{#if loaded}
  <DataTable {columns} rows={accounts} rowKey={(a) => a.id} defaultSort={{ key: 'username', dir: 'asc' }} caption={t('admin.mqtt.accounts')} empty={t('admin.mqtt.none')}>
    {#snippet actions(a)}
      <button type="button" class="secondary" onclick={() => ((act.error = ''), (form = { id: a.id, username: a.username, password: '', acl: a.acl.map((r) => ({ ...r })) }))}>{t('admin.edit')}</button>
      <button type="button" class="danger" onclick={() => confirm.ask(t('admin.mqtt.confirm_delete', { name: a.username }), () => remove(a), t('admin.delete'))}>{t('admin.delete')}</button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if form}
  <Dialog title={form.id ? t('admin.mqtt.edit') : t('admin.mqtt.create')} oncancel={() => (form = null)}>
    <form onsubmit={save}>
      <label class="field"><span>{t('admin.mqtt.username')}</span><input bind:value={form.username} required disabled={!!form.id} autocomplete="off" /></label>
      <label class="field">
        <span>{form.id ? t('admin.mqtt.new_password') : t('admin.mqtt.password')}</span>
        <input type="password" bind:value={form.password} required={!form.id} minlength="12" autocomplete="new-password" />
      </label>
      <p class="meta">{t('admin.mqtt.password_hint')}</p>
      <fieldset>
        <legend>{t('admin.mqtt.acl')}</legend>
        {#each form.acl as rule, i (i)}
          <div class="actions">
            <label class="field"><span>{t('admin.mqtt.pattern')}</span><input bind:value={rule.pattern} placeholder="zigbee2mqtt/#" /></label>
            <label class="field inline"><input type="checkbox" bind:checked={rule.read} /> {t('admin.mqtt.read')}</label>
            <label class="field inline"><input type="checkbox" bind:checked={rule.write} /> {t('admin.mqtt.write')}</label>
            <button type="button" class="secondary" onclick={() => form?.acl.splice(i, 1)}>{t('admin.mqtt.remove_rule')}</button>
          </div>
        {/each}
        <button type="button" class="secondary" onclick={() => form?.acl.push({ pattern: '', read: true, write: false })}>{t('admin.mqtt.add_rule')}</button>
      </fieldset>
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />

<style>
  .facts {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: 0.2rem 1rem;
    margin: 0 0 1rem;
  }
  dd {
    margin: 0;
  }
</style>
