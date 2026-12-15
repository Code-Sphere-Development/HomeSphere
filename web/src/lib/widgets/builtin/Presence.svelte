<script lang="ts">
  import { onMount } from 'svelte';
  import { now } from '$lib/calendar/store.svelte';
  import { createCapabilityWatcher } from '$lib/live';
  import { states } from '$lib/ws';
  import type { WidgetProps } from '../contract';
  import { deviceSource } from '../device-source';
  import { entryIcon, entryName, presenceOpts, shows } from '../display';
  import { fitRows } from '../fit-rows';
  import Icon from '$lib/components/Icon.svelte';
  import { initials, presenceEntries, presenceRows, sinceText, visibleCaps, type PresenceEntry } from '../home-data';

  /**
   * `presence` (Anwesenheit): who is home. One line per person (the persons
   * of the helpers) and per device with a presence sensor that belongs to
   * nobody; home first, then by name, each with initials, the state and
   * "seit <Zeit>" from its last change. The phones of a person are muted
   * behind the state ("Zu Hause seit 15:10 · iPhone Anna"), a zone that only
   * repeats the state is left out. The header says "1 von 2 zu Hause".
   * `show_devices` false: persons only. `include_ids` (only these, in this
   * order) and `exclude_ids` choose the entries.
   * Display: `show_detail` (the state line), `show_icon` (the avatar),
   * `labels` and `icons` per entry (an icon replaces the initials).
   */
  let { config, host }: WidgetProps = $props();

  const entries = $derived(presenceEntries(presenceRows($deviceSource.devices, (id) => $states.get(id), presenceOpts(config))));
  const showDetail = $derived(shows(config, 'show_detail'));
  const showIcon = $derived(shows(config, 'show_icon'));
  const home = $derived(entries.filter((r) => r.kind === 'home').length);
  const at = $derived(new Date($now));
  const norm = (v: string) => v.toLocaleLowerCase().replace(/[\s-]/g, '');
  /** "Zu Hause seit 15:10 · iPhone Anna": state (and a zone that says more than the state), since, then the devices. */
  const detail = (r: PresenceEntry) => {
    const state = host.t(`widgets.presence.${r.kind}`);
    const known = r.kind !== 'unknown';
    const zone = known ? r.zone || (r.kind === 'away' ? (r.devices.find((d) => d.zone)?.zone ?? '') : '') : '';
    const head = [state + (r.uncertain ? ` · ${host.t('widgets.presence.uncertain')}` : ''), zone && norm(zone) !== norm(state) ? zone : '']
      .filter(Boolean)
      .join(' · ');
    const since = known ? sinceText(r.since, at, host.t) : '';
    return [since ? `${head} ${since}` : head, ...r.devices.map((d) => entryName(config, d.capabilityId, d.name))].join(' · ');
  };

  const watcher = createCapabilityWatcher();
  $effect(() =>
    watcher.set(
      visibleCaps($deviceSource.devices)
        .filter(({ cap }) => cap.display_type === 'presence' || cap.key === 'zone')
        .map(({ cap }) => cap.id)
    )
  );
  onMount(() => () => watcher.stop());
</script>

