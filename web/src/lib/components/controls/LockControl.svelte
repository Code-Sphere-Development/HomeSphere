<script lang="ts">
  import { bool } from '$lib/devices';
  import { t } from '$lib/i18n';
  import { appIcons } from '$lib/icons';
  import Icon from '../Icon.svelte';
  import ConfirmSlider from './ConfirmSlider.svelte';
  import type { ControlProps } from './types';

  /** A lock never acts on a tap: the slider must be swiped to the end. */
  let { current, disabled, commands, run }: ControlProps = $props();

  const locked = $derived(bool(current.reported, 'locked'));
  let chosen = $state<string>('');
  // Known state: the opposite action. Unknown: the user picks one first ('open' has its own slider).
  const action = $derived(locked === true ? 'unlock' : locked === false ? 'lock' : chosen);
  const name = `lock-${Math.random().toString(36).slice(2)}`;
</script>

<p class="value big">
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
  label={action === 'unlock' ? t('controls.slide_to_unlock') : action === 'lock' ? t('controls.slide_to_lock') : t('controls.slide_to_run')}
  disabled={disabled || !action || !commands.includes(action)}
  oncomplete={() => {
    if (action) run(action, {}, true);
    chosen = '';
  }}
/>
{#if commands.includes('open')}
  <!-- Locks that can unlatch: opening (the door springs open) is a swipe of its own. -->
  <ConfirmSlider label={t('controls.slide_to_open')} {disabled} oncomplete={() => run('open', {}, true)} />
{/if}
