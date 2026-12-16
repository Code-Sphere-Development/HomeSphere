<script lang="ts">
  import { onDestroy } from 'svelte';
  import { currentState, str, type Capability } from '$lib/devices';
  import { t } from '$lib/i18n';
  import { detectVacuum } from '$lib/vacuum';
  import { vacuumStateText } from '$lib/widgets/builtin/describe';
  import { states } from '$lib/ws';
  import { CommandFlow } from './command-flow.svelte';
  import CommandDialogs from './CommandDialogs.svelte';
  import type { ControlProps } from './types';
  import VacuumPanel from './VacuumPanel.svelte';

  let { cap, current, disabled, commands, run, compact = false, detail = false, readOnly = false, siblings, siblingRow }: ControlProps = $props();
  const raw = $derived(str(current.reported, 'state'));

  // The details dialog: the same operation as the large widget (the main key stands in the dialog's header).
  const setup = $derived(detectVacuum(siblings ?? [], cap));
  const byId = $derived(new Map([cap, ...(siblings ?? [])].map((c) => [c.id, c] as const)));
  const stateOf = (id: string) => {
    const c = byId.get(id);
    return c ? currentState(c, $states.get(id)) : undefined;
  };

  // Suction, water, "find me" … are other capabilities: each has its own command path (confirmation, PIN, errors).
  const flows = new Map<string, CommandFlow>();
  let active = $state.raw<{ id: string; name: string; flow: CommandFlow }[]>([]);
  function flowFor(c: Capability): CommandFlow {
    let f = flows.get(c.id);
    if (!f) {
      const made = new CommandFlow(
        () => byId.get(c.id) ?? c,
        () => $states.get(c.id),
        () => readOnly || c.level !== 'control' || stateOf(c.id)?.availability === 'unavailable'
      );
      flows.set(c.id, made);
      active = [...active, { id: c.id, name: c.name, flow: made }];
      f = made;
    }
    return f;
  }
  onDestroy(() => flows.forEach((f) => f.dispose()));

  function send(capId: string, name: string, args: Record<string, unknown> = {}): Promise<unknown> {
    if (capId === cap.id) return Promise.resolve(run(name, args));
    const c = byId.get(capId);
    return c ? flowFor(c).run(name, args) : Promise.resolve('refused');
  }
  const extras = $derived(setup.wear.length + setup.rest.length);
</script>

{#snippet rowOf(c: Capability)}
  <div class="vrow" role="group" aria-label={c.name}>
    <span class="vname" title={c.name}>{c.name}</span>
    <span class="vctl">{@render siblingRow?.(c)}</span>
  </div>
{/snippet}

{#snippet more()}
  {#if extras > 0 && siblingRow}
    <details class="more" data-testid="vacuum-more-list">
      <summary>{t('controls.vacuum_more_count', { count: extras })}</summary>
      {#if setup.wear.length > 0}
        <h3>{t('controls.vacuum_wear')}</h3>
        {#each setup.wear as c (c.id)}{@render rowOf(c)}{/each}
      {/if}
      {#if setup.rest.length > 0}
        <h3>{t('controls.vacuum_values')}</h3>
        {#each setup.rest as c (c.id)}{@render rowOf(c)}{/each}
      {/if}
    </details>
  {/if}
{/snippet}

{#if detail}
  <VacuumPanel {setup} {stateOf} {t} {readOnly} {send} showPrimary={false} {more} />
  {#each active as a (a.id)}
    {#if a.flow.error}<p class="error" role="alert">{a.flow.error}</p>{/if}
    {#if a.flow.notice}<p class="toast" role="status">{a.flow.notice}</p>{/if}
    <CommandDialogs flow={a.flow} name={a.name} />
  {/each}
{:else}
  <!-- Compact (main bar of the device page): the bar shows the state itself, large. -->
  {#if raw && !compact}<p class="value">{vacuumStateText(cap, raw, t)}</p>{/if}
  <div class="row">
    {#each commands as c (c)}
      <button type="button" class="secondary" {disabled} onclick={() => run(c)}>{t(`commands.${c}`)}</button>
    {/each}
  </div>
{/if}

<style>
  .more {
    border-top: 1px solid var(--color-border-subtle);
    padding-top: var(--space-2);
  }
  summary {
    cursor: pointer;
    min-height: 2.75rem;
    display: flex;
    align-items: center;
    font-weight: 600;
  }
  summary:focus-visible {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
  }
  h3 {
    margin: var(--space-3) 0 var(--space-1);
    font-size: var(--font-size-s);
    text-transform: uppercase;
    letter-spacing: 0.07em;
    color: var(--color-text-muted);
  }
  .vrow {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    align-items: center;
    gap: var(--space-3);
    min-height: 2.9rem;
    border-top: 1px solid var(--color-border-subtle);
  }
  .vname {
    min-width: 0;
    overflow-wrap: anywhere;
    line-height: 1.25;
  }
  .vctl {
    min-width: 0;
    display: flex;
    justify-content: flex-end;
  }
</style>
