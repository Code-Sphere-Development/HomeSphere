<script lang="ts">
  import { t } from '$lib/i18n';
  import { hasData, type PackageType } from '$lib/market';
  import Dialog from '../Dialog.svelte';

  /** Asks before a package is removed; plugins and apps offer "Daten auch löschen" (off by default). */
  let { name, type, onconfirm, oncancel }: { name: string; type: PackageType; onconfirm: (purge: boolean) => void; oncancel: () => void } = $props();
  let purge = $state(false);
</script>

<Dialog title={t('market.remove.title', { name })} {oncancel}>
  <form
    onsubmit={(e) => {
      e.preventDefault();
      onconfirm(purge);
    }}
  >
    <p>{t('market.remove.question')}</p>
    {#if hasData(type)}
      <label class="field inline"><input type="checkbox" bind:checked={purge} /> {t('market.remove.purge')}</label>
      <p class="meta">{t(type === 'plugin' ? 'market.remove.purge_plugin' : 'market.remove.purge_app')}</p>
    {/if}
    <div class="actions">
      <button type="button" class="secondary" onclick={oncancel}>{t('common.cancel')}</button>
      <button type="submit" class="danger">{t('market.actions.remove')}</button>
    </div>
  </form>
</Dialog>
