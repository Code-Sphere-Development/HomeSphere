<script lang="ts">
  import { errorMessage } from '$lib/errors';
  import { t } from '$lib/i18n';
  import { loadNavigation, moveItem, resetNavigation, saveNavigation, type NavItem } from '$lib/nav';
  import { currentClientId, reloadNavigation } from '$lib/stores/app';

  /**
   * Navigation (visible dashboards, order) and start dashboard, for this
   * client or for all of the user's clients. Order by dragging or with the
   * up/down buttons (keyboard).
   */
  const clientId = currentClientId();
  let scope = $state<'client' | 'user'>(clientId ? 'client' : 'user');
  let items = $state<NavItem[]>([]);
  let start = $state('');
  let loaded = $state(false);
  let busy = $state(false);
  let error = $state('');
  let saved = $state(false);
  let dragFrom = $state<number | null>(null);
  let announce = $state('');
  let resetDone = $state(false);

  async function load(s: 'client' | 'user') {
    loaded = false;
    error = '';
    saved = false;
    resetDone = false;
    try {
      const nav = await loadNavigation(s === 'client' ? clientId : '');
      items = nav.items;
      start = nav.start_dashboard_id ?? '';
      loaded = true;
    } catch (e) {
      error = errorMessage(e);
    }
  }

  $effect(() => {
    void load(scope);
  });

  function move(from: number, to: number) {
    const next = moveItem(items, from, to);
    if (next === items) return;
    items = next;
    saved = false;
    resetDone = false;
    announce = t('settings.nav_moved', { title: items[to].title, position: to + 1, total: items.length });
  }

  // Drops this scope's own settings: the values inherit again (client →
  // user → dashboard defaults).
  async function reset() {
    busy = true;
    error = '';
    saved = false;
    try {
      await resetNavigation(scope === 'client' ? clientId : null);
      await reloadNavigation();
      await load(scope);
      resetDone = true;
    } catch (e) {
      error = errorMessage(e);
    } finally {
      busy = false;
    }
  }

  async function save() {
    busy = true;
    error = '';
    saved = false;
    resetDone = false;
    try {
      await saveNavigation(scope === 'client' ? clientId : null, items, start || null);
      await reloadNavigation();
      saved = true;
    } catch (e) {
      error = errorMessage(e);
    } finally {
      busy = false;
    }
  }
</script>

<fieldset class="choices">
  <legend>{t('settings.nav_scope')}</legend>
  <label><input type="radio" bind:group={scope} value="client" disabled={!clientId} />{t('settings.scope_client')}</label>
  <label><input type="radio" bind:group={scope} value="user" />{t('settings.scope_user')}</label>
</fieldset>
<p class="meta">{scope === 'client' ? t('settings.scope_client_hint') : t('settings.scope_user_hint')}</p>

{#if error}<p class="error" role="alert">{error}</p>{/if}
{#if loaded}
  {#if items.length === 0}
    <p class="meta">{t('settings.nav_empty')}</p>
  {:else}
    <ol class="items">
      {#each items as it, i (it.dashboard_id)}
        <li
          draggable="true"
          class:dragging={dragFrom === i}
          ondragstart={(e) => {
            dragFrom = i;
            e.dataTransfer?.setData('text/plain', it.dashboard_id);
          }}
          ondragover={(e) => e.preventDefault()}
          ondrop={(e) => {
            e.preventDefault();
            if (dragFrom !== null) move(dragFrom, i);
            dragFrom = null;
          }}
          ondragend={() => (dragFrom = null)}
        >
          <span class="grip" aria-hidden="true">⠿</span>
          <label class="vis">
            <input
              type="checkbox"
              checked={it.visible}
              onchange={(e) => {
                items[i] = { ...it, visible: e.currentTarget.checked };
                saved = false;
              }}
            />
            {it.title}
          </label>
          <button
            type="button"
            class="secondary"
            aria-label={t('settings.move_up', { title: it.title })}
            disabled={i === 0}
            onclick={() => move(i, i - 1)}>↑</button
          >
          <button
            type="button"
            class="secondary"
            aria-label={t('settings.move_down', { title: it.title })}
            disabled={i === items.length - 1}
            onclick={() => move(i, i + 1)}>↓</button
          >
        </li>
      {/each}
    </ol>
    <p class="sr-only" aria-live="polite">{announce}</p>
  {/if}
  <label class="field">
    <span>{t('settings.start_dashboard')}</span>
    <select bind:value={start}>
      <option value="">{t('settings.start_default')}</option>
      {#each items as it (it.dashboard_id)}<option value={it.dashboard_id}>{it.title}</option>{/each}
    </select>
  </label>
  {#if saved}<p class="meta" role="status">{t('common.saved')}</p>{/if}
  <div class="actions">
    <button type="button" class="secondary" disabled={busy} onclick={reset}>{t('settings.nav_reset')}</button>
    <button type="button" disabled={busy} onclick={save}>{t('common.save')}</button>
  </div>
  {#if resetDone}<p class="meta" role="status">{t('settings.nav_reset_done')}</p>{/if}
{:else if !error}
  <p class="meta">{t('common.loading')}</p>
{/if}

<style>
  .items {
    list-style: none;
    margin: 0.75rem 0;
    padding: 0;
    display: grid;
    gap: 0.35rem;
  }
  .items li {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    padding: 0.35rem 0.5rem;
    border: 1px solid var(--color-border);
    border-radius: 0.6rem;
    background: var(--color-surface);
  }
  .items li.dragging {
    opacity: 0.5;
  }
  .grip {
    cursor: grab;
    color: var(--color-text-muted);
  }
  .vis {
    flex: 1;
    display: flex;
    align-items: center;
    gap: 0.5rem;
  }
  .items button {
    padding: 0.3rem 0.65rem;
  }
  .sr-only {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0 0 0 0);
    white-space: nowrap;
  }
</style>
