<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiEmptyState, UiSelect, type UiSelectItem } from '../../components/ui';
  import {
    defaultFkConstraintName,
    FK_ACTION_OPTIONS,
    newFkDraft,
    type DesignerEngine,
    type DesignerFkDraft,
  } from './tableDesignerState.svelte';

  interface Props {
    engine: DesignerEngine;
    tableName: string;
    availableColumns: string[];
    availableTables: string[];
    fks: DesignerFkDraft[];
    readOnly?: boolean;
  }

  let { engine, tableName, availableColumns, availableTables, fks = $bindable(), readOnly = false }: Props = $props();

  let draft = $state<DesignerFkDraft>(newFkDraft(''));

  const columnItems = $derived<UiSelectItem[]>(availableColumns.map((c) => ({ value: c, label: c })));
  const tableItems = $derived<UiSelectItem[]>(availableTables.map((t) => ({ value: t, label: t })));
  const actionItems: UiSelectItem[] = FK_ACTION_OPTIONS.map((v) => ({ value: v, label: v || 'Default' }));
  const canAdd = $derived(Boolean(draft.fromColumn.trim() && draft.toTable.trim() && draft.toColumn.trim()));

  function addFk() {
    if (readOnly || !canAdd) return;
    const item = newFkDraft(tableName, draft.fromColumn.trim());
    item.constraintName = draft.constraintName.trim() || defaultFkConstraintName(tableName, draft.fromColumn);
    item.toTable = draft.toTable.trim();
    item.toColumn = draft.toColumn.trim();
    item.onUpdate = draft.onUpdate;
    item.onDelete = draft.onDelete;
    fks = [...fks, item];
    draft = newFkDraft(tableName);
  }

  const removeFk = (key: string) => {
    if (!readOnly) fks = fks.filter((f) => f.key !== key);
  };
</script>

{#snippet fkEditor(fk: DesignerFkDraft, disabled: boolean, isNewForm: boolean)}
  <div class="fk-grid">
    <input
      class="ui-input mono"
      type="text"
      aria-label={isNewForm ? 'New foreign key constraint name' : 'Foreign key constraint name'}
      placeholder="fk_name (auto)"
      {disabled}
      bind:value={fk.constraintName}
    />
    <UiSelect
      compact
      fullWidth
      mono
      ariaLabel={`Local column for ${fk.constraintName || 'foreign key'}`}
      placeholder="Column…"
      items={columnItems}
      value={fk.fromColumn}
      {disabled}
      onValueChange={(v) => (fk.fromColumn = v)}
    />
    {#if tableItems.length > 0 && (availableTables.includes(fk.toTable) || !fk.toTable)}
      <UiSelect
        compact
        fullWidth
        mono
        ariaLabel={`Referenced table for ${fk.constraintName || 'foreign key'}`}
        placeholder="Ref table…"
        items={tableItems}
        value={fk.toTable}
        {disabled}
        onValueChange={(v) => (fk.toTable = v)}
      />
    {:else}
      <input
        class="ui-input mono"
        type="text"
        aria-label={`Referenced table for ${fk.constraintName || 'foreign key'}`}
        placeholder="ref_table"
        {disabled}
        bind:value={fk.toTable}
      />
    {/if}
    <input
      class="ui-input mono"
      type="text"
      aria-label={`Referenced column for ${fk.constraintName || 'foreign key'}`}
      placeholder="ref_col"
      {disabled}
      bind:value={fk.toColumn}
    />
  </div>
  <div class="fk-bottom">
    <div class="action-pair">
      <span class="form-label">ON UPDATE</span>
      <UiSelect
        compact
        mono
        ariaLabel={`ON UPDATE for ${fk.constraintName || 'foreign key'}`}
        items={actionItems}
        value={fk.onUpdate}
        {disabled}
        onValueChange={(v) => (fk.onUpdate = v)}
      />
    </div>
    <div class="action-pair">
      <span class="form-label">ON DELETE</span>
      <UiSelect
        compact
        mono
        ariaLabel={`ON DELETE for ${fk.constraintName || 'foreign key'}`}
        items={actionItems}
        value={fk.onDelete}
        {disabled}
        onValueChange={(v) => (fk.onDelete = v)}
      />
    </div>
    {#if isNewForm}
      <UiButton type="submit" size="sm" variant="primary" icon="plus" disabled={!canAdd}>Add FK</UiButton>
    {:else}
      <UiButton
        variant="icon"
        size="sm"
        icon="trash"
        className="danger"
        ariaLabel={`Remove foreign key ${fk.constraintName || fk.fromColumn}`}
        title="Remove foreign key"
        {disabled}
        onclick={() => removeFk(fk.key)}
      />
    {/if}
  </div>
{/snippet}

<div class="fk-tab">
  <div class="fk-head row-between">
    <div class="row-gap-sm">
      <span class="section-title">Foreign Keys</span>
      <span class="badge off">{fks.length}</span>
    </div>
  </div>

  {#if engine === 'sqlite'}
    <div class="inline-banner">
      <span class="row-gap-sm">
        <Icon name="info" size={14} />
        <span>SQLite cannot add or drop foreign keys via ALTER TABLE. Changes preview as recreation SQL comments.</span>
      </span>
    </div>
  {/if}

  <div class="fk-body">
    {#if !readOnly}
      <form
        class="fk-card fk-form"
        onsubmit={(e) => {
          e.preventDefault();
          addFk();
        }}
      >
        {@render fkEditor(draft, false, true)}
      </form>
    {/if}

    {#if fks.length === 0}
      <UiEmptyState
        icon="link"
        title="No foreign keys"
        description="Link a local column to a referenced table and column above."
        centered
      />
    {:else}
      <div class="stack-sm">
        {#each fks as fk (fk.key)}
          <div class={['fk-card', { 'is-new': Boolean(!fk.origKey) }]}>
            {@render fkEditor(fk, readOnly, false)}
          </div>
        {/each}
      </div>
    {/if}
  </div>
</div>

<style>
  .fk-tab {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }
  .fk-head {
    padding: 8px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
    flex: none;
  }
  .fk-body {
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow-y: auto;
    padding: 12px;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .fk-card {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 10px 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--surface);
  }
  .fk-form {
    background: var(--bg-ctx);
    border-style: dashed;
    border-color: var(--border-strong);
  }
  .fk-card.is-new {
    border-color: color-mix(in srgb, var(--teal) 45%, var(--border));
    background: color-mix(in srgb, var(--teal-bg) 35%, var(--surface));
  }
  .fk-grid {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: 8px;
  }
  .fk-grid :global(.ui-input) {
    height: var(--input-h-sm);
    font-size: 0.8571rem;
  }
  .fk-bottom {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    flex-wrap: wrap;
    gap: 10px;
  }
  .action-pair {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }
  @media (max-width: 900px) {
    .fk-grid {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
  }
</style>
