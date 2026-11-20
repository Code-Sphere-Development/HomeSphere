<script lang="ts">
  import type { Snippet } from 'svelte';
  import { onMount } from 'svelte';
  import { afterNavigate, goto } from '$app/navigation';
  import { page } from '$app/state';
  import { locale, resolveLocale, setLocale, t } from '$lib/i18n';
  import { ApiError } from '$lib/api';
  import { detect } from '$lib/formfactor';
  import { buildNav, flatEntries } from '$lib/nav';
  import { installBridge, needsReloadAfterPlugin } from '$lib/plugins';
  import { app, clearApp, formFactor, loadApp, reloadNavigation, reloadPlugins } from '$lib/stores/app';
  import { refresh, routeFor, session } from '$lib/stores/session';
  import { connect, disconnect, onAccessChanged } from '$lib/ws';
  import LanguageSwitch from '$lib/components/LanguageSwitch.svelte';
  import Sidebar from '$lib/components/nav/Sidebar.svelte';
  import BottomBar from '$lib/components/nav/BottomBar.svelte';

  let { children }: { children: Snippet } = $props();
  let failed = $state(false);
  let appFailed = $state(false);
  let appUser = $state(''); // the user the shell data was loaded for
  let innerWidth = $state(1024);

  async function load() {
    failed = false;
    try {
      await refresh();
    } catch (e) {
      if (!(e instanceof ApiError)) throw e;
      failed = true;
    }
  }

  onMount(() => {
    setLocale(resolveLocale(navigator.language));
    installBridge();
    void load();
    // Rights changed: navigation and plugin pages may differ now.
    const off = onAccessChanged(() => {
      void reloadNavigation().catch(() => {});
      void reloadPlugins();
    });
    return () => {
      off();
      disconnect();
    };
  });

  // Plugin code must not outlive its page: leaving it loads the app anew.
  afterNavigate((nav) => {
    if (nav.to && needsReloadAfterPlugin(nav.to.url.pathname)) location.reload();
  });

  const target = $derived($session.state ? routeFor($session.state, page.url.pathname) : null);
  $effect(() => {
    if (target) void goto(target, { replaceState: true });
  });
  const ready = $derived($session.loaded && !target);
  $effect(() => {
    document.documentElement.lang = $locale;
  });

  // The app proper: signed in with every step of the login done.
  const st = $derived($session.state);
  const signedIn = $derived(!!st?.authenticated && !st.mfa_pending && !st.totp_enrollment_required);
  const userId = $derived(signedIn ? (st?.user?.id ?? '') : '');

  let loadingFor = ''; // not reactive: guards against loading twice

  async function loadShell(id: string) {
    appFailed = false;
    loadingFor = id;
    try {
      await loadApp();
      if (loadingFor === id) appUser = id;
    } catch (e) {
      if (!(e instanceof ApiError)) throw e;
      appFailed = true;
    } finally {
      if (loadingFor === id) loadingFor = '';
    }
  }

  $effect(() => {
    if (userId && userId !== appUser && userId !== loadingFor) {
      connect();
      void loadShell(userId);
    } else if (!userId && (appUser || loadingFor)) {
      appUser = '';
      loadingFor = '';
      disconnect();
      clearApp();
    }
  });

  $effect(() => {
    formFactor.set(detect(innerWidth, $app.me?.client?.form_factor_override));
  });

  const nav = $derived(buildNav($app.navigation, $app.plugins, !!$app.me?.is_admin, $locale));
  const shell = $derived(ready && signedIn && appUser !== '' && appUser === userId);
</script>

<svelte:window bind:innerWidth />

