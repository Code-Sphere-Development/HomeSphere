<script lang="ts">
  import { onMount } from 'svelte';
  import { mdiChevronRight } from '@mdi/js';
  import { groupAddDeviceOptions, loadAddDeviceOptions, type AddDeviceOption } from '$lib/admin/addDevice';
  import { label } from '$lib/admin/format';
  import { errorMessage } from '$lib/errors';
  import { locale, t } from '$lib/i18n';
  import { appIcons, namedIcon } from '$lib/icons';
  import { localized } from '$lib/plugins';
  import Dialog from '../Dialog.svelte';
  import Icon from '../Icon.svelte';
  import LinkButton from '../LinkButton.svelte';
  import PluginPageHost from '../PluginPageHost.svelte';

  /**
   * "Gerät hinzufügen": the integrations that can add a device (search over
   * name and description), radio and home networks first, then the other
   * integrations, the ones not enabled last; each group by name. An entry
   * opens the integration's add page (its back link leads to the
   * Integrationen tab), a not enabled one the plugin list. Below: the way to
   * more integrations, the marketplace (filtered to plugins).
   */
  let { oncancel }: { oncancel: () => void } = $props();

  let options = $state<AddDeviceOption[]>([]);
  let loaded = $state(false);
  let error = $state('');
  let q = $state('');
  // A ready plugin's add page opens inside this dialog (pairing stays in one place).
  let open = $state<{ option: AddDeviceOption; pluginId: string; pageId: string } | null>(null);

  /** The plugin page behind an entry's link (/p/<plugin>/<page>), if it is one. */
  function pluginPageOf(o: AddDeviceOption): { pluginId: string; pageId: string } | null {
    if (o.status !== 'ready') return null;
    const m = /^\/p\/([^/?#]+)\/([^/?#]+)/.exec(o.href);
    return m ? { pluginId: decodeURIComponent(m[1]), pageId: decodeURIComponent(m[2]) } : null;
  }

  function choose(e: MouseEvent, o: AddDeviceOption) {
    const target = pluginPageOf(o);
    if (!target || e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey) return; // a new tab still gets the page
    e.preventDefault();
    open = { option: o, ...target };
  }

  onMount(async () => {
    try {
      options = await loadAddDeviceOptions();
    } catch (e) {
      error = errorMessage(e);
    }
    loaded = true;
  });

  const groups = $derived(groupAddDeviceOptions(options, q, $locale));

  function statusText(o: AddDeviceOption): string {
    if (o.status === 'ready') return t('admin.add_device.status.ready');
    if (o.status === 'disabled') return t('admin.add_device.status.disabled');
    return t('admin.add_device.status.not_ready', { status: label('admin.plugins.statuses', o.plugin_status) });
  }
</script>

<Dialog title={open ? localized(open.option.title, $locale) : t('admin.add_device.title')} {oncancel} closable backdropCancel={!open} wide={!!open}>
  {#if open}
    {#key `${open.pluginId}/${open.pageId}`}
      <PluginPageHost pluginId={open.pluginId} pageId={open.pageId} />
    {/key}
  {:else}
  <p class="meta intro">{t('admin.add_device.intro')}</p>
  <label class="field">
    <span>{t('admin.add_device.search')}</span>
    <input type="search" bind:value={q} placeholder={t('admin.add_device.search_placeholder')} maxlength="100" autocomplete="off" />
  </label>
  {#if error}
    <p class="error" role="alert">{error}</p>
  {:else if !loaded}
    <p class="meta">{t('common.loading')}</p>
  {:else if options.length === 0}
    <p class="meta">{t('admin.add_device.empty')}</p>
  {:else if groups.length === 0}
    <p class="meta" role="status">{t('admin.add_device.no_match', { q: q.trim() })}</p>
  {:else}
    <div class="groups" aria-label={t('admin.add_device.list')} role="region">
      {#each groups as g (g.group)}
        <section>
          <h3>{t(`admin.add_device.groups.${g.group}`)}</h3>
          <ul>
            {#each g.options as o (o.id)}
              <li>
                <a href={o.href} class:inactive={o.status === 'disabled'} onclick={(e) => choose(e, o)}>
                  <span class="sym"><Icon path={namedIcon(o.icon) ?? appIcons.plugin} size="1.2rem" /></span>
                  <span class="text">
                    <span class="name">{localized(o.title, $locale)}</span>
                    <span class="desc">{localized(o.description, $locale)}</span>
                    <span class="status {o.status}">{statusText(o)}</span>
                    {#if o.status === 'not_ready' && o.reason}<span class="desc reason">{o.reason}</span>{/if}
                  </span>
                  <Icon path={mdiChevronRight} size="1.2rem" />
                </a>
              </li>
            {/each}
          </ul>
        </section>
      {/each}
    </div>
  {/if}
  {/if}
  {#snippet footer()}
    {#if open}
      <button type="button" class="secondary" onclick={() => (open = null)}>{t('admin.add_device.back')}</button>
    {:else}
      <LinkButton href="/admin/marktplatz/entdecken?type=plugin">{t('admin.add_device.market')}</LinkButton>
    {/if}
    <button type="button" class="secondary" onclick={oncancel}>{t('common.close')}</button>
  {/snippet}
</Dialog>

<style>
  .intro {
    margin: 0 0 var(--space-3);
  }
  .groups {
    display: grid;
    gap: var(--space-4);
    margin-top: var(--space-4);
  }
  h3 {
    margin: 0 0 var(--space-2);
    font-size: var(--font-size-s);
    font-weight: 650;
    color: var(--color-text-muted);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    border: 1px solid var(--color-border-subtle);
    border-radius: var(--radius-m);
    overflow: hidden;
  }
  li + li {
    border-top: 1px solid var(--color-border-subtle);
  }
  a {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    min-height: 3.5rem;
    padding: var(--space-2) var(--space-3);
    color: var(--color-text);
    text-decoration: none;
  }
  a:hover {
    background: color-mix(in srgb, var(--color-text) 3%, transparent);
  }
  a > :global(svg) {
    margin-inline-start: auto;
    flex: none;
    color: var(--color-text-muted);
  }
  .sym {
    flex: none;
    display: inline-grid;
    place-items: center;
    width: 2.25rem;
    height: 2.25rem;
    border-radius: var(--radius-m);
    background: var(--color-accent-soft);
    color: var(--color-accent);
  }
  .inactive .sym {
    background: var(--color-surface-sunken);
    color: var(--color-text-muted);
  }
  .text {
    min-width: 0;
    display: grid;
  }
  .name {
    font-weight: 600;
  }
  .desc {
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
  }
  .reason {
    overflow-wrap: anywhere;
  }
  /* The state in words; the colour only repeats it. */
  .status {
    font-size: var(--font-size-xs);
    font-weight: 600;
  }
  .status.ready {
    color: var(--color-ok);
  }
  .status.not_ready {
    color: var(--color-warn);
  }
  .status.disabled {
    color: var(--color-accent);
  }
</style>
