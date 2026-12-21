<script lang="ts">
  import { UiDialog, UiEmptyState } from '../../components/ui';
  import type { QueryHistoryEntry } from '../../../bindings/github.com/dev0hq/dev0/internal/store/models';

  interface Props {
    open: boolean;
    loading: boolean;
    error: string;
    items: QueryHistoryEntry[];
    onClose: () => void;
    onRestore: (statement: string) => void;
  }

  let { open, loading, error, items, onClose, onRestore }: Props = $props();
</script>

<UiDialog {open} {onClose} title="Query history" width="620px">
  {#if loading}
    <div class="stack-sm">
      <div class="skel hist-skel"></div>
      <div class="skel hist-skel"></div>
      <div class="skel hist-skel"></div>
    </div>
  {:else if error}
    <div class="field-error" role="alert">{error}</div>
  {:else if items.length === 0}
    <UiEmptyState
      centered
      icon="history"
      title="No saved queries"
      description="Executed queries for this connection appear here."
    />
  {:else}
    <div class="history-list">
      {#each items as item (item.id)}
        <button class="list-row history-item" type="button" onclick={() => onRestore(item.statement)}>
          <span class="mono history-sql">{item.statement}</span>
          <span class="mono muted history-meta">{item.durationMs} ms</span>
        </button>
      {/each}
    </div>
  {/if}
</UiDialog>

<style>
  .hist-skel {
    height: 30px;
    width: 100%;
  }
  .history-list {
    display: flex;
    flex-direction: column;
    max-height: 55dvh;
    overflow-y: auto;
    border-top: 1px solid var(--border);
  }
  .history-item {
    width: 100%;
    text-align: left;
    cursor: pointer;
    justify-content: space-between;
  }
  .history-sql {
    font-size: 0.8571rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    min-width: 0;
    flex: 1;
  }
  .history-meta {
    font-size: 0.7857rem;
    flex: none;
  }
</style>
