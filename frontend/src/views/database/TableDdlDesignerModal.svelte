<script lang="ts">
  import { UiButton, UiDialog, UiSelect, type UiSelectItem } from '../../components/ui';
  import { isDesktop } from '../../lib/invoke';
  import { copyText } from '../../lib/ui';
  import { databaseApi } from '../../modules/database/api';
  import TableAlterFields, { type AlterDraftState } from './TableAlterFields.svelte';

  interface ColumnSpecDraft {
    id: number;
    name: string;
    type: string;
    nullable: boolean;
    primaryKey: boolean;
    unique: boolean;
    default: string;
  }

  interface Props {
    open: boolean;
    engine: string;
    table: string;
    onClose: () => void;
    onLoadSql?: (sql: string) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { open, engine, table, onClose, onLoadSql, onLog }: Props = $props();

  const engineItems: UiSelectItem[] = [
    { value: 'mysql', label: 'MySQL' },
    { value: 'postgres', label: 'PostgreSQL' },
    { value: 'sqlite', label: 'SQLite' },
  ];

  let nextColId = 3;
  let mode = $state<'create' | 'alter'>('create');
  let selectedEngine = $state('sqlite');
  let tableName = $state('');
  let columns = $state<ColumnSpecDraft[]>([
    { id: 1, name: 'id', type: 'BIGINT', nullable: false, primaryKey: true, unique: false, default: '' },
    { id: 2, name: 'name', type: 'VARCHAR(255)', nullable: false, primaryKey: false, unique: false, default: '' },
  ]);

  let alterDraft = $state<AlterDraftState>({
    kind: 'AddColumn',
    colName: 'notes',
    colType: 'TEXT',
    colDefault: '',
    colNullable: true,
    colUnique: false,
    targetColName: '',
    newColName: '',
    newType: '',
    constraintName: '',
    refTable: '',
    refColumn: 'id',
    onDelete: '',
    onUpdate: '',
    indexName: '',
    indexColsText: '',
    indexUnique: false,
  });

  let previewSql = $state('');
  let busy = $state(false);
  let errMsg = $state('');
  let prevOpen = false;

  function normalizeEngine(raw: string): string {
    const low = raw.trim().toLowerCase();
    if (low === 'mysql' || low === 'postgres' || low === 'sqlite') return low;
    return 'sqlite';
  }

  $effect(() => {
    if (open && !prevOpen) {
      selectedEngine = normalizeEngine(engine);
      tableName = table || 'new_table';
      mode = table ? 'alter' : 'create';
      previewSql = '';
      errMsg = '';
    }
    prevOpen = open;
  });

  function addColumn() {
    columns = [
      ...columns,
      { id: nextColId++, name: '', type: 'TEXT', nullable: true, primaryKey: false, unique: false, default: '' },
    ];
  }

  function removeColumn(id: number) {
    if (columns.length <= 1) return;
    columns = columns.filter((c) => c.id !== id);
  }

  async function buildPreview() {
    errMsg = '';
    previewSql = '';
    if (!isDesktop('DBAPI')) {
      errMsg = 'SQL DDL preview requires desktop runtime.';
      return;
    }
    busy = true;
    try {
      let sql: string;
      if (mode === 'create') {
        const payload = columns.map((c) => ({
          name: c.name.trim(),
          type: c.type.trim(),
          nullable: c.nullable,
          primaryKey: c.primaryKey,
          unique: c.unique,
          default: c.default.trim(),
        }));
        sql = await databaseApi.previewTableCreateSQL(selectedEngine, tableName.trim(), payload);
      } else {
        const indexCols = alterDraft.indexColsText
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean);
        sql = await databaseApi.previewTableAlterSQL(selectedEngine, tableName.trim(), {
          kind: alterDraft.kind,
          column: {
            name: alterDraft.colName.trim(),
            type: alterDraft.colType.trim(),
            nullable: alterDraft.colNullable,
            primaryKey: false,
            unique: alterDraft.colUnique,
            default: alterDraft.colDefault.trim(),
          },
          columnName: alterDraft.targetColName.trim(),
          newColumnName: alterDraft.newColName.trim(),
          newType: alterDraft.newType.trim(),
          constraintName: alterDraft.constraintName.trim(),
          refTable: alterDraft.refTable.trim(),
          refColumn: alterDraft.refColumn.trim(),
          onDelete: alterDraft.onDelete,
          onUpdate: alterDraft.onUpdate,
          indexName: alterDraft.indexName.trim(),
          indexCols,
          unique: alterDraft.indexUnique,
        });
      }
      previewSql = sql;
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function copyPreview() {
    if (!previewSql) return;
    const ok = await copyText(previewSql);
    onLog('db', ok ? 'ok' : 'warn', ok ? `Copied DDL preview for ${tableName}` : 'Clipboard write failed.');
  }
</script>

<UiDialog
  {open}
  title="Visual DDL Designer"
  description="Generate validated SQL previews without executing changes."
  width="740px"
  ariaBusy={busy}
  {onClose}
>
  <div class="designer-wrap">
    <div class="designer-top">
      <div class="mode-group">
        <UiButton size="sm" variant={mode === 'create' ? 'primary' : 'default'} onclick={() => (mode = 'create')}>
          CREATE TABLE
        </UiButton>
        <UiButton size="sm" variant={mode === 'alter' ? 'primary' : 'default'} onclick={() => (mode = 'alter')}>
          ALTER TABLE
        </UiButton>
      </div>
      <div class="top-fields">
        <UiSelect
          items={engineItems}
          value={selectedEngine}
          onValueChange={(v) => (selectedEngine = v)}
          ariaLabel="Database dialect"
          compact
        />
        <input
          class="ui-input mono tbl-input"
          type="text"
          aria-label="Table name"
          placeholder="table_name"
          bind:value={tableName}
        />
      </div>
    </div>

    {#if mode === 'create'}
      <div class="cols-list">
        {#each columns as col (col.id)}
          <div class="col-row">
            <input
              class="ui-input mono"
              type="text"
              aria-label="Column name"
              placeholder="name"
              bind:value={col.name}
            />
            <input
              class="ui-input mono"
              type="text"
              aria-label="Column type"
              placeholder="VARCHAR(255)"
              bind:value={col.type}
            />
            <input
              class="ui-input mono"
              type="text"
              aria-label="Default value"
              placeholder="DEFAULT (optional)"
              bind:value={col.default}
            />
            <div class="col-flags">
              <label class="flag-item"><input type="checkbox" bind:checked={col.primaryKey} /><span>PK</span></label>
              <label class="flag-item"><input type="checkbox" bind:checked={col.nullable} /><span>NULL</span></label>
              <label class="flag-item"><input type="checkbox" bind:checked={col.unique} /><span>UNQ</span></label>
            </div>
            <UiButton
              size="sm"
              variant="ghost"
              disabled={columns.length <= 1}
              onclick={() => removeColumn(col.id)}
              ariaLabel="Remove column"
            >
              ×
            </UiButton>
          </div>
        {/each}
      </div>
      <div>
        <UiButton size="sm" icon="plus" onclick={addColumn}>Add column</UiButton>
      </div>
    {:else}
      <TableAlterFields bind:draft={alterDraft} />
    {/if}

    {#if errMsg}
      <div class="field-error" role="alert">{errMsg}</div>
    {/if}

    {#if previewSql}
      <div class="preview-box">
        <div class="preview-head">
          <span class="muted">SQL Preview (not executed)</span>
          <div class="row-gap-sm">
            {#if onLoadSql}
              <UiButton size="sm" icon="code" onclick={() => onLoadSql(previewSql)}>Load into SQL editor</UiButton>
            {/if}
            <UiButton size="sm" icon="copy" onclick={() => void copyPreview()}>Copy SQL</UiButton>
          </div>
        </div>
        <pre class="ddl-preview mono">{previewSql}</pre>
      </div>
    {/if}

    <div class="designer-actions">
      <UiButton size="sm" variant="ghost" onclick={onClose}>Close</UiButton>
      <UiButton size="sm" variant="primary" disabled={busy || !tableName.trim()} onclick={() => void buildPreview()}>
        {busy ? 'Generating…' : 'Preview SQL'}
      </UiButton>
    </div>
  </div>
</UiDialog>

<style>
  .designer-wrap {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .designer-top {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }
  .mode-group,
  .top-fields {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .tbl-input {
    width: 180px;
  }
  .cols-list {
    display: flex;
    flex-direction: column;
    gap: 6px;
    max-height: 220px;
    overflow-y: auto;
  }
  .col-row {
    display: grid;
    grid-template-columns: minmax(110px, 1fr) minmax(110px, 1fr) minmax(110px, 1fr) auto auto;
    gap: 6px;
    align-items: center;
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
  .preview-box {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .preview-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    font-size: 0.7857rem;
  }
  .ddl-preview {
    margin: 0;
    padding: 10px 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.8571rem;
    line-height: 1.45;
    max-height: 200px;
    overflow: auto;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .designer-actions {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
  }
</style>
