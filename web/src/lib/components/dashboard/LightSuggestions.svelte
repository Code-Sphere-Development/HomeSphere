<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { lightSuggestions } from '$lib/admin/lightSuggestions';
  import { listAreasWithFloors, listDevices, type AdminArea, type AdminDevice } from '$lib/admin/types';
  import { builtinIntegration } from '$lib/builtin-integrations';
  import Dialog from '$lib/components/Dialog.svelte';
  import { locale, t } from '$lib/i18n';
  import { localized, type LocalizedText } from '$lib/plugins';
  import { displayName } from '$lib/text';

  /**
   * Empty Beleuchtung dashboard, administrators only: switches and outlets that
   * perhaps drive a lamp, each with "Als Licht" (a confirmation in a dialog,
   * then the category becomes lamp). ondone reloads the dashboard.
   */
  let { ondone }: { ondone: () => void } = $props();

  const act = new Act();
  let devices = $state<AdminDevice[]>([]);
  let areas = $state<AdminArea[]>([]);
  let plugins = $state<{ id: string; name: LocalizedText }[]>([]);
  let pending = $state<AdminDevice | null>(null);

  onMount(async () => {
    // Suggestions are a convenience: without them the empty state still works.
    try {
      [devices, { areas }, plugins] = await Promise.all([
        listDevices(),
        listAreasWithFloors(),
        request<{ plugins: { id: string; name: LocalizedText }[] }>('GET', '/admin/plugins')
          .then((r) => r.plugins)
          .catch(() => [])
      ]);
    } catch {
      devices = [];
    }
  });

  const suggestions = $derived(lightSuggestions(devices, $locale));
  const pluginName = (id: string) => localized(plugins.find((p) => p.id === id)?.name, $locale) || (builtinIntegration(id) ? t(builtinIntegration(id)!.name) : id);
  const meta = (d: AdminDevice) =>
    [areas.find((a) => a.id === d.area_id)?.name, [...new Set(d.sources.map((s) => pluginName(s.plugin_id)))].join(', ')].filter(Boolean).join(' · ');

  async function confirmLight() {
    const d = pending;
    if (!d) return;
    // Only the category is sent: the update leaves every other field of the device as it is.
    if (await act.run(() => request('PATCH', `/admin/devices/${encodeURIComponent(d.id)}`, { category: 'lamp' }))) {
      pending = null;
      ondone();
    }
  }
</script>

{#if suggestions.length > 0}
  <section aria-labelledby="light-suggest-h">
    <h3 id="light-suggest-h">{t('dashboard.light_suggest.title')}</h3>
    <ul>
      {#each suggestions as d (d.id)}
        <li>
          <div class="who">
            <span class="name">{displayName(d.name)}</span>
            {#if meta(d)}<span class="meta">{meta(d)}</span>{/if}
          </div>
          <button
            type="button"
            class="secondary"
            aria-label={t('dashboard.light_suggest.as_light_name', { name: displayName(d.name) })}
            onclick={() => {
              act.error = '';
              pending = d;
            }}>{t('dashboard.light_suggest.as_light')}</button
          >
        </li>
      {/each}
    </ul>
  </section>
{/if}

{#if pending}
  <Dialog title={t('dashboard.light_suggest.confirm_title')} oncancel={() => (pending = null)}>
    <p>{t('dashboard.light_suggest.confirm_text', { name: pending.name })}</p>
    {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
    <div class="row">
      <button type="button" disabled={act.busy} onclick={confirmLight}>{t('dashboard.light_suggest.confirm_run')}</button>
      <button type="button" class="secondary" onclick={() => (pending = null)}>{t('common.cancel')}</button>
    </div>
  </Dialog>
{/if}

<style>
  h3 {
    margin: 0 0 var(--space-2);
    font-size: var(--font-size-s, 0.9rem);
    font-weight: 600;
    color: var(--color-text-muted);
  }
  ul {
    margin: 0;
    padding: 0;
    list-style: none;
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    background: var(--color-surface);
  }
  li {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    padding: var(--space-3);
  }
  li + li {
    border-top: 1px solid var(--color-border-subtle);
  }
  .who {
    flex: 1;
    min-width: 0;
    display: grid;
  }
  .name {
    font-weight: 600;
    overflow-wrap: anywhere;
  }
  .meta {
    font-size: var(--font-size-s, 0.9rem);
  }
</style>
