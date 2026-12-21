<script lang="ts">
  import { UiButton, UiDialog } from '../../components/ui';
  import { databaseApi } from '../../modules/database/api';
  import type { ColumnInfo, DBConnection } from '../../lib/types';

  interface Props {
    open: boolean;
    active: DBConnection | null;
    activeTable: string;
    tableCols: ColumnInfo[];
    onClose: () => void;
    onInserted: (connId: string, table: string) => Promise<void> | void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { open, active, activeTable, tableCols, onClose, onInserted, onLog }: Props = $props();

  let insertErr = $state('');
  let inserting = $state(false);
  let insertValues = $state<Record<string, { val: string; isNull: boolean; omit: boolean }>>({});
  let prevOpen = false;

  $effect(() => {
    if (open && !prevOpen) {
      const init: Record<string, { val: string; isNull: boolean; omit: boolean }> = {};
      for (const col of tableCols) {
        init[col.name] = {
          val: '',
          isNull: false,
          omit: col.primaryKey || col.default !== undefined,
        };
      }
      insertValues = init;
      insertErr = '';
    }
    prevOpen = open;
  });

  async function submitInsertRow() {
    if (!active || !activeTable || inserting) return;
    const values: Record<string, unknown> = {};
    for (const col of tableCols) {
      const entry = insertValues[col.name];
      if (!entry || entry.omit) continue;
      values[col.name] = entry.isNull ? null : entry.val;
    }
    if (Object.keys(values).length === 0) {
      insertErr = 'Provide at least one column value (or uncheck Omit).';
      return;
    }
    inserting = true;
    insertErr = '';
    try {
      const connId = active.id;
      const table = activeTable;
      await databaseApi.insertDBRow(connId, table, values);
      onLog('db', 'ok', `Inserted row into ${table}`);
      onClose();
      await onInserted(connId, table);
    } catch (err) {
      insertErr = String(err);
    } finally {
      inserting = false;
    }
  }
</script>

<UiDialog
  {open}
  onClose={() => {
    if (!inserting) onClose();
  }}
  title={`Insert row — ${activeTable}`}
  level="modal"
  width="560px"
  dismissible={!inserting}
>
  <form
    class="stack"
    onsubmit={(e) => {
      e.preventDefault();
      void submitInsertRow();
    }}
  >
    <div class="insert-fields">
      {#each tableCols as col (col.name)}
        {#if insertValues[col.name]}
          <div class="insert-row">
            <label for={`ins-${col.name}`} class="mono">
              {col.name} <span class="muted">({col.type}{col.primaryKey ? ', PK' : ''})</span>
            </label>
            <input
              id={`ins-${col.name}`}
              class="ui-input mono"
              disabled={insertValues[col.name].omit || insertValues[col.name].isNull}
              placeholder={insertValues[col.name].omit
                ? 'Use default / auto'
                : insertValues[col.name].isNull
                  ? 'NULL'
                  : col.type}
              bind:value={insertValues[col.name].val}
            />
            <div class="insert-flags">
              <label class="chk">
                <input type="checkbox" bind:checked={insertValues[col.name].omit} />
                <span>Omit</span>
              </label>
              <label class="chk">
                <input
                  type="checkbox"
                  disabled={insertValues[col.name].omit}
                  bind:checked={insertValues[col.name].isNull}
                />
                <span>NULL</span>
              </label>
            </div>
          </div>
        {/if}
      {/each}
    </div>
    {#if insertErr}<div class="field-error" role="alert">{insertErr}</div>{/if}
    <div class="form-actions">
      <UiButton disabled={inserting} onclick={onClose}>Cancel</UiButton>
      <UiButton variant="primary" type="submit" disabled={inserting} loading={inserting}>
        {inserting ? 'Inserting…' : 'Insert row'}
      </UiButton>
    </div>
  </form>
</UiDialog>

<style>
  .insert-fields {
    display: flex;
    flex-direction: column;
    gap: 10px;
    max-height: 55dvh;
    overflow-y: auto;
  }
  .insert-row {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 0.8571rem;
  }
  .insert-flags {
    display: flex;
    gap: 12px;
  }
  .chk {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 0.8571rem;
    color: var(--text-2);
    white-space: nowrap;
    cursor: pointer;
  }
  .chk input {
    margin: 0;
  }
</style>
