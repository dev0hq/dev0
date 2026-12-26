<script lang="ts">
  import { UiButton, UiEmptyState } from '../../components/ui';
  import type { WorkspaceSQLQuery } from '../../modules/database/api';

  interface Props {
    hasProjectDir: boolean;
    loading: boolean;
    grouped: [string, WorkspaceSQLQuery[]][];
    onLoadSql: (sql: string, title: string) => void;
    onRequestDelete: (query: WorkspaceSQLQuery) => void;
  }

  let { hasProjectDir, loading, grouped, onLoadSql, onRequestDelete }: Props = $props();
</script>

<div class="rq-list">
  {#if !hasProjectDir}
    <UiEmptyState
      icon="file-text"
      title="Set workspace path"
      description="Enter a project directory to browse and commit .dev0/queries/*.sql files."
    />
  {:else if !loading && grouped.length === 0}
    <UiEmptyState
      icon="file-text"
      title="No repo queries"
      description="Save the active SQL buffer to create a version-controlled .dev0/queries/*.sql file."
    />
  {:else}
    {#each grouped as [groupName, list] (groupName)}
      <div class="rq-group">
        <div class="rq-group-head">{groupName}</div>
        {#each list as q (q.fileName)}
          <div class="rq-row">
            <button
              type="button"
              class="rq-row-btn"
              title={q.description || q.sql}
              onclick={() => onLoadSql(q.sql, q.name || q.fileName)}
            >
              <span class="rq-row-title truncate">{q.name || q.fileName}</span>
              <span class="rq-row-meta mono truncate">{q.fileName}{q.database ? ` · ${q.database}` : ''}</span>
            </button>
            <UiButton
              variant="icon"
              size="sm"
              icon="trash"
              title={`Delete ${q.fileName}`}
              ariaLabel={`Delete ${q.fileName}`}
              onclick={() => onRequestDelete(q)}
            />
          </div>
        {/each}
      </div>
    {/each}
  {/if}
</div>

<style>
  .rq-list {
    flex: 1;
    min-height: 0;
    overflow: auto;
    padding: 6px 8px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .rq-group {
    display: flex;
    flex-direction: column;
    gap: 3px;
  }
  .rq-group-head {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
    padding: 4px 4px 0;
  }
  .rq-row {
    display: flex;
    align-items: center;
    gap: 4px;
    border-radius: var(--radius-sm);
    padding: 4px 4px 4px 6px;
  }
  .rq-row:hover {
    background: var(--surface-2);
  }
  .rq-row-btn {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 2px;
    background: transparent;
    border: none;
    padding: 0;
    color: var(--text);
    text-align: left;
    cursor: pointer;
  }
  .rq-row-title {
    font-size: 0.8571rem;
    font-weight: 500;
    width: 100%;
  }
  .rq-row-meta {
    font-size: 0.7143rem;
    color: var(--muted);
    width: 100%;
  }
</style>
