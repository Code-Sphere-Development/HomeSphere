<script lang="ts">
  import VacuumPanel from '$lib/components/controls/VacuumPanel.svelte';
  import { detectVacuum } from '$lib/vacuum';
  import type { WidgetProps } from '../contract';
  import { isReadOnly, tileName, unavailableReason } from './describe';

  /**
   * Large variant of `vacuum` (three rows or more): the whole operation of the robot as in the details dialog
   * (VacuumPanel): state, battery, running cleaning, the main key (start, pause, resume) with stop, dock and
   * "find me", suction / water / mode as segments, the rooms and a key to the other functions (they open in the
   * details dialog). Everything shows only when the robot offers it.
   */
  let { bound, config, host, readOnly }: WidgetProps = $props();

  const b = $derived(bound[0]);
  const s = $derived(b ? host.state(b.cap.id) : undefined);
  const setup = $derived(b ? detectVacuum(bound.map((x) => x.cap), b.cap) : undefined);
  const unavailable = $derived(s?.availability === 'unavailable');

  /** Runs a command through the host: 'sent', or why not. */
  const send = (capId: string, name: string, args: Record<string, unknown> = {}): Promise<string> =>
    host.command(capId, name, args).then(
      () => 'sent',
      () => 'failed'
    );
</script>

{#if b && s && setup}
  <div class="card" data-testid="vacuum-card">
    <header>
      <strong>{tileName(b, config)}</strong>
      {#if unavailable && unavailableReason(s, host.t)}
        <span class="meta" role="status">{host.t('tile.unavailable')}: {unavailableReason(s, host.t)}</span>
      {/if}
    </header>
    <VacuumPanel
      {setup}
      stateOf={(id) => host.state(id)}
      t={host.t}
      readOnly={isReadOnly(readOnly, b.cap)}
      {send}
      spread
      onmore={() => host.openDetails(b.cap.id)}
    />
  </div>
{/if}

<style>
  .card {
    box-sizing: border-box;
    height: 100%;
    overflow: auto;
    padding: var(--space-3);
    display: grid;
    grid-template-rows: auto minmax(0, 1fr);
    gap: var(--space-2);
  }
  header {
    display: grid;
    min-width: 0;
  }
  header strong {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
</style>
