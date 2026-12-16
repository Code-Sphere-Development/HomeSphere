<script lang="ts">
  import { t } from '$lib/i18n';
  import { filterMemberChoices, groupChoicesByRoom, kindsKey, type MemberDevice, type MemberKind, type MemberOption } from '$lib/admin/groupmembers';
  import { stripRoom } from '$lib/widgets/room-name';

  /**
   * Picks the members of a group from the choices of its kinds: a search over
   * the full width, the count of what is listed, a switch "only selected" and
   * the choices by room, each room with a checkbox for all of its visible
   * entries. Works on the capability ids in `selected`.
   */
  let { choices, kinds, selected = $bindable() }: { choices: MemberDevice[]; kinds: MemberKind[]; selected: string[] } = $props();

  const uid = `gmp-${Math.random().toString(36).slice(2)}`;
  let query = $state('');
  let onlySelected = $state(false);

  const key = $derived(kindsKey(kinds));
  const selectedSet = $derived(new Set(selected));
  // The kinds of the group decide what is offered at all; a search and "only selected" narrow it further.
  const ofKind = $derived(filterMemberChoices(choices, { query: '', kinds, onlySelected: false, selected: selectedSet }));
  const visible = $derived(filterMemberChoices(choices, { query, kinds, onlySelected, selected: selectedSet }));
  const rooms = $derived(groupChoicesByRoom(visible));
  const hits = $derived(visible.reduce((n, d) => n + d.options.length, 0));
  const filtered = $derived(query.trim() !== '' || onlySelected);
  const noun = (count: number) => t(`admin.groups.noun.${key}_${count === 1 ? 'one' : 'other'}`);
  const roomLabel = (name: string) => name || t('devices.no_area');
  const idsOf = (r: { devices: MemberDevice[] }) => r.devices.flatMap((d) => d.options.map((o) => o.id));
  const entryName = (d: MemberDevice, o: { name: string }) => {
    const base = stripRoom(d.name, d.area_name);
    return o.name ? `${base} · ${o.name}` : base;
  };
  const fullName = (d: MemberDevice, o: { name: string }) => (o.name ? `${d.name} · ${o.name}` : d.name);
  // The line under the name: the integration, or for a group how many members it has.
  const subline = (d: MemberDevice, o: MemberOption) => {
    const n = o.members ?? 0;
    return d.is_group ? t(n === 1 ? 'admin.groups.group_member_one' : 'admin.groups.group_members', { count: n }) : d.integration;
  };

  function toggle(id: string, on: boolean) {
    selected = on ? [...new Set([...selected, id])] : selected.filter((m) => m !== id);
  }
  function setRoom(r: { devices: MemberDevice[] }, on: boolean) {
    const ids = idsOf(r);
    selected = on ? [...new Set([...selected, ...ids])] : selected.filter((m) => !ids.includes(m));
  }
  function reset() {
    query = '';
    onlySelected = false;
  }
</script>