{#if failed}
  <div class="narrow">
    <p class="notice">{t('errors.network')}</p>
    <button onclick={load}>{t('common.retry')}</button>
  </div>
{:else if !ready}
  <div class="narrow"><p class="notice">{t('common.loading')}</p></div>
{:else if signedIn && appFailed}
  <div class="narrow">
    <p class="notice">{t('errors.network')}</p>
    <button onclick={() => loadShell(userId)}>{t('common.retry')}</button>
  </div>
{:else if signedIn && !shell}
  <div class="narrow"><p class="notice">{t('common.loading')}</p></div>
{:else if shell}
  <div class="app" data-form-factor={$formFactor}>
    {#if $formFactor !== 'phone'}
      <aside><Sidebar model={nav} path={page.url.pathname} /></aside>
    {/if}
    <main class="content">
      {#key $locale}
        {@render children()}
      {/key}
    </main>
    {#if $formFactor === 'phone'}
      <BottomBar entries={flatEntries(nav)} path={page.url.pathname} />
    {/if}
  </div>
{:else}
  <div class="narrow">
    {#if !$session.state?.authenticated}<LanguageSwitch />{/if}
    {#key $locale}
      {@render children()}
    {/key}
  </div>
{/if}

<style>
  :global(:root) {
    --bg: #f1f5f9;
    --surface: #ffffff;
    --text: #0f172a;
    --muted: #475569;
    --accent: #0f766e;
    --accent-text: #ffffff;
    --danger: #b91c1c;
    --warn: #b45309;
    --notice-bg: #e0f2fe;
    --border: #cbd5e1;
    --focus: #2563eb;
    color-scheme: light dark;
  }
  @media (prefers-color-scheme: dark) {
    :global(:root) {
      --bg: #0f172a;
      --surface: #1e293b;
      --text: #f1f5f9;
      --muted: #94a3b8;
      --accent: #2dd4bf;
      --accent-text: #042f2e;
      --danger: #fca5a5;
      --warn: #fbbf24;
      --notice-bg: #0c4a6e;
      --border: #475569;
      --focus: #93c5fd;
    }
  }
  :global(body) {
    margin: 0;
    background: var(--bg);
    color: var(--text);
    font-family: system-ui, -apple-system, 'Segoe UI', Roboto, sans-serif;
    line-height: 1.5;
  }
  :global(form) {
    display: grid;
    gap: 0.9rem;
  }
  :global(label.field) {
    display: grid;
    gap: 0.25rem;
    font-size: 0.9rem;
  }
  :global(label.field.inline) {
    display: flex;
    align-items: center;
    gap: 0.6rem;
  }
  :global(input, select, textarea) {
    font: inherit;
    padding: 0.6rem 0.75rem;
    border-radius: 0.6rem;
    border: 1px solid var(--border);
    background: var(--bg);
    color: var(--text);
  }
  :global(input[type='range']) {
    padding: 0;
    accent-color: var(--accent);
  }
  :global(input[type='color']) {
    padding: 0.1rem;
    width: 3rem;
    height: 2.2rem;
  }
  :global(input[type='checkbox'], input[type='radio']) {
    accent-color: var(--accent);
    width: 1.1rem;
    height: 1.1rem;
  }
  :global(button) {
    font: inherit;
    padding: 0.6rem 1rem;
    border-radius: 0.6rem;
    border: 0;
    background: var(--accent);
    color: var(--accent-text);
    cursor: pointer;
  }
  :global(button.secondary) {
    background: var(--bg);
    color: var(--text);
    border: 1px solid var(--border);
  }
  :global(button.danger) {
    background: var(--danger);
    color: var(--surface);
  }
  :global(button.link) {
    background: none;
    color: var(--muted);
    text-decoration: underline;
    padding: 0.25rem;
  }
  :global(button:disabled, input:disabled, select:disabled) {
    opacity: 0.55;
    cursor: not-allowed;
  }
  :global(:focus-visible) {
    outline: 3px solid var(--focus);
    outline-offset: 2px;
  }
  :global(.error) {
    color: var(--danger);
    margin: 0;
  }
  :global(.meta) {
    color: var(--muted);
    font-size: 0.875rem;
  }
  :global(.row) {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.5rem;
  }
  :global(.actions) {
    display: flex;
    justify-content: flex-end;
    flex-wrap: wrap;
    gap: 0.5rem;
  }
  :global(.value) {
    margin: 0;
    display: flex;
    align-items: center;
    gap: 0.4rem;
  }
  :global(.value.big) {
    font-size: 1.15rem;
    font-weight: 600;
  }
  :global(.card) {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: 0.9rem;
    padding: 0.9rem 1rem;
  }
  :global(fieldset.choices) {
    border: 1px solid var(--border);
    border-radius: 0.6rem;
    margin: 0;
    padding: 0.4rem 0.75rem 0.6rem;
    display: flex;
    flex-wrap: wrap;
    gap: 0.3rem 1rem;
  }
  :global(fieldset.choices legend) {
    font-size: 0.85rem;
    color: var(--muted);
  }
  :global(fieldset.choices label) {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
  }
  :global(.page-title) {
    font-size: 1.4rem;
    margin: 0 0 1rem;
  }
  .narrow {
    max-width: 26rem;
    margin: 0 auto;
    padding: max(1rem, env(safe-area-inset-top)) 1rem max(1rem, env(safe-area-inset-bottom));
    min-height: 100dvh;
    box-sizing: border-box;
  }
  .notice {
    text-align: center;
    color: var(--muted);
    margin-top: 30dvh;
  }
  .app {
    display: grid;
    grid-template-columns: 15rem 1fr;
    min-height: 100dvh;
  }
  .app[data-form-factor='phone'] {
    grid-template-columns: 1fr;
  }
  aside {
    position: sticky;
    top: 0;
    height: 100dvh;
    overflow: auto;
  }
  .content {
    min-width: 0;
    padding: max(1rem, env(safe-area-inset-top)) 1.25rem 2rem;
    box-sizing: border-box;
  }
  .app[data-form-factor='phone'] .content {
    padding: max(0.75rem, env(safe-area-inset-top)) 0.75rem calc(5rem + env(safe-area-inset-bottom));
  }
</style>
