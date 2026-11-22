<script lang="ts">
  import { onMount } from 'svelte';
  import { ApiError } from '$lib/api';
  import { errorMessage } from '$lib/errors';
  import { formatDate, t } from '$lib/i18n';
  import { session } from '$lib/stores/session';
  import {
    botLink,
    clearTelegramToken,
    codeExpired,
    createTelegramLink,
    getTelegram,
    getTelegramAdmin,
    minutesLeft,
    setTelegramToken,
    startCommand,
    unlinkTelegram,
    type TelegramAdminState,
    type TelegramLink,
    type TelegramState
  } from '$lib/telegram';

  /** Telegram of the signed-in user: link with a code, unlink; administrators also set the bot token. */
  let me = $state<TelegramState | null>(null);
  let admin = $state<TelegramAdminState | null>(null);
  let link = $state<TelegramLink | null>(null);
  let token = $state('');
  let busy = $state(false);
  let error = $state('');
  let now = $state(new Date());

  const isAdmin = $derived(!!$session.state?.user?.is_admin);
  const bot = $derived(link?.bot_username || me?.bot_username || '');
  const left = $derived(link ? minutesLeft(link.expires_at, now) : 0);
  const expired = $derived(!!link && codeExpired(link.expires_at, now));

  async function load() {
    try {
      const m = await getTelegram();
      me = m;
      if (isAdmin) admin = await getTelegramAdmin();
      if (m.linked) link = null;
    } catch (e) {
      error = errorMessage(e);
    }
  }

  onMount(() => {
    void load();
    // While a code is waiting (not expired), look whether the bot received it.
    const timer = setInterval(() => {
      now = new Date();
      if (link && !busy && !codeExpired(link.expires_at, now)) void load();
    }, 3000);
    return () => clearInterval(timer);
  });

  async function act(fn: () => Promise<void>) {
    busy = true;
    error = '';
    try {
      await fn();
    } catch (e) {
      error = e instanceof ApiError && e.code === 'conflict' ? t('settings.telegram_not_configured') : errorMessage(e);
    } finally {
      busy = false;
      await load();
    }
  }

  const startLink = () =>
    act(async () => {
      link = await createTelegramLink();
    });
  const unlink = () =>
    act(async () => {
      await unlinkTelegram();
      link = null;
    });
  const saveToken = () =>
    act(async () => {
      admin = await setTelegramToken(token.trim());
      token = '';
    });
  const removeToken = () =>
    act(async () => {
      await clearTelegramToken();
      link = null;
    });
</script>

<section class="telegram" aria-labelledby="telegram-h">
  <h3 id="telegram-h">{t('settings.telegram')}</h3>
  <p class="meta">{t('settings.telegram_intro')}</p>

  {#if me}
    {#if !me.configured}
      <p class="meta" role="note">{isAdmin ? t('settings.telegram_no_token_admin') : t('settings.telegram_no_token')}</p>
    {:else if me.linked}
      <p class="head">
        <strong>{t('settings.telegram_linked')}</strong>
        {#if me.linked_at}<span class="meta">{t('settings.telegram_since', { when: formatDate(new Date(me.linked_at), { dateStyle: 'medium', timeStyle: 'short' }) })}</span>{/if}
      </p>
      <div class="actions">
        <button type="button" class="secondary" disabled={busy} onclick={unlink}>{t('settings.telegram_unlink')}</button>
      </div>
    {:else}
      <p class="head"><strong>{t('settings.telegram_not_linked')}</strong></p>
      {#if link}
        <p class="code" aria-live="polite"><code>{link.code}</code></p>
        <p class="meta">
          {#if bot}{t('settings.telegram_instruction_bot', { bot: '@' + bot, command: startCommand(link.code) })}{:else}{t('settings.telegram_instruction', { command: startCommand(link.code) })}{/if}
          {#if expired}<strong class="expired">{t('settings.telegram_expired')}</strong>{:else}{t('settings.telegram_expires', { minutes: left })}{/if}
        </p>
        {#if botLink(bot, link.code)}<p><a href={botLink(bot, link.code)} target="_blank" rel="noopener noreferrer">{t('settings.telegram_open')}</a></p>{/if}
      {/if}
      <div class="actions">
        <button type="button" disabled={busy} onclick={startLink}>{link ? t('settings.telegram_new_code') : t('settings.telegram_link')}</button>
      </div>
    {/if}
  {/if}

  {#if isAdmin && admin}
    <form
      class="admin"
      onsubmit={(e) => {
        e.preventDefault();
        void saveToken();
      }}
    >
      <label for="tg-token">{t('settings.telegram_token')}</label>
      <input id="tg-token" type="password" autocomplete="off" spellcheck="false" bind:value={token} placeholder={admin.configured ? t('settings.telegram_token_set') : '123456:ABC-DEF…'} />
      {#if admin.token_invalid}<p class="error" role="alert">{t('settings.telegram_token_invalid')}</p>{/if}
      <div class="actions">
        <button type="submit" disabled={busy || token.trim() === ''}>{t('settings.telegram_token_save')}</button>
        {#if admin.configured}
          <button type="button" class="secondary" disabled={busy} onclick={removeToken}>{t('settings.telegram_token_remove')}</button>
        {/if}
      </div>
    </form>
  {/if}

  {#if error}<p class="error" role="alert">{error}</p>{/if}
</section>

<style>
  .telegram {
    margin-block-start: var(--space-4);
  }
  .head {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    align-items: center;
  }
  .code code {
    font-size: 1.4rem;
    letter-spacing: 0.15em;
    user-select: all;
  }
  .admin {
    display: grid;
    gap: var(--space-2);
    margin-block-start: var(--space-3);
  }
</style>
