<script lang="ts">
  import { page } from '$app/state';
  import { locale, t } from '$lib/i18n';
  import { localized, markPluginPageLoaded, pageScript } from '$lib/plugins';
  import { app } from '$lib/stores/app';

  /**
   * A plugin page: its script (an ES module from the plugin's UI files,
   * served by the core after a rights check) defines a custom element,
   * which is rendered here. It talks to the core via window.smarthome.
   */
  const pluginId = $derived(page.params.plugin ?? '');
  const pageId = $derived(page.params.page ?? '');
  // Only pages the core listed for this user (GET /plugins) are loaded.
  const plugin = $derived($app.plugins.find((p) => p.plugin_id === pluginId));
  const pluginPage = $derived(plugin?.pages.find((p) => p.id === pageId));

  // The effect below depends on these two strings, not on the page object:
  // the plugin list is loaded anew when access changes (a device the plugin
  // just created does that), and a changed object identity must not rebuild
  // the page, or a running pairing wizard would start over.
  const elementName = $derived(pluginPage?.element ?? '');
  const scriptUrl = $derived(pluginPage ? pageScript(pluginId, pluginPage) : null);

  const DEFINE_TIMEOUT = 10000; // the script must define its element by then

  let host = $state<HTMLDivElement>();
  let error = $state('');

  $effect(() => {
    const name = elementName;
    const url = scriptUrl;
    const el = host;
    if (!name || !el) return;
    let cancelled = false;
    error = '';
    if (!url) {
      error = t('plugins.invalid_page');
      return;
    }
    // From here on the module stays loaded: leaving this page reloads the
    // app (see markPluginPageLoaded in $lib/plugins).
    markPluginPageLoaded(page.url.pathname);
    import(/* @vite-ignore */ url)
      .then(() =>
        Promise.race([
          customElements.whenDefined(name),
          new Promise((_, reject) => setTimeout(() => reject(new Error('element not defined')), DEFINE_TIMEOUT))
        ])
      )
      .then(() => {
        if (!cancelled) el.replaceChildren(document.createElement(name));
      })
      .catch(() => {
        if (!cancelled) error = t('plugins.load_failed');
      });
    return () => {
      cancelled = true;
      el.replaceChildren();
    };
  });

  const title = $derived(pluginPage ? localized(pluginPage.title, $locale) : '');
</script>

<svelte:head><title>{title || t('common.app_name')}</title></svelte:head>

{#if !pluginPage}
  <h1 class="page-title">{t('plugins.not_found_title')}</h1>
  <p>{t('plugins.not_found')}</p>
{:else}
  <h1 class="page-title">{title}</h1>
  <p class="meta">{localized(plugin?.name, $locale)}</p>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  <div class="plugin-host" bind:this={host}></div>
{/if}
