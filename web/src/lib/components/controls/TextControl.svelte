<script lang="ts">
  import { str } from '$lib/devices';
  import { t } from '$lib/i18n';
  import { textBounds, textProblem } from '$lib/text';
  import type { ControlProps } from './types';

  /**
   * A writable text (command set_value): an input with a send button. In
   * announce mode (a speaker's "speak this text") the text is not a state:
   * the field starts empty and is cleared after sending. A time (display
   * type "time", text "HH:MM") gets the browser's time picker and is sent
   * when the picker closes or the field loses focus, without a button.
   */
  let { cap, current, disabled, run, commands, compact = false }: ControlProps = $props();

  const bounds = $derived(textBounds(cap.attributes));
  const announce = $derived(cap.display_type === 'announce' || cap.attributes.mode === 'announce');
  const time = $derived(!announce && cap.display_type === 'time');
  const stored = $derived(str(current.reported, 'value') ?? '');
  let draft = $state<string | null>(null);
  const text = $derived(draft ?? (announce ? '' : stored));
  const problem = $derived(textProblem(text, bounds));
  const canSend = $derived(!disabled && !problem && (announce ? text !== '' : draft !== null && draft !== stored));

  // A time picker reports every finished segment as a change, so a time is
  // sent once on leaving the field (the picker closes on phones) or on Enter.
  function send(e?: Event) {
    e?.preventDefault();
    if (!canSend) return;
    run('set_value', { value: text });
    draft = null;
  }
</script>

{#if commands.includes('set_value')}
{#if compact}
<!-- Device page row: the field without label (aria-label = name); a time still sends on leaving the field. -->
<form class="text-control compact" onsubmit={send}>
  {#if time}
    <input
      type="time"
      aria-label={cap.name}
      value={text}
      {disabled}
      aria-invalid={problem && text !== '' ? 'true' : undefined}
      oninput={(e) => (draft = e.currentTarget.value)}
      onblur={() => send()}
    />
  {:else}
    <input
      type="text"
      aria-label={cap.name}
      value={text}
      {disabled}
      minlength={bounds.min || undefined}
      maxlength={bounds.max}
      autocomplete="off"
      aria-invalid={problem ? 'true' : undefined}
      oninput={(e) => (draft = e.currentTarget.value)}
    />
    <button type="submit" disabled={!canSend}>{announce ? t('controls.announce_send') : t('controls.text_send')}</button>
  {/if}
  {#if problem && text !== ''}
    <p class="error" role="alert">{time ? t('controls.time_invalid') : t(`controls.text_${problem}`, { min: bounds.min, max: bounds.max })}</p>
  {/if}
</form>
{:else if time}
<form class="text-control" onsubmit={send}>
  <label class="field">
    <span>{t('controls.time')}</span>
    <input
      type="time"
      value={text}
      {disabled}
      aria-invalid={problem && text !== '' ? 'true' : undefined}
      oninput={(e) => (draft = e.currentTarget.value)}
      onblur={() => send()}
    />
  </label>
  {#if problem && text !== ''}<p class="error" role="alert">{t('controls.time_invalid')}</p>{/if}
</form>
{:else}
<form class="text-control" onsubmit={send}>
  <label class="field">
    <span>{announce ? t('controls.announce') : t('controls.text')}</span>
    <input
      type="text"
      value={text}
      {disabled}
      minlength={bounds.min || undefined}
      maxlength={bounds.max}
      autocomplete="off"
      aria-invalid={problem ? 'true' : undefined}
      oninput={(e) => (draft = e.currentTarget.value)}
    />
  </label>
  {#if problem && text !== ''}<p class="error" role="alert">{t(`controls.text_${problem}`, { min: bounds.min, max: bounds.max })}</p>{/if}
  <button type="submit" disabled={!canSend}>{announce ? t('controls.announce_send') : t('controls.text_send')}</button>
</form>
{/if}
{:else}
  <p class="value">{stored || '–'}</p>
{/if}

<style>
  .text-control {
    display: grid;
    gap: var(--space-2);
  }
  .text-control.compact {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: flex-end;
  }
  .text-control.compact input[type='time'] {
    width: 8.75rem;
  }
  .text-control.compact input[type='text'] {
    width: 11rem;
    max-width: 100%;
  }
  .text-control.compact .error {
    flex-basis: 100%;
    text-align: right;
  }
</style>
