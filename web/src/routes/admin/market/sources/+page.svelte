<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { ApiError } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { formatDate, locale, t } from '$lib/i18n';
  import { onMarketChanged } from '$lib/ws';
  import {
    addSource,
    insecureURL,
    listSources,
    marketError,
    patchSource,
    refreshAllSources,
    refreshSource,
    removeSource,
    type MarketSource
  } from '$lib/market';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import OnOffSwitch from '$lib/components/controls/OnOffSwitch.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import Badge from '$lib/components/market/Badge.svelte';

  /**
   * The marketplace sources (official first, then by name): add with
   * address and key (the core fetches and verifies first), status of the
   * last fetch, switches for active and pre-releases, fetch now, change
   * the key, remove.
   */
  let sources = $state<MarketSource[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let refreshing = $state(''); // id, or '*' for all
  const act = new Act();
  const confirm = new Confirmer();
  let gone = false;

  async function load() {
    try {
      const list = await listSources();
      if (gone) return;
      sources = list;
      loadError = '';
    } catch (e) {
      if (!gone) loadError = marketError(e);
    }
    loaded = true;
  }

  let off: (() => void) | undefined;
  onMount(() => {
    void load();
    off = onMarketChanged(() => void load());
  });
  onDestroy(() => {
    gone = true;
    off?.();
  });

  // Errors of these calls carry the core's reason (fetch, signature).
  async function call(fn: () => Promise<unknown>): Promise<boolean> {
    act.busy = true;
    act.error = '';
    try {
      await fn();
      return true;
    } catch (e) {
      act.error = marketError(e);
      return false;
    } finally {
      act.busy = false;
    }
  }

  async function refresh(s: MarketSource | null) {
    refreshing = s ? s.id : '*';
    await call(() => (s ? refreshSource(s.id) : refreshAllSources()));
    refreshing = '';
    await load();
  }

  async function toggle(s: MarketSource, field: 'enabled' | 'prerelease', on: boolean) {
    if (await call(() => patchSource(s.id, { [field]: on }))) await load();
  }

  async function remove(s: MarketSource) {
    if (await call(() => removeSource(s.id))) await load();
  }

  const fetchedText = (s: MarketSource) => (s.fetched_at ? formatDate(new Date(s.fetched_at)) : t('market.sources.never'));
  const columns = [
    {
      key: 'name',
      label: t('market.sources.name'),
      sortable: true,
      sortValue: (s: MarketSource) => [s.official ? 0 : 1, s.name.toLocaleLowerCase($locale)]
    },
    { key: 'url', label: t('market.sources.url'), sortable: true },
    { key: 'key_id', label: t('market.sources.key_id') },
    { key: 'status', label: t('market.sources.status'), value: fetchedText, sortValue: (s: MarketSource) => (s.fetched_at ? Date.parse(s.fetched_at) : null) },
    { key: 'enabled', label: t('market.sources.enabled') },
    { key: 'prerelease', label: t('market.sources.prerelease') }
  ];

  // --- add ---
  let form = $state<{ name: string; url: string; key: string } | null>(null);
  const openAdd = () => {
    act.error = '';
    form = { name: '', url: '', key: '' };
  };
  async function save(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
    let conflict = false;
    const ok = await call(async () => {
      try {
        await addSource(f.name.trim(), f.url.trim(), f.key.trim());
      } catch (err) {
        conflict = err instanceof ApiError && err.code === 'conflict';
        throw err;
      }
    });
    if (ok) {
      form = null;
      await load();
    } else if (conflict) act.error = t('market.sources.conflict');
  }

  // --- change key ---
  let keyForm = $state<{ source: MarketSource; key: string } | null>(null);
  async function saveKey(e: Event) {
    e.preventDefault();
    const f = keyForm;
    if (!f) return;
    if (await call(() => patchSource(f.source.id, { public_key: f.key.trim() }))) {
      keyForm = null;
      await load();
    }
  }
</script>

<svelte:head><title>{t('market.sources.title')}</title></svelte:head>

<div class="page-head">
  <h1 class="page-title">{t('market.sources.title')}</h1>
  <div class="actions">
    <button type="button" class="secondary" disabled={act.busy || sources.length === 0} onclick={() => refresh(null)}>{t('market.sources.refresh_all')}</button>
    <button type="button" onclick={openAdd}>{t('market.sources.add')}</button>
  </div>
</div>
<p class="meta intro">{t('market.sources.apps_hint')}</p>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error && !form && !keyForm}<p class="error" role="alert">{act.error}</p>{/if}
{#if refreshing === '*'}<p class="meta" role="status">{t('common.working')}</p>{/if}

{#if loaded}
  <DataTable {columns} rows={sources} rowKey={(s) => s.id} defaultSort={{ key: 'name', dir: 'asc' }} caption={t('market.sources.title')} empty={t('market.sources.empty')}>
    {#snippet cell(s, col, text)}
      {#if col.key === 'name'}
        <span class="name">{text}</span>
        {#if s.official}<Badge tone="accent" text={t('market.sources.official')} />{/if}
      {:else if col.key === 'url'}
        <span class="url">{s.url}</span>
        {#if s.insecure_http}<Badge tone="warn" text={t('market.sources.http')} />{/if}
      {:else if col.key === 'key_id'}
        <code>{s.key_id}</code>
      {:else if col.key === 'status'}
        <span class="status">
          {#if s.last_error}<Badge tone="problem" text={t('market.sources.error')} />{:else if s.fetched_at}<Badge tone="ok" text={t('market.sources.ok')} />{/if}
          <span class="meta">{text}{#if s.serial} · {t('market.sources.serial', { serial: s.serial })}{/if}</span>
        </span>
        {#if s.last_error}<span class="error block">{s.last_error}</span>{/if}
        {#if refreshing === s.id}<span class="meta block" role="status">{t('common.working')}</span>{/if}
      {:else if col.key === 'enabled'}
        <OnOffSwitch on={s.enabled} disabled={act.busy} label={t('market.sources.enabled')} onchange={(on) => toggle(s, 'enabled', on)} />
      {:else if col.key === 'prerelease'}
        <OnOffSwitch on={s.prerelease} disabled={act.busy} label={t('market.sources.prerelease')} onchange={(on) => toggle(s, 'prerelease', on)} />
      {:else}
        {text}
      {/if}
    {/snippet}
    {#snippet actions(s)}
      <button type="button" class="secondary" disabled={act.busy} onclick={() => refresh(s)}>{t('market.sources.refresh')}</button>
      {#if !s.official}
        <button type="button" class="secondary" disabled={act.busy} onclick={() => ((act.error = ''), (keyForm = { source: s, key: s.public_key }))}>{t('market.sources.change_key')}</button>
        <button type="button" class="danger" disabled={act.busy} onclick={() => confirm.ask(t('market.sources.confirm_remove', { name: s.name }), () => remove(s), t('market.sources.remove'))}
          >{t('market.sources.remove')}</button
        >
      {/if}
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if form}
  <Dialog title={t('market.sources.add')} oncancel={() => (form = null)} wide>
    <form onsubmit={save}>
      <label class="field"><span>{t('market.sources.name')}</span><input bind:value={form.name} required maxlength="100" /></label>
      <label class="field">
        <span>{t('market.sources.url')}</span>
        <input bind:value={form.url} required autocomplete="off" inputmode="url" placeholder="https://" />
        <span class="meta">{t('market.sources.url_hint')}</span>
      </label>
      {#if insecureURL(form.url)}<p class="warn-hint" role="note">{t('market.sources.insecure_hint')}</p>{/if}
      <label class="field">
        <span>{t('market.sources.key')}</span>
        <textarea bind:value={form.key} required rows="2" autocomplete="off" spellcheck="false"></textarea>
        <span class="meta">{t('market.sources.key_hint')}</span>
      </label>
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{act.busy ? t('common.working') : t('market.sources.add')}</button>
      </div>
    </form>
  </Dialog>
{/if}

{#if keyForm}
  <Dialog title={t('market.sources.change_key_title', { name: keyForm.source.name })} oncancel={() => (keyForm = null)} wide>
    <form onsubmit={saveKey}>
      <label class="field">
        <span>{t('market.sources.key')}</span>
        <textarea bind:value={keyForm.key} required rows="2" autocomplete="off" spellcheck="false"></textarea>
        <span class="meta">{t('market.sources.change_key_hint')}</span>
      </label>
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (keyForm = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />

<style>
  .intro {
    max-width: 52rem;
    margin: calc(-1 * var(--space-2)) 0 var(--space-3);
  }
  .name {
    font-weight: 600;
    margin-right: var(--space-1);
    white-space: nowrap;
  }
  .url {
    overflow-wrap: anywhere;
    margin-right: var(--space-1);
  }
  .status {
    display: inline-flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-1);
  }
  .block {
    display: block;
    margin-top: var(--space-1);
    font-size: var(--font-size-s);
    overflow-wrap: anywhere;
  }
  .warn-hint {
    margin: 0;
    padding: var(--space-2) var(--space-3);
    border-radius: var(--radius-m);
    background: color-mix(in srgb, var(--color-warn) 12%, transparent);
    border: 1px solid color-mix(in srgb, var(--color-warn) 40%, transparent);
    font-size: var(--font-size-s);
  }
  textarea {
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    font-size: var(--font-size-s);
  }
</style>
