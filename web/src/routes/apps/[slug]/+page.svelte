<script lang="ts">
  import { page } from '$app/state';
  import { ApiError } from '$lib/api';
  import { launchApp, safeNext } from '$lib/apps';
  import { errorMessage } from '$lib/errors';
  import { t } from '$lib/i18n';
  import { app } from '$lib/stores/app';

  const slug = $derived(page.params.slug ?? '');
  const item = $derived($app.apps.find((a) => a.slug === slug) ?? null);
  const rawNext = $derived(page.url.searchParams.get('next'));
  // "next" is only passed on when present, and always as a local path.
  const next = $derived(rawNext === null ? undefined : safeNext(rawNext));

  let src = $state('');
  let error = $state('');
  let notFound = $state(false);
  let blocked = $state(false);
  let busy = $state(false);
  let seq = 0;

  function fail(e: unknown) {
    if (e instanceof ApiError && e.status === 404) notFound = true;
    else error = errorMessage(e) || t('apps.launch_failed');
  }

  // Frame: every (re)load fetches a fresh ticket.
  async function load(id: string, n: string | undefined) {
    const my = ++seq;
    error = '';
    notFound = false;
    blocked = false;
    src = '';
    busy = true;
    try {
      const url = await launchApp(id, n);
      if (my === seq) src = url;
    } catch (e) {
      if (my === seq) fail(e);
    } finally {
      if (my === seq) busy = false;
    }
  }

  // Depends on primitives only: a refreshed app list must not re-launch the frame.
  const itemId = $derived(item?.id ?? '');
  const itemMode = $derived(item?.open_mode ?? '');
  $effect(() => {
    if (itemId && itemMode === 'frame') void load(itemId, next);
    else {
      seq++;
      src = '';
    }
  });

  // A new tab needs its own ticket (single use). The window is opened inside the
  // click, before any await, so Safari allows it; the ticket URL follows.
  async function openInTab() {
    if (!item) return;
    error = '';
    blocked = false;
    const w = window.open('', '_blank');
    if (!w) {
      blocked = true;
      return;
    }
    busy = true;
    try {
      const url = await launchApp(item.id, next);
      w.opener = null;
      w.location.href = url;
    } catch (e) {
      w.close();
      fail(e);
    } finally {
      busy = false;
    }
  }

  function reload() {
    if (itemId) void load(itemId, next);
  }
</script>

<svelte:head><title>{item?.name ?? t('common.app_name')}</title></svelte:head>

{#if !item || notFound}
  <h1 class="page-title">{t('apps.not_found_title')}</h1>
  <p>{t('apps.not_found')}</p>
  <p><a href="/devices">{t('nav.devices')}</a></p>
{:else if item.open_mode === 'frame'}
  <section class="frame">
    <header class="bar">
      <h1>{item.name}</h1>
      <div class="row">
        <button type="button" class="secondary" disabled={busy} onclick={openInTab}>{t('apps.open_new_tab')}</button>
        <button type="button" class="secondary" disabled={busy} onclick={reload}>{t('apps.reload')}</button>
      </div>
    </header>
    {#if error}<p class="error" role="alert">{error}</p>{/if}
    {#if blocked}<p class="meta" role="status">{t('apps.popup_blocked')}</p>{/if}
    {#if src}
      <iframe title={item.name} {src} allow="clipboard-write; fullscreen"></iframe>
    {:else if !error}
      <p class="meta">{t('common.loading')}</p>
    {/if}
  </section>
{:else}
  <h1 class="page-title">{item.name}</h1>
  <p>{t('apps.opens_in_tab')}</p>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if blocked}<p class="meta" role="status">{t('apps.popup_blocked')}</p>{/if}
  <button type="button" disabled={busy} onclick={openInTab}>{t('apps.open')}</button>
{/if}

<style>
  /* The frame fills the content area below a thin bar. */
  .frame {
    display: flex;
    flex-direction: column;
    height: calc(100dvh - var(--space-4) - var(--space-6));
    gap: var(--space-2);
  }
  :global(.app[data-form-factor='phone']) .frame {
    height: calc(100dvh - 8.5rem - env(safe-area-inset-bottom));
  }
  .bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
  }
  .bar h1 {
    margin: 0;
    font-size: var(--font-size-l);
  }
  iframe {
    flex: 1 1 auto;
    min-height: 0;
    width: 100%;
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    background: var(--color-surface-raised);
  }
</style>
