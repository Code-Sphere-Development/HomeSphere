<script lang="ts">
  import { mdiDelete, mdiPencil } from '@mdi/js';
  import { onMount } from 'svelte';
  import { ApiError, request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { listAreasWithFloors, type Zone } from '$lib/admin/types';
  import { DEFAULT_RADIUS, MAX_RADIUS, MIN_RADIUS, osmUrl, RADIUS_PRESETS, validRadius, ZONE_ICONS, zoneIconPath } from '$lib/zones';
  import { t } from '$lib/i18n';
  import { errorMessage } from '$lib/errors';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import DataTable from '$lib/components/admin/DataTable.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import Icon from '$lib/components/Icon.svelte';
  import Badge from '$lib/components/market/Badge.svelte';
  import AdminTabs from '$lib/components/hub/AdminTabs.svelte';

  /** Verwaltung › Räume › Bereiche: places like the flat, a parking lot or work; rooms are assigned to them. */
  interface Place {
    display_name: string;
    lat: number;
    lon: number;
  }
  interface Form {
    id: string;
    name: string;
    icon: string;
    address: string;
    lat: number | null;
    lon: number | null;
    radius: string;
    isHome: boolean;
    isPrimary: boolean;
  }

  let zones = $state<Zone[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let form = $state<null | Form>(null);
  let formError = $state('');
  let query = $state('');
  let places = $state<Place[] | null>(null);
  let chosen = $state(-1);
  const act = new Act();
  const search = new Act(searchError);
  const confirm = new Confirmer();

  async function load() {
    try {
      ({ zones } = await listAreasWithFloors());
      loadError = '';
    } catch (e) {
      loadError = errorMessage(e);
    }
    loaded = true;
  }
  onMount(load);

  const hasPlace = (z: Zone) => z.latitude !== null && z.longitude !== null;
  const placeText = (z: Zone) => z.address || (hasPlace(z) ? `${z.latitude}, ${z.longitude}` : t('admin.zones.no_place'));
  const columns = [
    // Default order: the primary zone first, then by name.
    { key: 'name', label: t('admin.zones.name'), sortable: true, sortValue: (z: Zone) => [z.is_primary ? 0 : 1, z.name] },
    { key: 'place', label: t('admin.zones.place'), sortable: true, value: placeText },
    { key: 'radius', label: t('admin.zones.radius'), sortable: true, value: (z: Zone) => (z.radius_m === null ? '' : t('admin.zones.metres', { n: z.radius_m })), sortValue: (z: Zone) => z.radius_m ?? -1 },
    { key: 'rooms', label: t('admin.zones.rooms'), sortable: true, value: (z: Zone) => z.room_count },
    { key: 'devices', label: t('admin.zones.devices'), sortable: true, value: (z: Zone) => z.device_count }
  ];

  /** The search failed: too short, too fast, or OpenStreetMap does not answer. */
  function searchError(e: unknown): string {
    if (e instanceof ApiError && e.code === 'source_unreachable') return t('admin.zones.search_unreachable');
    if (e instanceof ApiError && e.code === 'rate_limited') return t('admin.zones.search_wait');
    if (e instanceof ApiError && e.code === 'invalid_input') return t('admin.zones.search_length');
    return errorMessage(e);
  }

  function open(z: Zone | null) {
    act.error = '';
    search.error = '';
    formError = '';
    places = null;
    chosen = -1;
    query = z?.address ?? '';
    form = {
      id: z?.id ?? '',
      name: z?.name ?? '',
      icon: z?.icon ?? '',
      address: z?.address ?? '',
      lat: z?.latitude ?? null,
      lon: z?.longitude ?? null,
      radius: String(z?.radius_m ?? DEFAULT_RADIUS),
      isHome: z?.is_home ?? false,
      isPrimary: z?.is_primary ?? false
    };
  }

  /** The zone that is primary now, if it is another one than the one in the form (it loses the mark when this one becomes primary). */
  const formerPrimary = $derived(form && form.isPrimary ? zones.find((z) => z.is_primary && z.id !== form!.id) : undefined);

  async function find(e: Event) {
    e.preventDefault();
    e.stopPropagation();
    const q = query.trim();
    if (q.length < 3 || q.length > 200) {
      search.error = t('admin.zones.search_length');
      return;
    }
    let res: { places: Place[] } | undefined;
    if (await search.run(async () => (res = await request<{ places: Place[] }>('POST', '/admin/location/geocode', { query: q })))) {
      places = res!.places;
      chosen = -1;
    }
  }

  /** The chosen hit sets address and coordinates. */
  function choose(i: number) {
    chosen = i;
    const p = places![i];
    form!.address = p.display_name;
    form!.lat = p.lat;
    form!.lon = p.lon;
  }

  function removePlace() {
    form!.address = '';
    form!.lat = null;
    form!.lon = null;
    places = null;
    chosen = -1;
  }

  async function save(e: Event) {
    e.preventDefault();
    const f = form;
    if (!f) return;
    const located = f.lat !== null && f.lon !== null;
    const radius = Number(f.radius);
    if (located && !validRadius(radius)) {
      formError = t('admin.zones.radius_hint');
      return;
    }
    formError = '';
    const body = { name: f.name, icon: f.icon, address: located ? f.address : '', latitude: f.lat, longitude: f.lon, radius_m: located ? radius : null, is_home: f.isPrimary || f.isHome, is_primary: f.isPrimary };
    const ok = await act.run(() => (f.id ? request('PATCH', `/admin/zones/${encodeURIComponent(f.id)}`, body) : request('POST', '/admin/zones', body)));
    if (ok) {
      form = null;
      await load();
    }
  }
  async function remove(z: Zone) {
    if (await act.run(() => request('DELETE', `/admin/zones/${encodeURIComponent(z.id)}`))) await load();
  }
</script>

<svelte:head><title>{t('admin.zones.title')}</title></svelte:head>

<AdminTabs areaId="areas" />
<div class="page-head">
  <h1 class="page-title">{t('admin.zones.title')}</h1>
  <div class="actions">
    <button type="button" onclick={() => open(null)}>{t('admin.zones.create')}</button>
  </div>
</div>
<p class="meta">{t('admin.zones.intro')}</p>
{#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
{#if act.error && !form}<p class="error" role="alert">{act.error}</p>{/if}

{#if loaded}
  <DataTable {columns} rows={zones} rowKey={(z) => z.id} defaultSort={{ key: 'name', dir: 'asc' }} caption={t('admin.zones.title')} empty={t('admin.zones.empty')}>
    {#snippet cell(z, col, text)}
      {#if col.key === 'name'}
        <span class="name"><Icon path={zoneIconPath(z.icon)} size="1.1em" /> {text}{#if z.is_primary} <span data-testid="primary-badge"><Badge text={t('admin.zones.primary_badge')} tone="accent" /></span>{:else if z.is_home} <span data-testid="home-badge"><Badge text={t('admin.zones.home_badge')} /></span>{/if}</span>
      {:else}
        {text}
      {/if}
    {/snippet}
    {#snippet actions(z)}
      <button type="button" class="icon" aria-label={`${t('admin.edit')}: ${z.name}`} title={t('admin.edit')} onclick={() => open(z)}><Icon path={mdiPencil} size="1.1em" /></button>
      <button
        type="button"
        class="danger icon"
        aria-label={`${t('admin.delete')}: ${z.name}`}
        title={z.is_primary ? t('admin.zones.delete_primary_blocked') : t('admin.delete')}
        disabled={z.is_primary}
        onclick={() => confirm.ask(t('admin.zones.confirm_delete', { name: z.name }), () => remove(z), t('admin.delete'))}><Icon path={mdiDelete} size="1.1em" /></button>
    {/snippet}
  </DataTable>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

{#if form}
  <Dialog title={form.id ? t('admin.zones.edit') : t('admin.zones.create')} oncancel={() => (form = null)}>
    <form onsubmit={find} novalidate>
      <div class="field">
        <label for="zone-q">{t('admin.zones.search')}</label>
        <div class="row">
          <input id="zone-q" bind:value={query} autocomplete="off" maxlength="200" />
          <button type="submit" class="secondary" disabled={search.busy}>{t('admin.zones.search_button')}</button>
        </div>
        <span class="meta">{t('admin.zones.search_privacy')}</span>
        {#if search.error}<span class="error" role="alert">{search.error}</span>{/if}
      </div>
    </form>
    <div aria-live="polite">
      {#if places}
        {#if places.length === 0}
          <p class="meta" role="status">{t('admin.zones.no_hits')}</p>
        {:else}
          <fieldset class="field">
            <legend>{t('admin.zones.hits')}</legend>
            {#each places as p, i (i)}
              <label class="row"><input type="radio" name="zone-place" checked={chosen === i} onchange={() => choose(i)} /> {p.display_name}</label>
            {/each}
          </fieldset>
        {/if}
      {/if}
    </div>
    <form onsubmit={save} novalidate>
      <label class="field"><span>{t('admin.zones.name')}</span><input bind:value={form.name} required maxlength="100" /></label>
      <label class="field">
        <span>{t('admin.zones.icon')}</span>
        <select bind:value={form.icon}>
          <option value="">{t('admin.zones.icon_none')}</option>
          {#each ZONE_ICONS as i (i.id)}<option value={i.id}>{t(i.label)}</option>{/each}
        </select>
      </label>
      <label class="row check"><input type="checkbox" bind:checked={form.isPrimary} disabled={!form.isPrimary && (form.lat === null || form.lon === null)} /> {t('admin.zones.is_primary')}</label>
      <span class="meta">{t('admin.zones.is_primary_hint')}</span>
      {#if !form.isPrimary && (form.lat === null || form.lon === null)}<span class="meta" data-testid="primary-needs-place">{t('admin.zones.is_primary_needs_place')}</span>{/if}
      {#if formerPrimary}<span class="meta" role="status" data-testid="primary-replaces">{t('admin.zones.is_primary_replaces', { name: formerPrimary.name })}</span>{/if}
      <label class="row check"><input type="checkbox" checked={form.isPrimary || form.isHome} disabled={form.isPrimary} onchange={(e) => form && (form.isHome = e.currentTarget.checked)} /> {t('admin.zones.is_home')}</label>
      <span class="meta">{form.isPrimary ? t('admin.zones.is_home_primary_hint') : t('admin.zones.is_home_hint')}</span>
      {#if form.lat !== null && form.lon !== null}
        <dl class="facts">
          <dt>{t('admin.zones.address')}</dt>
          <dd>{form.address || t('admin.zones.no_place')}</dd>
          <dt>{t('admin.zones.coordinates')}</dt>
          <dd>
            {form.lat}, {form.lon}
            · <a href={osmUrl(form.lat, form.lon)} target="_blank" rel="noopener noreferrer">{t('admin.zones.osm')}</a>
          </dd>
        </dl>
        <fieldset class="field">
          <legend>{t('admin.zones.radius')}</legend>
          <div class="row presets">
            {#each RADIUS_PRESETS as r (r)}
              <button type="button" class="secondary" aria-pressed={form.radius === String(r)} onclick={() => form && (form.radius = String(r))}>{t('admin.zones.metres', { n: r })}</button>
            {/each}
          </div>
          <label class="field">
            <span>{t('admin.zones.radius_m')}</span>
            <input type="number" inputmode="numeric" step="1" min={MIN_RADIUS} max={MAX_RADIUS} bind:value={form.radius} />
          </label>
          <span class="meta">{t('admin.zones.radius_hint')}</span>
        </fieldset>
        <div class="actions">
          <button type="button" class="secondary" disabled={form.isPrimary} title={form.isPrimary ? t('admin.zones.remove_place_blocked') : undefined} onclick={removePlace}>{t('admin.zones.remove_place')}</button>
        </div>
        {#if form.isPrimary}<span class="meta">{t('admin.zones.remove_place_blocked')}</span>{/if}
      {:else}
        <p class="meta">{t('admin.zones.no_place')}</p>
      {/if}
      {#if formError}<p class="error" role="alert">{formError}</p>{/if}
      {#if act.error}<p class="error" role="alert">{act.error}</p>{/if}
      <div class="actions">
        <button type="button" class="secondary" onclick={() => (form = null)}>{t('common.cancel')}</button>
        <button type="submit" disabled={act.busy}>{t('common.save')}</button>
      </div>
    </form>
  </Dialog>
{/if}

<ConfirmHost c={confirm} />

<style>
  .icon {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: 2.25rem;
    min-height: 2.25rem;
  }
  .check {
    min-height: 2.75rem;
  }
  .name {
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
  }
  .row {
    display: flex;
    gap: 0.5rem;
    align-items: center;
    flex-wrap: wrap;
  }
  .row input:not([type]) {
    flex: 1;
  }
  .presets button[aria-pressed='true'] {
    outline: 2px solid var(--color-accent);
  }
</style>
