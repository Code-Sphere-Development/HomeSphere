<script lang="ts">
  import LightsOffButton from '$lib/components/dashboard/LightsOffButton.svelte';
  import type { WidgetProps } from '../contract';

  /**
   * `lights_off`: the "Alle aus" chip of the subheader. `bound` holds the
   * viewer's lights (no groups, like the "Lichter an" chip; a group follows
   * its members); the button switches off those that are on and that the
   * viewer may control, through the host (no confirmation, no PIN).
   */
  let { bound, host, readOnly }: WidgetProps = $props();
</script>

<LightsOffButton
  variant="chip"
  {bound}
  stateOf={(id) => host.state(id)}
  send={(id, name) => host.command(id, name)}
  label={host.t('dashboard.lights_off.all')}
  ariaLabel={host.t('dashboard.lights_off.all_aria')}
  disabled={readOnly}
/>
