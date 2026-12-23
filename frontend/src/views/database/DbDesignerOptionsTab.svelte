<script lang="ts">
  import { UiCodeEditor, UiFormField } from '../../components/ui';
  import type { TableFullSchema } from '../../lib/types';
  import type { DesignerDraft } from './tableDesignerState.svelte';

  interface Props {
    draft: DesignerDraft;
    schema: TableFullSchema | null;
    pendingSql: string;
    readOnly?: boolean;
  }

  let { draft = $bindable(), schema, pendingSql, readOnly = false }: Props = $props();

  const nativeDdl = $derived(schema?.createSql?.trim() ?? '');
  const pendingDisplay = $derived(pendingSql.trim() || '-- No pending schema changes.');
</script>

<div class="opts-tab">
  <div class="opts-scroll">
    <section class="opts-section">
      <div class="section-head">
        <span class="section-title">Table options</span>
        <span class="badge off">{draft.engine}</span>
      </div>

      <div class="form-grid-2">
        <UiFormField
          label="Table name"
          forId="designer-table-name"
          hint={draft.mode === 'alter' ? 'Changing this generates a rename statement last.' : undefined}
          required
        >
          <input
            id="designer-table-name"
            class="ui-input mono"
            type="text"
            disabled={readOnly}
            placeholder="table_name"
            bind:value={draft.tableName}
          />
        </UiFormField>

        <UiFormField
          label="Table comment"
          forId="designer-table-comment"
          hint={draft.engine === 'sqlite' ? 'SQLite does not support table comments.' : undefined}
        >
          <input
            id="designer-table-comment"
            class="ui-input"
            type="text"
            disabled={readOnly || draft.engine === 'sqlite'}
            placeholder={draft.engine === 'sqlite' ? 'Not supported on SQLite' : 'Optional table description'}
            bind:value={draft.comment}
          />
        </UiFormField>
      </div>

      {#if draft.mode === 'alter'}
        <div class="meta-grid">
          <div class="kv-row">
            <span class="kv-key">Table engine</span>
            <span class="kv-val mono">{schema?.tableEngine || draft.tableEngine || '—'}</span>
          </div>
          <div class="kv-row">
            <span class="kv-key">Collation</span>
            <span class="kv-val mono">{schema?.collation || draft.collation || '—'}</span>
          </div>
          <div class="kv-row">
            <span class="kv-key">Auto-increment</span>
            <span class="kv-val mono">{schema?.autoIncrement || draft.autoIncrement || '—'}</span>
          </div>
          <div class="kv-row">
            <span class="kv-key">Triggers</span>
            <span class="kv-val mono">{schema?.triggers?.length ?? 0}</span>
          </div>
        </div>
      {/if}
    </section>

    {#if schema?.triggers && schema.triggers.length > 0}
      <section class="opts-section">
        <div class="section-head">
          <span class="section-title">Triggers</span>
          <span class="badge off">{schema.triggers.length}</span>
        </div>
        <div class="trigger-list">
          {#each schema.triggers as trg (trg.name)}
            <div class="kv-row">
              <span class="mono">{trg.name}</span>
              <span class="muted mono">{trg.subType || trg.kind}</span>
            </div>
          {/each}
        </div>
      </section>
    {/if}

    <section class="opts-section">
      <div class="section-head">
        <span class="section-title">{draft.mode === 'create' ? 'Pending CREATE SQL' : 'Pending ALTER SQL'}</span>
      </div>
      <div class="editor-box">
        <UiCodeEditor
          value={pendingDisplay}
          lang="sql"
          readOnly={true}
          minHeight="120px"
          maxHeight="240px"
          ariaLabel="Pending SQL statements"
        />
      </div>
    </section>

    {#if draft.mode === 'alter' && nativeDdl}
      <section class="opts-section">
        <div class="section-head">
          <span class="section-title">Current CREATE TABLE DDL</span>
        </div>
        <div class="editor-box">
          <UiCodeEditor
            value={nativeDdl}
            lang="sql"
            readOnly={true}
            minHeight="140px"
            maxHeight="280px"
            ariaLabel="Current CREATE TABLE DDL"
          />
        </div>
      </section>
    {/if}
  </div>
</div>

<style>
  .opts-tab {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }

  .opts-scroll {
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow-y: auto;
    padding: 14px 16px 20px;
    display: flex;
    flex-direction: column;
    gap: 16px;
  }

  .opts-section {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .meta-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 0 24px;
    padding: 4px 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--surface);
  }

  .trigger-list {
    padding: 2px 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--surface);
  }

  .editor-box {
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    overflow: hidden;
    background: var(--bg-deep);
  }

  @media (max-width: 900px) {
    .meta-grid {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
