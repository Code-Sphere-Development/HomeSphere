<script lang="ts">
  import { t } from '$lib/i18n';

  /**
   * The one file picker of the app: a drop zone with a "choose file" button,
   * the chosen file's name and size, and a size check before anything is
   * uploaded. The real input stays in the label, so it keeps its name.
   */
  let {
    label,
    accept,
    maxBytes,
    tooLarge = '',
    disabled = false,
    file = $bindable(null),
    onchange
  }: {
    label: string;
    accept: string;
    maxBytes?: number;
    /** Shown when the file is larger than maxBytes. */
    tooLarge?: string;
    disabled?: boolean;
    file?: File | null;
    onchange?: (file: File | null) => void;
  } = $props();

  let input = $state<HTMLInputElement>();
  let error = $state('');
  let over = $state(false);

  function take(f: File | null) {
    error = '';
    if (f && maxBytes !== undefined && f.size > maxBytes) {
      error = tooLarge;
      f = null;
    }
    if (!f && input) input.value = '';
    file = f;
    onchange?.(f);
  }

  function drop(e: DragEvent) {
    e.preventDefault();
    over = false;
    if (!disabled) take(e.dataTransfer?.files?.[0] ?? null);
  }

  const size = (n: number) => (n < 1024 * 1024 ? `${Math.max(1, Math.round(n / 1024))} KB` : `${(n / 1024 / 1024).toFixed(1)} MB`);
</script>

<div class="upload">
  <label
    class="drop"
    class:over
    class:disabled
    ondragover={(e) => {
      e.preventDefault();
      over = !disabled;
    }}
    ondragleave={() => (over = false)}
    ondrop={drop}
  >
    <span class="label">{label}</span>
    <input bind:this={input} class="sr" type="file" {accept} {disabled} onchange={(e) => take(e.currentTarget.files?.[0] ?? null)} />
    <span class="row">
      <span class="btn secondary" aria-hidden="true">{t('common.choose_file')}</span>
      {#if file}
        <span class="name">{file.name}</span><span class="meta">{size(file.size)}</span>
      {:else}
        <span class="meta">{t('common.drop_file')}</span>
      {/if}
    </span>
  </label>
  {#if file && !disabled}
    <button type="button" class="link" onclick={() => take(null)}>{t('common.remove_file')}</button>
  {/if}
  {#if error}<p class="error" role="alert">{error}</p>{/if}
</div>

<style>
  .upload {
    display: grid;
    gap: var(--space-2);
    justify-items: start;
  }
  .drop {
    display: grid;
    gap: var(--space-2);
    width: 100%;
    box-sizing: border-box;
    padding: var(--space-4);
    border: 1px dashed var(--color-border);
    border-radius: var(--radius-m);
    background: var(--color-surface-raised);
    cursor: pointer;
  }
  .drop:hover,
  .drop.over {
    border-color: var(--color-accent);
    background: color-mix(in srgb, var(--color-accent) 6%, var(--color-surface-raised));
  }
  .drop:focus-within {
    outline: 3px solid var(--color-focus);
    outline-offset: 2px;
  }
  .drop.disabled {
    cursor: not-allowed;
    opacity: 0.6;
  }
  .label {
    font-weight: 600;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2) var(--space-3);
  }
  /* Looks like a secondary button; the whole zone is the click target. */
  .btn {
    display: inline-flex;
    align-items: center;
    min-height: var(--control-height);
    box-sizing: border-box;
    padding: var(--space-2) var(--space-4);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-m);
    font-weight: 600;
    background: var(--color-surface);
  }
  .name {
    font-weight: 500;
    overflow-wrap: anywhere;
  }
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0 0 0 0);
    white-space: nowrap;
  }
</style>
