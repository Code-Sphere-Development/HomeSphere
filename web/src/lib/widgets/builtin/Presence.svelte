<script lang="ts">
  import { onMount } from 'svelte';
  import { now } from '$lib/calendar/store.svelte';
  import { createCapabilityWatcher } from '$lib/live';
  import { states } from '$lib/ws';
  import type { WidgetProps } from '../contract';
  import { deviceSource } from '../device-source';
  import { initials, presenceRows, sinceText, visibleCaps, type PresenceRow } from '../home-data';

  /**
   * `presence` (Anwesenheit): who is home. The persons of the helpers and the
   * devices with a presence sensor (e.g. the HomeSphere app, with its zone);
   * home first, then by name, each with initials, the state and "seit
   * <Zeit>" from its last change. `show_devices` false: persons only.
   */
  let { config, host }: WidgetProps = $props();

  const rows = $derived(presenceRows($deviceSource.devices, (id) => $states.get(id), { devices: config.show_devices !== false }));
  const home = $derived(rows.filter((r) => r.kind === 'home').length);
  const at = $derived(new Date($now));
  const detail = (r: PresenceRow) =>
    [
      host.t(`widgets.presence.${r.kind}`) + (r.uncertain ? ` · ${host.t('widgets.presence.uncertain')}` : ''),
      r.kind !== 'unknown' ? r.zone : '',
      r.kind !== 'unknown' ? sinceText(r.since, at, host.t) : ''
    ]
      .filter(Boolean)
      .join(' · ');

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

<div class="presence">
  <h3>{host.t('widgets.presence.title')}{#if rows.length > 0} <span class="count">{host.t('widgets.presence.home_count', { n: home })}</span>{/if}</h3>
  {#if !$deviceSource.loaded}
    <p class="meta" role="status">{host.t('common.loading')}</p>
  {:else if rows.length === 0}
    <p class="meta">{host.t('widgets.presence.empty')}</p>
  {:else}
    <ul>
      {#each rows as r (r.capabilityId)}
        <li data-kind={r.kind}>
          <span class="avatar" aria-hidden="true">{initials(r.name)}</span>
          <span class="who">
            <span class="name">{r.name}</span>
            <span class="meta">{detail(r)}</span>
          </span>
        </li>
      {/each}
    </ul>
  {/if}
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
  .count {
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
  li[data-kind='away'] {
    opacity: 0.8;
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
</style>
