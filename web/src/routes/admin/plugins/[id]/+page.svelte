<script lang="ts">
  import { onMount } from 'svelte';
  import { page } from '$app/state';
  import { ApiError, request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { locale, t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import { localized, type LocalizedText } from '$lib/plugins';
  import type { Translations } from '$lib/admin/schema';
  import SchemaForm from '$lib/components/admin/SchemaForm.svelte';

  const id = $derived(page.params.id ?? '');
  let schema = $state<unknown>(null);
  let config = $state<unknown>({});
  // An empty schema (properties: {}) has nothing to set: no form, no save button.
  const hasFields = $derived(
    typeof schema === 'object' && schema !== null && Object.keys((schema as { properties?: object }).properties ?? {}).length > 0
  );
  let translations = $state<Translations>({});
  let pluginName = $state('');
  let loaded = $state(false);
  let loadError = $state('');
  let saved = $state(false);
  let invalid = $state(false);
  let version = $state(0); // remounts the form with the reloaded (masked) values
  const act = new Act();

  async function load() {
    try {
      const p = encodeURIComponent(id);
      const [s, c, list] = await Promise.all([
        request<{ schema: unknown; translations?: Translations }>('GET', `/admin/plugins/${p}/config-schema`),
        request<unknown>('GET', `/admin/plugins/${p}/config`),
        request<{ plugins: { id: string; name: LocalizedText }[] }>('GET', '/admin/plugins')
      ]);
      schema = s.schema;
      translations = s.translations ?? {};
      pluginName = localized(list.plugins.find((x) => x.id === id)?.name, $locale);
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
</script>

<svelte:head><title>{t('admin.plugins.config_title')}</title></svelte:head>

<h1 class="page-title">{t('admin.plugins.config_title')}: {pluginName || id}</h1>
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

<style>
  .form {
    max-width: 36rem;
  }
</style>
