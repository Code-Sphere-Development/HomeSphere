<script lang="ts">
  import { page } from '$app/state';
  import PluginPageHost from '$lib/components/PluginPageHost.svelte';
  import { locale, t } from '$lib/i18n';
  import { localized } from '$lib/plugins';
  import { app } from '$lib/stores/app';

  /** A plugin page (see PluginPageHost); only pages the core listed for this user. */
  const pluginId = $derived(page.params.plugin ?? '');
  const pageId = $derived(page.params.page ?? '');
  const plugin = $derived($app.plugins.find((p) => p.plugin_id === pluginId));
  const pluginPage = $derived(plugin?.pages.find((p) => p.id === pageId));
  const title = $derived(pluginPage ? localized(pluginPage.title, $locale) : '');

  // The core's OAuth callback (/api/v1/plugins/<id>/oauth/callback) lands here with ?oauth=ok|error&reason=<code>.
  const REASONS = ['access_denied', 'session_expired', 'state_mismatch', 'timeout', 'unavailable', 'unsupported'];
  const oauth = $derived(page.url.searchParams.get('oauth'));
  const oauthReason = $derived(page.url.searchParams.get('reason') ?? '');
  const oauthNotice = $derived(
    oauth === 'ok'
      ? t('plugins.oauth_ok')
      : oauth === 'error'
        ? REASONS.includes(oauthReason)
          ? `${t('plugins.oauth_error')} ${t(`plugins.oauth_reason.${oauthReason}`)}`
          : t('plugins.oauth_error')
        : ''
  );
</script>

<svelte:head><title>{title || t('common.app_name')}</title></svelte:head>

{#if !pluginPage}
  <h1 class="page-title">{t('plugins.not_found_title')}</h1>
  <p>{t('plugins.not_found')}</p>
{:else}
  <h1 class="page-title">{title}</h1>
  <p class="meta">{localized(plugin?.name, $locale)}</p>
  {#if oauthNotice}<p class={oauth === 'ok' ? 'notice-ok' : 'notice'} role="status">{oauthNotice}</p>{/if}
  {#key `${pluginId}/${pageId}`}
    <PluginPageHost {pluginId} {pageId} />
  {/key}
{/if}
