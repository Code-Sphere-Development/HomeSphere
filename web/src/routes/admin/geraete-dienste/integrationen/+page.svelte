<script lang="ts">
  import { page } from '$app/state';
  import { buildAdminTree, findList, integrationDevicesHref } from '$lib/admin-nav';
  import { locale, t } from '$lib/i18n';
  import { app } from '$lib/stores/app';
  import AdminTabs from '$lib/components/hub/AdminTabs.svelte';
  import Icon from '$lib/components/Icon.svelte';
  import AddDeviceDialog from '$lib/components/admin/AddDeviceDialog.svelte';
  import { BUILTIN_INTEGRATIONS } from '$lib/builtin-integrations';
  import { tileColor } from '$lib/tile-color';

  /**
   * The Integrationen tab: every plugin; each opens the list of its devices
   * (Geräte, filtered by the integration), which links to its settings and
   * pages. The admin tree keeps the plugin pages (their back links).
   */
  const node = $derived(findList(buildAdminTree($app.plugins, $locale), page.url.pathname));
  // Plugins, plus the device sources the core keeps itself (the HomeSphere app).
  const items = $derived([
    ...(node?.children ?? []).map(({ children: _, ...c }) => ({
      ...c,
      href: integrationDevicesHref(c.id),
      description: t('hub.desc.integration_devices')
    })),
    ...BUILTIN_INTEGRATIONS.map((b) => ({
      id: b.id,
      label: t(b.name),
      icon: b.icon,
      href: integrationDevicesHref(b.id),
      description: t('hub.desc.integration_devices')
    }))
  ]);
  // A grid (many integrations stay at a glance), sorted by name, with a search.
  const collator = $derived(new Intl.Collator($locale, { sensitivity: 'base' }));
  let query = $state('');
  const norm = (v: string) => v.normalize('NFD').replace(/[\u0300-\u036f]/g, '').toLowerCase();
  const shown = $derived(
    [...items]
      .sort((a, b) => collator.compare(a.label, b.label))
      .filter((it) => {
        const q = norm(query.trim());
        return q === '' || norm(it.label).includes(q) || norm(it.id).includes(q);
      })
  );
  // The central way to add a device: a dialog of the integrations that can.
  let adding = $state(false);
</script>

<svelte:head><title>{t('hub.areas.integrations')}</title></svelte:head>

<AdminTabs />
<div class="page-head">
  <h1 class="page-title">{t('hub.areas.integrations')}</h1>
  <div class="actions">
    <button type="button" onclick={() => (adding = true)}>{t('admin.add_device.button')}</button>
  </div>
</div>
{#if items.length}
  <label class="field search">
    <span>{t('common.search')}</span>
    <input type="search" bind:value={query} placeholder={t('hub.integrations_search')} />
  </label>
  {#if shown.length}
    <ul class="grid" aria-label={t('hub.areas.integrations')}>
      {#each shown as it (it.id)}
        <li>
          <a href={it.href}>
            <span class="sym" style:--tile={tileColor(it.id)}><Icon path={it.icon} size="1.5rem" /></span>
            <span class="name" title={it.label}>{it.label}</span>
          </a>
        </li>
      {/each}
    </ul>
  {:else}
    <p class="meta" role="status">{t('admin.add_device.no_match', { q: query.trim() })}</p>
  {/if}
{:else}
  <p class="meta">{t('hub.no_integrations')}</p>
{/if}

{#if adding}<AddDeviceDialog oncancel={() => (adding = false)} />{/if}

<style>
  .search {
    max-width: 24rem;
    margin-bottom: var(--space-4);
  }
  /* Tiles in as many columns as fit: many integrations stay at a glance. */
  .grid {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(10rem, 1fr));
    gap: var(--space-3);
  }
  .grid a {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: var(--space-2);
    /* border-box: with the padding added on top, 100% would grow past the cell and cover the row gap */
    box-sizing: border-box;
    height: 100%;
    min-height: 7rem;
    padding: var(--space-3);
    border-radius: var(--radius-l);
    background: var(--color-surface-raised);
    box-shadow: var(--shadow-1);
    color: var(--color-text);
    text-decoration: none;
    text-align: center;
  }
  .grid a:hover {
    background: color-mix(in srgb, var(--color-text) 3%, var(--color-surface-raised));
  }
  .grid a:focus-visible {
    outline: 2px solid var(--color-accent);
    outline-offset: 2px;
  }
  .sym {
    display: inline-grid;
    place-items: center;
    width: 3rem;
    height: 3rem;
    border-radius: var(--radius-m);
    /* Each integration its own colour (stable per id), softly tinted. */
    background: color-mix(in srgb, var(--tile, var(--color-accent)) 16%, transparent);
    color: var(--tile, var(--color-accent));
  }
  .name {
    font-weight: 600;
    max-width: 100%;
    overflow: hidden;
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow-wrap: anywhere;
    hyphens: auto;
  }
</style>
