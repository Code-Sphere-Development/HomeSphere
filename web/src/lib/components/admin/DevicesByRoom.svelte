<script lang="ts">
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { isMobile, type AdminArea, type AdminDevice } from '$lib/admin/types';
  import { compareNames, floorLabel, groupByFloor, hasFloors, type Floor } from '$lib/floors';
  import { t } from '$lib/i18n';
  import AreaOptions from '$lib/components/AreaOptions.svelte';
  import { displayName } from '$lib/text';

  /**
   * Systemzustand › Geräte je Raum: per room (grouped by floor) which
   * devices it holds, each a link to its page. "Ohne Raum" comes first and
   * open, with a room choice per device (saved at once) and "assign the
   * chosen ones to …". Managing only: availability as text, no controls.
   */
  let {
    devices,
    areas,
    floors,
    pluginName,
    onchanged
  }: {
    devices: AdminDevice[];
    areas: AdminArea[];
    floors: Floor[];
    pluginName: (id: string) => string;
    /** A device got a room: the caller reloads the devices. */
    onchanged: () => Promise<void> | void;
  } = $props();

  const act = new Act();
  let status = $state('');
  let chosen = $state<string[]>([]);
  let bulkArea = $state('');

  // Disabled devices are not part of the health view.
  const listed = $derived(devices.filter((d) => !d.is_group && !d.disabled).sort((a, b) => compareNames(a.name, b.name) || (a.id < b.id ? -1 : 1)));
  // Mobile devices (phone, watch, tablet) have no room by nature: they are not "ohne Raum".
  const unassigned = $derived(listed.filter((d) => !isMobile(d) && (!d.area_id || !areas.some((a) => a.id === d.area_id))));
  const inArea = (id: string) => listed.filter((d) => d.area_id === id);
  const groups = $derived(groupByFloor(areas, floors));
  const plugins = (d: AdminDevice) => [...new Set(d.sources.map((s) => pluginName(s.plugin_id)))].join(', ');
  const availText = (d: AdminDevice) => t(`admin.devices.availability.${d.availability}`);
  const href = (d: AdminDevice) => `/admin/devices/${encodeURIComponent(d.id)}`;
  const areaName = (id: string) => areas.find((a) => a.id === id)?.name ?? '';
  const countText = (n: number) => (n === 1 ? t('admin.health.device_count_one') : t('admin.health.device_count', { count: n }));

  /**
   * Saves the room of the devices one after the other, up to the first
   * failure (shown as the error). What was saved is reported and leaves the
   * choice; the caller reloads in any case. A failed single choice resets
   * its select (`select`), which must not show a room that was not saved.
   */
  async function assign(ids: string[], areaId: string, select?: HTMLSelectElement) {
    if (!areaId || ids.length === 0) return;
    status = '';
    const saved: string[] = [];
    const ok = await act.run(async () => {
      for (const id of ids) {
        await request('PATCH', `/admin/devices/${encodeURIComponent(id)}`, { area_id: areaId });
        saved.push(id);
      }
    });
    if (saved.length > 0) {
      const names = saved.map((id) => listed.find((d) => d.id === id)?.name ?? id);
      status = names.length === 1 ? t('admin.health.assigned_one', { device: names[0], area: areaName(areaId) }) : t('admin.health.assigned_many', { count: names.length, area: areaName(areaId) });
      chosen = chosen.filter((id) => !saved.includes(id));
    }
    if (ok) bulkArea = '';
    else if (select) select.value = '';
    await onchanged();
  }
  const toggle = (id: string, on: boolean) => (chosen = on ? [...chosen, id] : chosen.filter((x) => x !== id));
</script>

<p class="meta" role="status">{status}</p>
{#if act.error}<p class="error" role="alert">{act.error}</p>{/if}

<details class="room" open>
  <summary><span class="title">{t('devices.no_area')}</span> <span class="meta">{countText(unassigned.length)}</span></summary>
  {#if unassigned.length === 0}
    <p class="meta">{t('admin.health.all_assigned')}</p>
  {:else}
    <div class="bulk">
      <label class="field">
        <span>{t('admin.health.assign_chosen', { count: chosen.length })}</span>
        <select bind:value={bulkArea} disabled={chosen.length === 0 || act.busy}>
          <option value="">{t('admin.health.choose_room')}</option>
          <AreaOptions {areas} {floors} />
        </select>
      </label>
      <button type="button" disabled={chosen.length === 0 || !bulkArea || act.busy} onclick={() => assign(chosen, bulkArea)}>{t('admin.health.assign')}</button>
    </div>
    <ul class="devices">
      {#each unassigned as d (d.id)}
        <li>
          <input type="checkbox" aria-label={t('admin.health.choose_device', { name: displayName(d.name) })} checked={chosen.includes(d.id)} onchange={(e) => toggle(d.id, e.currentTarget.checked)} />
          <span class="info"><a href={href(d)}>{displayName(d.name)}</a> <span class="meta">{plugins(d)} · {availText(d)}</span></span>
          <select aria-label={t('admin.health.room_of', { name: displayName(d.name) })} value="" disabled={act.busy} onchange={(e) => assign([d.id], e.currentTarget.value, e.currentTarget)}>
            <option value="">{t('admin.health.choose_room')}</option>
            <AreaOptions {areas} {floors} />
          </select>
        </li>
      {/each}
    </ul>
  {/if}
</details>

{#each groups as g (g.floor?.id ?? '')}
  {#if hasFloors(floors)}<h4 class="floor">{floorLabel(g.floor)}</h4>{/if}
  {#each g.areas as a (a.id)}
    {@const list = inArea(a.id)}
    <details class="room">
      <summary><span class="title">{a.name}</span> <span class="meta">{countText(list.length)}</span></summary>
      {#if list.length === 0}
        <p class="meta">{t('admin.health.no_devices')}</p>
      {:else}
        <ul class="devices">
          {#each list as d (d.id)}
            <li><span class="info"><a href={href(d)}>{displayName(d.name)}</a> <span class="meta">{plugins(d)} · {availText(d)}</span></span></li>
          {/each}
        </ul>
      {/if}
    </details>
  {/each}
{/each}

<style>
  .room {
    border: 1px solid var(--color-border-subtle);
    border-radius: var(--radius-m);
    background: var(--color-surface-raised);
    padding: var(--space-2) var(--space-3);
    margin-block-end: var(--space-2);
  }
  summary {
    cursor: pointer;
    min-height: 2rem;
    display: flex;
    align-items: center;
    gap: var(--space-2);
  }
  .title {
    font-weight: 600;
  }
  .floor {
    font-size: var(--font-size-s);
    text-transform: uppercase;
    letter-spacing: 0.04em;
    color: var(--color-text-muted);
    margin: var(--space-4) 0 var(--space-2);
  }
  .devices {
    list-style: none;
    margin: var(--space-2) 0 0;
    padding: 0;
    display: grid;
    gap: var(--space-1);
  }
  .devices li {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2) var(--space-3);
    padding: var(--space-1) 0;
    border-top: 1px solid var(--color-border-subtle);
  }
  .info {
    flex: 1 1 14rem;
  }
  .devices select {
    flex: 0 1 14rem;
    min-width: 0;
  }
  .bulk {
    display: flex;
    flex-wrap: wrap;
    align-items: end;
    gap: var(--space-3);
    margin: var(--space-2) 0;
  }
</style>
