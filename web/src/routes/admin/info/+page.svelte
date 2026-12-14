<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { request } from '$lib/api';
  import { Act } from '$lib/admin/act.svelte';
  import { Confirmer } from '$lib/admin/confirm.svelte';
  import { waitForCoreRestart } from '$lib/admin/restart';
  import ConfirmHost from '$lib/components/admin/ConfirmHost.svelte';
  import { formatBytes, label } from '$lib/admin/format';
  import { errorMessage } from '$lib/errors';
  import { formatDate, t } from '$lib/i18n';

  interface Info {
    core: {
      version: string;
      commit?: string;
      build_time?: string;
      go_version: string;
      started_at: string;
      uptime_seconds: number;
      data_dir: string;
      plugin_isolation: boolean;
      dev: boolean;
    };
    environment: {
      os?: string;
      kernel?: string;
      arch: string;
      hostname?: string;
      container: { detected: boolean; runtime?: string };
      virtualization: { kind: string; technology?: string };
      cpu: { model?: string; cores: number };
      memory_bytes: number;
    };
    installation: {
      method: string;
      env: { name: string; value: string }[];
      update_agent: { present: boolean; checked_at: string | null };
      plugins: number;
      plugins_enabled: number;
      devices: number;
      capabilities: number;
      db_bytes?: number;
      disk_free_bytes?: number;
      disk_total_bytes?: number;
      last_backup?: string;
    };
  }
  interface Card {
    id: string;
    title: string;
    rows: [string, string][];
  }

  let info = $state<Info | null>(null);
  let error = $state('');
  let copied = $state<'' | 'ok' | 'failed'>('');

  async function load() {
    try {
      info = await request<Info>('GET', '/admin/system/info');
      error = '';
    } catch (e) {
      error = errorMessage(e);
    }
  }
  onMount(load);

  const DASH = '–';
  const yesNo = (b: boolean) => t(b ? 'admin.yes' : 'admin.no');
  const when = (iso?: string | null) => (iso ? formatDate(new Date(iso)) : DASH);

  function uptime(seconds: number): string {
    const d = Math.floor(seconds / 86400);
    const h = Math.floor((seconds % 86400) / 3600);
    const m = Math.floor((seconds % 3600) / 60);
    return [d ? `${d} d` : '', d || h ? `${h} h` : '', `${m} min`].filter(Boolean).join(' ');
  }

  function virtualization(v: { kind: string; technology?: string }): string {
    const kind = label('admin.info.virt', v.kind);
    return v.technology ? `${kind} (${v.technology})` : kind;
  }

  const cards = $derived.by((): Card[] => {
    if (!info) return [];
    const { core, environment: env, installation: ins } = info;
    return [
      {
        id: 'core',
        title: t('admin.info.core'),
        rows: [
          [t('admin.info.version'), core.commit ? `${core.version} (${core.commit})` : core.version],
          [t('admin.info.build_time'), when(core.build_time)],
          [t('admin.info.go_version'), core.go_version],
          [t('admin.info.uptime'), uptime(core.uptime_seconds)],
          [t('admin.info.started'), when(core.started_at)],
          [t('admin.info.data_dir'), core.data_dir || DASH],
          [t('admin.info.isolation'), t(core.plugin_isolation ? 'state.on' : 'state.off')],
          [t('admin.info.dev'), yesNo(core.dev)]
        ]
      },
      {
        id: 'environment',
        title: t('admin.info.environment'),
        rows: [
          [t('admin.info.os'), env.os || DASH],
          [t('admin.info.kernel'), env.kernel || DASH],
          [t('admin.info.arch'), env.arch],
          [t('admin.info.hostname'), env.hostname || DASH],
          [t('admin.info.container'), env.container.detected ? t('admin.info.container_yes', { runtime: label('admin.info.runtimes', env.container.runtime ?? 'container') }) : t('admin.no')],
          [t('admin.info.virtualization'), virtualization(env.virtualization)],
          [t('admin.info.cpu'), env.cpu.model || DASH],
          [t('admin.info.cores'), String(env.cpu.cores)],
          [t('admin.info.memory'), env.memory_bytes ? formatBytes(env.memory_bytes) : DASH]
        ]
      },
      {
        id: 'installation',
        title: t('admin.info.installation'),
        rows: [
          [t('admin.info.method'), label('admin.info.methods', ins.method)],
          ...[...ins.env].sort((a, b) => a.name.localeCompare(b.name)).map((v): [string, string] => [v.name, v.value]),
          [t('admin.info.agent'), ins.update_agent.present ? t('admin.info.agent_present', { time: when(ins.update_agent.checked_at) }) : t('admin.info.agent_absent')],
          [t('admin.info.plugins'), t('admin.info.plugins_value', { total: ins.plugins, enabled: ins.plugins_enabled })],
          [t('admin.info.devices'), String(ins.devices)],
          [t('admin.info.capabilities'), String(ins.capabilities)],
          [t('admin.info.db'), ins.db_bytes === undefined ? DASH : formatBytes(ins.db_bytes)],
          [t('admin.info.disk'), ins.disk_total_bytes ? t('admin.health.disk_value', { free: formatBytes(ins.disk_free_bytes ?? 0), total: formatBytes(ins.disk_total_bytes) }) : DASH],
          [t('admin.info.last_backup'), ins.last_backup ? when(ins.last_backup) : t('admin.info.no_backup')]
        ]
      }
    ];
  });

  const plain = $derived(cards.map((c) => [`${c.title}`, ...c.rows.map(([k, v]) => `${k}: ${v}`)].join('\n')).join('\n\n'));

  // Restart of the whole application: the core ends (exit code 75) and its
  // restart policy starts it again; until it answers again the page waits.
  const RESTART_WAIT_MS = 120000;
  const act = new Act();
  const confirm = new Confirmer();
  let restarting = $state<'' | 'waiting' | 'manual' | 'failed'>('');
  let stopped = false;
  onDestroy(() => (stopped = true));

  async function restart() {
    let res: { restarting: boolean } | undefined;
    if (!(await act.run(async () => (res = await request<{ restarting: boolean }>('POST', '/admin/system/restart'))))) return;
    if (!res?.restarting) {
      restarting = 'manual';
      return;
    }
    restarting = 'waiting';
    const up = await waitForCoreRestart({ timeoutMs: RESTART_WAIT_MS });
    if (stopped) return;
    if (up) location.reload();
    else restarting = 'failed';
  }

  async function copy() {
    try {
      await navigator.clipboard.writeText(plain);
      copied = 'ok';
    } catch {
      copied = 'failed';
    }
  }
