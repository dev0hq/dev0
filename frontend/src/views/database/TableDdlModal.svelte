<script lang="ts">
  import { UiButton, UiDialog, UiEmptyState } from '../../components/ui';
  import { databaseApi } from '../../modules/database/api';
  import { copyText } from '../../lib/ui';
  import type { TableDDL } from '../../lib/types';
  import TableDdlDesignerModal from './TableDdlDesignerModal.svelte';

  interface Props {
    open: boolean;
    connId: string;
    table: string;
    onClose: () => void;
    onLoadSql?: (sql: string) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { open, connId, table, onClose, onLoadSql, onLog }: Props = $props();

  let ddl = $state.raw<TableDDL | null>(null);
  let loading = $state(false);
  let errMsg = $state('');
  let designerOpen = $state(false);
  let reqSeq = 0;

  async function loadDDL() {
    if (!connId || !table) return;
    const seq = ++reqSeq;
    loading = true;
    errMsg = '';
    ddl = null;
    try {
      const res = await databaseApi.getDBTableDDL(connId, table);
      if (seq !== reqSeq) return;
      ddl = res;
    } catch (err) {
      if (seq !== reqSeq) return;
      errMsg = String(err);
      onLog('db', 'err', `Failed to load DDL for ${table}: ${errMsg}`);
    } finally {
      if (seq === reqSeq) loading = false;
    }
  }

  async function copyDDL() {
    if (!ddl?.createSql) return;
    const ok = await copyText(ddl.createSql);
    onLog('db', ok ? 'ok' : 'warn', ok ? `Copied DDL for ${table}` : 'Clipboard write failed.');
  }

  $effect(() => {
    if (open && connId && table) {
      void loadDDL();
    } else if (!open) {
      reqSeq++;
      designerOpen = false;
    }
  });
</script>

<UiDialog
  {open}
  title={table ? `Table DDL: ${table}` : 'Table DDL'}
  description={ddl ? `Engine: ${ddl.engine}` : 'CREATE TABLE definition and indexes'}
  width="680px"
  ariaBusy={loading}
  {onClose}
>
  {#if loading}
    <div class="ddl-loading muted">Loading DDL…</div>
  {:else if errMsg}
    <div class="inline-banner err" role="alert">
      <span class="err-text">{errMsg}</span>
      <UiButton size="sm" onclick={() => void loadDDL()}>Retry</UiButton>
    </div>
  {:else if !ddl}
    <UiEmptyState icon="code" title="No DDL available" description="Select a table to inspect its schema SQL." />
  {:else}
    <div class="ddl-wrap">
      <div class="ddl-toolbar">
        <span class="mono muted">{ddl.engine}, {ddl.table}</span>
        <div class="row-gap-sm">
          <UiButton size="sm" onclick={() => (designerOpen = true)}>Design SQL</UiButton>
          <UiButton size="sm" icon="copy" onclick={() => void copyDDL()}>Copy DDL</UiButton>
          <UiButton size="sm" icon="refresh" onclick={() => void loadDDL()}>Refresh</UiButton>
        </div>
      </div>
      <pre class="ddl-code mono">{ddl.createSql}</pre>

      <div class="ddl-subhead">Indexes ({ddl.indexes?.length ?? 0})</div>
      {#if !ddl.indexes || ddl.indexes.length === 0}
        <div class="muted ddl-empty">No indexes reported for this table.</div>
      {:else}
        <div class="ddl-indexes">
          {#each ddl.indexes as idx (idx.name)}
            <div class="ddl-idx">
              <div class="ddl-idx-head">
                <span class="mono ddl-idx-name">{idx.name}</span>
                {#if idx.primary}
                  <span class="ddl-badge ok">PRIMARY</span>
                {/if}
                {#if idx.unique}
                  <span class="ddl-badge">UNIQUE</span>
                {/if}
                {#if idx.columns && idx.columns.length > 0}
                  <span class="mono muted">{idx.columns.join(', ')}</span>
                {/if}
              </div>
              {#if idx.ddl}
                <pre class="ddl-idx-sql mono">{idx.ddl}</pre>
              {/if}
            </div>
          {/each}
        </div>
      {/if}
    </div>
  {/if}
</UiDialog>

<TableDdlDesignerModal
  open={designerOpen}
  engine={ddl?.engine ?? 'sqlite'}
  table={ddl?.table ?? table}
  onClose={() => (designerOpen = false)}
  onLoadSql={onLoadSql
    ? (sql) => {
        designerOpen = false;
        onClose();
        onLoadSql(sql);
      }
    : undefined}
  {onLog}
/>

<style>
  .ddl-loading,
  .ddl-empty {
    font-size: 0.8571rem;
    padding: 8px 0;
  }
  .ddl-wrap {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .ddl-toolbar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    font-size: 0.7857rem;
  }
  .ddl-code {
    margin: 0;
    padding: 10px 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.8571rem;
    line-height: 1.45;
    max-height: 280px;
    overflow: auto;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .ddl-subhead {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
  }
  .ddl-indexes {
    display: flex;
    flex-direction: column;
    gap: 6px;
    max-height: 180px;
    overflow: auto;
  }
  .ddl-idx {
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--surface);
    padding: 6px 8px;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .ddl-idx-head {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    font-size: 0.7857rem;
  }
  .ddl-idx-name {
    font-weight: 600;
    color: var(--text);
  }
  .ddl-badge {
    font-size: 0.7857rem;
    padding: 1px 6px;
    border-radius: var(--radius-xs);
    border: 1px solid var(--border);
    background: var(--surface-2);
    color: var(--text-2);
  }
  .ddl-badge.ok {
    border-color: color-mix(in srgb, var(--teal) 40%, var(--border));
    background: var(--teal-bg);
    color: var(--teal);
  }
  .ddl-idx-sql {
    margin: 0;
    font-size: 0.7857rem;
    color: var(--text-2);
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .err-text {
    overflow-wrap: anywhere;
    min-width: 0;
    flex: 1;
  }
</style>
