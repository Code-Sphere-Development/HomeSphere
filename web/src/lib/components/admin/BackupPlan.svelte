<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { changedSettings, settingError, SETTINGS, toText } from '$lib/admin/settings';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import Dialog from '$lib/components/Dialog.svelte';

  type Values = Record<string, unknown>;

  // The plan's settings (schedule, retention, extra directory); the core
  // validates them as before, through the settings API.
  const defs = SETTINGS.filter((d) => d.group === 'backup');

  let values = $state<Values>({});
  let texts = $state<Record<string, string>>({});
  let loaded = $state(false);
  let loadError = $state('');
  let open = $state(false);
  let saved = $state(false);
  let fieldErrors = $state<Record<string, string>>({});
  let serverError = $state('');
  const act = new Act();

  function adopt(settings: Values) {
    values = Object.fromEntries(defs.filter((d) => d.key in settings).map((d) => [d.key, settings[d.key]]));
  }

  onMount(async () => {
    try {
      adopt((await request<{ settings: Values }>('GET', '/admin/settings')).settings);
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  });

  const schedule = $derived(String(values.backup_schedule ?? '').trim());
  const keep = $derived(Number(values.backup_keep ?? 0));
  const target = $derived(String(values.backup_target_dir ?? '').trim());
  const summary = $derived(
    [
      schedule ? t('admin.backup.plan.daily', { time: schedule }) : t('admin.backup.plan.off'),
      t('admin.backup.plan.keep', { n: keep })
    ].join(', ')
  );

  function edit() {
    texts = Object.fromEntries(defs.map((d) => [d.key, toText(d, values[d.key])]));
    fieldErrors = {};
    serverError = '';
    act.error = '';
    saved = false;
    open = true;
  }

  async function save(e: Event) {
    e.preventDefault();
    serverError = '';
    const { body, errors } = changedSettings(defs, values, texts);
    fieldErrors = errors;
    if (Object.keys(errors).length > 0) return;
    if (Object.keys(body).length === 0) {
      open = false;
      return;
    }
    let res: { settings: Values } | undefined;
    const ok = await act.run(async () => {
      try {
        res = await request<{ settings: Values }>('PATCH', '/admin/settings', body);
      } catch (err) {
        serverError = settingError(err);
        throw err;
      }
    });
    if (ok && res) {
      adopt(res.settings);
      saved = true;
      open = false;
    }
  }
</script>

<section class="card block" aria-labelledby="b-plan">
  <h2 id="b-plan">{t('admin.backup.plan.title')}</h2>
  {#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
  {#if loaded && !loadError}
    <p>{summary}</p>
    {#if target}<p class="meta">{t('admin.backup.plan.target', { dir: target })}</p>{/if}
    {#if saved}<p class="meta" role="status">{t('common.saved')}</p>{/if}
    <div class="actions"><button type="button" class="secondary" onclick={edit}>{t('admin.edit')}</button></div>
  {:else if !loaded}
    <p class="meta">{t('common.loading')}</p>
  {/if}
</section>

{#if open}
  <Dialog title={t('admin.backup.plan.edit')} oncancel={() => (open = false)}>
    <form onsubmit={save} novalidate>
      {#each defs.filter((d) => d.key in texts) as d (d.key)}
        <label class="field">
          <span>{t(`admin.settings.keys.${d.key}`)}</span>
          <input bind:value={texts[d.key]} inputmode={d.kind === 'int' ? 'numeric' : 'text'} autocomplete="off" aria-invalid={fieldErrors[d.key] ? 'true' : undefined} />
          <span class="meta">{t(`admin.settings.hints.${d.kind}`)}</span>
          {#if fieldErrors[d.key]}<span class="error" role="alert">{fieldErrors[d.key]}</span>{/if}
        </label>
      {/each}
      {#if act.error}<p class="error" role="alert">{serverError || act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (open = false)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<style>
  h2 {
    font-size: 1.15rem;
    margin: 0 0 0.5rem;
  }
  .block {
    margin: 1.2rem 0;
  }
</style>
