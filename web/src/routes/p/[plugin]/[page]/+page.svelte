<script lang="ts">
  import { untrack } from 'svelte';
  import { page } from '$app/state';
  import SandboxFrame from '$lib/components/SandboxFrame.svelte';
  import { API_BASE } from '$lib/api';
  import { locale, t } from '$lib/i18n';
  import { loadPluginTranslations, localized, markPluginPageLoaded, pageScript } from '$lib/plugins';
  import { SCRIPT_RE } from '$lib/sandbox/protocol';
  import { app } from '$lib/stores/app';

  /**
   * A plugin page: its script (an ES module from the plugin's UI files,
   * served by the core after a rights check) defines a custom element,
   * which is rendered here. It talks to the core via window.smarthome.
   * Pages of sandboxed plugins (market plugins) run in the sandbox frame
   * instead (SandboxFrame), never in the app's origin.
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
  const sandboxed = $derived(plugin?.sandboxed === true);
  // The frame loads the script relative to the plugin's assets.
  const sandboxScript = $derived.by(() => {
    const prefix = `${API_BASE}/plugins/${encodeURIComponent(pluginId)}/assets/`;
    if (!scriptUrl?.startsWith(prefix)) return null;
    const file = scriptUrl.slice(prefix.length);
    return SCRIPT_RE.test(file) ? file : null;
  });

  const DEFINE_TIMEOUT = 10000; // the script must define its element by then

  let host = $state<HTMLDivElement>();
  let error = $state('');

  // A sandboxed page starts without the error of the page shown before.
  $effect(() => {
    void [elementName, sandboxScript];
    if (sandboxed) error = '';
  });

  $effect(() => {
    const name = elementName;
    const url = scriptUrl;
    const el = host;
    if (!name || !el || sandboxed) return;
    let cancelled = false;
    error = '';
    if (!url) {
      error = t('plugins.invalid_page');
      return;
    }
    // From here on the module stays loaded: leaving this page reloads the
    // app (see markPluginPageLoaded in $lib/plugins).
    markPluginPageLoaded(page.url.pathname);
    // The plugin's texts first (its script may read them as it loads); untracked,
    // so a reloaded plugin list does not rebuild the page.
    const forPlugin = untrack(() => plugin);
    (forPlugin ? loadPluginTranslations(forPlugin) : Promise.resolve())
      .then(() => import(/* @vite-ignore */ url))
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
  {#if !sandboxed}
    <div class="plugin-host" bind:this={host}></div>
  {:else if !sandboxScript}
    <p class="error" role="alert">{t('plugins.invalid_page')}</p>
  {:else if !error}
    <SandboxFrame
      kind="page"
      origin="plugin:{pluginId}"
      page={pageId}
      script={sandboxScript}
      element={elementName}
      onError={() => (error = t('plugins.load_failed'))}
    />
  {/if}
{/if}
