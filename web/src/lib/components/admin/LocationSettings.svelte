<script lang="ts">
  import { ApiError, request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { changedSettings, settingError, SETTINGS, toText } from '$lib/admin/settings';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import Dialog from '$lib/components/Dialog.svelte';

  type Values = Record<string, unknown>;
  interface Place {
    display_name: string;
    lat: number;
    lon: number;
  }

  /** The current settings, and what to do with the settings after a save. */
  let { settings, onsaved }: { settings: Values; onsaved: (settings: Values) => void } = $props();

  const defs = SETTINGS.filter((d) => d.group === 'location');
  const ADDRESS = 'location.address';

  let open = $state(false);
  let texts = $state<Record<string, string>>({});
  let query = $state('');
  let places = $state<Place[] | null>(null);
  let chosen = $state(-1);
  let fieldErrors = $state<Record<string, string>>({});
  let serverError = $state('');
  let saved = $state(false);
  const search = new Act(searchError);
  const act = new Act();

  const address = $derived(String(settings[ADDRESS] ?? '').trim());
  const lat = $derived(Number(settings['location.latitude'] ?? 0));
  const lon = $derived(Number(settings['location.longitude'] ?? 0));
  const zone = $derived(String(settings['location.timezone'] ?? '').trim());
  const hasCoords = $derived(lat !== 0 || lon !== 0);

  /** The search failed: too short, too fast, or OpenStreetMap does not answer. */
  function searchError(e: unknown): string {
    if (e instanceof ApiError && e.code === 'source_unreachable') return t('admin.location.search_unreachable');
    if (e instanceof ApiError && e.code === 'rate_limited') return t('admin.location.search_wait');
    if (e instanceof ApiError && e.code === 'invalid_input') return t('admin.location.search_length');
    return errorMessage(e);
  }

  function edit() {
    texts = Object.fromEntries(defs.map((d) => [d.key, toText(d, settings[d.key])]));
    query = address;
    places = null;
    chosen = -1;
    fieldErrors = {};
    serverError = '';
    act.error = '';
    search.error = '';
    saved = false;
    open = true;
  }

  async function find(e: Event) {
    e.preventDefault();
    e.stopPropagation();
    const q = query.trim();
    if (q.length < 3 || q.length > 200) {
      search.error = t('admin.location.search_length');
      return;
    }
    let res: { places: Place[] } | undefined;
    if (await search.run(async () => (res = await request<{ places: Place[] }>('POST', '/admin/location/geocode', { query: q })))) {
      places = res!.places;
      chosen = -1;
    }
  }

  /** The chosen hit sets address and coordinates (still adjustable under "Advanced"). */
  function choose(i: number) {
    chosen = i;
    const p = places![i];
    texts[ADDRESS] = p.display_name;
    texts['location.latitude'] = String(p.lat);
    texts['location.longitude'] = String(p.lon);
  }

  async function save(e: Event) {
    e.preventDefault();
    serverError = '';
    const { body, errors } = changedSettings(defs, settings, texts);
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
      onsaved(res.settings);
      saved = true;
      open = false;
    }
  }
</script>

<section class="card loc" aria-labelledby="loc-h">
  <div class="head">
    <h2 id="loc-h">{t('admin.settings.groups.location')}</h2>
    <button type="button" class="secondary" onclick={edit}>{t('admin.edit')}</button>
  </div>
  <dl class="facts">
    <dt>{t('admin.location.address')}</dt>
    <dd>{address || (hasCoords ? t('admin.location.manual') : t('admin.location.none'))}</dd>
    {#if hasCoords}
      <dt>{t('admin.location.coordinates')}</dt>
      <dd>{lat}, {lon}</dd>
    {/if}
    <dt>{t('admin.location.timezone')}</dt>
    <dd>{zone || t('admin.location.system_zone')}</dd>
  </dl>
  {#if saved}<p class="meta" role="status">{t('common.saved')}</p>{/if}
</section>

{#if open}
  <Dialog title={t('admin.location.edit')} oncancel={() => (open = false)}>
    <form onsubmit={find} novalidate>
      <div class="field">
        <label for="loc-q">{t('admin.location.search')}</label>
        <div class="row">
          <input id="loc-q" bind:value={query} autocomplete="off" maxlength="200" />
          <button type="submit" class="secondary" disabled={search.busy}>{t('admin.location.search_button')}</button>
        </div>
        <span class="meta">{t('admin.location.privacy')}</span>
        {#if search.error}<span class="error" role="alert">{search.error}</span>{/if}
      </div>
    </form>
    <div aria-live="polite">
      {#if places}
        {#if places.length === 0}
          <p class="meta" role="status">{t('admin.location.no_hits')}</p>
        {:else}
          <fieldset class="field">
            <legend>{t('admin.location.hits')}</legend>
            {#each places as p, i (i)}
              <label class="row"><input type="radio" name="loc-place" checked={chosen === i} onchange={() => choose(i)} /> {p.display_name}</label>
            {/each}
          </fieldset>
        {/if}
      {/if}
    </div>
    <form onsubmit={save} novalidate>
      <p class="meta">{texts[ADDRESS] ? t('admin.location.selected', { address: texts[ADDRESS] }) : t('admin.location.none')}</p>
      <details>
        <summary>{t('admin.location.advanced')}</summary>
        {#each defs.filter((d) => d.key !== ADDRESS) as d (d.key)}
          <label class="field">
            <span>{t(`admin.settings.keys.${d.key}`)}</span>
            <input bind:value={texts[d.key]} inputmode={d.kind === 'number' ? 'decimal' : d.kind === 'int' ? 'numeric' : 'text'} autocomplete="off" aria-invalid={fieldErrors[d.key] ? 'true' : undefined} oninput={() => d.kind === 'number' && (texts[ADDRESS] = '')} />
            <span class="meta">{t(`admin.settings.hints.${d.kind}`)}</span>
            {#if fieldErrors[d.key]}<span class="error" role="alert">{fieldErrors[d.key]}</span>{/if}
          </label>
        {/each}
      </details>
      {#if act.error}<p class="error" role="alert">{serverError || act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (open = false)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<style>
  .loc {
    display: grid;
    gap: var(--space-3);
  }
  .head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
  }
  h2 {
    margin: 0;
    font-size: var(--font-size-m);
    font-weight: 650;
  }
  /* Label left, value right: three short facts in three short lines. */
  .facts {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: var(--space-1) var(--space-3);
    margin: 0;
  }
  .facts dt {
    color: var(--color-text-muted);
    font-size: var(--font-size-s);
  }
  .facts dd {
    margin: 0;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .row {
    display: flex;
    gap: 0.5rem;
    align-items: center;
  }
  .row input:not([type]) {
    flex: 1;
  }
</style>
