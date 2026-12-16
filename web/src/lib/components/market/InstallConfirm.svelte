<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { locale, t } from '$lib/i18n';
  import { confirmationItems, marketError, packageName, prepareInstall, type ManifestSummary, type MarketPackage } from '$lib/market';
  import Dialog from '../Dialog.svelte';

  /**
   * The confirmation before a plugin is installed: the core downloads,
   * checks and stages the version (dry run) and answers what it brings —
   * pages, widgets, actions with their level, MQTT topics, runtime — plus
   * the network note and the origin. Nothing is active before "Installieren".
   */
  let { pkg, version, onconfirm, oncancel }: { pkg: MarketPackage; version: string; onconfirm: () => void; oncancel: () => void } = $props();

  let summary = $state<ManifestSummary | null>(null);
  let error = $state('');
  let gone = false;
  onDestroy(() => (gone = true));

  onMount(async () => {
    try {
      const s = await prepareInstall(pkg.source, pkg.type, pkg.id, version);
      if (!gone) summary = s;
    } catch (e) {
      if (!gone) error = marketError(e);
    }
  });

  const items = $derived(summary ? confirmationItems(summary, $locale) : null);
  const name = $derived(packageName(pkg, $locale));
  const levelText = (l: string) => {
    const key = `market.levels.${l}`;
    const s = t(key);
    return s === key ? l : s;
  };
</script>

{#snippet list(title: string, entries: string[])}
  <div class="group">
    <h3 class="section-label">{title}</h3>
    {#if entries.length === 0}<p class="meta">{t('market.confirm.none')}</p>{:else}
      <ul>{#each entries as e, i (i)}<li>{e}</li>{/each}</ul>
    {/if}
  </div>
{/snippet}

<Dialog title={t('market.confirm.title', { name })} {oncancel} wide>
  {#snippet footer()}
    <button type="button" class="secondary" onclick={oncancel}>{t('common.cancel')}</button>
    <button type="button" disabled={!items} onclick={onconfirm}>{t('market.confirm.install')}</button>
  {/snippet}
  {#if error}
    <p class="error" role="alert">{error}</p>
  {:else if !items}
    <p class="meta" role="status">{t('market.confirm.preparing')}</p>
  {:else}
    <p>{t('market.confirm.intro')}</p>
    <div class="summary">
      {@render list(t('market.confirm.pages'), items.pages)}
      {@render list(t('market.confirm.widgets'), items.widgets)}
      <div class="group">
        <h3 class="section-label">{t('market.confirm.actions')}</h3>
        {#if items.actions.length === 0}<p class="meta">{t('market.confirm.none')}</p>{:else}
          <ul class="actions-list">
            {#each items.actions as a (a.id)}
              <li><code>{a.id}</code> <span class="level">{t('market.confirm.level', { level: levelText(a.level) })}</span></li>
            {/each}
          </ul>
        {/if}
      </div>
      {@render list(t('market.confirm.mqtt'), items.mqtt)}
      {#if items.runtime}{@render list(t('market.confirm.runtime'), [items.runtime])}{/if}
      {#if items.needs.length > 0}{@render list(t('market.confirm.needs'), items.needs)}{/if}
    </div>
    <p class="note"><strong>{t('market.confirm.network')}</strong></p>
    <p class="meta">{t('market.confirm.origin', { source: pkg.source_name, key: pkg.source_key_id })}</p>
  {/if}
</Dialog>

<style>
  .summary {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(12rem, 1fr));
    gap: var(--space-3) var(--space-4);
    margin-bottom: var(--space-3);
  }
  .group h3 {
    margin-bottom: var(--space-1);
  }
  .group p {
    margin: 0;
  }
  ul {
    margin: 0;
    padding-left: 1.1rem;
    font-size: var(--font-size-s);
  }
  .level {
    color: var(--color-text-muted);
  }
  .note {
    margin: 0 0 var(--space-1);
    padding: var(--space-2) var(--space-3);
    border-radius: var(--radius-m);
    background: color-mix(in srgb, var(--color-warn) 12%, transparent);
  }
</style>
