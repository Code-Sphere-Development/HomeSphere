<script lang="ts">
  import { mdiHomeImportOutline, mdiPause, mdiPlay } from '@mdi/js';
  import Icon from '$lib/components/Icon.svelte';
  import { str } from '$lib/devices';
  import { formatNumber } from '$lib/i18n';
  import { detectVacuum, sensorNumber, vacuumPrimary } from '$lib/vacuum';
  import type { WidgetProps } from '../contract';
  import { describe, isReadOnly } from './describe';
  import Tile from './Tile.svelte';
  import VacuumCard from './VacuumCard.svelte';

  /**
   * `vacuum`: a robot vacuum. One row: the tile with the state and the battery ("reinigt · 80 %"), a tap opens the
   * details. Two rows: below it the main key (start, pause, resume) and "back to the station". Three rows or more:
   * the large card (VacuumCard), built like the details dialog.
   */
  let props: WidgetProps = $props();

  const b = $derived(props.bound[0]);
  const s = $derived(b ? props.host.state(b.cap.id) : undefined);
  const setup = $derived(b ? detectVacuum(props.bound.map((x) => x.cap), b.cap) : undefined);
  const battery = $derived(setup?.battery ? sensorNumber(props.host.state(setup.battery.id)) : undefined);
  const stateText = $derived.by(() => {
    if (!b || !s) return undefined;
    const base = describe(b.cap, s, props.host.t).text;
    return s.availability === 'unavailable' || battery === undefined ? base : `${base} · ${formatNumber(Math.round(battery))} %`;
  });
  const locked = $derived(!b || !s || s.availability === 'unavailable' || isReadOnly(props.readOnly, b.cap));
  const primary = $derived(b && s && props.size.h >= 2 && !locked ? vacuumPrimary(b.cap.commands ?? [], str(s.reported, 'state')) : null);
  const dock = $derived(props.size.h >= 2 && !locked && !!b && (b.cap.commands ?? []).includes('return_home'));
  const run = (name: string) => b && void props.host.command(b.cap.id, name).catch(() => {});
</script>

{#if props.size.h >= 3}
  <VacuumCard {...props} />
{:else}
  <Tile {...props} {stateText}>
    {#snippet children()}
      {#if primary || dock}
        <div class="buttons">
          {#if primary}
            <button type="button" class="main" data-command={primary.command} onclick={() => run(primary.command)}>
              <Icon path={primary.command === 'pause' ? mdiPause : mdiPlay} size="1.35rem" />
              <span>{props.host.t(`controls.vacuum_${primary.label}`)}</span>
            </button>
          {/if}
          {#if dock}
            <button type="button" class="secondary" data-command="return_home" aria-label={props.host.t('commands.return_home')} onclick={() => run('return_home')}>
              <Icon path={mdiHomeImportOutline} size="1.35rem" />
            </button>
          {/if}
        </div>
      {/if}
    {/snippet}
  </Tile>
{/if}

<style>
  .buttons {
    display: flex;
    gap: var(--space-2);
  }
  .buttons button {
    min-height: 2.75rem;
    min-width: 2.75rem;
    padding: 0 var(--space-3);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: var(--space-1);
  }
  .buttons .main {
    flex: 1;
    border: 0;
    border-radius: var(--radius-m);
    background: var(--color-accent);
    color: var(--color-accent-text);
    font: inherit;
    font-weight: 700;
  }
  .buttons .secondary {
    flex: none;
  }
  .buttons button:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
  }
</style>
