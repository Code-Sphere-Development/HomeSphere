<script lang="ts">
  import { t } from '$lib/i18n';
  import { ADMIN_SECTIONS } from '$lib/admin/sections';
</script>

<svelte:head><title>{t('nav.admin')}</title></svelte:head>

<h1 class="page-title">{t('nav.admin')}</h1>
<ul class="cards">
  {#each ADMIN_SECTIONS as s (s.href)}
    <li class="card"><a href={s.href}>{t(s.label)}</a></li>
  {/each}
</ul>

<style>
  .cards {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(12rem, 1fr));
    gap: 0.75rem;
  }
  a {
    color: var(--color-text);
    font-weight: 600;
    text-decoration: none;
  }
</style>
