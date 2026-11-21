<script lang="ts">
  import { page } from '$app/state';
  import { ApiError } from '$lib/api';
  import { loadDashboard, type Dashboard, type Layout } from '$lib/dashboards';
  import { loadDevices, type Device } from '$lib/devices';
  import { errorMessage } from '$lib/errors';
  import { t } from '$lib/i18n';
  import { app, formFactor } from '$lib/stores/app';
  import type { FormFactor } from '$lib/formfactor';
  import { onAccessChanged, onDeviceChanged, onReconnected } from '$lib/ws';
  import Grid from '$lib/components/dashboard/Grid.svelte';
  import EditMode from '$lib/components/editor/EditMode.svelte';

  let dashboard = $state<Dashboard | null>(null);
  let layout = $state<Layout | null>(null);
  let inheritedFrom = $state<FormFactor | null>(null);
  // The form factor the layout was loaded for (the grid follows it, not a newer one still loading).
  let layoutFor = $state<FormFactor>('desktop');
  let devices = $state<Device[]>([]);
  let error = $state('');
  let notFound = $state(false);
  let seq = 0;

  const slug = $derived(page.params.slug ?? '');
  // Editing is for admins only (the core refuses the layout routes to anyone else, too).
  const kiosk = $derived($app.me?.client?.kiosk === true);
  const isAdmin = $derived($app.me?.is_admin === true && !kiosk); // no edit button in kiosk mode
  let editing = $state(false);

  async function load(s: string, ff: typeof $formFactor) {
    const my = ++seq;
    error = '';
    try {
      const [d, devs] = await Promise.all([loadDashboard(s, ff), loadDevices()]);
      if (my !== seq) return; // a newer load is under way
      dashboard = d.dashboard;
      layout = d.layout;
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
      } else error = errorMessage(e);
    }
  }

  $effect(() => {
    void load(slug, $formFactor);
  });

  // Another dashboard: not in edit mode (the editor asked before leaving).
  $effect(() => {
    void slug;
    editing = false;
  });

  $effect(() => {
    const reload = () => void load(slug, $formFactor);
    const offs = [onAccessChanged(reload), onReconnected(reload), onDeviceChanged(reload)];
    return () => offs.forEach((off) => off());
  });
</script>

<svelte:head><title>{dashboard?.title ?? t('common.app_name')}</title></svelte:head>

{#if notFound}
  <h1 class="page-title">{t('dashboard.not_found_title')}</h1>
  <p>{t('dashboard.not_found')}</p>
  <p><a href="/devices">{t('nav.devices')}</a></p>
{:else if layout && dashboard}
  <div class="head">
    {#if !kiosk}<h1 class="page-title">{dashboard.title}</h1>{/if}
    {#if isAdmin && !editing}
      <button type="button" class="secondary" onclick={() => (editing = true)}>{t('editor.edit')}</button>
    {/if}
  </div>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if editing && isAdmin}
    {#key `${dashboard.id}:${dashboard.template}`}
      <EditMode
        {dashboard}
        {devices}
        formFactor={layoutFor}
        onclose={(saved) => {
          editing = false;
          if (saved) void load(slug, $formFactor);
        }}
        onconverted={(d) => {
          dashboard = d;
          void load(slug, $formFactor);
        }}
      />
    {/key}
  {:else}
    <!-- Grid subscribes the live states of exactly the capabilities it shows. -->
    <Grid {layout} fit={kiosk || layout.fit} formFactor={layoutFor} {inheritedFrom} {devices} dashboardId={dashboard.id} />
  {/if}
{:else if error}
  <p class="error" role="alert">{error}</p>
  <button onclick={() => load(slug, $formFactor)}>{t('common.retry')}</button>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}

<style>
  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    justify-content: space-between;
    gap: var(--space-2);
  }
</style>
