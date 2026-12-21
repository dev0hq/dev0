<script lang="ts">
  import { UiSelect, type UiSelectItem } from '../../components/ui';

  export interface AlterDraftState {
    kind: string;
    colName: string;
    colType: string;
    colDefault: string;
    colNullable: boolean;
    colUnique: boolean;
    targetColName: string;
    newColName: string;
    newType: string;
    constraintName: string;
    refTable: string;
    refColumn: string;
    onDelete: string;
    onUpdate: string;
    indexName: string;
    indexColsText: string;
    indexUnique: boolean;
  }

  interface Props {
    draft: AlterDraftState;
  }

  let { draft = $bindable() }: Props = $props();

  const alterOpItems: UiSelectItem[] = [
    { value: 'AddColumn', label: 'Add column' },
    { value: 'DropColumn', label: 'Drop column' },
    { value: 'RenameColumn', label: 'Rename column' },
    { value: 'AlterColumnType', label: 'Alter column type' },
    { value: 'AddForeignKey', label: 'Add foreign key' },
    { value: 'AddIndex', label: 'Add index' },
    { value: 'DropIndex', label: 'Drop index' },
  ];

  const fkActionItems: UiSelectItem[] = [
    { value: '', label: 'Default action' },
    { value: 'NO ACTION', label: 'NO ACTION' },
    { value: 'RESTRICT', label: 'RESTRICT' },
    { value: 'CASCADE', label: 'CASCADE' },
    { value: 'SET NULL', label: 'SET NULL' },
    { value: 'SET DEFAULT', label: 'SET DEFAULT' },
  ];
</script>

<div class="alter-box">
  <UiSelect
    items={alterOpItems}
    value={draft.kind}
    onValueChange={(v) => (draft.kind = v)}
    ariaLabel="Alter operation"
    compact
  />

  {#if draft.kind === 'AddColumn'}
    <div class="col-row">
      <input
        class="ui-input mono"
        type="text"
        aria-label="New column name"
        placeholder="column_name"
        bind:value={draft.colName}
      />
      <input
        class="ui-input mono"
        type="text"
        aria-label="New column type"
        placeholder="TEXT"
        bind:value={draft.colType}
      />
      <input
        class="ui-input mono"
        type="text"
        aria-label="New column default"
        placeholder="DEFAULT (optional)"
        bind:value={draft.colDefault}
      />
      <div class="col-flags">
        <label class="flag-item"><input type="checkbox" bind:checked={draft.colNullable} /><span>NULL</span></label>
        <label class="flag-item"><input type="checkbox" bind:checked={draft.colUnique} /><span>UNQ</span></label>
      </div>
    </div>
  {:else if draft.kind === 'DropColumn'}
    <input
      class="ui-input mono"
      type="text"
      aria-label="Column name to drop"
      placeholder="column_to_drop"
      bind:value={draft.targetColName}
    />
  {:else if draft.kind === 'RenameColumn'}
    <div class="pair-grid">
      <input
        class="ui-input mono"
        type="text"
        aria-label="Current column name"
        placeholder="current_column"
        bind:value={draft.targetColName}
      />
      <input
        class="ui-input mono"
        type="text"
        aria-label="New column name"
        placeholder="new_column_name"
        bind:value={draft.newColName}
      />
    </div>
  {:else if draft.kind === 'AlterColumnType'}
    <div class="pair-grid">
      <input
        class="ui-input mono"
        type="text"
        aria-label="Column name"
        placeholder="column_name"
        bind:value={draft.targetColName}
      />
      <input
        class="ui-input mono"
        type="text"
        aria-label="New SQL type"
        placeholder="VARCHAR(500)"
        bind:value={draft.newType}
      />
    </div>
  {:else if draft.kind === 'AddForeignKey'}
    <div class="fk-grid">
      <input
        class="ui-input mono"
        type="text"
        aria-label="Local column name"
        placeholder="user_id"
        bind:value={draft.targetColName}
      />
      <input
        class="ui-input mono"
        type="text"
        aria-label="Referenced table"
        placeholder="users"
        bind:value={draft.refTable}
      />
      <input
        class="ui-input mono"
        type="text"
        aria-label="Referenced column"
        placeholder="id"
        bind:value={draft.refColumn}
      />
    </div>
    <div class="fk-grid">
      <input
        class="ui-input mono"
        type="text"
        aria-label="Constraint name (optional)"
        placeholder="fk_orders_user_id (optional)"
        bind:value={draft.constraintName}
      />
      <UiSelect
        compact
        ariaLabel="ON DELETE action"
        items={fkActionItems}
        value={draft.onDelete}
        onValueChange={(v) => (draft.onDelete = v)}
      />
      <UiSelect
        compact
        ariaLabel="ON UPDATE action"
        items={fkActionItems}
        value={draft.onUpdate}
        onValueChange={(v) => (draft.onUpdate = v)}
      />
    </div>
  {:else if draft.kind === 'AddIndex'}
    <div class="idx-grid">
      <input
        class="ui-input mono"
        type="text"
        aria-label="Index name"
        placeholder="idx_table_col"
        bind:value={draft.indexName}
      />
      <input
        class="ui-input mono"
        type="text"
        aria-label="Index columns (comma-separated)"
        placeholder="col1, col2"
        bind:value={draft.indexColsText}
      />
      <label class="flag-item"><input type="checkbox" bind:checked={draft.indexUnique} /><span>UNIQUE</span></label>
    </div>
  {:else}
    <input
      class="ui-input mono"
      type="text"
      aria-label="Index name to drop"
      placeholder="idx_to_drop"
      bind:value={draft.indexName}
    />
  {/if}
</div>

<style>
  .alter-box {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .col-row {
    display: grid;
    grid-template-columns: minmax(110px, 1fr) minmax(110px, 1fr) minmax(110px, 1fr) auto;
    gap: 6px;
    align-items: center;
  }
  .pair-grid {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 6px;
  }
  .fk-grid,
  .idx-grid {
    display: grid;
    grid-template-columns: 1fr 1fr auto;
    gap: 6px;
    align-items: center;
  }
  .fk-grid {
    grid-template-columns: 1fr 1fr 1fr;
  }
  .col-flags {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 0.7857rem;
  }
  .flag-item {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    color: var(--text-2);
    white-space: nowrap;
  }
</style>
