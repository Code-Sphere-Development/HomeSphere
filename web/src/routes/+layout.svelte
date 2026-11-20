<script lang="ts">
  import type { Snippet } from 'svelte';
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { locale, resolveLocale, setLocale, t } from '$lib/i18n';
  import { ApiError } from '$lib/api';
  import { refresh, routeFor, session } from '$lib/stores/session';
  import LanguageSwitch from '$lib/components/LanguageSwitch.svelte';

  let { children }: { children: Snippet } = $props();
  let failed = $state(false);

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
    void load();
  });

  const target = $derived($session.state ? routeFor($session.state, page.url.pathname) : null);
  $effect(() => {
    if (target) void goto(target, { replaceState: true });
  });
  const ready = $derived($session.loaded && !target);
  $effect(() => {
    document.documentElement.lang = $locale;
  });
</script>

<div class="shell">
  {#if failed}
    <p class="notice">{t('errors.network')}</p>
    <button onclick={load}>{t('common.working')}</button>
  {:else if !ready}
    <p class="notice">{t('common.loading')}</p>
  {:else}
    {#if !$session.state?.authenticated}<LanguageSwitch />{/if}
    {#key $locale}
      {@render children()}
    {/key}
  {/if}
</div>

<style>
  :global(:root) {
    --bg: #f1f5f9;
    --surface: #ffffff;
    --text: #0f172a;
    --muted: #475569;
    --accent: #0f766e;
    --accent-text: #ffffff;
    --danger: #b91c1c;
    --border: #cbd5e1;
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
      --border: #475569;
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
  :global(input) {
    font: inherit;
    padding: 0.7rem 0.8rem;
    border-radius: 0.6rem;
    border: 1px solid var(--border);
    background: var(--bg);
    color: var(--text);
  }
  :global(button) {
    font: inherit;
    padding: 0.75rem 1rem;
    border-radius: 0.6rem;
    border: 0;
    background: var(--accent);
    color: var(--accent-text);
    cursor: pointer;
  }
  :global(button.link) {
    background: none;
    color: var(--muted);
    text-decoration: underline;
    padding: 0.25rem;
  }
  :global(button:disabled) {
    opacity: 0.6;
    cursor: progress;
  }
  :global(.error) {
    color: var(--danger);
    margin: 0;
  }
  .shell {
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
</style>
