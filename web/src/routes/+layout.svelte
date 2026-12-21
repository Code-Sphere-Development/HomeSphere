<script lang="ts">
  import '$lib/theme/tokens.css';
  import type { Snippet } from 'svelte';
  import { onMount } from 'svelte';
  import { afterNavigate, goto } from '$app/navigation';
  import { page } from '$app/state';
  import { locale, resolveLocale, setLocale, t } from '$lib/i18n';
  import { ApiError } from '$lib/api';
  import { detect } from '$lib/formfactor';
  import { startKiosk, DEFAULT_IDLE_MINUTES } from '$lib/kiosk';
  import { buildNav, startPath } from '$lib/nav';
  import { installBridge, needsReloadAfterPlugin } from '$lib/plugins';
  import { installErrorReporter } from '$lib/errorReporter';
  import { loadForeignWidgets } from '$lib/widgets/loader';
  import { app, clearApp, formFactor, loadApp, reloadApps, reloadNavigation, reloadPlugins, startAppsRefresh } from '$lib/stores/app';
  import { refresh, routeFor, session } from '$lib/stores/session';
  import { applyTheme, resolveTheme } from '$lib/theme/theme';
  import { connect, disconnect, onAccessChanged, onAppsChanged, onMarketChanged, onReconnected } from '$lib/ws';
  import { marketUpdates } from '$lib/market';
  import { reloadUpdates } from '$lib/updates';
  import { reloadSystemUpdate, systemUpdateAvailable } from '$lib/systemUpdate';
  import LanguageSwitch from '$lib/components/LanguageSwitch.svelte';
  import KioskExit from '$lib/components/KioskExit.svelte';
  import Sidebar from '$lib/components/nav/Sidebar.svelte';
  import NavDrawer from '$lib/components/nav/NavDrawer.svelte';
  import { appIcons } from '$lib/icons';
  import Bell from '$lib/components/notify/Bell.svelte';
  import SearchButton from '$lib/components/search/SearchButton.svelte';
  import SearchHost from '$lib/components/search/SearchHost.svelte';
  import Icon from '$lib/components/Icon.svelte';
  import { mdiChevronLeft } from '@mdi/js';
  import { buildAdminTree, isAdminPath, parentOf, type HubNode } from '$lib/admin-nav';
  import { settingsRoot, settingsTree } from '$lib/components/settings/sections';

  let { children }: { children: Snippet } = $props();
  let failed = $state(false);
  let appFailed = $state(false);
  let appUser = $state(''); // the user the shell data was loaded for
  let innerWidth = $state(1024);
  let navOpen = $state(false); // the phone's navigation drawer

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
    // Uncaught errors of the page go to the admin error log (signed-in users only).
    const stopReporter = installErrorReporter(() => signedIn);
    void load();
    // Rights changed: navigation and plugin pages may differ now.
    const off = onAccessChanged(() => {
      void reloadNavigation().catch(() => {});
      void reloadPlugins();
    });
    // App status and the app list: on every app change and once a minute
    // while the page is visible.
    const offApps = onAppsChanged(() => void reloadApps());
    // The update counter of the marketplace (admins only).
    const offMarket = onMarketChanged(() => {
      if (isAdmin) void reloadUpdates($locale);
    });
    // Changes missed while the connection was down.
    const offReconnect = onReconnected(() => {
      if (isAdmin) void reloadUpdates($locale);
    });
    const stopApps = startAppsRefresh(reloadApps);
    return () => {
      off();
      offApps();
      offMarket();
      offReconnect();
      stopApps();
      stopReporter();
      disconnect();
    };
  });

  // Plugin code must not outlive its page: leaving it loads the app anew.
  afterNavigate((nav) => {
    if (nav.to && needsReloadAfterPlugin(nav.to.url.pathname)) location.reload();
  });

  const target = $derived($session.state ? routeFor($session.state, page.url.pathname) : null);
  $effect(() => {
    if (target) void goto(target, { replace: true });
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
      // Foreign widgets (plugins, packages) load in the background; tiles appear once registered.
      void loadForeignWidgets();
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

  // The marketplace's update counter (Verwaltung): loaded for admins.
  const isAdmin = $derived(!!$app.me?.is_admin);
  $effect(() => {
    if (isAdmin) {
      void reloadUpdates($locale);
      void reloadSystemUpdate();
    } else {
      marketUpdates.set(0);
      systemUpdateAvailable.set(0);
    }
  });

  $effect(() => {
    formFactor.set(detect(innerWidth, $app.me?.client?.form_factor_override));
  });

  // Signed out (no me): "auto", i.e. the system setting.
  $effect(() => {
    applyTheme(resolveTheme($app.me?.user_theme, $app.me?.client?.theme));
  });

  // The labels follow the language, the entries the data.
  const nav = $derived.by(() => {
    void $locale;
    return buildNav($app.navigation, !!$app.me?.is_admin, $app.apps, $marketUpdates);
  });
  // Verwaltung and Einstellungen are drill-down pages: every page below their
  // list gets a back link to its parent list (from the tree the lists render).
  const back = $derived.by((): HubNode | null => {
    const path = page.url.pathname;
    if ($app.me?.client?.kiosk === true) return null;
    if ($app.me?.is_admin && isAdminPath(path)) return parentOf(buildAdminTree($app.plugins, $locale), path, page.url.searchParams.get('from'));
    void $locale;
    if (path.startsWith('/settings/')) return parentOf(settingsRoot(), path);
    // Others reach plugin pages from the settings' Integrationen section.
    if (!$app.me?.is_admin && path.startsWith('/p/')) return parentOf(settingsTree($app.plugins, $locale), path);
    return null;
  });
  // Kiosk (per client): no navigation, idle return, wake lock, night dimming.
  const kiosk = $derived($app.me?.client?.kiosk === true);
  const kioskIdle = $derived($app.me?.client?.kiosk_idle_minutes ?? DEFAULT_IDLE_MINUTES);
  const kioskDimFrom = $derived($app.me?.client?.kiosk_dim?.from ?? '');
  const kioskDimTo = $derived($app.me?.client?.kiosk_dim?.to ?? '');
  const kioskStart = $derived(startPath($app.navigation));
  $effect(() => {
    if (!kiosk || !shell) return;
    return startKiosk({
      idleMinutes: kioskIdle,
      startPath: kioskStart,
      dim: kioskDimFrom && kioskDimTo ? { from: kioskDimFrom, to: kioskDimTo } : null,
      navigate: (p) => void goto(p),
      currentPath: () => page.url.pathname
    });
  });
  // Entering kiosk mode (or opening the client in it) leads to the start dashboard.
  $effect(() => {
    if (kiosk && shell && !page.url.pathname.startsWith('/d/') && page.url.pathname !== kioskStart) void goto(kioskStart, { replace: true });
  });

  // Navigating (or leaving the phone layout) closes the drawer.
  $effect(() => {
    void page.url.pathname;
    navOpen = false;
  });
  $effect(() => {
    if ($formFactor !== 'phone' || kiosk) navOpen = false;
  });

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
  <div class="app" class:kiosk data-form-factor={$formFactor}>
    {#if kiosk}<KioskExit />{/if}
    {#if $formFactor !== 'phone' && !kiosk}
      <aside><Sidebar model={nav} path={page.url.pathname} compact={$formFactor === 'tablet'} /></aside>
    {/if}
    <main class="content">
      {#if !kiosk}
        <div class="shell-actions">
          {#if $formFactor === 'phone'}<SearchButton />{/if}
          <Bell />
        </div>
        <SearchHost />
      {/if}
      {#if $formFactor === 'phone' && !kiosk}
        <div class="menu-row">
          <button
            type="button"
            class="menu-button secondary"
            aria-label={t('nav.open_menu')}
            aria-expanded={navOpen}
            aria-controls="nav-drawer"
            onclick={() => (navOpen = true)}
          >
            <Icon path={appIcons.expandNav} size="1.25rem" />
          </button>
        </div>
      {/if}
      {#key $locale}
        {#if back}
          <a class="back" href={back.href}><Icon path={mdiChevronLeft} size="1.25rem" />{back.label}</a>
        {/if}
        {@render children()}
      {/key}
    </main>
    {#if $formFactor === 'phone' && !kiosk && navOpen}
      <NavDrawer id="nav-drawer" model={nav} path={page.url.pathname} onclose={() => (navOpen = false)} />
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
  /* Colours, spacing and type: $lib/theme/tokens.css (the only source). */
  :global(body) {
    margin: 0;
    background: var(--color-bg);
    color: var(--color-text);
    font-family: var(--font-family);
    font-size: var(--font-size-m);
    line-height: 1.45;
    -webkit-font-smoothing: antialiased;
    text-rendering: optimizeLegibility;
  }
  :global(h1, h2, h3) {
    line-height: 1.25;
    letter-spacing: -0.01em;
  }
  :global(a) {
    color: var(--color-accent);
    text-underline-offset: 0.15em;
  }
  :global(form) {
    display: grid;
    gap: var(--space-3);
  }
  :global(label.field) {
    display: grid;
    gap: var(--space-1);
    font-size: var(--font-size-s);
    font-weight: 500;
  }
  :global(label.field.inline) {
    display: flex;
    align-items: center;
    gap: var(--space-2);
  }
  :global(input, select, textarea) {
    font: inherit;
    font-size: var(--font-size-m);
    font-weight: 400;
    padding: var(--space-2) var(--space-3);
    border-radius: var(--radius-m);
    border: 1px solid var(--color-border);
    background: var(--color-surface-raised);
    color: var(--color-text);
  }
  :global(input:not([type='checkbox'], [type='radio'], [type='range'], [type='color']), select) {
    min-height: var(--control-height);
    box-sizing: border-box;
  }
  /* A select is as wide as its longest option. Inside a grid or flex column that
     would push the whole page wider than a phone, so it may shrink instead. */
  :global(select) {
    min-width: 0;
    max-width: 100%;
  }
  :global(input:hover:not(:disabled), select:hover:not(:disabled), textarea:hover:not(:disabled)) {
    border-color: color-mix(in srgb, var(--color-text) 30%, var(--color-border));
  }
  :global(input[type='range']) {
    padding: 0;
    accent-color: var(--color-accent);
  }
  /* The swatch fills the field: the current colour, not a white box with a dot. */
  :global(input[type='color']) {
    padding: 3px;
    width: 3rem;
    height: 2.25rem;
    cursor: pointer;
  }
  :global(input[type='color']::-webkit-color-swatch-wrapper) {
    padding: 0;
  }
  :global(input[type='color']::-webkit-color-swatch) {
    border: 1px solid color-mix(in srgb, var(--color-text) 18%, transparent);
    border-radius: calc(var(--radius-m) - 3px);
  }
  :global(input[type='color']::-moz-color-swatch) {
    border: 1px solid color-mix(in srgb, var(--color-text) 18%, transparent);
    border-radius: calc(var(--radius-m) - 3px);
  }
  :global(input[type='checkbox'], input[type='radio']) {
    accent-color: var(--color-accent);
    width: 1.125rem;
    height: 1.125rem;
  }
  /* One button size app-wide (as high as an input); only links and icon
     buttons opt out. Variants change colour, not size. */
  :global(button) {
    font: inherit;
    font-weight: 600;
    min-height: var(--control-height);
    box-sizing: border-box;
    padding: var(--space-2) var(--space-4);
    border-radius: var(--radius-m);
    border: 0;
    background: var(--color-accent);
    color: var(--color-accent-text);
    cursor: pointer;
  }
  :global(button:hover:not(:disabled)) {
    filter: brightness(1.06);
  }
  :global(button.secondary) {
    background: var(--color-surface-raised);
    color: var(--color-text);
    border: 1px solid var(--color-border);
    box-shadow: 0 1px 1px rgb(0 0 0 / 0.03);
  }
  :global(button.secondary:hover:not(:disabled)) {
    filter: none;
    border-color: color-mix(in srgb, var(--color-text) 30%, var(--color-border));
  }
  :global(button.danger) {
    background: var(--color-problem);
    color: var(--color-surface);
  }
  /* A link that acts like a button (navigation, downloads) looks like one. */
  :global(a.btn) {
    display: inline-flex;
    align-items: center;
    min-height: var(--control-height);
    box-sizing: border-box;
    padding: var(--space-2) var(--space-4);
    border-radius: var(--radius-m);
    font-weight: 600;
    text-decoration: none;
    background: var(--color-accent);
    color: var(--color-accent-text);
  }
  :global(a.btn.secondary) {
    background: var(--color-surface-raised);
    color: var(--color-text);
    border: 1px solid var(--color-border);
  }
  :global(a.btn.secondary:hover) {
    border-color: color-mix(in srgb, var(--color-text) 30%, var(--color-border));
  }
  /* Touch: icon-only buttons (↑ ↓ ✕) are as wide as they are high. */
  @media (pointer: coarse), (max-width: 600px) {
    :global(button:not(.link)) {
      min-width: var(--control-height);
    }
  }
  /* Touch: inline links, <summary> and checkbox labels get a 40px hit area
     (padding grows the tap area of inline links without moving the text).
     Only plain text links: a link a component styles itself (a list row, a tab,
     a card) carries a class, and the negative margin would pull such rows into
     each other. */
  @media (pointer: coarse) {
    :global(a:not([class])) {
      padding-block: 0.75rem;
      margin-block: -0.75rem;
    }
    :global(summary) {
      display: list-item;
      min-height: var(--control-height);
      box-sizing: border-box;
      padding-block: 0.5rem;
      cursor: pointer;
    }
    :global(label.field.inline),
    :global(label:has(> input[type='checkbox'], > input[type='radio'])) {
      min-height: var(--control-height);
    }
    :global(input[type='checkbox'], input[type='radio']) {
      width: 1.375rem;
      height: 1.375rem;
    }
  }
  :global(button.link) {
    min-height: 0;
    background: none;
    color: var(--color-text-muted);
    font-weight: 400;
    text-decoration: underline;
    padding: var(--space-1);
  }
  :global(button:disabled, input:disabled, select:disabled) {
    opacity: 0.55;
    cursor: not-allowed;
  }
  :global(:focus-visible) {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
  }
  :global(.error) {
    color: var(--color-problem);
    margin: 0;
  }
  :global(.meta) {
    color: var(--color-text-muted);
    font-size: var(--font-size-s);
  }
  :global(.row) {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2);
  }
  /* A filter bar above a list or table: the same gap to it everywhere. */
  :global(.filters) {
    margin-block-end: var(--space-4);
  }
  :global(.actions) {
    display: flex;
    justify-content: flex-end;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
  :global(.value) {
    margin: 0;
    display: flex;
    align-items: center;
    gap: var(--space-2);
    font-variant-numeric: tabular-nums;
  }
  :global(.value.big) {
    font-size: var(--font-size-l);
    font-weight: 600;
  }
  /* The card: raised surface, fine contour (in --shadow-1), soft shadow. */
  :global(.card) {
    background: var(--color-surface-raised);
    border: 0;
    border-radius: var(--radius-l);
    padding: var(--space-4);
    box-shadow: var(--shadow-1);
  }
  :global(fieldset.choices) {
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    margin: 0;
    padding: var(--space-1) var(--space-3) var(--space-2);
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-1) var(--space-4);
  }
  :global(fieldset.choices legend) {
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
  }
  :global(fieldset.choices label) {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
  }
  /*
   * The page head: title left, the page's actions right, in one row. The
   * shell's own actions (the bell) sit in the top right corner of the
   * content; --shell-actions keeps the row clear of them.
   */
  :global(.page-title) {
    display: flex;
    align-items: center;
    min-height: var(--control-height);
    margin: 0 var(--shell-actions, 0) var(--space-4) 0;
    font-size: var(--font-size-xl);
    font-weight: 650;
    letter-spacing: -0.015em;
  }
  :global(.page-head) {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2) var(--space-3);
    min-height: var(--control-height);
    margin: 0 var(--shell-actions, 0) var(--space-4) 0;
  }
  :global(.page-head .page-title) {
    margin: 0;
    min-width: 0;
  }
  :global(.page-head > .actions) {
    margin-inline-start: auto;
  }
  /*
   * A settings page uses the width: its sections are cards side by side on
   * wide screens (at least ~360 px each), one below the other on narrow
   * ones; .wide spans the whole row (lists such as the clients).
   */
  :global(.settings-page) {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(22.5rem, 100%), 1fr));
    align-items: start;
    gap: var(--space-4);
    max-width: 87.5rem;
  }
  :global(.settings-page > *) {
    min-width: 0;
    margin: 0;
    padding: var(--space-4) var(--space-5);
    border-radius: var(--radius-l);
    background: var(--color-surface-raised);
    box-shadow: var(--shadow-1);
  }
  :global(.settings-page > .wide) {
    grid-column: 1 / -1;
  }
  /* Fields of a form side by side where there is room (2 or 3 columns). */
  :global(.field-grid) {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(11rem, 100%), 1fr));
    align-items: end;
    gap: var(--space-3);
  }
  /* A long option or value never pushes a column beyond its track. */
  :global(.field-grid > *) {
    min-width: 0;
  }
  :global(.field-grid :is(input:not([type='checkbox'], [type='radio'], [type='color']), select, textarea)) {
    width: 100%;
    min-width: 0;
    box-sizing: border-box;
  }
  :global(.settings-page h2, .settings-page h3) {
    margin: 0 0 var(--space-3);
    font-size: var(--font-size-m);
    font-weight: 600;
  }
  /* A section label: small, uppercase, muted. */
  :global(.section-label) {
    margin: 0 0 var(--space-2);
    font-size: var(--font-size-xs);
    font-weight: 650;
    letter-spacing: 0.06em;
    text-transform: uppercase;
    color: var(--color-text-muted);
  }
  @media (prefers-reduced-motion: reduce) {
    :global(*, *::before, *::after) {
      animation-duration: 0.01ms !important;
      animation-iteration-count: 1 !important;
      transition-duration: 0.01ms !important;
      scroll-behavior: auto !important;
    }
  }
  .narrow {
    max-width: 26rem;
    margin: 0 auto;
    padding: max(var(--space-4), env(safe-area-inset-top)) var(--space-4) max(var(--space-4), env(safe-area-inset-bottom));
    min-height: 100dvh;
    box-sizing: border-box;
  }
  .notice {
    text-align: center;
    color: var(--color-text-muted);
    margin-top: 30dvh;
  }
  .app {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    min-height: 100dvh;
  }
  .app[data-form-factor='phone'] {
    grid-template-columns: minmax(0, 1fr);
  }
  /* The column paints the full page height; the navigation in it stays put while scrolling. */
  aside {
    position: relative;
    z-index: 30;
    background: var(--color-surface);
    border-right: 1px solid var(--color-border);
  }
  /* Tablet: the column stays narrow; the unfolded list lies over the content. */
  .app[data-form-factor='tablet'] aside {
    width: var(--sidebar-compact-width);
  }
  .content {
    --shell-actions: calc(var(--control-height) + var(--space-3));
    position: relative;
    min-width: 0;
    padding: max(var(--space-5), env(safe-area-inset-top)) var(--space-6) var(--space-6);
    box-sizing: border-box;
  }
  /* A navigation page (a hub list): title and list as one centred column; the back link stays at the left. */
  :global(.hub-page) {
    max-width: 44rem;
    margin-inline: auto;
  }
  /* The back link of a drill-down page ("‹ Verwaltung"), above its title. */
  .back {
    display: inline-flex;
    align-items: center;
    gap: 2px;
    min-height: var(--control-height);
    margin: 0 0 var(--space-1) calc(-1 * var(--space-1));
    padding-right: var(--space-2);
    color: var(--color-accent);
    font-weight: 600;
    text-decoration: none;
  }
  .shell-actions {
    position: absolute;
    top: max(var(--space-5), env(safe-area-inset-top));
    inset-inline-end: var(--space-6);
    z-index: 25;
    display: flex;
    gap: var(--space-2);
  }
  .app.kiosk .content {
    --shell-actions: 0px;
  }
  .app[data-form-factor='tablet'] .content {
    padding-inline: var(--space-4);
  }
  .app[data-form-factor='tablet'] .shell-actions {
    inset-inline-end: var(--space-4);
  }
  .app.kiosk {
    grid-template-columns: minmax(0, 1fr);
  }
  .app.kiosk .content {
    padding: var(--space-3);
  }
  /* Phone: the menu button and the bell share the top row; room for the home indicator below. */
  .app[data-form-factor='phone']:not(.kiosk) .content {
    --shell-actions: 0px;
    padding: max(var(--space-3), env(safe-area-inset-top)) max(var(--space-3), env(safe-area-inset-right)) calc(var(--space-4) + env(safe-area-inset-bottom)) max(var(--space-3), env(safe-area-inset-left));
  }
  .menu-row {
    display: flex;
    align-items: center;
    min-height: var(--control-height);
    margin-block-end: var(--space-2);
  }
  .menu-button {
    display: grid;
    place-items: center;
    width: var(--control-height);
    padding: 0;
  }
  .app[data-form-factor='phone'] .shell-actions {
    top: max(var(--space-3), env(safe-area-inset-top));
    inset-inline-end: var(--space-3);
  }
</style>
