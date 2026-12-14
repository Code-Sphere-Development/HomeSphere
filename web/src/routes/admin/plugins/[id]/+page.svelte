<script lang="ts">
  import { onMount } from 'svelte';
  import { page } from '$app/state';
  import { ApiError, request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import { locale, t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import { label } from '$lib/admin/format';
  import { localized, type LocalizedText } from '$lib/plugins';
  import type { Translations } from '$lib/admin/schema';
  import SchemaForm from '$lib/components/admin/SchemaForm.svelte';
  import { mdiPuzzleOutline } from '@mdi/js';
  import PluginLogo from '$lib/components/PluginLogo.svelte';
  import OriginBadge from '$lib/components/market/OriginBadge.svelte';
  import { listSourcesOrNone } from '$lib/market';
  import { originOf, type Origin, type OriginInput } from '$lib/origin';

  const id = $derived(page.params.id ?? '');
  let schema = $state<unknown>(null);
  let config = $state<unknown>({});
  // An empty schema (properties: {}) has nothing to set: no form, no save button.
  const hasFields = $derived(
    typeof schema === 'object' && schema !== null && Object.keys((schema as { properties?: object }).properties ?? {}).length > 0
  );
  let translations = $state<Translations>({});
  let pluginName = $state('');
  let logoUrl = $state('');
  let origin = $state<Origin | null>(null);
  let enabled = $state(false);
  let loaded = $state(false);
  let loadError = $state('');
  let saved = $state(false);
  let invalid = $state(false);
  let version = $state(0); // remounts the form with the reloaded (masked) values
  const act = new Act();
  const restartAct = new Act();
  const confirm = new Confirmer();
  let restartedStatus = $state<string | null>(null);

  async function load() {
    try {
      const p = encodeURIComponent(id);
      const [s, c, list, sources] = await Promise.all([
        request<{ schema: unknown; translations?: Translations }>('GET', `/admin/plugins/${p}/config-schema`),
        request<unknown>('GET', `/admin/plugins/${p}/config`),
        request<{ plugins: ({ id: string; name: LocalizedText; logo_url?: string; enabled: boolean } & OriginInput)[] }>('GET', '/admin/plugins'),
        listSourcesOrNone().catch(() => [])
      ]);
      schema = s.schema;
      translations = s.translations ?? {};
      const me = list.plugins.find((x) => x.id === id);
      pluginName = localized(me?.name, $locale);
      logoUrl = me?.logo_url ?? '';
      enabled = me?.enabled ?? false;
      origin = me ? originOf(me, sources) : null;
      config = c;
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
    version++;
  }
  onMount(load);

  async function save(value: unknown) {
    saved = false;
    invalid = false;
    const ok = await act.run(async () => {
      try {
        await request('PUT', `/admin/plugins/${encodeURIComponent(id)}/config`, value);
      } catch (e) {
        invalid = e instanceof ApiError && e.code === 'invalid_input';
        throw e;
      }
    });
    if (ok) {
      saved = true;
      await load();
    }
  }

  async function restart() {
    restartedStatus = null;
    let res: { status: string } | undefined;
    if (await restartAct.run(async () => (res = await request<{ status: string }>('POST', `/admin/plugins/${encodeURIComponent(id)}/restart`)))) {
      restartedStatus = res?.status ?? '';
      await load();
    }
  }
</script>

<svelte:head><title>{t('admin.plugins.config_title')}</title></svelte:head>

<h1 class="page-title">
  {#if logoUrl}<PluginLogo {logoUrl} fallback={mdiPuzzleOutline} size={2.25} alt={pluginName || id} />{' '}{/if}{t('admin.plugins.config_title')}: {pluginName || id}
</h1>
{#if origin}<p class="origin"><OriginBadge {origin} type="plugin" /></p>{/if}
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if loaded && !loadError}
  {#if !hasFields}
    <p class="meta">{t('admin.plugins.no_settings')}</p>
  {:else}
  <div class="card form">
    {#key version}
      <SchemaForm {schema} value={config} {translations} onsubmit={save} busy={act.busy} />
    {/key}
    {#if act.error}<p class="error" role="alert">{invalid ? t('admin.plugins.config_invalid') : act.error}</p>{/if}
    {#if saved}<p class="meta" role="status">{t('common.saved')}</p>{/if}
  </div>
  {/if}
{:else if !loaded}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if loaded && !loadError}
  <section class="card form restart" aria-labelledby="p-restart">
    <h2 id="p-restart">{t('admin.plugins.restart_title')}</h2>
    <p class="meta">{enabled ? t('admin.plugins.restart_hint') : t('admin.plugins.restart_disabled')}</p>
    <div class="actions">
      <button
        type="button"
        class="secondary"
        disabled={!enabled || restartAct.busy}
        onclick={() => confirm.ask(t('admin.plugins.confirm_restart', { name: pluginName || id }), restart, t('admin.plugins.restart'))}
      >{t('admin.plugins.restart')}</button>
    </div>
    {#if restartAct.error}<p class="error" role="alert">{restartAct.error}</p>{/if}
    {#if restartedStatus !== null}<p class="meta" role="status">{t('admin.plugins.restarted', { status: label('admin.plugins.statuses', restartedStatus) })}</p>{/if}
  </section>
{/if}

<ConfirmHost c={confirm} />

<style>
  .origin {
    margin: 0 0 var(--space-3);
  }
  .form {
    max-width: 36rem;
  }
  .restart {
    margin-top: var(--space-4);
  }
  .restart h2 {
    font-size: 1.15rem;
    margin: 0 0 var(--space-2);
  }
</style>
