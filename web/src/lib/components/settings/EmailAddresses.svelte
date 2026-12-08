<script lang="ts">
  import { t } from '$lib/i18n';

  /**
   * The e-mail section of a user form: the primary address and a list of
   * additional ones (max 10). `draft` is the text of the "add" input; the
   * parent adds it on save (see withDraft) so a typed address is not lost.
   */
  let {
    primary = $bindable(''),
    extras = $bindable<string[]>([]),
    draft = $bindable('')
  }: { primary?: string; extras?: string[]; draft?: string } = $props();

  const MAX = 10;
  const same = (a: string, b: string) => a.trim().toLowerCase() === b.trim().toLowerCase();

  function add() {
    const v = draft.trim();
    if (!v) return;
    if (!same(v, primary) && !extras.some((e) => same(e, v)) && extras.length < MAX) extras = [...extras, v];
    draft = '';
  }
  function remove(i: number) {
    extras = extras.filter((_, j) => j !== i);
  }
  function onkey(e: KeyboardEvent) {
    if (e.key === 'Enter') {
      e.preventDefault(); // Enter adds the address, it does not save the form
      add();
    }
  }
</script>

<fieldset class="emails">
  <legend>{t('common.emails_title')}</legend>
  <label class="field">
    <span>{t('common.email_primary')}</span>
    <input type="email" bind:value={primary} maxlength="254" autocomplete="email" />
  </label>
  {#if extras.length === 0}
    <p class="meta">{t('common.email_extra_none')}</p>
  {:else}
    <ul class="rows">
      {#each extras as address, i (address)}
        <li>
          <input type="email" value={address} readonly aria-label={t('common.email_extra_label')} />
          <button type="button" class="secondary" onclick={() => remove(i)}>{t('common.email_extra_remove', { address })}</button>
        </li>
      {/each}
    </ul>
  {/if}
  {#if extras.length < MAX}
    <div class="rows add">
      <input
        type="email"
        bind:value={draft}
        maxlength="254"
        autocomplete="off"
        aria-label={t('common.email_extra_label')}
        placeholder={t('common.email_extra_label')}
        onkeydown={onkey}
      />
      <button type="button" class="secondary" onclick={add} disabled={!draft.trim()}>{t('common.email_extra_add')}</button>
    </div>
  {/if}
  <small class="meta">{t('common.email_hint')}</small>
</fieldset>

<style>
  .emails {
    display: grid;
    gap: var(--space-2);
    margin: 0;
    padding: 0;
    border: 0;
    min-width: 0;
  }
  legend {
    padding: 0;
    margin-bottom: var(--space-2);
    font-weight: 600;
  }
  .rows,
  ul.rows {
    display: flex;
    gap: var(--space-2);
    align-items: center;
    margin: 0;
    padding: 0;
    list-style: none;
  }
  ul.rows {
    flex-direction: column;
    align-items: stretch;
  }
  ul.rows li {
    display: flex;
    gap: var(--space-2);
    align-items: center;
  }
  .rows input,
  ul.rows input {
    flex: 1;
    min-width: 0;
    box-sizing: border-box;
  }
  .rows button {
    flex: none;
  }
  @media (max-width: 30rem) {
    .rows.add,
    ul.rows li {
      flex-wrap: wrap;
    }
    .rows button {
      flex: 1 1 100%;
    }
  }
</style>
