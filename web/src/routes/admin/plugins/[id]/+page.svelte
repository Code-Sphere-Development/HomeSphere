<script lang="ts">
  import { onMount } from 'svelte';
  import { page } from '$app/state';
  import { ApiError, request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import SchemaForm from '$lib/components/admin/SchemaForm.svelte';

  const id = $derived(page.params.id ?? '');
  let schema = $state<unknown>(null);
  let config = $state<unknown>({});
  let loaded = $state(false);
  let loadError = $state('');
  let saved = $state(false);
  let detail = $state('');
  let version = $state(0); // remounts the form with the reloaded (masked) values
  const act = new Act();

  async function load() {
    try {
      const p = encodeURIComponent(id);
      const [s, c] = await Promise.all([
        request<{ schema: unknown }>('GET', `/admin/plugins/${p}/config-schema`),
        request<unknown>('GET', `/admin/plugins/${p}/config`)
      ]);
      schema = s.schema;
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
    detail = '';
    const ok = await act.run(async () => {
      try {
        await request('PUT', `/admin/plugins/${encodeURIComponent(id)}/config`, value);
      } catch (e) {
        // The core names the offending field (never its value) in English.
        if (e instanceof ApiError && e.code === 'invalid_input') detail = e.message;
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

<p><a href="/admin/plugins">← {t('admin.plugins.title')}</a></p>
<h1 class="page-title">{t('admin.plugins.config_title')}: {id}</h1>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if loaded && !loadError}
  <div class="card form">
    {#key version}
      <SchemaForm {schema} value={config} onsubmit={save} busy={act.busy} />
    {/key}
    {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
    {#if detail}<p class="meta">{detail}</p>{/if}
    {#if saved}<p class="meta" role="status">{t('common.saved')}</p>{/if}
  </div>
{:else if !loaded}
  <p class="meta">{t('common.loading')}</p>
{/if}

<style>
  .form {
    max-width: 36rem;
  }
</style>