<div class="presence" use:fitRows={(n) => host.t('widgets.more_rows', { n })}>
  <div class="summary">
    {#if entries.length > 0}
      <strong class="big">{host.t('widgets.presence.home_of', { n: home, total: entries.length })}</strong>
      <span class="meta">{host.t('widgets.presence.title')}</span>
    {:else}
      <span class="meta">{host.t($deviceSource.loaded ? 'widgets.presence.empty' : 'common.loading')}</span>
    {/if}
  </div>
  <div class="full">
  <h3>{host.t('widgets.presence.title')}{#if entries.length > 0} <span class="count">{host.t('widgets.presence.home_of', { n: home, total: entries.length })}</span>{/if}</h3>
  {#if !$deviceSource.loaded}
    <p class="meta" role="status">{host.t('common.loading')}</p>
  {:else if entries.length === 0}
    <p class="meta">{host.t('widgets.presence.empty')}</p>
  {:else}
    <ul>
      {#each entries as r (r.capabilityId)}
        <li data-kind={r.kind}>
          {#if showIcon}
            {@const own = entryIcon(config, r.capabilityId)}
            <span class="avatar" aria-hidden="true">{#if own}<Icon path={own} size="1.4em" />{:else}{initials(entryName(config, r.capabilityId, r.name))}{/if}</span>
          {/if}
          <span class="who">
            <span class="name">{entryName(config, r.capabilityId, r.name)}</span>
            {#if showDetail}<span class="meta" title={detail(r)}>{detail(r)}</span>{/if}
          </span>
        </li>
      {/each}
    </ul>
  {/if}
  </div>
</div>

<style>
  .presence {
    height: 100%;
    box-sizing: border-box;
    padding: var(--space-3);
    overflow: auto;
    min-width: 0;
  }
  h3 {
    font-size: var(--font-size-m);
    margin: 0 0 var(--space-2);
  }
  .summary {
    display: none;
  }
  .count {
    margin-inline-start: var(--space-1);
    font-weight: 400;
    color: var(--color-text-muted);
    font-size: var(--font-size-s);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: var(--space-2);
  }
  li {
    display: flex;
    align-items: center;
    gap: var(--space-3);
  }
  .avatar {
    flex: none;
    display: grid;
    place-items: center;
    width: 2.5rem;
    height: 2.5rem;
    border-radius: 50%;
    font-weight: 600;
    background: var(--color-surface-sunken);
    color: var(--color-text-muted);
    border: 2px solid transparent;
  }
  li[data-kind='home'] .avatar {
    background: var(--color-accent);
    color: var(--color-accent-text);
  }
  /* Away: a visible ring and the full text colour, not a faded avatar (contrast in light and dark). */
  li[data-kind='away'] .avatar,
  li[data-kind='unknown'] .avatar {
    color: var(--color-text);
    border-color: var(--color-border);
  }
  .who {
    display: grid;
    min-width: 0;
  }
  .name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-weight: 600;
  }
  .who .meta {
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    overflow: hidden;
  }
  /* Narrow: smaller avatars, the detail line is cut by ellipsis. */
  @container tile (max-width: 14rem) {
    .avatar {
      width: 2rem;
      height: 2rem;
      font-size: var(--font-size-s);
    }
    li {
      gap: var(--space-2);
    }
  }
  /* One column: avatar over name, no detail. */
  @container tile (max-width: 8rem) {
    li {
      flex-direction: column;
      align-items: flex-start;
      gap: 0.125rem;
      width: 100%;
    }
    .who {
      width: 100%;
    }
    .who .meta {
      display: none;
    }
    .name {
      font-size: var(--font-size-s);
    }
    h3 {
      font-size: var(--font-size-s);
    }
    ul {
      gap: var(--space-3);
    }
  }
  @container tile (max-height: 6.5rem) {
    .full {
      display: none;
    }
    .summary {
      display: flex;
      flex-wrap: wrap;
      align-items: center;
      align-content: center;
      gap: var(--space-1) var(--space-3);
      height: 100%;
      min-width: 0;
    }
    .big {
      font-size: var(--font-size-l);
      line-height: 1.15;
    }
  }
  .summary .meta {
    display: block;
    max-width: 100%;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  /* One cell: the summary shrinks to value and label. */
  @container tile (max-height: 6.5rem) and (max-width: 8rem) {
    .presence {
      padding: var(--space-2);
    }
    .summary {
      flex-direction: column;
      flex-wrap: nowrap;
      align-items: flex-start;
      justify-content: center;
      gap: 0;
    }
    .big {
      max-width: 100%;
      font-size: var(--font-size-m);
      line-height: 1.15;
      overflow: hidden;
      display: -webkit-box;
      -webkit-box-orient: vertical;
      -webkit-line-clamp: 2;
      line-clamp: 2;
    }
  }
</style>
