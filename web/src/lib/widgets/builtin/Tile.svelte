<script lang="ts">
  import type { Snippet } from 'svelte';
  import { bool } from '$lib/devices';
  import { appIcons, iconPath, namedIcon } from '$lib/icons';
  import { shows } from '../display';
  import { tileStyle } from '../ha-widgets';
  import type { WidgetProps } from '../contract';
  import { describe, isReadOnly, mediaKind, primaryAction, tileName, unavailableReason } from './describe';
  import { roomOf, useSectionRoom } from '../room-name';
  import TileBody from './TileBody.svelte';

  /**
   * `tile`: any capability — state as text, tap = its primary action
   * (switch, toggle, lock with confirmation), otherwise the details. Also the
   * base of the light, cover, lock and group widgets (group, children).
   * Display options: `icon` ("mdi:name", replaces the symbol), `show_state`
   * false hides the state line (problems like "Nicht verfügbar" stay);
   * `style` "pill" rounds it into a pill, `layout` "vertical" puts the symbol
   * above the name. `level`/`onlevel` (a dimmable light) and `warm` (a
   * heating thermostat) are handed down by the light and climate widgets; `stateText` replaces the state
   * line (the vacuum widget adds the battery).
   */
  let {
    bound,
    config,
    host,
    readOnly,
    size,
    group = false,
    level,
    onlevel,
    showLevel = false,
    warm = false,
    stateText,
    children
  }: WidgetProps & { stateText?: string; group?: boolean; level?: number; onlevel?: (value: number) => void; showLevel?: boolean; warm?: boolean; children?: Snippet } = $props();
  const b = $derived(bound[0]);
  // Every kind of tile shows "on" in the one theme colour unless the tile has its own `active_color`.
  const look = $derived(tileStyle(config));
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
    if (b?.cap.type === 'media_player' && s) {
      const kind = mediaKind(b.cap, s.reported);
      if (kind) return kind === 'audio' ? appIcons.speaker : appIcons.television;
    }
    return iconPath(null, b?.cap.display_type);
  });
  // The room of the section the tile stands in (empty elsewhere): left out of the name shown, kept in the title and for assistive technology.
  const section = useSectionRoom();
  const room = $derived(b ? roomOf(section(), b.device) : '');
  const fullName = $derived(b ? tileName(b, config) : '');
  const name = $derived(b ? tileName(b, config, room) : '');
</script>

{#if b && s && d}
  <TileBody
    {host}
    capId={b.cap.id}
    {name}
    {fullName}
    {icon}
    text={stateText ?? d.text}
    showState={shows(config, 'show_state')}
    active={d.active}
    pending={s.pending}
    unavailable={s.availability === 'unavailable'}
    reason={unavailableReason(s, host.t)}
    readOnly={isReadOnly(readOnly, b.cap) && (b.cap.commands ?? []).length > 0}
    {toggle}
    scale={size.h >= 2 ? 'l' : 'm'}
    pill={look.pill}
    wide={size.w >= 2}
    accent={look.accent}
    vertical={look.vertical}
    {warm}
    {level}
    {onlevel}
    {showLevel}
    levelLabel={host.t('controls.brightness')}
    onprimary={action ? () => void host.command(b.cap.id, action.name).catch(() => {}) : undefined}
    {children}
  />
{/if}
