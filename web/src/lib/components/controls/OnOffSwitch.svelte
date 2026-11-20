<script lang="ts">
  import { t } from '$lib/i18n';

  /** An on/off switch (role="switch"); the state is also written out. */
  let {
    on,
    disabled,
    label,
    onchange
  }: { on: boolean | undefined; disabled: boolean; label: string; onchange: (on: boolean) => void } = $props();
</script>

<button
  type="button"
  role="switch"
  class="switch"
  class:on
  aria-checked={on === true}
  aria-label={label}
  {disabled}
  onclick={() => onchange(!on)}
>
  <span class="knob" aria-hidden="true"></span>
  <span class="text">{on === undefined ? t('state.unknown') : on ? t('state.on') : t('state.off')}</span>
</button>

<style>
  .switch {
    display: inline-flex;
    align-items: center;
    gap: 0.5rem;
    padding: 0.35rem 0.75rem 0.35rem 0.35rem;
    border-radius: 2rem;
    background: var(--bg);
    color: var(--text);
    border: 1px solid var(--border);
    min-height: 2.5rem;
  }
  .knob {
    width: 1.6rem;
    height: 1.6rem;
    border-radius: 50%;
    background: var(--muted);
    transition: transform 0.15s;
  }
  .on {
    background: var(--accent);
    color: var(--accent-text);
    border-color: var(--accent);
  }
  .on .knob {
    background: var(--accent-text);
  }
</style>
