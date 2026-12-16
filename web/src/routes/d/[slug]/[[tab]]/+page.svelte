<script lang="ts">
  import { setContext } from 'svelte';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { ApiError } from '$lib/api';
  import { loadDashboard, type Dashboard, type Layout, type LayoutTab, type Tab } from '$lib/dashboards';
  import { loadDevices, type Device } from '$lib/devices';
  import { errorMessage } from '$lib/errors';
  import { t } from '$lib/i18n';
  import { app, formFactor } from '$lib/stores/app';
  import type { FormFactor } from '$lib/formfactor';
  import { desktopMinCells, needsWidening, observeContentSize, type ContentSize } from '$lib/layout/narrow';
  import { onAccessChanged, onDeviceChanged, onReconnected, onTasksChanged } from '$lib/ws';
  import DashboardHeader from '$lib/components/dashboard/DashboardHeader.svelte';
  import Grid from '$lib/components/dashboard/Grid.svelte';
  import LightsOffNotice from '$lib/components/dashboard/LightsOffNotice.svelte';
  import Subheader from '$lib/components/dashboard/Subheader.svelte';
  import DashboardSettings from '$lib/components/editor/DashboardSettings.svelte';
  import EditMode from '$lib/components/editor/EditMode.svelte';
  import EmptyState from '$lib/components/EmptyState.svelte';
  import LightSuggestions from '$lib/components/dashboard/LightSuggestions.svelte';
  import LinkButton from '$lib/components/LinkButton.svelte';
  import { DETAIL_HISTORY_CONTEXT, historyOffIds, type DetailHistoryLookup } from '$lib/widgets/detail-history';
  import { mdiDevices, mdiLightbulbOutline, mdiSofaOutline, mdiWindowShutter } from '@mdi/js';

  let dashboard = $state<Dashboard | null>(null);
  let layout = $state<Layout | null>(null);
  let tabs = $state<Tab[]>([]);
  let inheritedFrom = $state<FormFactor | null>(null);
  // The form factor the layout was loaded for (the grid follows it, not a newer one still loading).
  let layoutFor = $state<FormFactor>('desktop');
  let devices = $state<Device[]>([]);
  let error = $state('');
  let notFound = $state(false);
  let seq = 0;

  const slug = $derived(page.params.slug ?? '');
  // /d/<slug> opens the first tab; an unknown tab id shows the first tab, too (no error).
  const tabParam = $derived(page.params.tab ?? '');
  // No tab list at all (should not happen: the core always sends at least main) falls back to the
  // layout's first tab, or main, instead of "loading" forever.
  const activeTab = $derived(
    tabs.find((x) => x.id === tabParam) ?? tabs[0] ?? (layout ? { id: layout.tabs[0]?.id ?? 'main', title: '', icon: '' } : undefined)
  );
  // The content of the shown tab (a tab the layout has no content for is empty).
  const content = $derived.by((): LayoutTab | undefined => {
    if (!layout || !activeTab) return undefined;
    return layout.tabs.find((x) => x.id === activeTab.id) ?? { id: activeTab.id, subheader: [], sections: [] };
  });
  // The details dialog of a sensor shows its history unless a widget showing it has the option off.
  const historyOff = $derived(
    content ? historyOffIds([...content.subheader, ...content.sections.flatMap((x) => x.widgets)], devices) : new Set<string>()
  );
  setContext<DetailHistoryLookup>(DETAIL_HISTORY_CONTEXT, (capId) => !historyOff.has(capId));
  // Editing is for admins only (the core refuses the layout routes to anyone else, too).
  const kiosk = $derived($app.me?.client?.kiosk === true);
  const isAdmin = $derived($app.me?.is_admin === true && !kiosk); // no edit button in kiosk mode
  let editing = $state(false);
  let settingsOpen = $state(false);
  // Desktop in the view with a content area (beside an open sidebar, e.g. iPad in landscape) too narrow for
  // 2-cell tiles: the cell count they need then (else 0). If the desktop layout has tiles that narrow, the
  // tablet layout of the dashboard is shown instead (see load). Editing always works on the device's own layout.
  let contentSize = $state<ContentSize>({ gridPx: 0, gapPx: 0, remPx: 16 });
  const narrowCells = $derived(
    $formFactor === 'desktop' && !editing ? desktopMinCells(contentSize.gridPx, contentSize.gapPx, contentSize.remPx) : 0
  );
  $effect(() => observeContentSize((s) => (contentSize = s)));
  // The url of an image that failed to load: the page then shows no
  // background (a dim layer and light text over the plain page colour would
  // be unreadable). A new url (?v=) tries again.
  let failedImage = $state<string | null>(null);
  // The background of the dashboard (an image only with its url).
  const background = $derived.by(() => {
    const b = dashboard?.background;
    if (b?.kind === 'preset') return b;
    if (b?.kind === 'image' && b.url && b.url !== failedImage) return b;
    return null;
  });

  async function load(s: string, device: typeof $formFactor, narrow: number) {
    const my = ++seq;
    error = '';
    try {
      let ff = device;
      let [d, devs] = await Promise.all([loadDashboard(s, ff), loadDevices()]);
      if (my !== seq) return; // a newer load is under way
      // A desktop layout whose tiles are too narrow for this content area would have to be rebuilt: show the tablet one.
      if (ff === 'desktop' && narrow > 2 && needsWidening(d.layout.tabs.flatMap((x) => x.sections), 12, narrow)) {
        ff = 'tablet';
        d = await loadDashboard(s, ff);
      }
      if (my !== seq) return; // a newer load is under way
      dashboard = d.dashboard;
      // An unchanged layout is kept: its widgets (and what they show) stay.
      if (JSON.stringify(d.layout) !== JSON.stringify(layout)) layout = d.layout;
      if (JSON.stringify(d.tabs) !== JSON.stringify(tabs)) tabs = d.tabs;
      inheritedFrom = d.inherited_from;
      layoutFor = ff;
      devices = devs;
      notFound = false;
    } catch (e) {
      if (my !== seq) return;
      notFound = e instanceof ApiError && e.status === 404;
      if (notFound) {
        dashboard = null;
        layout = null;
        tabs = [];
      } else error = errorMessage(e);
    }
  }

  $effect(() => {
    void load(slug, $formFactor, narrowCells);
  });

  // Another dashboard: not in edit mode (the editor asked before leaving).
  $effect(() => {
    void slug;
    editing = false;
    settingsOpen = false;
  });

  $effect(() => {
    const reload = () => void load(slug, $formFactor, narrowCells);
    const offs = [onAccessChanged(reload), onReconnected(reload), onDeviceChanged(reload)];
    return () => offs.forEach((off) => off());
  });

  // The Aufgaben dashboard is made of the viewer's task lists: a list
  // added, renamed or given recurring tasks changes it.
  $effect(() => {
    if (dashboard?.template !== 'todo') return;
    return onTasksChanged(() => void load(slug, $formFactor, narrowCells));
  });
