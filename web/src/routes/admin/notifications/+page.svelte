<script lang="ts">
  import { onMount } from 'svelte';
  import '$lib/components/automations/editor.css';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import NotifyGroups from '$lib/components/admin/NotifyGroups.svelte';
  import { isTemplateRule, listAutomations, setAutomationEnabled, type Automation } from '$lib/automations';
  import { errorMessage } from '$lib/errors';
  import { locale, t } from '$lib/i18n';
  import { getTelegramAdmin, type TelegramAdminState } from '$lib/telegram';
  import { getSignalAdmin, type SignalConfig } from '$lib/signal';

  const CONTACT = 'notify.push_contact';

  let telegram = $state<TelegramAdminState | null>(null);
  let signal = $state<SignalConfig | null | undefined>(undefined);
  let telegramError = $state('');
  let contact = $state('');
  let contactSaved = $state('');
  let contactError = $state('');
  let contactOpen = $state(false);
  let defaults = $state<Automation[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  const act = new Act();
  const contactAct = new Act();

  async function loadDefaults() {
    try {
      defaults = (await listAutomations()).filter((a) => a.default_id !== '');
    } catch (e) {
      loadError = errorMessage(e);
    }
  }

  onMount(async () => {
    await Promise.all([
      loadDefaults(),
      getSignalAdmin().then(
        (c) => (signal = c),
        () => (signal = undefined)
      ),
      getTelegramAdmin().then(
        (s) => (telegram = s),
        (e) => (telegramError = errorMessage(e))
      ),
      request<{ settings: Record<string, unknown> }>('GET', '/admin/settings').then(
        (r) => {
          contact = typeof r.settings[CONTACT] === 'string' ? (r.settings[CONTACT] as string) : '';
          contactSaved = contact;
        },
        (e) => (contactError = errorMessage(e))
      )
    ]);
    loaded = true;
  });

  async function saveContact(e: Event) {
    e.preventDefault();
    const value = contact.trim();
    if (await contactAct.run(() => request('PATCH', '/admin/settings', { [CONTACT]: value }))) {
      contact = contactSaved = value;
      contactOpen = false;
    }
  }

  const toggle = async (a: Automation) => {
    if (await act.run(() => setAutomationEnabled(a.id, !a.enabled))) await loadDefaults();
  };

  // $locale: the labels follow a change of the language.
  const columns = $derived.by(() => {
    void $locale;
    return [
      { key: 'name', label: t('automations.fields.name'), sortable: true, value: (a: Automation) => a.name },
      { key: 'status', label: t('automations.status.title'), sortable: true, value: (a: Automation) => (a.enabled ? t('automations.status.active') : t('automations.status.inactive')) },
      { key: 'description', label: t('automations.fields.description'), value: (a: Automation) => a.description }
    ];
  });

  const telegramState = $derived(!telegram ? '' : telegram.token_invalid ? t('admin.notifications.telegram_invalid') : telegram.configured ? t('admin.notifications.telegram_on', { bot: telegram.bot_username ? `@${telegram.bot_username}` : '' }) : t('admin.notifications.telegram_off'));
</script>

<svelte:head><title>{t('admin.notifications.title')}</title></svelte:head>

<h1 class="page-title">{t('admin.notifications.title')}</h1>
<p class="meta">{t('admin.notifications.intro')}</p>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}

