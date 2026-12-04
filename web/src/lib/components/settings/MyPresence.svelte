<script lang="ts">
  import { request } from '$lib/api';
  import { errorMessage } from '$lib/errors';
  import { t } from '$lib/i18n';

  /** "Anwesenheit": which devices count for the user's presence (read only; the administration assigns them). */
  interface Source {
    capability_id: string;
    name: string;
    auto: boolean;
  }
  interface MyPresence {
    configured: boolean;
    present: boolean;
    uncertain: boolean;
    debounce_seconds: number;
    sources: Source[];
  }

  let data = $state<MyPresence | null>(null);
  let error = $state('');

  $effect(() => {
    (async () => {
      try {
        const r = await request<MyPresence>('GET', '/me/presence');
        // By name, the ID breaks ties.
        data = { ...r, sources: [...r.sources].sort((a, b) => a.name.localeCompare(b.name) || a.capability_id.localeCompare(b.capability_id)) };
      } catch (e) {
        error = errorMessage(e);
      }
    })();
  });

  const stateText = (p: MyPresence) =>
    (p.present ? t('admin.users.presence.home') : t('admin.users.presence.away')) + (p.uncertain ? ` (${t('admin.users.presence.uncertain')})` : '');
</script>

<section aria-labelledby="presence-h">
  <h2 id="presence-h">{t('settings.presence_title')}</h2>
  <p class="meta">{t('settings.presence_hint')}</p>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if data === null && !error}
    <p class="meta">{t('common.loading')}</p>
  {:else if data && data.sources.length === 0}
    <p class="meta">{t('settings.presence_none')}</p>
  {:else if data}
    <p class="meta">{t('settings.presence_state')}: <strong>{stateText(data)}</strong></p>
    <ul aria-label={t('settings.presence_title')}>
      {#each data.sources as s (s.capability_id)}
        <li>{s.name}{#if s.auto}{' '}<span class="tag">{t('settings.presence_auto')}</span>{/if}</li>
      {/each}
    </ul>
  {/if}
</section>
