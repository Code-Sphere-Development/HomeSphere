<script lang="ts">
  import { onMount } from 'svelte';
  import { ApiError, request } from '$lib/api';
  import { errorMessage } from '$lib/errors';
  import { formatDate, t } from '$lib/i18n';
  import { session } from '$lib/stores/session';
  import { pushSupport, type PushSupport } from '$lib/push';
  import {
    NoWorkerError,
    currentBrowserSubscription,
    listPushSubs,
    removePushSub,
    subscribePush,
    vapidInfo,
    testPush,
    unsubscribePush,
    type PushSub
  } from '$lib/pushClient';

  /** A message that is already worded for the person. */
  class Shown extends Error {}

  /** Web Push of this device (subscribe, unsubscribe, test) and the user's other devices with push. */
  let support = $state<PushSupport>('unsupported');
  let subs = $state<PushSub[]>([]);
  let endpoint = $state(''); // this browser's own subscription
  let clientNames = $state<Record<string, string>>({});
  let contactMissing = $state(false);
  let busy = $state(false);
  let error = $state('');
  let notice = $state('');

  const mine = $derived(subs.find((s) => s.endpoint === endpoint));
  // This device is shown above; the others by age.
  const others = $derived(subs.filter((s) => s.id !== mine?.id));

  async function load() {
    try {
      const [list, own, cl] = await Promise.all([
        listPushSubs(),
        support === 'unsupported' ? Promise.resolve(null) : currentBrowserSubscription(),
        request<{ clients: { id: string; name: string }[] }>('GET', '/me/clients')
      ]);
      subs = list;
      endpoint = own?.endpoint ?? '';
      clientNames = Object.fromEntries(cl.clients.map((c) => [c.id, c.name]));
    } catch (e) {
      error = errorMessage(e);
    }
  }

  onMount(() => {
    support = pushSupport({
      serviceWorker: 'serviceWorker' in navigator ? navigator.serviceWorker : undefined,
      PushManager: 'PushManager' in window ? window.PushManager : undefined,
      Notification: 'Notification' in window ? Notification : undefined
    });
    void load();
    if (support !== 'unsupported') {
      vapidInfo().then((v) => (contactMissing = !v.contact_configured)).catch(() => {});
    }
  });

  async function act(fn: () => Promise<string>) {
    busy = true;
    error = '';
    notice = '';
    try {
      notice = await fn();
    } catch (e) {
      error = e instanceof NoWorkerError ? t('settings.push_no_worker') : e instanceof Shown ? e.message : errorMessage(e);
    } finally {
      busy = false;
      support = pushSupport({ serviceWorker: navigator.serviceWorker, PushManager: window.PushManager, Notification });
      await load();
    }
  }

  const subscribe = () =>
    act(async () => {
      await subscribePush();
      return '';
    });
  const unsubscribe = () =>
    act(async () => {
      if (mine) await unsubscribePush(mine.id);
      return '';
    });
  const test = () =>
    act(async () => {
      if (!mine) return '';
      try {
        await testPush(mine.id);
        return t('settings.push_test_sent');
      } catch (e) {
        if (e instanceof ApiError && e.status === 404) throw new Shown(t('settings.push_test_gone'));
        if (e instanceof ApiError && e.status === 502) throw new Shown(t('settings.push_test_failed'));
        throw e;
      }
    });
  const remove = (s: PushSub) =>
    act(async () => {
      await removePushSub(s.id);
      return t('settings.push_removed');
    });

  function when(s: PushSub): string {
    return s.last_ok_at ? t('settings.push_last_ok', { when: formatDate(new Date(s.last_ok_at), { dateStyle: 'medium', timeStyle: 'short' }) }) : t('settings.push_never_ok');
  }
</script>

<section class="push" aria-labelledby="push-h">
  <h3 id="push-h">{t('settings.push')}</h3>
  <p class="meta">{t('settings.push_intro')}</p>

  {#if support === 'unsupported'}
    <p class="meta" role="status">{t('settings.push_unsupported')}</p>
  {:else}
    <p class="head"><strong>{t('settings.push_this_device')}</strong> <span class="tag">{mine ? t('settings.push_on') : t('settings.push_off')}</span></p>
    {#if support === 'denied' && !mine}<p class="error" role="status">{t('settings.push_denied')}</p>{/if}
    {#if contactMissing}
      <p class="meta" role="note">
        {t('settings.push_contact_hint')}
        {#if $session.state?.user?.is_admin}<a href="/admin/settings">{t('settings.push_contact_link')}</a>{/if}
      </p>
    {/if}
    <div class="actions">
      {#if mine}
        <button type="button" class="secondary" disabled={busy} onclick={test}>{t('settings.push_test')}</button>
        <button type="button" class="secondary" disabled={busy} onclick={unsubscribe}>{t('settings.push_unsubscribe')}</button>
      {:else}
        <button type="button" disabled={busy || support === 'denied'} onclick={subscribe}>{t('settings.push_subscribe')}</button>
      {/if}
    </div>
  {/if}

  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if notice}<p class="meta" role="status">{notice}</p>{/if}

  {#if others.length > 0}
    <h4>{t('settings.push_others')}</h4>
    <ul class="others">
      {#each others as s (s.id)}
        <li>
          <span class="name">{clientNames[s.client_id] ?? t('settings.push_unknown_client')}</span>
          <span class="meta">
            {when(s)}{#if s.failures > 0} · {t('settings.push_failures', { count: s.failures })}{/if}
          </span>
          <button type="button" class="secondary" disabled={busy} onclick={() => remove(s)}>{t('settings.push_remove')}</button>
        </li>
      {/each}
    </ul>
  {/if}
</section>

<style>
  .push {
    margin-block-start: var(--space-4);
  }
  .head {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    align-items: center;
  }
  .others {
    list-style: none;
    padding: 0;
    margin: 0;
    display: grid;
    gap: var(--space-2);
  }
  .others li {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    align-items: center;
  }
  .tag {
    font-size: 0.75rem;
    padding: 0.05rem 0.5rem;
    border-radius: 1rem;
    border: 1px solid var(--color-border);
    color: var(--color-text-muted);
  }
  .name {
    font-weight: 600;
  }
</style>
