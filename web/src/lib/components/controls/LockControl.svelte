<script lang="ts">
  import { bool } from '$lib/devices';
  import { t } from '$lib/i18n';
  import { appIcons } from '$lib/icons';
  import Icon from '../Icon.svelte';
  import ConfirmSlider from './ConfirmSlider.svelte';
  import type { ControlProps } from './types';

  /** A lock never acts on a tap: the slider must be swiped to the end. */
  let { cap, current, disabled, commands, run, compact = false }: ControlProps = $props();

  const locked = $derived(bool(current.reported, 'locked'));
  let chosen = $state<string>('');
  // Known state: the opposite action. Unknown: the user picks one first ('open' has its own slider).
  const action = $derived(locked === true ? 'unlock' : locked === false ? 'lock' : chosen);
  // Compact (a row among many): the slider's label names the lock, "Haustür: Zum Entriegeln schieben".
  const named = (key: string) => (compact ? t('controls.slide_named', { name: cap.name, action: t(key) }) : undefined);
  const key = $derived(action === 'unlock' ? 'controls.slide_to_unlock' : action === 'lock' ? 'controls.slide_to_lock' : 'controls.slide_to_run');
  const baseLabel = $derived(t(key));
  const slideLabel = $derived(named(key));
  const name = `lock-${Math.random().toString(36).slice(2)}`;
</script>

{#snippet body()}
  <p class="value" class:big={!compact}>
    {#if locked === undefined}
      {t('state.unknown')}
    {:else}
      <Icon path={locked ? appIcons.locked : appIcons.unlocked} />
      {locked ? t('state.locked') : t('state.unlocked')}
    {/if}
  </p>
  {#if locked === undefined}
    <fieldset class="choices" {disabled}>
      <legend>{t('controls.choose_action')}</legend>
      {#each commands.filter((c) => c !== 'open') as c (c)}
        <label><input type="radio" {name} value={c} bind:group={chosen} />{t(`commands.${c}`)}</label>
      {/each}
    </fieldset>
  {/if}
  <ConfirmSlider
    label={baseLabel}
    ariaLabel={slideLabel}
    disabled={disabled || !action || !commands.includes(action)}
    oncomplete={() => {
      if (action) run(action, {}, true);
      chosen = '';
    }}
  />
  {#if commands.includes('open')}
    <!-- Locks that can unlatch: opening (the door springs open) is a swipe of its own. -->
    <ConfirmSlider label={t('controls.slide_to_open')} ariaLabel={named('controls.slide_to_open')} {disabled} oncomplete={() => run('open', {}, true)} />
  {/if}
{/snippet}

{#if compact}
  <!-- Device page row: the same flow, the state and the slider side by side. -->
  <div class="lock-compact">{@render body()}</div>
{:else}
  {@render body()}
{/if}

<style>
  .lock-compact {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: flex-end;
    gap: var(--space-2);
  }
  .lock-compact :global(.slider) {
    width: 12rem;
    max-width: 100%;
  }
  .lock-compact :global(fieldset.choices) {
    flex-basis: 100%;
  }
</style>
