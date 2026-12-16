<script lang="ts">
  import { t } from '$lib/i18n';
  import { filterMemberChoices, groupChoicesByRoom, memberLabels, NO_AREA, optionKind, selectionKind, type MemberDevice } from '$lib/admin/groupmembers';
  import type { Floor } from '$lib/floors';
  import type { AdminArea } from '$lib/admin/types';
  import AreaOptions from '$lib/components/AreaOptions.svelte';
  import { displayName } from '$lib/text';

  /**
   * Picks the members of a group: the selection on top as removable chips,
   * a search and filters, and the choices grouped by room. Works on the
   * capability ids in `selected`.
   */
  let { choices, selected = $bindable(), areas, floors }: { choices: MemberDevice[]; selected: string[]; areas: AdminArea[]; floors: Floor[] } = $props();

  const COLLAPSED = 12;
  const headId = `gmp-${Math.random().toString(36).slice(2)}`;
  let query = $state('');
  let area = $state('');
  let kind = $state('');
  let onlySelected = $state(false);
  let expanded = $state(false);

  const selectedSet = $derived(new Set(selected));
  // A group is switchable (lights, switches) or a contact group (windows, doors), never both: the other kind stays unavailable.
  const lockedTo = $derived(selectionKind(choices, selected));
  const blocked = (o: { id: string; type: string }) => lockedTo !== '' && optionKind(o) !== lockedTo && !selectedSet.has(o.id);
  const labels = $derived(memberLabels(choices, selected).map((m) => ({ ...m, label: m.known ? m.label : t('admin.groups.unknown', { id: m.id }) })));
  const shownChips = $derived(expanded ? labels : labels.slice(0, COLLAPSED));
  const visible = $derived(filterMemberChoices(choices, { query, area, kind, onlySelected, selected: selectedSet }));
  const rooms = $derived(groupChoicesByRoom(visible));
  const hits = $derived(visible.reduce((n, d) => n + d.options.length, 0));
  const filtered = $derived(query.trim() !== '' || area !== '' || kind !== '' || onlySelected);
  const roomLabel = (name: string) => name || t('devices.no_area');
  // What "select all" of a room takes: only options of the kind the group has (or, if still empty, of the room's first option).
  const roomIds = (r: { devices: MemberDevice[] }) => {
    const opts = r.devices.flatMap((d) => d.options);
    const kind = lockedTo || (opts[0] ? optionKind(opts[0]) : '');
    return opts.filter((o) => optionKind(o) === kind).map((o) => o.id);
  };
  // Count over all choices of the room, not only the visible ones.
  const roomAll = (r: { area_id: string | null }) => choices.filter((d) => d.area_id === r.area_id).flatMap((d) => d.options.map((o) => o.id));

  function toggle(id: string, on: boolean) {
    selected = on ? [...new Set([...selected, id])] : selected.filter((m) => m !== id);
  }
  function setRoom(r: { devices: MemberDevice[] }, on: boolean) {
    const ids = roomIds(r);
    selected = on ? [...new Set([...selected, ...ids])] : selected.filter((m) => !ids.includes(m));
  }
  function reset() {
    query = '';
    area = '';
    kind = '';
    onlySelected = false;
  }
</script>

