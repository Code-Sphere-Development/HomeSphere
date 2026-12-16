<script lang="ts">
  import { onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { changedSettings, settingError, SETTINGS, toText } from '$lib/admin/settings';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import LocationSettings from '$lib/components/admin/LocationSettings.svelte';

  // Everything the core sent: the location card reads its values from here.
  let all = $state<Record<string, unknown>>({});
  let original = $state<Record<string, unknown>>({});
  let texts = $state<Record<string, string>>({});
  let loaded = $state(false);
  let loadError = $state('');
  let fieldErrors = $state<Record<string, string>>({});
  let saved = $state(false);
  let serverError = $state('');
  const act = new Act();

  // The backup plan lives on the backup page, the location has a card of its own.
  const groups = ['general', 'access', 'security', 'retention', 'plugins', 'tasks', 'energy', 'apps', 'map'] as const;
  const defs = SETTINGS.filter((d) => d.group !== 'backup' && d.group !== 'location');

  function adopt(settings: Record<string, unknown>) {
    all = settings;
    original = settings;
    texts = Object.fromEntries(defs.filter((d) => d.key in settings).map((d) => [d.key, toText(d, settings[d.key])]));
  }

  onMount(async () => {
    try {
      adopt((await request<{ settings: Record<string, unknown> }>('GET', '/admin/settings')).settings);
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  });

  async function save(e: Event) {
    e.preventDefault();
    saved = false;
    serverError = '';
    const { body, errors } = changedSettings(defs, original, texts);
    fieldErrors = errors;
    if (Object.keys(errors).length > 0) return;
    if (Object.keys(body).length === 0) {
      saved = true; // nothing changed: nothing to send
      return;
    }
    let res: { settings: Record<string, unknown> } | undefined;
    const ok = await act.run(async () => {
      try {
        res = await request<{ settings: Record<string, unknown> }>('PATCH', '/admin/settings', body);
      } catch (err) {
        serverError = settingError(err);
        throw err;
      }
    });
    if (ok && res) {
      adopt(res.settings);
      saved = true;
    }
  }
</script>

<svelte:head><title>{t('admin.settings.title')}</title></svelte:head>

<h1 class="page-title">{t('admin.settings.title')}</h1>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}

{#if loaded && !loadError}
  <!-- Cards packed in columns (no gaps under short ones). The form sits only
       around the save button: the fields join it by form=, so the location
       card's dialog (forms of its own) is not nested in it. -->
  <div class="cards">
    <LocationSettings settings={all} onsaved={(s) => (all = s)} />
    {#each groups as g (g)}
      {@const items = defs.filter((d) => d.group === g && d.key in texts)}
      {#if items.length}
      <section class="card group" aria-labelledby="set-{g}">
        <h2 id="set-{g}">{t(`admin.settings.groups.${g}`)}</h2>
        {#each items as d (d.key)}
          {#if d.kind === 'bool'}
            <label class="field check">
              <span class="row">
                <input
                  type="checkbox"
                  form="settings-form"
                  checked={texts[d.key] === 'true'}
                  onchange={(e) => (texts[d.key] = e.currentTarget.checked ? 'true' : 'false')}
                />
                {t(`admin.settings.keys.${d.key}`)}
              </span>
              <span class="meta">{t(`admin.settings.key_hints.${d.key}`)}</span>
            </label>
          {:else}
          <label class="field">
            <span>{t(`admin.settings.keys.${d.key}`)}</span>
            {#if d.kind === 'lines' || d.kind === 'json'}
              <textarea form="settings-form" rows={d.kind === 'json' ? 4 : 3} bind:value={texts[d.key]} aria-invalid={fieldErrors[d.key] ? 'true' : undefined}></textarea>
            {:else if d.kind === 'locale'}
              <select form="settings-form" bind:value={texts[d.key]}><option value="de">Deutsch</option><option value="en">English</option></select>
            {:else}
              <input form="settings-form" bind:value={texts[d.key]} inputmode={d.kind === 'int' ? 'numeric' : d.kind === 'number' || d.kind === 'price' ? 'decimal' : 'text'} autocomplete="off" aria-invalid={fieldErrors[d.key] ? 'true' : undefined} />
            {/if}
            <span class="meta">{t(`admin.settings.hints.${d.kind}`)}</span>
            {#if d.hint}<span class="meta">{t(`admin.settings.key_hints.${d.key}`)}</span>{/if}
            {#if fieldErrors[d.key]}<span class="error" role="alert">{fieldErrors[d.key]}</span>{/if}
          </label>
          {/if}
        {/each}
      </section>
      {/if}
    {/each}
  </div>
  <form id="settings-form" class="savebar" onsubmit={save} novalidate>
    {#if act.error}<p class="error" role="alert">{serverError || act.error}</p>{/if}
    {#if saved}<p class="meta" role="status">{t('common.saved')}</p>{/if}
    <div class="actions"><button type="submit" disabled={act.busy}>{t('common.save')}</button></div>
  </form>
{:else if !loaded}
  <p class="meta">{t('common.loading')}</p>
{/if}

<style>
  /* Columns instead of a grid: cards of different heights stack without
     holes; one column on narrow screens. */
  .cards {
    columns: 22rem;
    column-gap: var(--space-4);
  }
  .cards > :global(.card) {
    break-inside: avoid;
    margin: 0 0 var(--space-4);
  }
  .group {
    display: grid;
    gap: var(--space-3);
  }
  h2 {
    margin: 0;
    font-size: var(--font-size-m);
    font-weight: 650;
  }
  textarea {
    font-family: ui-monospace, monospace;
  }
  .savebar {
    display: grid;
    gap: var(--space-2);
  }
</style>
