<script lang="ts">
  import { page } from '$app/state';
  import { ADMIN_AREAS } from '$lib/admin/sections';
  import { t } from '$lib/i18n';

  /**
   * The tab row of an area of the Verwaltung shown as tabs: "Geräte & Dienste"
   * (Integrationen · Geräte · Entitäten, the default) or "Räume" (Räume · Etagen ·
   * Bereiche). Each tab is a route; the current one (the longest tab address the
   * path is at or below) is marked with aria-current. On a phone the row scrolls
   * sideways.
   */
  let { areaId = 'devices' }: { areaId?: string } = $props();
  const area = $derived(ADMIN_AREAS.find((a) => a.id === areaId && a.defaultTab)!);
  const path = $derived(page.url.pathname);
  const under = (href: string) => path === href || path.startsWith(href + '/');
  const currentHref = $derived(area.pages.map((p) => p.href).filter(under).sort((a, b) => b.length - a.length)[0]);
  const current = (href: string) => href === currentHref;
</script>

<nav class="tabs" aria-label={t(area.label)}>
  {#each area.pages as tab (tab.href)}
    <a href={tab.href} aria-current={current(tab.href) ? 'page' : undefined}>{t(tab.label)}</a>
  {/each}
</nav>

<style>
  .tabs {
    display: flex;
    gap: var(--space-1);
    margin: 0 var(--shell-actions, 0) var(--space-4) 0;
    border-bottom: 1px solid var(--color-border);
    overflow-x: auto;
    scrollbar-width: none;
    -webkit-overflow-scrolling: touch;
  }
  .tabs::-webkit-scrollbar {
    display: none;
  }
  a {
    flex: none;
    display: inline-flex;
    align-items: center;
    min-height: 2.75rem;
    padding: 0 var(--space-4);
    margin-bottom: -1px;
    border-bottom: 3px solid transparent;
    color: var(--color-text-muted);
    font-weight: 600;
    text-decoration: none;
    white-space: nowrap;
  }
  a:hover {
    color: var(--color-text);
  }
  /* The current tab: accent underline and full-strength text (not colour alone). */
  a[aria-current='page'] {
    color: var(--color-text);
    border-bottom-color: var(--color-accent);
  }
</style>
