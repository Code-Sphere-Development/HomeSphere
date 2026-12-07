<script lang="ts">
  import { onMount } from 'svelte';
  import '$lib/components/automations/editor.css';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import NotifyGroups from '$lib/components/admin/NotifyGroups.svelte';
  import { isTemplateRule, listAutomations, setAutomationEnabled, type Automation } from '$lib/automations';
  import { errorMessage } from '$lib/errors';
  import { locale, t } from '$lib/i18n';
  import { getTelegramAdmin, type TelegramAdminState } from '$lib/telegram';
  import { getSignalAdmin, type SignalConfig } from '$lib/signal';
  import { DEFAULT_APNS_TOPIC, clearApns, getApnsAdmin, setApns, validAppleId, type ApnsAdminState } from '$lib/apns';

  const CONTACT = 'notify.push_contact';

  let telegram = $state<TelegramAdminState | null>(null);
  let signal = $state<SignalConfig | null | undefined>(undefined);
  let telegramError = $state('');
  let contact = $state('');
  let contactSaved = $state('');
  let contactError = $state('');
  let contactOpen = $state(false);
  let apns = $state<ApnsAdminState | null>(null);
  let apnsError = $state('');
  let apnsOpen = $state(false);
  let apnsKey = $state('');
  let apnsKeyId = $state('');
  let apnsTeamId = $state('');
  let apnsTopic = $state('');
  const apnsAct = new Act();
  const confirm = new Confirmer();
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
      getApnsAdmin().then(
        (s) => (apns = s),
        (e) => (apnsError = errorMessage(e))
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

  function openApns() {
    apnsKey = '';
    apnsKeyId = apns?.key_id ?? '';
    apnsTeamId = apns?.team_id ?? '';
    apnsTopic = apns?.topic || DEFAULT_APNS_TOPIC;
    apnsAct.error = '';
    apnsOpen = true;
  }

  // The .p8 file is read in the browser and sent like a pasted key; it is never shown again.
  async function pickKey(e: Event) {
    const f = (e.currentTarget as HTMLInputElement).files?.[0];
    if (f) apnsKey = (await f.text()).trim();
  }

  const apnsValid = $derived(validAppleId(apnsKeyId) && validAppleId(apnsTeamId) && apnsTopic.trim() !== '' && (apnsKey.trim() !== '' || !!apns?.configured));

  async function saveApns(e: Event) {
    e.preventDefault();
    if (await apnsAct.run(async () => (apns = await setApns({ key: apnsKey.trim(), key_id: apnsKeyId.trim(), team_id: apnsTeamId.trim(), topic: apnsTopic.trim() })))) {
      apnsKey = '';
      apnsOpen = false;
    }
  }

  async function removeApns() {
    if (await apnsAct.run(clearApns)) {
      apns = await getApnsAdmin().catch(() => null);
      apnsOpen = false;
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
        {t('admin.notifications.app_title')}
        {#if apns}<span class="ae-badge" class:ae-ok={apns.configured && !apns.invalid} class:ae-problem={apns.invalid}>{apns.invalid ? t('admin.notifications.app_invalid') : apns.configured ? t('admin.notifications.app_on') : t('admin.notifications.app_off')}</span>{/if}
      </h3>
      <p class="meta">{t('admin.notifications.app_hint')}</p>
      {#if apnsError}<p class="error" role="alert">{apnsError}</p>{/if}
      {#if apns?.invalid}<p class="error" role="alert">{t('admin.notifications.app_invalid_msg')}</p>{/if}
      {#if apns?.configured}<p><span class="meta">{t('admin.notifications.app_topic')}:</span> {apns.topic}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" disabled={!apns} onclick={openApns}>{t('admin.edit')}</button>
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

{#if apnsOpen}
  <Dialog title={t('admin.notifications.app_title')} oncancel={() => (apnsOpen = false)}>
    <form class="contact-form" onsubmit={saveApns}>
      <p class="meta">{t('admin.notifications.app_hint')}</p>
      <label class="field">
        <span>{t('admin.notifications.app_key')}</span>
        <textarea bind:value={apnsKey} rows="4" spellcheck="false" autocomplete="off" placeholder="-----BEGIN PRIVATE KEY-----"></textarea>
        <small class="meta">{apns?.configured ? t('admin.notifications.app_key_keep') : t('admin.notifications.app_key_hint')}</small>
      </label>
      <label class="field">
        <span>{t('admin.notifications.app_key_file')}</span>
        <input type="file" accept=".p8,.pem,text/plain" onchange={pickKey} />
      </label>
      <label class="field">
        <span>{t('admin.notifications.app_key_id')}</span>
        <input bind:value={apnsKeyId} maxlength="10" autocomplete="off" spellcheck="false" />
        <small class="meta">{t('admin.notifications.app_id_hint')}</small>
      </label>
      <label class="field">
        <span>{t('admin.notifications.app_team_id')}</span>
        <input bind:value={apnsTeamId} maxlength="10" autocomplete="off" spellcheck="false" />
        <small class="meta">{t('admin.notifications.app_id_hint')}</small>
      </label>
      <label class="field">
        <span>{t('admin.notifications.app_topic')}</span>
        <input bind:value={apnsTopic} autocomplete="off" spellcheck="false" />
      </label>
      {#if apnsAct.error}<p class="error" role="alert">{apnsAct.error}</p>{/if}
      <div class="actions">
        {#if apns?.configured}<button type="button" class="secondary" disabled={apnsAct.busy} onclick={() => confirm.ask(t('admin.notifications.app_remove_confirm'), removeApns, t('admin.notifications.app_remove'))}>{t('admin.notifications.app_remove')}</button>{/if}
        <button type="button" class="secondary" onclick={() => (apnsOpen = false)}>{t('common.cancel')}</button>
        <button type="submit" disabled={apnsAct.busy || !apnsValid}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}
<ConfirmHost c={confirm} />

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
