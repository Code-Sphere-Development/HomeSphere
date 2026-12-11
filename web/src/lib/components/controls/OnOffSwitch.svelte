<script lang="ts">
  import { t } from '$lib/i18n';

  /** An on/off switch (role="switch"); the state is also written out. */
  let {
    on,
    disabled,
    label,
    compact = false,
    onchange
  }: { on: boolean | undefined; disabled: boolean; label: string; compact?: boolean; onchange: (on: boolean) => void } = $props();
</script>

<button
  type="button"
  role="switch"
  class="switch"
  class:on
  class:unknown={on === undefined}
  class:compact
  aria-checked={on === true}
  aria-label={label}
  {disabled}
  onclick={() => onchange(!on)}
>
  <span class="track" aria-hidden="true"><span class="knob"></span></span>
  {#if !compact}<span class="text">{on === undefined ? t('state.unknown') : on ? t('state.on') : t('state.off')}</span>{/if}
</button>

<style>
  /* A switch: the knob's side and the fill say it, the word says it too. */
  .switch {
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
    min-height: 2.75rem;
    padding: 0 var(--space-1);
    margin-inline-start: calc(-1 * var(--space-1));
    border-radius: var(--radius-m);
    background: none;
    color: var(--color-text);
    font-weight: 600;
  }
  /* Compact (device page row): just the toggle, no text, no extra height. */
  .switch.compact {
    min-height: 0;
    padding: 0;
    margin-inline-start: 0;
  }
  .switch:hover:not(:disabled) {
    filter: none;
  }
  .track {
    position: relative;
    flex: none;
    width: 2.75rem;
    height: 1.625rem;
    border-radius: 1rem;
    background: color-mix(in srgb, var(--color-text) 22%, var(--color-surface-raised));
    transition: background-color 0.15s;
  }
  .knob {
    position: absolute;
    top: 0.1875rem;
    left: 0.1875rem;
    width: 1.25rem;
    height: 1.25rem;
    border-radius: 50%;
    background: var(--color-surface-raised);
    box-shadow: 0 1px 2px rgb(0 0 0 / 0.25);
    transition: transform 0.15s;
  }
  .on .track {
    background: var(--color-accent);
  }
  .on .knob {
    transform: translateX(1.125rem);
  }
  /* Unknown: the knob in the middle, the track dashed. */
  .unknown .track {
    background: transparent;
    outline: 1px dashed var(--color-text-muted);
    outline-offset: -1px;
  }
  .unknown .knob {
    transform: translateX(0.5625rem);
    background: var(--color-text-muted);
  }
  .switch:not(.on) .text {
    color: var(--color-text-muted);
  }
</style>
