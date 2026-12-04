<script lang="ts">
  import type { Snippet } from 'svelte';
  import { bool } from '$lib/devices';
  import { appIcons, iconPath, namedIcon } from '$lib/icons';
  import { shows } from '../display';
  import type { WidgetProps } from '../contract';
  import { describe, isReadOnly, primaryAction, tileName, unavailableReason } from './describe';
  import TileBody from './TileBody.svelte';

  /**
   * `tile`: any capability — state as text, tap = its primary action
   * (switch, toggle, lock with confirmation), otherwise the details. Also the
   * base of the light, cover, lock and group widgets (group, children).
   * Display options: `icon` ("mdi:name", replaces the symbol), `show_state`
   * false hides the state line (problems like "Nicht verfügbar" stay).
   */
  let {
    bound,
    config,
    host,
    readOnly,
    size,
    group = false,
    children
  }: WidgetProps & { group?: boolean; children?: Snippet } = $props();

  const b = $derived(bound[0]);
  const s = $derived(b ? host.state(b.cap.id) : undefined);
  const isGroup = $derived(group || (b?.device.is_group ?? false));
  const d = $derived(b && s ? describe(b.cap, s, host.t, isGroup) : null);
  const action = $derived(b && s ? primaryAction(b.cap, s, isGroup) : null);
  const toggle = $derived(!!action && ['turn_on', 'turn_off', 'toggle'].includes(action.name));
  const icon = $derived.by(() => {
    const own = namedIcon(typeof config.icon === 'string' ? config.icon : null);
    if (own) return own;
    if (b?.cap.type === 'lock' && s) {
      const locked = bool(s.reported, 'locked');
      if (locked !== undefined) return locked ? appIcons.locked : appIcons.unlocked;
    }
    return iconPath(null, b?.cap.display_type);
  });
</script>

{#if b && s && d}
  <TileBody
    {host}
    capId={b.cap.id}
    name={tileName(b, config)}
    {icon}
    text={d.text}
    showState={shows(config, 'show_state')}
    active={d.active}
    pending={s.pending}
    unavailable={s.availability === 'unavailable'}
    reason={unavailableReason(s, host.t)}
    readOnly={isReadOnly(readOnly, b.cap) && (b.cap.commands ?? []).length > 0}
    {toggle}
    scale={size.h >= 2 ? 'l' : 'm'}
    onprimary={action ? () => void host.command(b.cap.id, action.name).catch(() => {}) : undefined}
    {children}
  />
{/if}
