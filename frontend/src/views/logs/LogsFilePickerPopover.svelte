<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiPopover } from '../../components/ui';
  import { fileBasename, MAX_MERGED_LOG_FILES } from './logsHelpers';

  interface Props {
    files: string[];
    selectedFiles: string[];
    onSelectSingleFile: (path: string) => void;
    onToggleMergedFile: (path: string) => void;
  }

  let { files, selectedFiles, onSelectSingleFile, onToggleMergedFile }: Props = $props();

  let open = $state(false);
  const selectedSet = $derived(new Set(selectedFiles));
  const isMerged = $derived(selectedFiles.length > 1);
  const triggerLabel = $derived.by(() => {
    if (files.length === 0) return 'No log files';
    if (selectedFiles.length === 0) return 'Select file';
    if (selectedFiles.length === 1) return fileBasename(selectedFiles[0]);
    return `${selectedFiles.length} files merged`;
  });
</script>

<UiPopover
  {open}
  onOpenChange={(v) => (open = v)}
  align="start"
  ariaLabel="Select log files"
  contentClass="log-pop-files"
>
  {#snippet trigger({ props })}
    <button
      {...props}
      class={['btn btn-sm mono file-trigger', { 'is-active': Boolean(isMerged) }]}
      type="button"
      disabled={files.length === 0}
      title={isMerged
        ? `Merging ${selectedFiles.length} files chronologically (max ${MAX_MERGED_LOG_FILES})`
        : selectedFiles[0] || 'Select log file'}
    >
      <span class="trigger-text">{triggerLabel}</span>
      <Icon name="chevron-down" size={12} />
    </button>
  {/snippet}
  <div class="pop-head">
    <span class="pop-title">Log files ({selectedFiles.length}/{MAX_MERGED_LOG_FILES})</span>
    {#if isMerged}
      <button
        class="pop-link"
        type="button"
        onclick={() => {
          onSelectSingleFile(selectedFiles[0]);
          open = false;
        }}
      >
        Single file
      </button>
    {/if}
  </div>
  <div class="file-checklist" role="group" aria-label="Merge up to 8 log files">
    {#each files as f (f)}
      {const checked = $derived(selectedSet.has(f))}
      {const atCap = $derived(!checked && selectedFiles.length >= MAX_MERGED_LOG_FILES)}
      <div class={['file-item', { selected: Boolean(checked) }]}>
        <input
          type="checkbox"
          {checked}
          disabled={atCap || (checked && selectedFiles.length === 1)}
          aria-label="Include {fileBasename(f)} in merged view"
          onchange={() => onToggleMergedFile(f)}
        />
        <button
          class="file-name mono"
          type="button"
          title={f}
          onclick={() => {
            onSelectSingleFile(f);
            open = false;
          }}
        >
          {fileBasename(f)}
        </button>
      </div>
    {/each}
  </div>
  <div class="pop-foot muted">Click a name for single view, or check up to {MAX_MERGED_LOG_FILES} to merge.</div>
</UiPopover>

<style>
  .file-trigger {
    max-width: 220px;
    gap: 6px;
  }
  .trigger-text {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .file-trigger.is-active {
    background: var(--surface-2);
    border-color: var(--border-strong);
    color: var(--text);
  }
  :global(.log-pop-files) {
    width: 280px;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .pop-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    font-size: 0.7857rem;
    color: var(--text-2);
    padding: 0 2px;
  }
  .pop-title {
    font-weight: 600;
  }
  .pop-link {
    font-size: 0.7857rem;
    color: var(--text-2);
    text-decoration: underline;
    cursor: pointer;
  }
  .pop-foot {
    font-size: 0.7857rem;
    padding: 2px;
  }
  .file-checklist {
    display: flex;
    flex-direction: column;
    gap: 2px;
    max-height: 220px;
    overflow-y: auto;
  }
  .file-item {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 3px 6px;
    border-radius: var(--radius-xs);
  }
  .file-item:hover {
    background: var(--surface-hover);
  }
  .file-item.selected {
    background: var(--surface-2);
  }
  .file-name {
    flex: 1;
    min-width: 0;
    text-align: left;
    font-size: 0.8571rem;
    color: var(--text);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    cursor: pointer;
  }
</style>
