<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiAlertDialog, UiButton, UiCodeEditor, UiEmptyState, UiTabs, type UiTabItem } from '../../components/ui';
  import { isDesktop } from '../../lib/invoke';
  import type { TableFullSchema } from '../../lib/types';
  import { copyText } from '../../lib/ui';
  import { databaseApi } from '../../modules/database/api';
  import DbDesignerColumnsTab from './DbDesignerColumnsTab.svelte';
  import DbDesignerFksTab from './DbDesignerFksTab.svelte';
  import DbDesignerIndexesTab from './DbDesignerIndexesTab.svelte';
  import DbDesignerOptionsTab from './DbDesignerOptionsTab.svelte';
  import {
    buildAlterOps,
    buildCreateColumnSpecs,
    buildCreateExtraOps,
    countPendingChanges,
    createDraftFromSchema,
    createEmptyDraft,
    filterExecutableStatements,
    newColumnDraft,
    normalizeDesignerEngine,
    validateDraft,
    type DesignerDraft,
  } from './tableDesignerState.svelte';

  interface Props {
    mode?: 'alter' | 'create';
    connId: string;
    database?: string;
    engine: string;
    table?: string;
    availableTables?: string[];
    isProd?: boolean;
    isReadOnly?: boolean;
    onApplied?: (savedTableName: string) => void;
    onOpenInQuery?: (sql: string) => void;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let {
    mode = 'alter',
    connId,
    database = '',
    engine,
    table = '',
    availableTables = [],
    isProd = false,
    isReadOnly = false,
    onApplied,
    onOpenInQuery,
    onLog,
  }: Props = $props();

  let activeTab = $state('columns');
  let initialSchema = $state<TableFullSchema | null>(null);
  let draft = $state<DesignerDraft>(createEmptyDraft('sqlite', 'new_table'));
  let loading = $state(false);
  let loadError = $state('');
  let previewStmts = $state<string[]>([]);
  let previewBusy = $state(false);
  let previewError = $state('');
  let saving = $state(false);
  let saveError = $state('');
  let prodConfirmOpen = $state(false);
  let loadSeq = 0;
  let previewSeq = 0;
  let previewTimer: ReturnType<typeof setTimeout> | null = null;

  const availableColumns = $derived(draft.columns.map((c) => c.name.trim()).filter(Boolean));
  const pendingCount = $derived(countPendingChanges(initialSchema, draft));
  const validationErrors = $derived(validateDraft(draft));
  const stmtSplit = $derived(filterExecutableStatements(previewStmts));
  const pendingSqlText = $derived(previewStmts.join('\n\n'));
  const tabs = $derived<UiTabItem[]>([
    { id: 'columns', label: 'Columns', icon: 'table', count: draft.columns.length },
    { id: 'indexes', label: 'Indexes', icon: 'hash', count: draft.indexes.length },
    { id: 'fks', label: 'Foreign Keys', icon: 'link', count: draft.fks.length },
    { id: 'options', label: 'Options', icon: 'sliders' },
    { id: 'sql', label: 'SQL', icon: 'code', count: stmtSplit.executable.length || undefined },
  ]);

  const log = (level: string, msg: string) => onLog?.('db', level, msg);

  async function loadTarget() {
    const seq = ++loadSeq;
    loadError = saveError = previewError = '';
    previewStmts = [];
    prodConfirmOpen = false;
    if (mode === 'create' || !connId || !table || !isDesktop('DBAPI')) {
      initialSchema = null;
      draft = createEmptyDraft(engine, mode === 'create' ? table || 'new_table' : table);
      loadError = mode === 'alter' && connId && table ? 'Table designer requires desktop runtime.' : '';
      loading = false;
      return;
    }
    loading = true;
    try {
      const schema = await databaseApi.getDBTableFullSchema(connId, database, table);
      if (seq !== loadSeq) return;
      initialSchema = schema;
      draft = createDraftFromSchema(schema);
    } catch (err) {
      if (seq === loadSeq) loadError = String(err);
    } finally {
      if (seq === loadSeq) loading = false;
    }
  }

  $effect(() => {
    void [mode, connId, database, table, engine];
    void loadTarget();
  });

  async function generatePreview(): Promise<string[]> {
    const seq = ++previewSeq;
    previewError = '';
    if ((draft.mode === 'alter' && !initialSchema) || !isDesktop('DBAPI')) {
      previewStmts = [];
      if (!isDesktop('DBAPI')) previewError = 'SQL preview requires desktop runtime.';
      return [];
    }
    previewBusy = true;
    try {
      let stmts: string[] = [];
      const tbl = draft.tableName.trim();
      if (draft.mode === 'create' && tbl) {
        const cols = buildCreateColumnSpecs(draft);
        if (cols.length) {
          const createSql = await databaseApi.previewTableCreateSQL(draft.engine, tbl, cols);
          const extra = buildCreateExtraOps(draft);
          const more = extra.length ? await databaseApi.previewTableAlterBatchSQL(draft.engine, tbl, extra) : [];
          stmts = [...(createSql ? [createSql] : []), ...more];
        }
      } else if (initialSchema) {
        const ops = buildAlterOps(initialSchema, draft);
        if (ops.length) stmts = await databaseApi.previewTableAlterBatchSQL(draft.engine, initialSchema.table, ops);
      }
      if (seq === previewSeq) previewStmts = stmts;
      return seq === previewSeq ? stmts : previewStmts;
    } catch (err) {
      if (seq === previewSeq) {
        previewStmts = [];
        previewError = String(err);
      }
      return [];
    } finally {
      if (seq === previewSeq) previewBusy = false;
    }
  }

  $effect(() => {
    void [JSON.stringify(draft), initialSchema];
    if (loading) return;
    if (previewTimer) clearTimeout(previewTimer);
    previewTimer = setTimeout(() => void generatePreview(), 220);
    return () => {
      if (previewTimer) clearTimeout(previewTimer);
    };
  });

  function moveColumn(idx: number, delta: -1 | 1) {
    const nextIdx = idx + delta;
    if (isReadOnly || nextIdx < 0 || nextIdx >= draft.columns.length) return;
    const copy = [...draft.columns];
    [copy[idx], copy[nextIdx]] = [copy[nextIdx], copy[idx]];
    draft.columns = copy;
  }

  function discardChanges() {
    saveError = previewError = '';
    previewStmts = [];
    const fallback = table || 'new_table';
    draft =
      initialSchema && mode === 'alter' ? createDraftFromSchema(initialSchema) : createEmptyDraft(engine, fallback);
  }

  const ensureSql = async () => (previewStmts.length ? previewStmts : await generatePreview()).join('\n\n');

  async function copySql() {
    const sql = await ensureSql();
    if (!sql) return;
    const ok = await copyText(sql);
    log(ok ? 'ok' : 'warn', ok ? `Copied DDL for ${draft.tableName}` : 'Clipboard write failed.');
  }

  async function openInQuery() {
    const sql = await ensureSql();
    if (sql && onOpenInQuery) onOpenInQuery(sql);
  }

  async function requestSave() {
    if (isReadOnly || saving) return;
    saveError = '';
    if (validationErrors.length) return void (saveError = validationErrors[0]);
    const { executable } = filterExecutableStatements(await generatePreview());
    if (!executable.length) return void (saveError = previewError || 'No executable SQL statements to apply.');
    if (isProd) return void (prodConfirmOpen = true);
    await executeSave(executable, false);
  }

  async function executeSave(executable: string[], confirmProd: boolean) {
    saving = true;
    saveError = '';
    prodConfirmOpen = false;
    const targetName = draft.tableName.trim();
    try {
      await databaseApi.applyDBTableDDL(connId, database, executable, confirmProd);
      log('ok', `${mode === 'create' ? 'Created' : 'Updated'} table "${targetName}"`);
      if (mode === 'alter' && targetName === table) await loadTarget();
      onApplied?.(targetName);
    } catch (err) {
      saveError = String(err);
      log('err', `Table DDL failed for "${targetName}": ${err}`);
    } finally {
      saving = false;
    }
  }
</script>

<div class="designer-pane">
  <div class="wb-toolbar row-between">
    <div class="row-gap min-w-0">
      <Icon name="table" size={15} />
      <span class="wb-toolbar-title mono">
        {mode === 'create' ? draft.tableName.trim() || 'new_table' : table || 'Table'}
      </span>
      <span class="badge off">{mode === 'create' ? 'New table' : normalizeDesignerEngine(draft.engine)}</span>
      {#if isProd}<span class="badge red">Production</span>{/if}
    </div>
    {#if mode === 'alter'}
      <UiButton size="sm" variant="ghost" icon="refresh" disabled={loading || saving} onclick={() => void loadTarget()}>
        Reload
      </UiButton>
    {/if}
  </div>

  {#if isReadOnly}
    <div class="inline-banner">
      <span class="row-gap-sm">
        <Icon name="lock" size={14} />
        <span>Read-only connection: schema structure can be inspected, but changes cannot be saved.</span>
      </span>
    </div>
  {/if}

  <div class="tabs-bar">
    <UiTabs
      items={tabs}
      value={activeTab}
      onValueChange={(v) => (activeTab = v)}
      size="sm"
      ariaLabel="Table sections"
    />
  </div>

  <div class="designer-body">
    {#if loading}
      <UiEmptyState icon="clock" title="Loading table schema…" centered />
    {:else if loadError}
      <UiEmptyState icon="alert-triangle" title="Could not load table schema" description={loadError} centered>
        {#snippet action()}<UiButton size="sm" icon="refresh" onclick={() => void loadTarget()}>
            Retry
          </UiButton>{/snippet}
      </UiEmptyState>
    {:else if activeTab === 'columns'}
      <DbDesignerColumnsTab
        engine={draft.engine}
        bind:columns={draft.columns}
        readOnly={isReadOnly}
        onAdd={() => {
          if (!isReadOnly) draft.columns = [...draft.columns, newColumnDraft(draft.engine)];
        }}
        onDelete={(idx) => {
          if (!isReadOnly && draft.columns.length > 1) draft.columns = draft.columns.filter((_, i) => i !== idx);
        }}
        onMoveUp={(i) => moveColumn(i, -1)}
        onMoveDown={(i) => moveColumn(i, 1)}
      />
    {:else if activeTab === 'indexes'}
      <DbDesignerIndexesTab
        tableName={draft.tableName}
        {availableColumns}
        bind:indexes={draft.indexes}
        readOnly={isReadOnly}
      />
    {:else if activeTab === 'fks'}
      <DbDesignerFksTab
        engine={draft.engine}
        tableName={draft.tableName}
        {availableColumns}
        {availableTables}
        bind:fks={draft.fks}
        readOnly={isReadOnly}
      />
    {:else if activeTab === 'options'}
      <DbDesignerOptionsTab bind:draft schema={initialSchema} pendingSql={pendingSqlText} readOnly={isReadOnly} />
    {:else}
      <div class="designer-body">
        {#if previewError}
          <div class="inline-banner err">{previewError}</div>
        {:else if stmtSplit.advisoryCount > 0}
          <div class="inline-banner warn">
            {stmtSplit.advisoryCount} advisory comment{stmtSplit.advisoryCount === 1 ? '' : 's'} require manual table recreation
            on {draft.engine} and will be skipped when saving.
          </div>
        {/if}
        <UiCodeEditor
          value={pendingSqlText || '-- No pending schema changes.'}
          lang="sql"
          readOnly={true}
          ariaLabel="Pending DDL SQL preview"
        />
      </div>
    {/if}
  </div>

  {#if pendingCount > 0 || saveError}
    <div class="dirty-bar row-between row-wrap" role="region" aria-label="Pending table changes">
      <div class="row-gap row-wrap min-w-0">
        <span class="badge warn">{pendingCount} pending change{pendingCount === 1 ? '' : 's'}</span>
        {#if saveError}
          <span class="field-error truncate" title={saveError}>{saveError}</span>
        {:else if validationErrors.length > 0}
          <span class="field-error truncate" title={validationErrors[0]}>{validationErrors[0]}</span>
        {:else if previewBusy}
          <span class="muted hint-sm">Updating SQL preview…</span>
        {/if}
      </div>
      <div class="row-gap row-wrap">
        <UiButton
          size="sm"
          variant="ghost"
          icon="code"
          onclick={() => {
            activeTab = 'sql';
            void generatePreview();
          }}
        >
          Preview SQL
        </UiButton>
        <UiButton size="sm" variant="ghost" icon="copy" disabled={!previewStmts.length} onclick={() => void copySql()}>
          Copy SQL
        </UiButton>
        {#if onOpenInQuery}
          <UiButton
            size="sm"
            variant="ghost"
            icon="external"
            disabled={!previewStmts.length}
            onclick={() => void openInQuery()}
          >
            Open in Query
          </UiButton>
        {/if}
        <UiButton size="sm" disabled={saving} onclick={discardChanges}>Discard</UiButton>
        <UiButton
          size="sm"
          variant="primary"
          icon="save"
          loading={saving}
          disabled={isReadOnly || validationErrors.length > 0}
          onclick={() => void requestSave()}
        >
          Save Changes
        </UiButton>
      </div>
    </div>
  {/if}
</div>

<UiAlertDialog
  open={prodConfirmOpen}
  title={`Apply DDL to production "${table || draft.tableName}"?`}
  description={`Execute ${stmtSplit.executable.length} DDL statement${stmtSplit.executable.length === 1 ? '' : 's'} on this production connection? Schema changes may lock tables or alter data irreversibly.`}
  dismissible={!saving}
  initialFocus=".prod-cancel"
  width="560px"
  onClose={() => (prodConfirmOpen = false)}
>
  {#snippet body()}
    <div class="confirm-sql">
      <UiCodeEditor
        value={stmtSplit.executable.join('\n\n')}
        lang="sql"
        readOnly={true}
        minHeight="100px"
        maxHeight="220px"
        ariaLabel="DDL statements to execute"
      />
    </div>
  {/snippet}
  {#snippet actions()}
    <UiButton className="prod-cancel" disabled={saving} onclick={() => (prodConfirmOpen = false)}>Cancel</UiButton>
    <UiButton variant="danger" loading={saving} onclick={() => void executeSave(stmtSplit.executable, true)}>
      Apply to production
    </UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .designer-pane,
  .designer-body {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }
  .designer-pane {
    height: 100%;
    background: var(--bg);
  }
  .tabs-bar {
    padding: 0 12px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    flex: none;
    overflow-x: auto;
  }
  .tabs-bar :global(.ui-tabs-list.variant-underline) {
    border-bottom: none;
  }
  .dirty-bar {
    padding: 8px 12px;
    background: var(--surface);
    border-top: 1px solid var(--border-strong);
    box-shadow: var(--shadow-sm);
    z-index: var(--z-sticky);
    flex: none;
  }
  .hint-sm {
    font-size: 0.7857rem;
  }
  .confirm-sql {
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    overflow: hidden;
    background: var(--bg-deep);
  }
</style>
