<script lang="ts">
  import type { Snippet } from 'svelte';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { t } from '$lib/i18n';
  import { ADMIN_SECTIONS } from '$lib/admin/sections';
  import { app } from '$lib/stores/app';

  let { children }: { children: Snippet } = $props();

  // Client-side guard only; the core refuses every /admin call of non-admins.
  const isAdmin = $derived(!!$app.me?.is_admin);
  $effect(() => {
    if (!isAdmin) void goto('/', { replaceState: true });
  });
</script>

{#if isAdmin}
  <nav class="subnav" aria-label={t('admin.nav_label')}>
    {#each ADMIN_SECTIONS as s (s.href)}
      <a href={s.href} aria-current={page.url.pathname.startsWith(s.href) ? 'page' : undefined}>{t(s.label)}</a>
    {/each}
  </nav>
  {@render children()}
{/if}

<style>
  .subnav {
    display: flex;
    flex-wrap: wrap;
    gap: 0.25rem 0.5rem;
    margin-bottom: 1rem;
    padding-bottom: 0.6rem;
    border-bottom: 1px solid var(--color-border);
  }
  a {
    padding: 0.3rem 0.65rem;
    border-radius: 0.5rem;
    color: var(--color-text);
    text-decoration: none;
    font-size: 0.9rem;
  }
  a[aria-current='page'] {
    background: var(--color-accent);
    color: var(--color-accent-text);
  }
</style>
