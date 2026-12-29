<script lang="ts">
  import { UiButton } from '../../components/ui';

  interface Props {
    totalFiles: number;
    selectedCount: number;
    disabled?: boolean;
    onSelectAll: () => void;
    onDownloadSelected: () => void;
    onClearSelection: () => void;
  }

  let {
    totalFiles,
    selectedCount,
    disabled = false,
    onSelectAll,
    onDownloadSelected,
    onClearSelection,
  }: Props = $props();
</script>

{#if totalFiles > 0}
  <div class="sftp-bulk-bar">
    <button class="bulk-toggle mono" type="button" {disabled} onclick={onSelectAll}>
      {selectedCount === totalFiles && totalFiles > 0 ? 'Unselect all' : `Select files (${totalFiles})`}
    </button>
    {#if selectedCount > 0}
      <span class="row-gap-sm">
        <UiButton size="sm" variant="primary" icon="download" {disabled} onclick={onDownloadSelected}>
          Download ({selectedCount})
        </UiButton>
        <UiButton size="sm" variant="ghost" ariaLabel="Clear selection" onclick={onClearSelection}>Clear</UiButton>
      </span>
    {/if}
  </div>
{/if}

<style>
  .sftp-bulk-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 6px;
    padding: 4px 6px;
    border-radius: var(--radius-sm);
    background: var(--bg-ctx);
    border: 1px solid var(--border);
  }
  .bulk-toggle {
    font-size: 0.7857rem;
    color: var(--text-2);
    background: transparent;
    border: none;
    padding: 2px 4px;
    cursor: pointer;
  }
  .bulk-toggle:hover:not(:disabled) {
    color: var(--text);
  }
  .bulk-toggle:disabled {
    opacity: 0.5;
    cursor: default;
  }
</style>
