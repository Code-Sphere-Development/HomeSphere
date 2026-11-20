<script lang="ts">
  import { t } from '$lib/i18n';
  import { isActive, type NavModel } from '$lib/nav';
  import Icon from '../Icon.svelte';

  /** Tablet/desktop navigation: dashboards, device list, plugin pages, settings. */
  let { model, path }: { model: NavModel; path: string } = $props();
</script>

<nav class="sidebar" aria-label={t('nav.label')}>
  <p class="brand">{t('common.app_name')}</p>
  <ul>
    {#each model.main as e (e.href)}
      <li>
        <a href={e.href} aria-current={isActive(e.href, path) ? 'page' : undefined}><Icon path={e.icon} />{e.label}</a>
      </li>
    {/each}
  </ul>
  {#each model.plugins as p (p.name)}
    <p class="group">{p.name}</p>
    <ul>
      {#each p.entries as e (e.href)}
        <li>
          <a href={e.href} aria-current={isActive(e.href, path) ? 'page' : undefined}><Icon path={e.icon} />{e.label}</a>
        </li>
      {/each}
    </ul>
  {/each}
  <ul class="tail">
    {#each model.tail as e (e.href)}
      <li>
        <a href={e.href} aria-current={isActive(e.href, path) ? 'page' : undefined}><Icon path={e.icon} />{e.label}</a>
      </li>
    {/each}
  </ul>
</nav>

<style>
  .sidebar {
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
    padding: 1rem 0.75rem;
    background: var(--surface);
    border-right: 1px solid var(--border);
    min-height: 100%;
    box-sizing: border-box;
  }
  .brand {
    font-weight: 700;
    margin: 0 0.5rem 0.75rem;
  }
  .group {
    margin: 0.75rem 0.5rem 0.25rem;
    font-size: 0.8rem;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    color: var(--muted);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 0.15rem;
  }
  .tail {
    margin-top: auto;
    padding-top: 1rem;
  }
  a {
    display: flex;
    align-items: center;
    gap: 0.6rem;
    padding: 0.5rem 0.6rem;
    border-radius: 0.5rem;
    color: var(--text);
    text-decoration: none;
  }
  a:hover {
    background: var(--bg);
  }
  a[aria-current='page'] {
    background: var(--accent);
    color: var(--accent-text);
    font-weight: 600;
  }
</style>
