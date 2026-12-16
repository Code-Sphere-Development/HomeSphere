<script lang="ts">
  import { onDestroy } from 'svelte';
  import { coverCommandLabel, coverWord } from '$lib/coverKinds';
  import { currentState, num, type Capability } from '$lib/devices';
  import { deskPick, detectDesk } from '$lib/desk';
  import { t } from '$lib/i18n';
  import { states } from '$lib/ws';
  import { CommandFlow } from './command-flow.svelte';
  import CommandDialogs from './CommandDialogs.svelte';
  import DeskPanel from './DeskPanel.svelte';
  import type { ControlProps } from './types';

  let { cap, current, disabled, commands, run, detail = false, readOnly = false, siblings, widgetConfig, deviceName = '' }: ControlProps = $props();

  const position = $derived(num(current.reported, 'position'));

  // A desk in the details dialog: the same operation as the large widget (bar slider, up / stop / down, positions).
  const desk = $derived(detail && cap.display_type === 'desk');
  const setup = $derived(detectDesk(siblings ?? [], cap, deskPick(widgetConfig ?? {})));
  const byId = $derived(new Map([cap, ...(siblings ?? [])].map((c) => [c.id, c] as const)));
  const stateOf = (id: string) => {
    const c = byId.get(id);
    return c ? currentState(c, $states.get(id)) : undefined;
  };
  // The target height is another capability: its own command path (confirmation, PIN, errors).
  const targetFlow = new CommandFlow(
    () => (setup.target ?? cap) as Capability,
    () => $states.get((setup.target ?? cap).id),
    () => disabled
  );
  onDestroy(() => targetFlow.dispose());

  function send(capId: string, name: string, args: Record<string, unknown> = {}): Promise<unknown> {
    if (capId === cap.id) return Promise.resolve(run(name, args));
    if (capId === setup.target?.id) return targetFlow.run(name, args);
    return Promise.resolve('refused');
  }
</script>

{#if desk}
  <DeskPanel {setup} {stateOf} config={widgetConfig} {t} {deviceName} {readOnly} density="normal" {send} />
  {#if targetFlow.error}<p class="error" role="alert">{targetFlow.error}</p>{/if}
  {#if targetFlow.notice}<p class="toast" role="status">{targetFlow.notice}</p>{/if}
  <CommandDialogs flow={targetFlow} name={setup.target?.name ?? cap.name} />
{:else}
  <div class="row">
    {#each ['open', 'stop', 'close'].filter((c) => commands.includes(c)) as c (c)}
      <button type="button" class="secondary" {disabled} onclick={() => run(c)}>{coverCommandLabel(t, cap.display_type, c)}</button>
    {/each}
  </div>
  {#if commands.includes('set_position')}
    <label class="field">
      <span>{coverWord(t, cap.display_type, 'position')}{position !== undefined ? `: ${position} %` : ''}</span>
      <input
        type="range"
        min="0"
        max="100"
        step="1"
        value={position ?? 0}
        {disabled}
        onchange={(e) => run('set_position', { value: Number(e.currentTarget.value) })}
      />
    </label>
  {/if}
{/if}
