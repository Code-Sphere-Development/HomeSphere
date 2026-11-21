<script lang="ts">
  import type { Snippet } from 'svelte';
  import { t } from '$lib/i18n';

  let { title, intro, children }: { title: string; intro?: string; children: Snippet } = $props();
</script>

<main class="card">
  <h1>{title}</h1>
  {#if intro}<p class="intro">{intro}</p>{/if}
  {@render children()}
</main>
<p class="brand">{t('common.app_name')}</p>

<style>
  .card {
    background: var(--color-surface);
    border-radius: 1rem;
    padding: 1.5rem;
    box-shadow: 0 1px 8px rgb(0 0 0 / 0.12);
  }
  h1 {
    margin: 0 0 0.5rem;
    font-size: 1.4rem;
  }
  .intro {
    margin: 0 0 1rem;
    color: var(--color-text-muted);
  }
  .brand {
    text-align: center;
    color: var(--color-text-muted);
    font-size: 0.85rem;
  }
</style>
