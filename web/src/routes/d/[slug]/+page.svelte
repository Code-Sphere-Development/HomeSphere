<script lang="ts">
  import { page } from '$app/state';
  import { ApiError } from '$lib/api';
  import { capabilityIndex, layoutCapabilityIds, loadDashboard, type Dashboard, type Layout } from '$lib/dashboards';
  import { loadDevices, type Device } from '$lib/devices';
  import { errorMessage } from '$lib/errors';
  import { loadHealth, type HealthReport } from '$lib/health';
  import { t } from '$lib/i18n';
  import { createCapabilityWatcher } from '$lib/live';
  import { formFactor } from '$lib/stores/app';
  import { onAccessChanged, onDeviceChanged, onReconnected } from '$lib/ws';
  import DashboardView from '$lib/components/DashboardView.svelte';

  let dashboard = $state<Dashboard | null>(null);
  let layout = $state<Layout | null>(null);
  let devices = $state<Device[]>([]);
  let health = $state<HealthReport | null>(null);
  let error = $state('');
  let notFound = $state(false);
  let seq = 0;

  const slug = $derived(page.params.slug ?? '');

  async function load(s: string, ff: typeof $formFactor) {
    const my = ++seq;
    error = '';
    try {
      const [d, devs] = await Promise.all([loadDashboard(s, ff), loadDevices()]);
      const wantsHealth = d.layout.sections.some((sec) => sec.widgets.some((w) => w.type.startsWith('health_')));
      const h = wantsHealth ? await loadHealth().catch(() => null) : null;
      if (my !== seq) return; // a newer load is under way
      dashboard = d.dashboard;
      layout = d.layout;
      devices = devs;
      health = h;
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

  // Only the capabilities on this dashboard are subscribed; leaving it
  // (or switching dashboards) unsubscribes them.
  const ids = $derived(layoutCapabilityIds(layout));
  const watcher = createCapabilityWatcher();
  $effect(() => watcher.set(ids));
  $effect(() => () => watcher.stop());

  $effect(() => {
    const reload = () => void load(slug, $formFactor);
    const offs = [onAccessChanged(reload), onReconnected(reload), onDeviceChanged(reload)];
    return () => offs.forEach((off) => off());
  });

  const caps = $derived(capabilityIndex(devices));
</script>

<svelte:head><title>{dashboard?.title ?? t('common.app_name')}</title></svelte:head>

{#if notFound}
  <h1 class="page-title">{t('dashboard.not_found_title')}</h1>
  <p>{t('dashboard.not_found')}</p>
  <p><a href="/devices">{t('nav.devices')}</a></p>
{:else if layout && dashboard}
  <h1 class="page-title">{dashboard.title}</h1>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  <DashboardView {layout} {caps} {devices} {health} />
{:else if error}
  <p class="error" role="alert">{error}</p>
  <button onclick={() => load(slug, $formFactor)}>{t('common.retry')}</button>
{:else}
  <p class="meta">{t('common.loading')}</p>
{/if}
