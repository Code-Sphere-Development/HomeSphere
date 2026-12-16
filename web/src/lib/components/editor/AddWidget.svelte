<script lang="ts">
  import { mdiChevronLeft } from '@mdi/js';
  import { onDestroy, onMount, tick } from 'svelte';
  import type { Area, Device } from '$lib/devices';
  import type { Floor } from '$lib/floors';
  import type { FormFactor } from '$lib/formfactor';
  import { locale, t } from '$lib/i18n';
  import { createCapabilityWatcher } from '$lib/live';
  import '$lib/widgets/builtin';
  import { configuredTypes, ofTypes } from '$lib/widgets/display-types';
  import { boundCapabilities } from '$lib/widgets/host';
  import { getWidget, widgetRevision } from '$lib/widgets/registry';
  import Dialog from '../Dialog.svelte';
  import Icon from '../Icon.svelte';
  import AddPreview from './AddPreview.svelte';
  import {
    defaultCapability,
    deviceGroups,
    displayTypeName,
    draftOf,
    hasStyle,
    kindsFor,
    OVERVIEW_CATEGORIES,
    overviewDraft,
    overviewItems,
    searchGroups,
    searchOverviews,
    sizeSteps,
    type DeviceItem,
    type Draft,
    type Kind,
    type OverviewItem,
    type Shape,
    type SizeStep
  } from './adder';

  /**
   * "Add widget": pick on the left, see and adjust on the right. Tabs:
   * "Geräte" (one entry per device, listed by room: floor, then name, "Ohne
   * Raum" last; groups and rooms stand with them) and "Übersichten" (widgets
   * bound to nothing: weather, calendar, energy …). The right side shows the
   * real widget with the current states (AddPreview, which sends nothing),
   * the widget types that fit as picture tiles, shape and size, and which
   * values of a device to show. "Hinzufügen" adds and closes, "Hinzufügen und
   * weiter" adds and stays (search and position kept). What is added is the
   * same widget entry as always: type, binding, settings, size; the exact
   * size is dragged on the dashboard afterwards.
   *
   * Info chips of the subheader have no size, section or shape and are
   * limited in number: they keep their own, smaller dialog (ChipPalette).
   */
  let {
    devices,
    areas,
    floors = [],
    sections,
    sectionId = '',
    formFactor = 'desktop',
    cols = 12,
    background = '',
    onadd,
    oncancel
  }: {
    devices: Device[];
    areas: Area[];
    floors?: Floor[];
    /** The sections to add to (with the room each stands for). */
    sections: { id: string; title: string; area_id?: string }[];
    /** Preselected target section ("": a new section is created). */
    sectionId?: string;
    formFactor?: FormFactor;
    cols?: number;
    /** CSS background of the dashboard (the preview's canvas). */
    background?: string;
    /**
     * Adds the widget to the section; returns the id of the section it went
     * into (a new one is created for ""). `keepOpen`: the dialog stays.
     */
    onadd: (draft: Draft, label: string, sectionId: string, keepOpen: boolean) => string | void;
    oncancel: () => void;
  } = $props();

  type Tab = 'devices' | 'overviews';
  const uid = `aw-${Math.random().toString(36).slice(2, 8)}`;

  let tab = $state<Tab>('devices');
  let query = $state('');
  let selKey = $state<string | null>(null);
  /** Phone: which half is shown (the choice first, then preview and look). */
  let step = $state<'pick' | 'config'>('pick');
  let kindType = $state('');
  let capId = $state('');
  let valueTypes = $state<string[]>([]);
  let shape = $state<Shape>('default');
  let size = $state<SizeStep>('M');
  // svelte-ignore state_referenced_locally
  let target = $state(sectionId);
  let targetTouched = false;
  let message = $state('');
  let messageTimer: ReturnType<typeof setTimeout> | undefined;
  let searchEl = $state<HTMLInputElement>();

  const groups = $derived.by(() => {
    void $widgetRevision; // foreign widgets register once their scripts are loaded
    void $locale;
    return deviceGroups(devices, areas, floors);
  });
  const overviews = $derived.by(() => {
    void $widgetRevision;
    void $locale;
    return overviewItems();
  });
  const shownGroups = $derived(searchGroups(groups, query));
  const shownOverviews = $derived(searchOverviews(overviews, query));
  const visible = $derived<(DeviceItem | OverviewItem)[]>(tab === 'devices' ? shownGroups.flatMap((g) => g.items) : shownOverviews);

  const item = $derived<DeviceItem | OverviewItem | undefined>(
    selKey === null ? undefined : (groups.flatMap((g) => g.items).find((i) => i.key === selKey) ?? overviews.find((o) => o.key === selKey))
  );
  const deviceItem = $derived(item && 'kind' in item ? item : undefined);
  const kinds = $derived<Kind[]>(deviceItem ? kindsFor(deviceItem) : []);
  const kind = $derived(kinds.find((k) => k.type === kindType) ?? kinds[0]);
  const overview = $derived(item && !('kind' in item) ? item : undefined);
  const type = $derived(kind?.type ?? overview?.type ?? '');
  const entry = $derived(type ? getWidget(type) : undefined);
  const spec = $derived(entry?.spec);
  const steps = $derived(spec ? sizeSteps(spec, formFactor, cols) : {});
  const stepList = $derived((['S', 'M', 'L'] as SizeStep[]).filter((s) => steps[s]));
  const draft = $derived.by((): Draft | undefined => {
    if (!spec) return undefined;
    if (deviceItem && kind) return draftOf(deviceItem, { kind, capId, valueTypes, shape, step: size }, spec, formFactor, cols);
    if (overview) return overviewDraft(overview, spec, formFactor, cols, size, shape);
    return undefined;
  });
  const bound = $derived.by(() => {
    if (!draft || !spec) return [];
    // With the type: a widget such as the desk also reaches the other capabilities of its device (as on the dashboard).
    let b = boundCapabilities({ ...draft.ref, type: draft.type }, devices);
    if (spec.binding === 'device' && spec.displayTypes) b = ofTypes(b, configuredTypes(draft.config, spec.displayTypes));
    return b;
  });
  const targetSection = $derived(sections.find((s) => s.id === target));
  const room = $derived(targetSection?.area_id && targetSection.title ? { areaId: targetSection.area_id, title: targetSection.title } : null);

  /** The name of what is added, for the announcements: the device, with the value when it is not the main one. */
  const addedName = $derived.by(() => {
    if (overview) return overview.title;
    if (!deviceItem) return '';
    const c = kind?.binding === 'capability' ? deviceItem.caps.find((x) => x.id === capId) : undefined;
    const many = deviceItem.caps.length > 1 && c && c.name;
    return many ? `${deviceItem.label}: ${c.name}` : deviceItem.label;
  });
  const title = $derived(deviceItem ? deviceItem.short : (overview?.title ?? ''));

  // Live states of what the preview shows (ref-counted: the dashboard behind keeps its own).
  const watcher = createCapabilityWatcher();
  $effect(() => watcher.set(bound.map((b) => b.cap.id)));
  onDestroy(() => {
    watcher.stop();
    clearTimeout(messageTimer);
  });

  onMount(() => {
    // Not on a phone: the keyboard would cover the dialog before anything is seen.
    if (typeof window !== 'undefined' && window.matchMedia?.('(max-width: 600px)').matches) return;
    const id = setTimeout(() => searchEl?.focus(), 0);
    return () => clearTimeout(id);
  });

  function select(next: DeviceItem | OverviewItem) {
    selKey = next.key;
    step = 'config';
    shape = 'default';
    size = 'M';
    if ('kind' in next) {
      const ks = kindsFor(next);
      kindType = ks[0]?.type ?? '';
      if (ks[0]) {
        capId = defaultCapability(next, ks[0]);
        valueTypes = [...ks[0].valueTypes];
      }
      // A room section of the device's room is the natural target (only when it is one).
      const areaId = next.device?.area?.id ?? next.areaId;
      const rooms = areaId ? sections.filter((s) => s.area_id === areaId) : [];
      if (!targetTouched && rooms.length === 1) target = rooms[0].id;
    } else {
      kindType = '';
    }
  }

  function pickKind(k: Kind) {
    kindType = k.type;
    if (deviceItem) {
      if (!k.caps.some((c) => c.id === capId)) capId = defaultCapability(deviceItem, k);
      valueTypes = [...k.valueTypes];
    }
    const sp = getWidget(k.type)?.spec;
    if (!sp || !hasStyle(sp)) shape = 'default';
    if (!sizeSteps(sp!, formFactor, cols)[size]) size = 'M';
  }

  /** Takes a value in or out; the last one stays (false then). */
  function toggleValue(vt: string, on: boolean): boolean {
    const next = on ? [...valueTypes, vt] : valueTypes.filter((v) => v !== vt);
    if (next.length === 0) return false;
    valueTypes = next;
    return true;
  }

  function move(delta: number, to?: 'first' | 'last') {
    const list = visible;
    if (list.length === 0) return;
    const at = list.findIndex((i) => i.key === selKey);
    const i = to === 'first' ? 0 : to === 'last' ? list.length - 1 : Math.max(0, Math.min(list.length - 1, at < 0 ? (delta > 0 ? 0 : list.length - 1) : at + delta));
    select(list[i]);
    // The phone shows the choice first: moving with the keys only changes the highlight there.
    step = 'pick';
    void tick().then(() => document.getElementById(`${uid}-${list[i].key}`)?.scrollIntoView?.({ block: 'nearest' }));
  }

  function listKey(e: KeyboardEvent) {
    if (e.key === 'ArrowDown') move(1);
    else if (e.key === 'ArrowUp') move(-1);
    else if (e.key === 'Home') move(0, 'first');
    else if (e.key === 'End') move(0, 'last');
    else return;
    e.preventDefault();
  }

  const TABS: Tab[] = ['devices', 'overviews'];
  function tabKey(e: KeyboardEvent, i: number) {
    const n = e.key === 'ArrowRight' ? i + 1 : e.key === 'ArrowLeft' ? i - 1 : e.key === 'Home' ? 0 : e.key === 'End' ? TABS.length - 1 : -1;
    if (n < 0) return;
    e.preventDefault();
    const next = TABS[(n + TABS.length) % TABS.length];
    tab = next;
    void tick().then(() => document.getElementById(`${uid}-tab-${next}`)?.focus());
  }

  function add(keepOpen: boolean) {
    if (!draft || !item) return;
    const used = onadd(draft, addedName, target, keepOpen);
    if (typeof used === 'string') target = used;
    if (!keepOpen) return;
    message = '';
    void tick().then(() => (message = t('addwidget.added', { name: addedName })));
    clearTimeout(messageTimer);
    messageTimer = setTimeout(() => (message = ''), 5000);
  }

  const valueName = (c: { name: string; display_type: string }) => (c.name && c.name.trim() ? c.name.trim() : displayTypeName(c.display_type));
  const categoryTitle = (c: string) => t(`editor.palette.cat.${c}`);
  const overviewGroups = $derived(
    OVERVIEW_CATEGORIES.map((c) => ({ category: c, items: shownOverviews.filter((o) => o.category === c) })).filter((g) => g.items.length > 0)
  );
  const sizeLabel = (s: SizeStep) => t(`addwidget.size_${s.toLowerCase()}`);
  const cells = $derived(draft ? t('addwidget.size_cells', { w: draft.w, h: draft.h }) : '');