<section class="card ae-section channels" aria-labelledby="h-ch">
  <h2 id="h-ch">{t('admin.notifications.channels')}</h2>

  <div class="channel-grid">
    <div class="channel">
      <h3>{t('admin.notifications.center')} <span class="ae-badge ae-ok">{t('admin.notifications.always_on')}</span></h3>
      <p class="meta">{t('admin.notifications.center_hint')}</p>
    </div>

    <div class="channel">
      <h3>{t('settings.push')} <span class="ae-badge" class:ae-ok={contactSaved !== ''} class:ae-warn={contactSaved === ''}>{contactSaved ? t('admin.notifications.contact_set') : t('admin.notifications.contact_missing')}</span></h3>
      <p class="meta">{t('admin.notifications.push_hint')}</p>
      {#if contactSaved}<p><span class="meta">{t('admin.settings.keys.notify.push_contact')}:</span> {contactSaved}</p>{/if}
      {#if contactError}<p class="error" role="alert">{contactError}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => ((contact = contactSaved), (contactAct.error = ''), (contactOpen = true))}>{t('admin.edit')}</button>
      </div>
    </div>

    <div class="channel">
      <h3>
        Telegram
        {#if telegram}<span class="ae-badge" class:ae-ok={telegram.configured && !telegram.token_invalid} class:ae-problem={telegram.token_invalid}>{telegramState}</span>{/if}
      </h3>
      <p class="meta">{t('admin.notifications.telegram_hint')}</p>
      {#if telegramError}<p class="error" role="alert">{telegramError}</p>{/if}
      {#if telegram?.token_invalid}<p class="error" role="alert">{t('settings.telegram_token_invalid')}</p>{/if}
      <p><a href="/settings">{t('admin.notifications.telegram_manage')}</a></p>
    </div>

    <div class="channel">
      <h3>
        Signal
        {#if signal !== undefined}<span class="ae-badge" class:ae-ok={!!signal}>{signal ? t('admin.notifications.signal_on', { sender: signal.sender }) : t('admin.notifications.signal_off')}</span>{/if}
      </h3>
      <p class="meta">{t('admin.notifications.signal_hint')}</p>
      <p><a href="/settings/mitteilungen">{t('admin.notifications.telegram_manage')}</a></p>
    </div>
  </div>
</section>

<!-- The groups card brings no outer margin of its own: same gap as the other sections. -->
<div class="groups"><NotifyGroups /></div>

{#if contactOpen}
  <Dialog title={t('settings.push')} oncancel={() => (contactOpen = false)}>
    <form class="contact-form" onsubmit={saveContact}>
      <p class="meta">{t('admin.notifications.push_hint')}</p>
      <label class="field">
        <span>{t('admin.settings.keys.notify.push_contact')}</span>
        <input bind:value={contact} placeholder="mailto:name@example.org" autocomplete="off" inputmode="email" />
      </label>
      {#if contactAct.error}<p class="error" role="alert">{contactAct.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (contactOpen = false)}>{t('common.cancel')}</button>
        <button type="submit" disabled={contactAct.busy || contact.trim() === contactSaved}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<section class="card ae-section" aria-labelledby="h-def">
  <h2 id="h-def">{t('admin.notifications.defaults')}</h2>
  <p class="meta">{t('admin.notifications.defaults_hint')}</p>
  {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
  {#if loaded}
    <DataTable {columns} rows={defaults} rowKey={(a) => a.id} defaultSort={{ key: 'name', dir: 'asc' }} caption={t('admin.notifications.defaults')} empty={t('admin.notifications.defaults_none')}>
      {#snippet cell(a, col, text)}
        {#if col.key === 'name'}
          <a href="/admin/automations/{a.id}">{a.name}</a> {#if isTemplateRule(a)}<span class="ae-badge" title={t('automations.templates.badge_hint')}>{t('automations.templates.badge')}</span>{:else}<span class="ae-badge" title={t('automations.default_hint')}>{t('automations.default_badge')}</span>{/if}
        {:else if col.key === 'status'}
          <span class="ae-badge" class:ae-ok={a.enabled}>{text}</span>
        {:else}{text}{/if}
      {/snippet}
      {#snippet actions(a)}
        <button type="button" class:secondary={a.enabled} disabled={act.busy} onclick={() => toggle(a)}>{a.enabled ? t('automations.disable') : t('automations.enable_default')}</button>
      {/snippet}
    </DataTable>
  {:else}
    <p class="meta">{t('common.loading')}</p>
  {/if}
</section>

<style>
  section.card,
  .groups {
    margin-bottom: var(--space-4);
  }
  /* The channels side by side on wide screens, one below the other on narrow ones. */
  .channel-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(18rem, 100%), 1fr));
    gap: var(--space-5);
  }
  .channel {
    display: grid;
    align-content: start;
    gap: var(--space-2);
    padding-block: var(--space-2);
  }
  h3 {
    margin: 0;
    font-size: var(--font-size-m);
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    align-items: center;
  }
</style>
