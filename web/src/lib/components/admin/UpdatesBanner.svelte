<script lang="ts">
  import { onDestroy } from 'svelte';
  import { locale, t } from '$lib/i18n';
  import { marketError } from '$lib/market';
  import { app } from '$lib/stores/app';
  import { systemUpdateAvailable, systemUpdateVersion } from '$lib/systemUpdate';
  import { applyUpdate, pendingUpdates, reloadUpdates, sortUpdates, UpdateFailed, type UpdateItem } from '$lib/updates';

  /**
   * The note at the top of the Verwaltung: an update of the core (it links to
   * the Aktualisierung page, which confirms and shows the progress) and of
   * plugins, widgets and packages (updated from here, one by one or all).
   * Nothing is shown without an update or for a non-admin.
   */
  const ctl = new AbortController();
  onDestroy(() => ctl.abort());

  let busyKey = $state(''); // the item being updated
  let all = $state(false); // "Alle aktualisieren" runs
  let done = $state<string[]>([]);
  let errors = $state<string[]>([]);

  const key = (i: UpdateItem) => `${i.kind}/${i.type}/${i.id}`;
  // Core first (its own row), then the packages by name: sorted here, whatever the order of the store.
  const items = $derived(sortUpdates($pendingUpdates, $locale));
  const core = $derived($systemUpdateAvailable > 0);
  const admin = $derived(!!$app.me?.is_admin);
  const busy = $derived(busyKey !== '' || all);

  async function one(i: UpdateItem): Promise<boolean> {
    busyKey = key(i);
    try {
      await applyUpdate(i, ctl.signal);
      if (ctl.signal.aborted) return false;
      done = [...done, t('updates_banner.done', { name: i.name })];
      return true;
    } catch (e) {
      if (!ctl.signal.aborted) errors = [...errors, t('updates_banner.failed', { name: i.name, error: e instanceof UpdateFailed ? e.message : marketError(e) })];
      return false;
    } finally {
      busyKey = '';
    }
  }

  async function run(list: UpdateItem[]) {
    done = [];
    errors = [];
    all = list.length > 1;
    for (const i of list) {
      // Sequential, and a failed update stops the rest: the cause may hit them all.
      if (!(await one(i))) break;
    }
    all = false;
    if (!ctl.signal.aborted) await reloadUpdates($locale);
  }
</script>

{#if admin && (core || items.length > 0)}
  <section class="updates" aria-labelledby="upd-title">
    <h2 id="upd-title">{t('updates_banner.title')}</h2>
    <ul>
      {#if core}
        <li>
          <span class="what">{$systemUpdateVersion ? t('updates_banner.core', { version: $systemUpdateVersion }) : t('updates_banner.core_unknown')}</span>
          <a class="btn" href="/admin/update">{t('updates_banner.update')}</a>
        </li>
      {/if}
      {#each items as i (key(i))}
        <li>
          <span class="what">
            <strong>{i.name}</strong>
            <span class="meta">{t('updates_banner.versions', { from: i.installed, to: i.available })}</span>
            {#if busyKey === key(i)}<span class="meta" role="status">{t('updates_banner.running')}</span>{/if}
          </span>
          <button type="button" disabled={busy} onclick={() => run([i])}>{t('updates_banner.update')}</button>
        </li>
      {/each}
    </ul>
    {#if items.length > 1}
      <p class="all"><button type="button" class="secondary" disabled={busy} onclick={() => run(items)}>{t('updates_banner.update_all')}</button></p>
    {/if}
    {#each done as m (m)}<p class="meta" role="status">{m}</p>{/each}
    {#each errors as m (m)}<p class="error" role="alert">{m}</p>{/each}
  </section>
{:else if done.length > 0 || errors.length > 0}
  <section class="updates" aria-label={t('updates_banner.title')}>
    {#each done as m (m)}<p class="meta" role="status">{m}</p>{/each}
    {#each errors as m (m)}<p class="error" role="alert">{m}</p>{/each}
  </section>
{/if}

<style>
  .updates {
    border: 2px solid var(--color-accent);
    background: var(--color-accent-soft);
    border-radius: 0.7rem;
    padding: 0.7rem 1rem;
    margin: 0 0 1rem;
  }
  h2 {
    margin: 0 0 0.4rem;
    font-size: 1.05rem;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 0.5rem;
  }
  li {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem 1rem;
  }
  .what {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 0.2rem 0.6rem;
  }
  .all {
    margin: 0.6rem 0 0;
  }
</style>