<div class="pane">
  <input type="search" class="search" bind:value={query} onkeydown={(e) => e.key === 'Enter' && e.preventDefault()} placeholder={t(`admin.groups.search_${key}`)} aria-label={t(`admin.groups.search_${key}`)} />
  <div class="status">
    <span class="meta" aria-live="polite">
      {#if hits === 0}
        {t('admin.groups.no_hits')}
        {#if filtered}<button type="button" class="link" onclick={reset}>{t('admin.groups.reset_filters')}</button>{/if}
      {:else}
        {t(rooms.length === 1 ? 'admin.groups.hits_one_room' : 'admin.groups.hits', { count: hits, what: noun(hits), rooms: rooms.length })}
      {/if}
    </span>
    <label class="only"><input type="checkbox" bind:checked={onlySelected} /> {t('admin.groups.only_selected')}</label>
  </div>

  {#if ofKind.length === 0}
    <p class="meta">{t('admin.groups.no_choices')}</p>
  {:else}
    <div class="list">
      {#each rooms as r (r.area_id ?? '')}
        {@const ids = idsOf(r)}
        {@const chosen = ids.filter((i) => selectedSet.has(i)).length}
        {@const room = roomLabel(r.area_name)}
        {@const rid = `${uid}-room-${r.area_id ?? 'none'}`}
        <div class="room" role="group" aria-labelledby={rid}>
          <div class="head">
            <input
              type="checkbox"
              id={`${rid}-all`}
              aria-label={r.area_id ? t('admin.groups.select_room', { what: noun(2), room }) : t('admin.groups.select_room_none', { what: noun(2) })}
              checked={chosen === ids.length}
              indeterminate={chosen > 0 && chosen < ids.length}
              onchange={(e) => setRoom(r, e.currentTarget.checked)}
            />
            <label id={rid} for={`${rid}-all`}>{room}</label>
            <span class="meta count">{t('admin.groups.room_count', { selected: chosen, total: ids.length })}</span>
          </div>
          {#each r.devices as d (d.id)}
            {#each d.options as o (o.id)}
              {@const nid = `${uid}-n-${o.id}`}
              <label class="item">
                <input type="checkbox" aria-labelledby={nid} aria-describedby={`${nid}-s`} checked={selectedSet.has(o.id)} onchange={(e) => toggle(o.id, e.currentTarget.checked)} />
                <span class="text">
                  <span class="name" id={nid} title={fullName(d, o)}>{entryName(d, o)}</span>
                  <span class="sub" id={`${nid}-s`}>{subline(d, o)}</span>
                </span>
              </label>
            {/each}
          {/each}
        </div>
      {/each}
    </div>
  {/if}
</div>

<style>
  .pane {
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
    min-width: 0;
    min-height: 0;
    flex: 1 1 auto;
  }
  .search {
    width: 100%;
    box-sizing: border-box;
  }
  .status {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2) var(--space-3);
  }
  .only {
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
    min-height: 2.75rem;
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
    cursor: pointer;
  }
  .link {
    background: none;
    border: 0;
    padding: 0 var(--space-1);
    min-height: 2.75rem;
    color: var(--color-accent);
    text-decoration: underline;
    font-size: var(--font-size-s);
    font-weight: 600;
  }
  .list {
    flex: 1 1 auto;
    min-height: 0;
    overflow-y: auto;
    overflow-x: hidden;
    overscroll-behavior: contain;
    border: 1px solid var(--color-border-subtle);
    border-radius: var(--radius-m);
    background: var(--color-surface-raised);
  }
  .head {
    position: sticky;
    top: 0;
    z-index: 1;
    display: flex;
    align-items: center;
    gap: var(--space-3);
    min-height: 2.75rem;
    padding: 0 var(--space-3);
    background: var(--color-surface);
    border-bottom: 1px solid var(--color-border-subtle);
  }
  .room + .room .head {
    border-top: 1px solid var(--color-border-subtle);
  }
  .head label {
    flex: 1 1 auto;
    min-width: 0;
    font-size: var(--font-size-s);
    font-weight: 700;
    overflow-wrap: anywhere;
    cursor: pointer;
    padding-block: var(--space-2);
  }
  .count {
    flex: none;
  }
  .item {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    min-height: 2.75rem;
    padding: 0 var(--space-3);
    cursor: pointer;
  }
  .item + .item {
    border-top: 1px solid var(--color-border-subtle);
  }
  .item:hover {
    background: var(--color-surface);
  }
  .text {
    display: grid;
    min-width: 0;
  }
  .name {
    overflow-wrap: anywhere;
  }
  .sub {
    font-size: var(--font-size-xs);
    color: var(--color-text-muted);
  }
  .sub:empty {
    display: none;
  }
  /* One column: the dialog scrolls as a whole, the list is as long as it is. */
  @container gdlg (max-width: 42rem) {
    .list {
      overflow: visible;
      flex: none;
    }
  }
</style>
