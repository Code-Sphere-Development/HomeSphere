<script lang="ts">
  import type { AdminCapability } from '$lib/admin/types';
  import CapabilityControl from '$lib/components/controls/CapabilityControl.svelte';
  import Icon from '$lib/components/Icon.svelte';
  import { currentState, type Capability } from '$lib/devices';
  import { t } from '$lib/i18n';
  import { appIcons, iconPath } from '$lib/icons';
  import { describe } from '$lib/widgets/builtin/describe';
  import { states } from '$lib/ws';

  /**
   * One capability on the device page: its live value in the dashboard's
   * wording and, when the device offers commands, the same control as the
   * dashboard's details (command path with confirmation and PIN). Our own
   * settings open in a dialog (onsettings). view: the viewer's form of the
   * capability (state, commands); missing while it is not loaded.
   */
  let {
    cap,
    view,
    isGroup = false,
    onsettings,
    onstats
  }: { cap: AdminCapability; view?: Capability; isGroup?: boolean; onsettings: () => void; onstats?: () => void } = $props();

  const uid = `cap-${Math.random().toString(36).slice(2)}`;
  const current = $derived(view ? currentState(view, $states.get(view.id)) : undefined);
  const hasControl = $derived((view?.commands ?? []).length > 0);
  // The on/off toggle (with its sliders) already says what the value line
  // would ("Aus", "An · 60 %"); without a control the value is shown.
  // A button has no value at all.
  const toggleSays = $derived(hasControl && (isGroup || ['switch', 'light', 'fan'].includes(cap.type)));
  const value = $derived(
    view && current && view.type !== 'button' && !toggleSays ? describe(view, current, t, isGroup).text : ''
  );
  const unavailable = $derived((current?.availability ?? cap.availability) === 'unavailable');
  // Short values ("21,5 °C", "17") stay large; longer text and dates get a calmer size and wrap cleanly.
  const long = $derived(value.length > 9);
</script>

<section class="card cap" aria-labelledby={`${uid}-h`} data-type={cap.type}>
  <div class="head">
    <Icon path={iconPath(null, cap.display_type)} size="1.25em" />
    <h3 id={`${uid}-h`} title={cap.name}>{cap.name}</h3>
    <div class="tools">
      {#if onstats}
        <button
          type="button"
          class="secondary icon-btn"
          aria-label={t('admin.statistics.open_for', { name: cap.name })}
          title={t('admin.statistics.open')}
          onclick={onstats}
        >
          <Icon path={appIcons.chart} size="1.1em" />
        </button>
      {/if}
      <button
        type="button"
        class="secondary icon-btn"
        aria-label={t('admin.devices.cap_settings_for', { name: cap.name })}
        title={t('admin.devices.cap_settings')}
        onclick={onsettings}
      >
        <Icon path={appIcons.edit} size="1.1em" />
      </button>
    </div>
  </div>
  {#if value}<p class="value" class:long={long} title={long ? value : undefined}>{value}</p>{/if}
  {#if view && hasControl}
    <CapabilityControl cap={view} {isGroup} />
  {:else if unavailable}
    <p class="meta warn">{t('controls.unavailable')}</p>
  {/if}
</section>

<style>
  .cap {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    min-width: 0;
  }
  .head {
    display: flex;
    align-items: center;
    gap: var(--space-2);
  }
  /* The buttons stay on the name's line, at the end of the card. */
  .tools {
    display: flex;
    gap: var(--space-2);
    margin-left: auto;
    flex: none;
  }
  .head :global(svg) {
    flex: none;
    color: var(--color-text-muted);
  }
  h3 {
    /* Takes the room left of the buttons and wraps inside it. */
    flex: 1 1 0;
    min-width: 0;
    margin: 0;
    font-size: 0.95rem;
    font-weight: 600;
    line-height: 1.3;
    /* Hyphenate long German compounds instead of cutting words apart; at most two lines, the full name is the tooltip. */
    overflow-wrap: break-word;
    hyphens: auto;
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    overflow: hidden;
  }
  /* Square icon buttons of one size, the icon centred; the label is the tooltip and aria-label. */
  .icon-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex: none;
    box-sizing: border-box;
    width: 2rem;
    height: 2rem;
    min-height: 2rem;
    padding: 0;
    border-radius: var(--radius-m);
  }
  /* Touch: a full-size tap target. */
  @media (pointer: coarse), (max-width: 600px) {
    .icon-btn {
      width: var(--control-height);
      height: var(--control-height);
      min-height: var(--control-height);
    }
  }
  .icon-btn :global(svg) {
    color: var(--color-text-muted);
  }
  .icon-btn:hover :global(svg),
  .icon-btn:focus-visible :global(svg) {
    color: var(--color-text);
  }
  .value {
    margin: 0;
    font-size: 1.5rem;
    font-weight: 600;
    line-height: 1.2;
    overflow-wrap: break-word;
    hyphens: auto;
    font-variant-numeric: tabular-nums;
  }
  /* Longer text values and dates: smaller, at most three lines (full text in the tooltip). */
  .value.long {
    font-size: 1.05rem;
    line-height: 1.35;
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 3;
    line-clamp: 3;
    overflow: hidden;
  }
  .warn {
    color: var(--color-warn);
    margin: 0;
  }
</style>
