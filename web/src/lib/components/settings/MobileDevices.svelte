<script lang="ts">
  import { request } from '$lib/api';
  import { errorMessage } from '$lib/errors';
  import { formatDate, t } from '$lib/i18n';

  /** "HomeSphere-Apps": the user's own registered apps (iPhones) with "Entfernen". */
  interface MobileDevice {
    id: string;
    name: string;
    model: string;
    os_version: string;
    app_version: string;
    zone: string;
    created_at: string;
    last_report_at: string | null;
    online: boolean;
  }

  let devices = $state<MobileDevice[] | null>(null);
  let error = $state('');
  let notice = $state('');
  let busy = $state(false);

  // By name (the server sorts the same way), the ID breaks ties.
  const sorted = (list: MobileDevice[]) => [...list].sort((a, b) => a.name.localeCompare(b.name) || a.id.localeCompare(b.id));

  async function load() {
    error = '';
    try {
      const r = await request<{ devices: MobileDevice[] }>('GET', '/me/mobile-devices');
      devices = sorted(r.devices);
    } catch (e) {
      error = errorMessage(e);
    }
  }

  $effect(() => {
    void load();
  });

  async function remove(d: MobileDevice) {
    busy = true;
    error = '';
    notice = '';
    try {
      await request('DELETE', `/mobile/devices/${encodeURIComponent(d.id)}`);
      notice = t('settings.mobile_removed');
      await load();
    } catch (e) {
      error = errorMessage(e);
    } finally {
      busy = false;
    }
  }
</script>

<section aria-labelledby="mobile-h">
  <h2 id="mobile-h">{t('settings.mobile_title')}</h2>
  <p class="meta">{t('settings.mobile_hint')}</p>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if notice}<p class="meta" role="status">{notice}</p>{/if}
  {#if devices === null && !error}
    <p class="meta">{t('common.loading')}</p>
  {:else if devices && devices.length === 0}
    <p class="meta">{t('settings.mobile_none')}</p>
  {:else if devices}
    <ul class="apps" aria-label={t('settings.mobile_title')}>
      {#each devices as d (d.id)}
        <li>
          <div class="info">
            <strong>{d.name}</strong>
            <span class="tag">{d.online ? t('settings.mobile_online') : t('settings.mobile_offline')}</span>
            <span class="meta">
              {d.last_report_at ? t('settings.mobile_last', { time: formatDate(new Date(d.last_report_at)) }) : t('settings.mobile_never')}
            </span>
            <span class="meta">{[d.model, t('settings.mobile_versions', { app: d.app_version || '–', os: d.os_version || '–' })].filter(Boolean).join(' · ')}</span>
          </div>
          <button type="button" class="danger" disabled={busy} onclick={() => remove(d)}>{t('settings.mobile_remove')}</button>
        </li>
      {/each}
    </ul>
  {/if}
</section>

<style>
  section {
    margin-top: var(--space-5);
  }
  h2 {
    margin: 0 0 var(--space-1);
    font-size: var(--font-size-m);
    font-weight: 650;
  }
  .apps {
    list-style: none;
    margin: var(--space-2) 0 0;
    padding: 0;
    display: grid;
  }
  .apps li {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
    padding: var(--space-2) var(--space-1);
  }
  .apps li + li {
    border-top: 1px solid var(--color-border-subtle);
  }
  .info {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-1) var(--space-3);
  }
  .tag {
    font-size: var(--font-size-xs);
    padding: 0.05rem 0.5rem;
    border-radius: 1rem;
    border: 1px solid var(--color-border);
    color: var(--color-text-muted);
  }
</style>
