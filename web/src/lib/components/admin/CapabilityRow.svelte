<script lang="ts">
  import type { AdminCapability } from '$lib/admin/types';
  import CapabilityControl from '$lib/components/controls/CapabilityControl.svelte';
  import { currentState, type Capability } from '$lib/devices';
  import { PART_TYPES } from '$lib/admin/capGroups';
  import { PART_LABEL, type CapPart } from '$lib/admin/capParts';
  import { t } from '$lib/i18n';
  import { nowPlaying } from '$lib/media';
  import { describe } from '$lib/widgets/builtin/describe';
  import { states } from '$lib/ws';
  import CapTools from './CapTools.svelte';

  /**
   * One capability as a slim row of a group box on the device page: the name
   * left, the value (sensor) or the compact control right, the tools at the
   * far end. The control is the dashboard's CapabilityControl in its compact
   * form, so confirmation, PIN, errors and status badges keep working.
   * view: the viewer's form (state, commands); missing while it is not loaded
   * and for disabled capabilities.
   * part: the row shows only this part of the capability (a light: on/off,
   * brightness …) under the part's name; only the row with tools = true has
   * the statistics and settings buttons, the others an invisible placeholder.
   */
  let {
    cap,
    view,
    isGroup = false,
    part,
    prefix,
    tools = true,
    onsettings,
    onstats
  }: {
    cap: AdminCapability;
    view?: Capability;
    isGroup?: boolean;
    part?: CapPart;
    /** With several lights in a box: the light's name in front of the part's ("Decke · Helligkeit"). */
    prefix?: string;
    tools?: boolean;
    onsettings: () => void;
    onstats?: () => void;
  } = $props();

  const rowName = $derived(part ? (prefix ? `${prefix} · ${t(PART_LABEL[part])}` : t(PART_LABEL[part])) : cap.name);

  const current = $derived(view ? currentState(view, $states.get(view.id)) : undefined);
  // A capability with parts never gets its whole control into a slim row: only through a part's row.
  const hasControl = $derived(((view?.commands ?? []).length > 0 || part === 'now') && (part !== undefined || !PART_TYPES.has(cap.type)));
  const unavailable = $derived((current?.availability ?? cap.availability) === 'unavailable');
  const value = $derived(view && current ? describe(view, current, t, isGroup).text : '');
  // A lock and a free text field are wide (a time is narrow and stays in the row): on a phone they get a line of their own below the name.
  // The media rows "now playing" and "remote" are wide too; the remote pad takes the full width on every screen.
  const full = $derived(part === 'remote');
  // "Now playing" only needs its own line while something plays; the dash fits in the row.
  const nowWide = $derived.by(() => {
    if (part !== 'now' || !current) return false;
    const m = nowPlaying(current.reported);
    return !!(m.title || m.artist || m.album || m.image);
  });
  const wide = $derived(cap.type === 'lock' || nowWide || full || (cap.type === 'text' && (view?.display_type ?? cap.display_type) !== 'time'));
</script>

<div
  class="cap-row"
  role="group"
  aria-label={rowName}
  data-type={cap.type}
  data-part={part}
  class:wide
  class:full
>
  <div class="name" title={rowName}>{rowName}</div>
  <div class="ctl">
    {#if view && hasControl}
      <!-- Stays mounted when unavailable (then disabled, with its own "nicht verfügbar" badge): errors and an open PIN dialog must not vanish. -->
      <CapabilityControl cap={view} {isGroup} {part} showStatus={tools} compact />
    {:else if unavailable}
      <span class="na" data-status="unavailable">{t('controls.unavailable')}</span>
    {:else if value}
      <span class="val">{value}</span>
    {/if}
  </div>
  <CapTools name={cap.name} {onsettings} {onstats} blank={!tools} />
</div>

<style>
  .cap-row {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto auto;
    align-items: center;
    gap: var(--space-3);
    min-height: 2.9rem;
    padding: 0.3rem var(--space-2) 0.3rem var(--space-4);
    border-top: 1px solid var(--color-border-subtle);
  }
  .cap-row:hover {
    background: var(--color-surface);
  }
  .name {
    min-width: 0;
    line-height: 1.25;
    overflow-wrap: break-word;
    hyphens: auto;
  }
  .ctl {
    min-width: 0;
    max-width: 100%;
    display: flex;
    justify-content: flex-end;
  }
  .val {
    font-weight: 600;
    font-variant-numeric: tabular-nums;
    text-align: right;
    overflow-wrap: anywhere;
  }
  .na {
    color: var(--color-warn);
    font-size: 0.8rem;
    font-weight: 500;
    border: 1px solid currentColor;
    border-radius: 999px;
    padding: 0.05rem 0.5rem;
    white-space: nowrap;
  }
  .cap-row.full {
    grid-template-columns: minmax(0, 1fr) auto;
  }
  .cap-row.full .name {
    grid-column: 1;
    grid-row: 1;
  }
  .cap-row.full :global(.tools) {
    grid-column: 2;
    grid-row: 1;
  }
  .cap-row.full .ctl {
    grid-column: 1 / -1;
    grid-row: 2;
    justify-content: flex-start;
  }
  @media (max-width: 600px) {
    .cap-row {
      gap: var(--space-2);
      padding-left: 0.8rem;
    }
    .cap-row.wide {
      grid-template-columns: minmax(0, 1fr) auto;
    }
    .cap-row.wide .name {
      grid-column: 1;
      grid-row: 1;
    }
    .cap-row.wide :global(.tools) {
      grid-column: 2;
      grid-row: 1;
    }
    .cap-row.wide .ctl {
      grid-column: 1 / -1;
      grid-row: 2;
    }
  }
</style>
