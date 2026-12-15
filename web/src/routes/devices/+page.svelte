<script lang="ts">
  import { currentState, hasProblem, loadDevices, type Device } from '$lib/devices';
  import { errorMessage } from '$lib/errors';
  import { locale, t } from '$lib/i18n';
  import { createCapabilityWatcher } from '$lib/live';
  import { onAccessChanged, onDeviceChanged, onReconnected, states } from '$lib/ws';
  import DeviceCard from '$lib/components/DeviceCard.svelte';
  import { displayName } from '$lib/text';

  /** Every visible device by area, with search and filters (Spec 7.8). */
  let devices = $state<Device[] | null>(null);
  let error = $state('');
  let query = $state('');
  let displayType = $state('');
  let problemsOnly = $state(false);

  async function load() {
    error = '';
    try {
      devices = await loadDevices();
    } catch (e) {
      error = errorMessage(e);
    }
  }

  $effect(() => {
    void load();
    const offs = [onAccessChanged(load), onReconnected(load), onDeviceChanged(load)];
    return () => offs.forEach((off) => off());
  });

  const label = (dt: string) => {
    const k = `display_types.${dt}`;
    const s = t(k);
    return s === k ? dt : s;
  };
  const collator = $derived(new Intl.Collator($locale, { sensitivity: 'base', numeric: true }));

  // Display types present, alphabetical by their label.
  const displayTypes = $derived(
    [...new Set((devices ?? []).flatMap((d) => d.capabilities.map((c) => c.display_type)))].sort((a, b) =>
      collator.compare(label(a), label(b))
    )
  );

  // Search and display type decide what is shown and subscribed.
  const matching = $derived.by(() => {
    const q = query.trim().toLocaleLowerCase();
    const out: Device[] = [];
    for (const d of devices ?? []) {
      if (q && !displayName(d.name).toLocaleLowerCase().includes(q) && !(d.area?.name ?? '').toLocaleLowerCase().includes(q)) continue;
      const caps = displayType ? d.capabilities.filter((c) => c.display_type === displayType) : d.capabilities;
      if (caps.length > 0) out.push({ ...d, capabilities: caps });
    }
    return out;
  });

  // The problems filter uses the live state, so it is applied last (the
  // capabilities stay subscribed and can come back when they recover).
  const shown = $derived(
    problemsOnly
      ? matching
          .map((d) => ({ ...d, capabilities: d.capabilities.filter((c) => hasProblem(currentState(c, $states.get(c.id)))) }))
          .filter((d) => d.capabilities.length > 0)
      : matching
  );

  // Areas in the order of the core (floor, then name; the device list comes
  // that way); devices without area last; devices alphabetically.
  const areaOrder = $derived(new Map([...new Set((devices ?? []).map((d) => d.area?.id ?? ''))].map((id, i) => [id, i])));
  const groups = $derived.by(() => {
    const byArea = new Map<string, { key: string; name: string; devices: Device[] }>();
    for (const d of shown) {
      const key = d.area?.id ?? '';
      let g = byArea.get(key);
      if (!g) {
        g = { key, name: d.area?.name ?? t('devices.no_area'), devices: [] };
        byArea.set(key, g);
      }
      g.devices.push(d);
    }
    const list = [...byArea.values()];
    for (const g of list) g.devices.sort((a, b) => collator.compare(a.name, b.name) || a.id.localeCompare(b.id));
    const rank = (key: string) => (key === '' ? Infinity : (areaOrder.get(key) ?? Infinity));
    return list.sort((a, b) => rank(a.key) - rank(b.key) || collator.compare(a.name, b.name));
  });

  const ids = $derived(matching.flatMap((d) => d.capabilities.map((c) => c.id)));
  const watcher = createCapabilityWatcher();
  $effect(() => watcher.set(ids));
  $effect(() => () => watcher.stop());
</script>

<svelte:head><title>{t('nav.devices')}</title></svelte:head>

<h1 class="page-title">{t('nav.devices')}</h1>

<div class="filters" role="search">
  <label class="field">
    <span>{t('devices.search')}</span>
    <input type="search" bind:value={query} placeholder={t('devices.search_placeholder')} />
  </label>
  <label class="field">
    <span>{t('devices.display_type')}</span>
    <select bind:value={displayType}>
      <option value="">{t('devices.all_types')}</option>
      {#each displayTypes as dt (dt)}<option value={dt}>{label(dt)}</option>{/each}
    </select>
  </label>
  <label class="check"><input type="checkbox" bind:checked={problemsOnly} />{t('devices.problems_only')}</label>
</div>

{#if error}
  <p class="error" role="alert">{error}</p>
  <button onclick={load}>{t('common.retry')}</button>
{:else if devices === null}
  <p class="meta">{t('common.loading')}</p>
{:else if groups.length === 0}
  <p class="meta">{devices.length === 0 ? t('devices.none') : t('devices.no_match')}</p>
{:else}
  {#each groups as g (g.key)}
    <section>
      <h2 class="section-label">{g.name}</h2>
      <div class="grid">
        {#each g.devices as d (d.id)}<DeviceCard device={d} />{/each}
      </div>
    </section>
  {/each}
{/if}

<style>
  .filters {
    display: flex;
    flex-wrap: wrap;
    align-items: end;
    gap: var(--space-3);
  }
  .filters .field {
    flex: 1 1 12rem;
    max-width: 24rem;
  }
  .check {
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
    padding-bottom: var(--space-2);
  }
  section + section {
    margin-top: var(--space-5);
  }
  .grid {
    display: grid;
    gap: var(--space-3);
    grid-template-columns: repeat(auto-fill, minmax(16.5rem, 1fr));
  }
</style>