</script>

<Dialog title={t('editor.palette.title')} {oncancel} xwide closable fill>
  <div class="aw" class:config={step === 'config'}>
    <div class="sr" role="status" aria-live="polite">{message}</div>
    <div class="pick">
      <div class="tabs" role="tablist" aria-label={t('addwidget.tabs')}>
        {#each TABS as id, i (id)}
          <button
            type="button"
            role="tab"
            id="{uid}-tab-{id}"
            class="tab"
            aria-selected={tab === id}
            aria-controls="{uid}-panel"
            tabindex={tab === id ? 0 : -1}
            onclick={() => (tab = id)}
            onkeydown={(e) => tabKey(e, i)}>{t(`addwidget.tab_${id}`)}</button
          >
        {/each}
      </div>
      <label class="search">
        <span class="sr">{t('editor.palette.search')}</span>
        <input
          type="search"
          bind:this={searchEl}
          bind:value={query}
          placeholder={tab === 'devices' ? t('addwidget.search_devices') : t('addwidget.search_overviews')}
          autocomplete="off"
          aria-controls="{uid}-list"
          onkeydown={(e) => {
            if (e.key === 'ArrowDown' || e.key === 'ArrowUp') listKey(e);
          }}
        />
      </label>
      <div
        class="list"
        id="{uid}-panel"
        role="tabpanel"
        aria-labelledby="{uid}-tab-{tab}"
      >
        <div
          id="{uid}-list"
          class="listbox"
          role="listbox"
          tabindex="0"
          aria-label={tab === 'devices' ? t('addwidget.list_devices') : t('addwidget.list_overviews')}
          aria-activedescendant={selKey && visible.some((i) => i.key === selKey) ? `${uid}-${selKey}` : undefined}
          onkeydown={listKey}
        >
          {#if visible.length === 0}
            <p class="meta none" role="presentation">{t('editor.palette.none')}</p>
          {:else if tab === 'devices'}
            {#each shownGroups as g (g.key)}
              <div role="group" aria-label={g.floor ? `${g.name || t('dashboard.no_area')}, ${g.floor}` : g.name || t('dashboard.no_area')} class="room">
                <div class="sec" id="{uid}-{g.key}">
                  {g.name || t('dashboard.no_area')}{#if g.floor}<span class="floor">{g.floor}</span>{/if}
                </div>
                {#each g.items as i (i.key)}
                  <!-- svelte-ignore a11y_click_events_have_key_events (the listbox handles the keys) -->
                  <div
                    role="option"
                    id="{uid}-{i.key}"
                    class="it"
                    class:on={selKey === i.key}
                    aria-selected={selKey === i.key}
                    tabindex="-1"
                    title={i.label}
                    aria-label={i.kind === 'area' ? `${t('addwidget.whole_room')}: ${i.short}` : undefined}
                    onclick={() => select(i)}
                  >
                    <span class="ic" aria-hidden="true"><Icon path={i.icon} size="1.15em" /></span>
                    <span class="txt">
                      <span class="n">{i.kind === 'area' ? t('addwidget.whole_room', { room: i.short }) : i.short}</span>
                      <span class="s">{i.summary}</span>
                    </span>
                  </div>
                {/each}
              </div>
            {/each}
          {:else}
            {#each overviewGroups as g (g.category)}
              <div role="group" aria-labelledby="{uid}-cat-{g.category}" class="room">
                <div class="sec" id="{uid}-cat-{g.category}">{categoryTitle(g.category)}</div>
                {#each g.items as o (o.key)}
                  <!-- svelte-ignore a11y_click_events_have_key_events (the listbox handles the keys) -->
                  <div
                    role="option"
                    id="{uid}-{o.key}"
                    class="it"
                    class:on={selKey === o.key}
                    aria-selected={selKey === o.key}
                    tabindex="-1"
                    onclick={() => select(o)}
                  >
                    <span class="ic" aria-hidden="true"><Icon path={o.icon} size="1.15em" /></span>
                    <span class="txt">
                      <span class="n">{o.title}</span>
                      {#if o.description}<span class="s">{o.description}</span>{/if}
                    </span>
                  </div>
                {/each}
              </div>
            {/each}
          {/if}
        </div>
      </div>
    </div>

    <div class="detail">
      <button type="button" class="back secondary" onclick={() => (step = 'pick')}>
        <Icon path={mdiChevronLeft} size="1.2em" />{t('addwidget.back')}
      </button>
      {#if entry && spec && draft}
        <h3 class="what" title={deviceItem?.label ?? overview?.title}>{title}</h3>
        <div class="block">
          <div class="head">{t('addwidget.preview')}</div>
          <AddPreview
            {entry}
            {draft}
            {bound}
            {formFactor}
            {room}
            {background}
            label={t('addwidget.preview_label', { name: addedName, kind: spec.title[$locale] ?? spec.type, cells })}
          />
          <p class="meta note">{t('addwidget.preview_note')}</p>
        </div>

        {#if kinds.length > 0}
          <fieldset class="block">
            <legend class="head">{t('addwidget.display')}</legend>
            <div class="kinds">
              {#each kinds as k (k.type)}
                <label class="kind" class:on={kind?.type === k.type}>
                  <input type="radio" name="{uid}-kind" value={k.type} checked={kind?.type === k.type} onchange={() => pickKind(k)} />
                  <Icon path={k.icon} size="1.4em" />
                  <span class="kn">{k.title}</span>
                  {#if k.suggested}<span class="tagline">{t('addwidget.suggested')}</span>{/if}
                </label>
              {/each}
            </div>
          </fieldset>
        {/if}

        {#if (spec && hasStyle(spec)) || stepList.length > 1}
          <div class="block opts">
            {#if hasStyle(spec)}
              <fieldset class="opt">
                <legend class="head">{t('addwidget.shape')}</legend>
                <div class="seg">
                  {#each ['default', 'pill'] as s (s)}
                    <label class:on={shape === s}>
                      <input type="radio" name="{uid}-shape" value={s} checked={shape === s} onchange={() => (shape = s as Shape)} />
                      <span>{t(`addwidget.shape_${s}`)}</span>
                    </label>
                  {/each}
                </div>
              </fieldset>
            {/if}
            {#if stepList.length > 1}
              <fieldset class="opt">
                <legend class="head">{t('addwidget.size')}</legend>
                <div class="seg">
                  {#each stepList as s (s)}
                    <label class:on={size === s}>
                      <input type="radio" name="{uid}-size" value={s} checked={size === s} onchange={() => (size = s)} />
                      <span>{sizeLabel(s)}</span>
                    </label>
                  {/each}
                </div>
              </fieldset>
            {/if}
            <p class="meta note grow">{t('addwidget.size_hint', { cells })}</p>
          </div>
        {:else}
          <p class="meta note">{t('addwidget.size_fixed', { cells })}</p>
        {/if}

        {#if deviceItem && kind && kind.binding === 'capability'}
          <fieldset class="block">
            <legend class="head">{t('addwidget.values')}</legend>
            {#if kind.caps.length > 1}
              <div class="values" role="radiogroup" aria-label={t('addwidget.values')}>
                {#each kind.caps as c (c.id)}
                  <label class="val" class:on={capId === c.id}>
                    <input type="radio" name="{uid}-cap" value={c.id} checked={capId === c.id} onchange={() => (capId = c.id)} />
                    <span>{valueName(c)}</span>
                  </label>
                {/each}
              </div>
              <p class="meta note">{t('addwidget.values_one_hint')}</p>
            {:else}
              <div class="values">
                <span class="val on only"><span>{valueName(kind.caps[0])}</span></span>
              </div>
              <p class="meta note">{deviceItem.caps.length > 1 ? t('addwidget.values_fit_one') : t('addwidget.values_single')}</p>
            {/if}
          </fieldset>
        {:else if deviceItem && kind && kind.binding === 'device' && kind.valueTypes.length > 0}
          <fieldset class="block">
            <legend class="head">{t('addwidget.values')}</legend>
            <div class="values">
              {#each kind.valueTypes as vt (vt)}
                <label class="val" class:on={valueTypes.includes(vt)}>
                  <input type="checkbox" checked={valueTypes.includes(vt)} onchange={(e) => {
                      if (!toggleValue(vt, e.currentTarget.checked)) e.currentTarget.checked = true;
                    }}
                  />
                  <span>{displayTypeName(vt)}</span>
                </label>
              {/each}
            </div>
            <p class="meta note">{t('addwidget.values_many_hint')}</p>
          </fieldset>
        {/if}
      {:else}
        <p class="meta empty">{t('addwidget.pick_first')}</p>
      {/if}
    </div>
  </div>

  {#snippet footer()}
    <div class="bar" class:picking={step === 'pick'}>
      <label class="target">
        <span>{t('addwidget.section')}</span>
        <select
          bind:value={target}
          onchange={() => (targetTouched = true)}
        >
          {#each sections as s (s.id)}
            <option value={s.id}>{s.title || t('editor.section_untitled')}</option>
          {/each}
          {#if sections.length === 0 || !sections.some((s) => s.id === target)}<option value={target}>{t('editor.palette.new_section')}</option>{/if}
        </select>
      </label>
      {#if message}<span class="done meta" aria-hidden="true">✓ {message}</span>{/if}
      <span class="buttons">
        <button type="button" class="secondary cancel" onclick={oncancel}>{t('common.cancel')}</button>
        <button type="button" class="secondary more" disabled={!draft} onclick={() => add(true)}>{t('addwidget.add_more')}</button>
        <button type="button" class="primary" disabled={!draft} onclick={() => add(false)}>{t('addwidget.add')}</button>
      </span>
    </div>
  {/snippet}
</Dialog>

<style>
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
  .aw {
    display: grid;
    grid-template-columns: minmax(15rem, 1fr) minmax(19rem, 1.3fr);
    height: 100%;
    min-height: 0;
  }
  .pick,
  .detail {
    min-height: 0;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .pick {
    padding: var(--space-4) var(--space-4) 0 var(--space-5);
    gap: var(--space-3);
  }
  .detail {
    overflow-y: auto;
    overscroll-behavior: contain;
    padding: var(--space-4) var(--space-5);
    gap: var(--space-4);
    background: var(--color-surface);
    border-left: 1px solid var(--color-border-subtle);
  }
  .detail > * {
    flex: none;
  }
  .tabs {
    display: flex;
    gap: var(--space-1);
  }
  .tab {
    min-height: 2.75rem;
    padding: 0 var(--space-4);
    border-radius: 999px;
    background: transparent;
    border-color: transparent;
    box-shadow: none;
    color: var(--color-text-muted);
    font-weight: 600;
  }
  .tab[aria-selected='true'] {
    background: var(--color-accent-soft);
    color: var(--color-accent);
  }
  .search input {
    width: 100%;
    box-sizing: border-box;
    min-height: 2.75rem;
  }
  .list {
    flex: 1 1 auto;
    min-height: 0;
    overflow-y: auto;
    overscroll-behavior: contain;
    margin: 0 calc(-1 * var(--space-4)) 0 calc(-1 * var(--space-2));
    padding: 0 var(--space-4) var(--space-4) var(--space-2);
  }
  .listbox {
    outline: none;
    border-radius: var(--radius-m);
  }
  .listbox:focus-visible {
    box-shadow: 0 0 0 2px var(--color-accent);
  }
  .room + .room {
    margin-top: var(--space-2);
  }
  .sec {
    position: sticky;
    top: 0;
    z-index: 1;
    padding: var(--space-2) var(--space-2) var(--space-1);
    background: var(--color-surface-raised);
    font-size: var(--font-size-xs, 0.75rem);
    font-weight: 600;
    letter-spacing: 0.06em;
    text-transform: uppercase;
    color: var(--color-text-muted);
  }
  .floor {
    font-weight: 400;
    text-transform: none;
    letter-spacing: 0;
  }
  .floor::before {
    content: ' · ';
    white-space: pre;
  }
  .it {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    min-height: 2.75rem;
    padding: var(--space-2) var(--space-3);
    border-radius: var(--radius-m);
    border: 1px solid transparent;
    cursor: pointer;
  }
  .it:hover {
    background: var(--color-surface);
  }
  .it.on {
    background: var(--color-accent-soft);
    border-color: var(--color-accent);
  }
  .ic {
    flex: none;
    display: grid;
    place-items: center;
    width: 2rem;
    height: 2rem;
    border-radius: 50%;
    background: var(--color-surface-sunken);
    color: var(--color-text);
  }
  .txt {
    display: grid;
    min-width: 0;
  }
  .n {
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .s {
    font-size: var(--font-size-s);
    color: var(--color-text-muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .none {
    padding: var(--space-4) var(--space-2);
  }
  .what {
    margin: 0;
    font-size: var(--font-size-l, 1.1rem);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .block {
    display: grid;
    gap: var(--space-2);
    border: 0;
    padding: 0;
    margin: 0;
    min-width: 0;
  }
  .head {
    padding: 0;
    font-size: var(--font-size-xs, 0.75rem);
    font-weight: 600;
    letter-spacing: 0.06em;
    text-transform: uppercase;
    color: var(--color-text-muted);
  }
  .note {
    margin: 0;
    font-size: var(--font-size-s);
  }
  .empty {
    margin: auto;
    max-width: 18rem;
    text-align: center;
  }
  .kinds {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(6.25rem, 1fr));
    gap: var(--space-2);
  }
  .kind {
    position: relative;
    display: grid;
    justify-items: center;
    align-content: center;
    gap: 2px;
    min-height: 4.5rem;
    padding: var(--space-2);
    border-radius: var(--radius-m);
    background: var(--color-surface-raised);
    box-shadow: 0 0 0 1px var(--color-border);
    text-align: center;
    cursor: pointer;
    min-width: 0;
  }
  .kind.on {
    background: var(--color-accent-soft);
    box-shadow: 0 0 0 2px var(--color-accent);
    color: var(--color-accent);
  }
  .kind:has(input:focus-visible),
  .seg label:has(input:focus-visible),
  .val:has(input:focus-visible) {
    outline: 2px solid var(--color-accent);
    outline-offset: 2px;
  }
  .kn {
    font-size: var(--font-size-s);
    font-weight: 600;
    max-width: 100%;
    overflow-wrap: anywhere;
    line-height: 1.2;
  }
  .tagline {
    font-size: 0.7rem;
    color: var(--color-text-muted);
  }
  .kind input,
  .seg input,
  .val input[type='radio'] {
    position: absolute;
    opacity: 0;
    inset: 0;
    margin: 0;
    cursor: pointer;
  }
  .opts {
    grid-template-columns: repeat(auto-fit, minmax(10rem, max-content));
    align-items: end;
    column-gap: var(--space-4);
  }
  .opts .grow {
    grid-column: 1 / -1;
  }
  .opt {
    border: 0;
    padding: 0;
    margin: 0;
    display: grid;
    gap: var(--space-1);
    min-width: 0;
  }
  .seg {
    display: inline-grid;
    grid-auto-flow: column;
    grid-auto-columns: 1fr;
    border-radius: var(--radius-m);
    overflow: hidden;
    box-shadow: 0 0 0 1px var(--color-border);
  }
  .seg label {
    position: relative;
    display: grid;
    place-items: center;
    min-height: 2.75rem;
    min-width: 4.5rem;
    padding: 0 var(--space-3);
    background: var(--color-surface-raised);
    font-weight: 600;
    font-size: var(--font-size-s);
    cursor: pointer;
  }
  .seg label.on {
    background: var(--color-accent);
    color: var(--color-accent-text);
  }
  .values {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
  .val {
    position: relative;
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
    min-height: 2.75rem;
    padding: 0 var(--space-3);
    border-radius: var(--radius-m);
    background: var(--color-surface-raised);
    box-shadow: 0 0 0 1px var(--color-border);
    font-weight: 600;
    font-size: var(--font-size-s);
    cursor: pointer;
  }
  .val.on {
    background: var(--color-accent-soft);
    box-shadow: 0 0 0 2px var(--color-accent);
  }
  .val.only {
    cursor: default;
  }
  .val input[type='checkbox'] {
    width: 1.1rem;
    height: 1.1rem;
    margin: 0;
  }
  .back {
    display: none;
  }
  .bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2) var(--space-3);
    width: 100%;
  }
  .target {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    font-size: var(--font-size-s);
    min-width: 0;
  }
  .target select {
    min-height: 2.75rem;
    min-width: 0;
    max-width: 14rem;
  }
  .done {
    margin: 0;
    color: var(--color-ok, var(--color-text));
    font-weight: 600;
  }
  .buttons {
    margin-left: auto;
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
  .buttons button {
    min-height: 2.75rem;
  }

  /* Phone: the choice first; after it the preview and the look, with a way back. */
  @media (max-width: 600px) {
    .aw {
      grid-template-columns: minmax(0, 1fr);
    }
    .aw:not(.config) .detail,
    .aw.config .pick {
      display: none;
    }
    .pick {
      padding: var(--space-3) var(--space-4) 0;
    }
    .detail {
      border-left: 0;
      padding: var(--space-3) var(--space-4);
    }
    .back {
      display: inline-flex;
      align-items: center;
      align-self: start;
      min-height: 2.75rem;
      padding-inline: var(--space-2) var(--space-3);
    }
    /* Nothing chosen yet: only "Abbrechen". */
    .bar.picking .target,
    .bar.picking .more,
    .bar.picking .primary {
      display: none;
    }
    /* Once something is chosen the close button and "Zurück zur Auswahl" cancel: two add buttons share a row. */
    .bar:not(.picking) .cancel {
      display: none;
    }
    .bar .buttons {
      margin-left: 0;
      width: 100%;
      flex-wrap: nowrap;
    }
    .bar .buttons button {
      flex: 1 1 0;
      min-width: 0;
      padding-inline: var(--space-2);
    }
    .bar .target {
      width: 100%;
    }
    .bar .target select {
      flex: 1 1 auto;
      max-width: none;
    }
  }
</style>