</script>

<svelte:head><title>{t('admin.info.title')}</title></svelte:head>

<h1 class="page-title">{t('admin.info.title')}</h1>
{#if error}<p class="error" role="alert">{error}</p>{/if}

{#if restarting}
  <section class="card block" role="status">
    {#if restarting === 'waiting'}<p>{t('admin.info.restarting')}</p>
    {:else if restarting === 'manual'}<p>{t('admin.info.restart_manual')}</p>
    {:else}<p class="error">{t('admin.info.restart_failed')}</p>{/if}
  </section>
{/if}

{#if info}
  <p class="actions">
    <button type="button" class="secondary" onclick={copy}>{t('admin.info.copy')}</button>
    <span class="meta" role="status">
      {#if copied === 'ok'}{t('admin.info.copied')}{:else if copied === 'failed'}{t('admin.info.copy_failed')}{/if}
    </span>
  </p>
  {#each cards as card (card.id)}
    <section class="card block" aria-labelledby="i-{card.id}">
      <h2 id="i-{card.id}">{card.title}</h2>
      <dl class="facts">
        {#each card.rows as [k, v], i (i)}
          <dt>{k}</dt>
          <dd>{v}</dd>
        {/each}
      </dl>
    </section>
  {/each}
  <section class="card block" aria-labelledby="i-restart">
    <h2 id="i-restart">{t('admin.info.restart')}</h2>
    <p class="meta">{t('admin.info.restart_hint')}</p>
    <div class="actions">
      <button
        type="button"
        class="danger"
        disabled={act.busy || restarting === 'waiting'}
        onclick={() => confirm.ask(t('admin.info.confirm_restart') + (info?.core.dev ? t('admin.info.confirm_restart_dev') : ''), restart, t('admin.info.restart'))}
      >{t('admin.info.restart')}</button>
    </div>
    {#if act.error}<p class="error" role="alert">{t('admin.info.restart_error', { error: act.error })}</p>{/if}
  </section>
{:else if !error}
  <p class="meta">{t('common.loading')}</p>
{/if}

<ConfirmHost c={confirm} />

<style>
  .block {
    margin: 1.2rem 0;
  }
  .block h2 {
    font-size: 1.15rem;
    margin: 0 0 0.5rem;
  }
  .facts {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: 0.3rem 1rem;
    margin: 0;
  }
  .facts dd {
    margin: 0;
    overflow-wrap: anywhere;
  }
</style>
