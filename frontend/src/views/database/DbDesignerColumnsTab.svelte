<script lang="ts">
  import { UiButton, UiEmptyState } from '../../components/ui';
  import { getTypeSuggestions, type DesignerColumnDraft, type DesignerEngine } from './tableDesignerState.svelte';

  interface Props {
    engine: DesignerEngine;
    columns: DesignerColumnDraft[];
    readOnly?: boolean;
    onAdd: () => void;
    onDelete: (index: number) => void;
    onMoveUp: (index: number) => void;
    onMoveDown: (index: number) => void;
  }

  let { engine, columns = $bindable(), readOnly = false, onAdd, onDelete, onMoveUp, onMoveDown }: Props = $props();

  const suggestions = $derived(getTypeSuggestions(engine));
  const listId = $derived(`db-designer-types-${engine}`);

  function onTogglePrimaryKey(col: DesignerColumnDraft, checked: boolean) {
    col.primaryKey = checked;
    if (checked) {
      col.nullable = false;
      col.unique = false;
    }
  }
</script>

<datalist id={listId}>
  {#each suggestions as t (t)}
    <option value={t}></option>
  {/each}
</datalist>

<div class="cols-tab">
  <div class="cols-head row-between">
    <div class="row-gap-sm">
      <span class="section-title">Columns</span>
      <span class="badge off">{columns.length}</span>
    </div>
    <UiButton size="sm" icon="plus" disabled={readOnly} onclick={onAdd}>Add column</UiButton>
  </div>

  {#if columns.length === 0}
    <UiEmptyState
      icon="table"
      title="No columns defined"
      description="Add at least one column to define this table structure."
      centered
    >
      {#snippet action()}
        <UiButton size="sm" variant="primary" icon="plus" disabled={readOnly} onclick={onAdd}>Add column</UiButton>
      {/snippet}
    </UiEmptyState>
  {:else}
    <div class="grid-scroll">
      <table class="designer-table" aria-label="Table columns designer">
        <thead>
          <tr>
            <th class="col-ord">#</th>
            <th class="col-name">Name</th>
            <th class="col-type">Type</th>
            <th class="col-flag" title="Allow NULL values">Null</th>
            <th class="col-flag" title="Primary key">PK</th>
            <th class="col-flag" title="Auto-increment / identity">AI</th>
            <th class="col-flag" title="Unique constraint">Unq</th>
            <th class="col-default">Default</th>
            <th class="col-comment">Comment</th>
            <th class="col-actions">Actions</th>
          </tr>
        </thead>
        <tbody>
          {#each columns as col, i (col.key)}
            <tr class={{ 'is-new': Boolean(!col.origName) }}>
              <td class="col-ord mono muted">{i + 1}</td>
              <td class="col-name">
                <input
                  class="ui-input cell-input mono"
                  type="text"
                  list={undefined}
                  aria-label={`Column ${i + 1} name`}
                  placeholder="column_name"
                  disabled={readOnly}
                  bind:value={col.name}
                />
              </td>
              <td class="col-type">
                <input
                  class="ui-input cell-input mono"
                  type="text"
                  list={listId}
                  aria-label={`Column ${i + 1} data type`}
                  placeholder="TEXT"
                  disabled={readOnly}
                  bind:value={col.type}
                />
              </td>
              <td class="col-flag">
                <input
                  class="flag-check"
                  type="checkbox"
                  aria-label={`Column ${col.name || i + 1} nullable`}
                  disabled={readOnly || col.primaryKey}
                  bind:checked={col.nullable}
                />
              </td>
              <td class="col-flag">
                <input
                  class="flag-check"
                  type="checkbox"
                  aria-label={`Column ${col.name || i + 1} primary key`}
                  disabled={readOnly}
                  checked={col.primaryKey}
                  onchange={(e) => onTogglePrimaryKey(col, (e.currentTarget as HTMLInputElement).checked)}
                />
              </td>
              <td class="col-flag">
                <input
                  class="flag-check"
                  type="checkbox"
                  aria-label={`Column ${col.name || i + 1} auto increment`}
                  disabled={readOnly}
                  bind:checked={col.autoIncrement}
                />
              </td>
              <td class="col-flag">
                <input
                  class="flag-check"
                  type="checkbox"
                  aria-label={`Column ${col.name || i + 1} unique`}
                  disabled={readOnly || col.primaryKey}
                  bind:checked={col.unique}
                />
              </td>
              <td class="col-default">
                <input
                  class="ui-input cell-input mono"
                  type="text"
                  aria-label={`Column ${col.name || i + 1} default value`}
                  placeholder="None"
                  disabled={readOnly}
                  bind:value={col.defaultValue}
                />
              </td>
              <td class="col-comment">
                <input
                  class="ui-input cell-input"
                  type="text"
                  aria-label={`Column ${col.name || i + 1} comment`}
                  placeholder={engine === 'sqlite' ? 'N/A' : 'Optional note'}
                  disabled={readOnly || engine === 'sqlite'}
                  bind:value={col.comment}
                />
              </td>
              <td class="col-actions">
                <div class="act-group">
                  <UiButton
                    variant="icon"
                    size="sm"
                    icon="arrow-up"
                    ariaLabel={`Move ${col.name || `column ${i + 1}`} up`}
                    title="Move up"
                    disabled={readOnly || i === 0}
                    onclick={() => onMoveUp(i)}
                  />
                  <UiButton
                    variant="icon"
                    size="sm"
                    icon="arrow-down"
                    ariaLabel={`Move ${col.name || `column ${i + 1}`} down`}
                    title="Move down"
                    disabled={readOnly || i === columns.length - 1}
                    onclick={() => onMoveDown(i)}
                  />
                  <UiButton
                    variant="icon"
                    size="sm"
                    icon="trash"
                    className="danger"
                    ariaLabel={`Delete ${col.name || `column ${i + 1}`}`}
                    title="Delete column"
                    disabled={readOnly || columns.length <= 1}
                    onclick={() => onDelete(i)}
                  />
                </div>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}

  {#if engine === 'sqlite'}
    <p class="engine-note muted">
      SQLite supports adding, renaming, and dropping columns directly. Changing type, nullability, or default requires
      recreating the table (shown as advisory comments in SQL preview).
    </p>
  {/if}
</div>

<style>
  .cols-tab {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }

  .cols-head {
    padding: 8px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
    flex: none;
  }

  .grid-scroll {
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow: auto;
  }

  .designer-table {
    width: 100%;
    min-width: 780px;
    border-collapse: collapse;
    font-size: 0.8571rem;
  }

  .designer-table thead th {
    position: sticky;
    top: 0;
    z-index: var(--z-sticky);
    padding: 7px 8px;
    font-size: 0.7857rem;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    white-space: nowrap;
  }

  .designer-table tbody td {
    padding: 4px 6px;
    border-bottom: 1px solid var(--border);
    vertical-align: middle;
  }

  .designer-table tbody tr:hover {
    background: var(--row-hover);
  }

  .designer-table tbody tr.is-new {
    background: color-mix(in srgb, var(--teal-bg) 42%, transparent);
  }

  .col-ord {
    width: 34px;
    text-align: center;
  }

  .col-name {
    min-width: 140px;
    width: 18%;
  }

  .col-type {
    min-width: 140px;
    width: 18%;
  }

  .col-flag {
    width: 44px;
    text-align: center;
  }

  .col-default {
    min-width: 110px;
    width: 14%;
  }

  .col-comment {
    min-width: 130px;
    width: 18%;
  }

  .col-actions {
    width: 90px;
    text-align: right;
  }

  .cell-input {
    width: 100%;
    height: var(--input-h-sm);
    padding: 0 7px;
    font-size: 0.8571rem;
    border-radius: var(--radius-sm);
    border-color: var(--border);
    background: var(--bg-deep);
  }

  .cell-input:focus-visible {
    border-color: var(--accent);
  }

  .flag-check {
    width: 14px;
    height: 14px;
    accent-color: var(--accent);
    cursor: pointer;
    vertical-align: middle;
  }

  .flag-check:disabled {
    cursor: not-allowed;
    opacity: 0.45;
  }

  .act-group {
    display: inline-flex;
    align-items: center;
    justify-content: flex-end;
    gap: 2px;
  }

  .engine-note {
    margin: 0;
    padding: 7px 12px;
    border-top: 1px solid var(--border);
    background: var(--bg-ctx);
    font-size: 0.7857rem;
    flex: none;
  }
</style>