</script>

<svelte:head><title>{dashboard?.title ?? t('common.app_name')}</title></svelte:head>

{#if notFound}
  <h1 class="page-title">{t('dashboard.not_found_title')}</h1>
  <p>{t('dashboard.not_found')}</p>
  <p><a href="/devices">{t('nav.devices')}</a></p>
{:else if layout && dashboard && activeTab && content}
  <!-- The background sits behind the whole content area, out of the flow (the
       grid's fit measures its real top, which this layer must not move). -->
  {#if background?.kind === 'preset'}
    <div class="dash-bg" class:kiosk aria-hidden="true" style="background: var(--dash-bg-{background.preset})"></div>
  {:else if background?.kind === 'image'}
    <div class="dash-bg image" class:kiosk aria-hidden="true">
      <img src={background.url} alt="" onerror={() => (failedImage = background.url ?? null)} />
      <div class="dim" style:opacity={background.dim / 100}></div>
    </div>
  {/if}
  <!-- Kiosk: no title (and no edit button), but the tab bar stays: a wall tablet must switch tabs.
       While editing, the editor shows its own tab bar (the links would leave edit mode). -->
  <DashboardHeader
    title={kiosk ? null : dashboard.title}
    {slug}
    tabs={editing ? [] : tabs}
    current={activeTab.id}
    actions={isAdmin && !editing && dashboard.template === null ? editAction : undefined}
    onsettings={isAdmin && editing && dashboard.template === null ? () => (settingsOpen = true) : undefined}
  />
  {#if settingsOpen && isAdmin && dashboard.template === null}
    <DashboardSettings
      {dashboard}
      onclose={(changed) => {
        settingsOpen = false;
        if (changed) void load(slug, $formFactor, narrowCells);
      }}
    />
  {/if}
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if editing && isAdmin && dashboard.template === null}
    {#key `${dashboard.id}:${dashboard.template}`}
      <EditMode
        {dashboard}
        {devices}
        formFactor={$formFactor}
        tab={activeTab.id}
        onclose={(saved, tabId) => {
          editing = false;
          if (saved) void load(slug, $formFactor, narrowCells);
          // Back on the tab that was edited (it may have been added or moved meanwhile).
          if (tabId && tabId !== activeTab.id) void goto(`/d/${encodeURIComponent(slug)}/${encodeURIComponent(tabId)}`, { replace: true });
        }}
      />
    {/key}
  {:else}
    <Subheader subheader={content.subheader} {devices} formFactor={layoutFor} controls={!kiosk} />
    <!-- Grid subscribes the live states of exactly the capabilities it shows. -->
    <Grid
      tab={content}
      fit={kiosk || layout.fit}
      fillGaps={dashboard.fill_gaps !== false}
      formFactor={layoutFor}
      {inheritedFrom}
      {devices}
      dashboardId={dashboard.id}
      controls={!kiosk}
      labelNoArea={dashboard.template !== 'todo' && dashboard.template !== 'energy'}
      empty={dashboard.template === 'todo' ? todoEmpty : dashboard.template === 'energy' ? energyEmpty : genericEmpty}
    />
  {/if}
{:else if error}
  <p class="error" role="alert">{error}</p>
  <button onclick={() => load(slug, $formFactor, narrowCells)}>{t('common.retry')}</button>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

<LightsOffNotice />

<!-- Standard dashboards are converted under Verwaltung › Dashboards only. -->
{#snippet editAction()}
  <button type="button" class="secondary" onclick={() => (editing = true)}>{t('editor.edit')}</button>
{/snippet}

<!-- The Aufgaben dashboard without lists: nothing exists yet (an administrator sees every list). -->
{#snippet todoEmpty()}
  {#if $app.me?.is_admin}
    <p class="meta">{t('tasks.empty_admin')}</p>
    {#if !kiosk}<LinkButton href="/admin/tasks">{t('admin.tasks.create')}</LinkButton>{/if}
  {:else}
    <p class="meta">{t('tasks.empty')}</p>
  {/if}
{/snippet}

<!-- The Energie dashboard without power or energy sensors: say which devices provide them. -->
{#snippet energyEmpty()}
  <EmptyState icon={mdiDevices} title={t('dashboard.empty_by.energy.title')} text={t('dashboard.energy_empty')}>
    {#snippet actions()}
      {#if isAdmin}<LinkButton href="/admin/devices">{t('dashboard.energy_empty_admin')}</LinkButton>{/if}
    {/snippet}
  </EmptyState>
{/snippet}

<!-- Any other dashboard without visible content: what it would show; administrators get the next steps (never in kiosk mode). -->
{#snippet genericEmpty()}
  {@const key = dashboard?.template ?? ''}
  {@const known = ['lighting', 'media', 'security', 'climate', 'covers', 'calendar'].includes(key)}
  <EmptyState
    icon={key === 'lighting' ? mdiLightbulbOutline : key === 'covers' ? mdiWindowShutter : mdiSofaOutline}
    title={known ? t(`dashboard.empty_by.${key}.title`) : t('dashboard.empty_title')}
    text={known ? t(`dashboard.empty_by.${key}.text`) : t('dashboard.empty')}
  >
    {#snippet children()}
      {#if isAdmin && key === 'lighting'}<LightSuggestions ondone={() => void load(slug, $formFactor, narrowCells)} />{/if}
    {/snippet}
    {#snippet actions()}
      {#if isAdmin}
        <LinkButton href="/admin/geraete-dienste">{t('dashboard.empty_add_device')}</LinkButton>
        <LinkButton href="/admin/devices">{t('dashboard.empty_all_devices')}</LinkButton>
      {/if}
    {/snippet}
  </EmptyState>
{/snippet}

<style>
  /* No stacking context on main (it would trap dialogs below the sidebar and
     bottom bar): z-index -1 keeps the layer above the canvas colour and
     below the content. */
  .dash-bg {
    position: absolute;
    inset: 0;
    z-index: -1;
    overflow: hidden;
    pointer-events: none;
  }
  .dash-bg img {
    width: 100%;
    height: 100%;
    max-width: none;
    object-fit: cover;
    display: block;
  }
  .dim {
    position: absolute;
    inset: 0;
    background: #000;
  }
  /* Cards on a background: tiles and chips become half-transparent with a blur, so the
     picture or gradient shows through; text keeps its theme colour (the card stays opaque
     enough for >= 4.5:1: a photo gets the denser mix; gradients get transparency but no blur). Without a background nothing changes. */
  :global(main.content:has(> .dash-bg)) {
    --dash-card: color-mix(in srgb, var(--color-surface-raised) var(--dash-card-mix, 68%), transparent);
    --dash-card-inner: transparent;
  }
  /* A photo: a dense card (muted text stays >= 4.5:1 on any picture) and a light blur; not in kiosk mode (a wall tablet stays cheap to paint). */
  :global(main.content:has(> .dash-bg.image)) {
    --dash-card: color-mix(in srgb, var(--color-surface-raised) 92%, transparent);
    --dash-card-blur: blur(8px);
  }
  :global(main.content:has(> .dash-bg.image.kiosk)) {
    --dash-card-blur: none;
  }
  @media (prefers-reduced-transparency: reduce) {
    :global(main.content:has(> .dash-bg)),
    :global(main.content:has(> .dash-bg.image)),
    :global(main.content:has(> .dash-bg.image.kiosk)) {
      --dash-card: var(--color-surface-raised);
      --dash-card-inner: var(--color-surface-raised);
      --dash-card-blur: none;
    }
  }
  /* Text standing on a photo (title, tabs, section labels) gets a light
     colour with a shadow; tiles and chips keep their own surfaces. */
  :global(main.content:has(> .dash-bg.image) > .page-head .page-title),
  :global(main.content:has(> .dash-bg.image) > .tabs a[aria-current='page']),
  :global(main.content:has(> .dash-bg.image) section.section > h2) {
    color: #fff;
    text-shadow: 0 1px 3px rgb(0 0 0 / 0.65);
  }
  /* The other tabs stay dimmer and the current one keeps a white underline,
     so it stands out on any photo (not by colour alone). */
  :global(main.content:has(> .dash-bg.image) > .tabs a:not([aria-current='page'])) {
    color: rgb(255 255 255 / 0.72);
    text-shadow: 0 1px 3px rgb(0 0 0 / 0.65);
  }
  :global(main.content:has(> .dash-bg.image) > .tabs a[aria-current='page']) {
    border-bottom-color: #fff;
  }
  :global(main.content:has(> .dash-bg.image) > .tabs a:not([aria-current='page']):hover) {
    color: #fff;
  }
</style>
