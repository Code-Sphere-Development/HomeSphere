<script lang="ts">
  import { t } from '$lib/i18n';
  import { COMPARE_OPS, issuesAt, num, OP_SYMBOL, str, valueKind, type Node } from '$lib/automations';
  import CapabilityPicker from './CapabilityPicker.svelte';
  import DurationInput from './DurationInput.svelte';
  import Field from './Field.svelte';
  import ValueInput from './ValueInput.svelte';
  import { getEnv } from './env.svelte';

  /**
   * The fields of a state trigger ("Lampe wird an", "Temperatur > 25") or a
   * state condition ("Lampe ist an"): a capability and either a value (with an
   * optional previous value) or a comparison on one key, and how long it must
   * hold. Fields the form does not show stay in the node untouched.
   */
  let { node = $bindable(), path, trigger }: { node: Node; path: string; trigger: boolean } = $props();

  const env = getEnv();
  const cap = $derived(env.cap(node.capability_id));
  const compare = $derived(!!node.op);
  const at = (f: string) => issuesAt(env.issues, path, f);

  function setMode(e: Event) {
    const cmp = (e.currentTarget as HTMLSelectElement).value === 'compare';
    if (cmp) {
      delete node.to;
      delete node.from;
      node.op = valueKind(cap).kind === 'number' ? 'gt' : 'eq';
    } else {
      delete node.op;
      delete node.value;
      delete node.key;
    }
  }
  function setFor(s: number) {
    if (s > 0) node.for_seconds = s;
    else delete node.for_seconds;
  }
  const clearEmpty = (k: string) => {
    if (node[k] === undefined || node[k] === '') delete node[k];
  };
</script>

<CapabilityPicker
  bind:value={() => str(node, 'capability_id'), (v) => (node.capability_id = v)}
  label={t('automations.fields.capability_id')}
  accept={(c) => c.type !== 'event' && c.type !== 'camera'}
  issues={at('capability_id')}
/>
<div class="ae-grid">
  <Field label={t('automations.state_check')}>
    <select value={compare ? 'compare' : 'value'} onchange={setMode}>
      <option value="value">{t(trigger ? 'automations.state_becomes' : 'automations.state_is')}</option>
      <option value="compare">{t('automations.state_compare')}</option>
    </select>
  </Field>
  {#if compare}
    <Field label={t('automations.fields.op')} issues={at('op')}>
      <select value={node.op} onchange={(e) => (node.op = e.currentTarget.value)}>
        {#each COMPARE_OPS as o (o)}<option value={o}>{OP_SYMBOL[o]} {t(`automations.ops.${o}`)}</option>{/each}
      </select>
    </Field>
    <ValueInput bind:value={node.value} {cap} numeric={['gt', 'lt', 'ge', 'le'].includes(str(node, 'op'))} label={t('automations.fields.value')} issues={at('value')} />
  {:else}
    <ValueInput bind:value={node.to} {cap} optional={trigger} label={t(trigger ? 'automations.fields.to_trigger' : 'automations.fields.to_cond')} issues={at('to')} />
  {/if}
  <DurationInput
    bind:seconds={() => num(node, 'for_seconds'), setFor}
    label={t(trigger ? 'automations.fields.for_trigger' : 'automations.fields.for_cond')}
    hint={t(trigger ? 'automations.for_trigger_hint' : 'automations.for_cond_hint')}
    issues={at('for_seconds')}
  />
</div>
<details class="ae-adv" open={!!node.key || (trigger && node.from !== undefined)}>
  <summary>{t('automations.advanced')}</summary>
  <div class="ae-grid">
    <Field label={t('automations.fields.key')} hint={t('automations.key_hint')}>
      <input value={str(node, 'key')} oninput={(e) => { node.key = e.currentTarget.value.trim(); clearEmpty('key'); }} autocomplete="off" />
    </Field>
    {#if trigger && !compare}
      <ValueInput bind:value={node.from} {cap} optional label={t('automations.fields.from')} />
    {/if}
  </div>
</details>