<div class="picker">
  <section class="chosen" aria-labelledby={headId}>
    <div class="chosen-head">
      <strong id={headId}>{t('admin.groups.selected', { count: selected.length })}</strong>
      {#if selected.length > 0}
        <button type="button" class="link" onclick={() => (selected = [])}>{t('admin.groups.clear_all')}</button>
      {/if}
    </div>
    {#if selected.length === 0}
      <p class="meta" id="group-members-hint">{t('admin.groups.members_required')}</p>
    {:else}
      <div class="chips">
        {#each shownChips as m (m.id)}
          <button type="button" class="chip" class:unknown={!m.known} aria-label={t('admin.groups.remove', { name: m.label })} onclick={() => toggle(m.id, false)}>
            {m.label} <span aria-hidden="true">×</span>
          </button>
        {/each}
        {#if labels.length > COLLAPSED}
          <button type="button" class="link" aria-expanded={expanded} onclick={() => (expanded = !expanded)}>
            {expanded ? t('admin.groups.less') : t('admin.groups.more', { count: labels.length - COLLAPSED })}
          </button>
        {/if}
      </div>
    {/if}
  </section>

  {#if choices.length === 0}
    <p class="meta">{t('admin.groups.no_choices')}</p>
  {:else}
    <div class="filters">
      <input type="search" class="search" bind:value={query} onkeydown={(e) => e.key === 'Enter' && e.preventDefault()} placeholder={t('admin.groups.search')} aria-label={t('admin.groups.search')} />
      <select bind:value={area} aria-label={t('admin.devices.area')}>
        <option value="">{t('admin.groups.filter_area_all')}</option>
        <option value={NO_AREA}>{t('devices.no_area')}</option>
        <AreaOptions {areas} {floors} />
      </select>
      <select bind:value={kind} aria-label={t('admin.groups.filter_kind')}>
        <option value="">{t('admin.groups.filter_kind_all')}</option>
        <option value="light">{t('admin.groups.kind_light')}</option>
        <option value="switch">{t('admin.groups.kind_switch')}</option>
        <option value="contact">{t('admin.groups.kind_contact')}</option>
        <option value="group">{t('admin.groups.kind_group')}</option>
      </select>
      <label class="only"><input type="checkbox" bind:checked={onlySelected} /> {t('admin.groups.only_selected')}</label>
    </div>

    {#if lockedTo}<p class="meta" id="group-kind-hint">{t(lockedTo === 'contact' ? 'admin.groups.kind_locked_contact' : 'admin.groups.kind_locked_switch')}</p>{/if}
    <div class="list">
      {#each rooms as r (r.area_id ?? '')}
        {@const ids = roomIds(r)}
        {@const chosen = ids.filter((i) => selectedSet.has(i)).length}
        {@const all = roomAll(r)}
        {@const room = roomLabel(r.area_name)}
        <section class="room">
          <header>
            <h3>{room}</h3>
            <span class="meta">{t('admin.groups.room_count', { selected: all.filter((i) => selectedSet.has(i)).length, total: all.length })}</span>
            <button type="button" class="link" aria-label={t(chosen < ids.length ? 'admin.groups.select_all_in' : 'admin.groups.deselect_all_in', { room })} onclick={() => setRoom(r, chosen < ids.length)}>
              {chosen < ids.length ? t('admin.groups.select_all') : t('admin.groups.deselect_all')}
            </button>
          </header>
          {#each r.devices as d (d.id)}
            {#if d.options.length === 1 && d.options[0].name === ''}
              {@const c = d.options[0]}
              <div class="item">
                <label><input type="checkbox" disabled={blocked(c)} checked={selectedSet.has(c.id)} onchange={(e) => toggle(c.id, e.currentTarget.checked)} /> {displayName(d.name)}</label>
                {#if d.is_group}<span class="meta tag">{t('admin.groups.is_group')}</span>{/if}
              </div>
            {:else}
              <span class="device">{displayName(d.name)}{#if d.is_group}<span class="meta tag">{t('admin.groups.is_group')}</span>{/if}</span>
              {#each d.options as c (c.id)}
                <div class="item cap"><label><input type="checkbox" disabled={blocked(c)} checked={selectedSet.has(c.id)} onchange={(e) => toggle(c.id, e.currentTarget.checked)} /> {c.name}</label></div>
              {/each}
            {/if}
          {/each}
        </section>
      {/each}
    </div>
    <p class="meta hits" aria-live="polite">
      {#if hits === 0}
        {t('admin.groups.no_hits')}
        {#if filtered}<button type="button" class="link" onclick={reset}>{t('admin.groups.reset_filters')}</button>{/if}
      {:else}
        {hits === 1 ? t('admin.groups.hits_one') : t('admin.groups.hits', { count: hits })}
      {/if}
    </p>
  {/if}
</div>

<style>
  .picker {
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
    container-type: inline-size;
    min-width: 0;
  }
  .chosen-head {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: var(--space-2);
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-1);
    margin-block-start: var(--space-2);
  }
  .chip {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
    min-height: 0;
    padding: 0.15rem 0.6rem;
    border-radius: 999px;
    font-size: var(--font-size-s);
    max-width: 100%;
    overflow-wrap: anywhere;
    text-align: start;
  }
  .chip.unknown {
    font-style: italic;
  }
  .link {
    background: none;
    border: 0;
    padding: 0;
    min-height: 0;
    color: var(--color-accent, inherit);
    text-decoration: underline;
    font-size: var(--font-size-s);
    cursor: pointer;
  }
  .filters {
    display: grid;
    grid-template-columns: 2fr 1fr 1fr auto;
    gap: var(--space-2);
    align-items: center;
  }
  .filters :is(input:not([type='checkbox']), select) {
    min-width: 0;
    width: 100%;
    box-sizing: border-box;
  }
  .only {
    display: inline-flex;
    align-items: center;
    gap: var(--space-1);
    white-space: nowrap;
  }
  @container (max-width: 30rem) {
    .filters {
      grid-template-columns: 1fr;
    }
  }
  .list {
    max-height: min(28rem, 50vh);
    overflow-y: auto;
    overflow-x: hidden;
    border: 1px solid var(--color-border-subtle);
    border-radius: var(--radius-m, 0.5rem);
    padding: 0 var(--space-3) var(--space-2);
  }
  .room header {
    position: sticky;
    top: 0;
    z-index: 1;
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: var(--space-2);
    padding: var(--space-2) 0;
    background: var(--color-surface-raised);
    border-bottom: 1px solid var(--color-border-subtle);
  }
  .room h3 {
    margin: 0;
    font-size: var(--font-size-s);
    flex: 1 1 auto;
  }
  .item {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    padding-block: var(--space-1);
  }
  .item label {
    min-width: 0;
    overflow-wrap: anywhere;
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
  }
  .device {
    display: block;
    font-size: var(--font-size-s);
    font-weight: 600;
    overflow-wrap: anywhere;
    margin-block-start: var(--space-2);
  }
  .cap {
    padding-inline-start: var(--space-4);
  }
  .tag {
    margin-inline-start: var(--space-2);
  }
  .item .tag {
    margin: 0;
  }
  .hits {
    margin: 0;
  }
</style>
