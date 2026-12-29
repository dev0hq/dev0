<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiPopover, UiSelect, UiStatusDot, type UiSelectItem } from '../../components/ui';
  import type { LogFilterPreset } from '../../lib/types';
  import { CAP_ITEMS } from './logsHelpers';

  interface Props {
    mode: 'buffer' | 'file';
    selectedFiles: string[];
    selectedParser: string;
    parserItems: UiSelectItem[];
    lineCap: number;
    isStreaming: boolean;
    presets: LogFilterPreset[];
    selectedPresetId: string;
    savingPreset: boolean;
    onParserChange: (next: string) => void;
    onLineCapChange: (next: number) => void;
    onToggleStream: () => void;
    onApplyPreset: (id: string) => void;
    onDeletePreset: (id: string) => void;
    onSavePreset: () => void;
    onOpenAlerts: () => void;
    onExportCSV: () => void;
  }

  let {
    mode,
    selectedFiles,
    selectedParser,
    parserItems,
    lineCap,
    isStreaming,
    presets,
    selectedPresetId,
    savingPreset,
    onParserChange,
    onLineCapChange,
    onToggleStream,
    onApplyPreset,
    onDeletePreset,
    onSavePreset,
    onOpenAlerts,
    onExportCSV,
  }: Props = $props();

  let presetsOpen = $state(false);
  let fileOptsOpen = $state(false);
  const isMerged = $derived(selectedFiles.length > 1);
</script>

{#if mode === 'buffer'}
  <UiPopover
    open={presetsOpen}
    onOpenChange={(v) => (presetsOpen = v)}
    align="end"
    ariaLabel="Log filter presets"
    contentClass="log-pop-menu"
  >
    {#snippet trigger({ props })}
      <button {...props} class="btn btn-sm filter-trigger" type="button">
        <span>Presets</span>
        <Icon name="chevron-down" size={12} />
      </button>
    {/snippet}
    <div class="pop-head"><span class="pop-title">Saved presets</span></div>
    {#if presets.length === 0}
      <div class="pop-empty muted">No saved presets yet.</div>
    {:else}
      <div class="preset-list">
        {#each presets as p (p.id)}
          <div class={['preset-row', { selected: Boolean(selectedPresetId === p.id) }]}>
            <button
              class="preset-apply"
              type="button"
              onclick={() => {
                onApplyPreset(p.id);
                presetsOpen = false;
              }}
            >
              {p.name}
            </button>
            <button
              class="btn-icon sm preset-del"
              type="button"
              title="Delete preset {p.name}"
              aria-label="Delete preset {p.name}"
              onclick={() => onDeletePreset(p.id)}
            >
              <Icon name="trash" size={12} />
            </button>
          </div>
        {/each}
      </div>
    {/if}
    <div class="pop-divider"></div>
    <button
      class="pop-action"
      type="button"
      disabled={savingPreset}
      onclick={() => {
        onSavePreset();
        presetsOpen = false;
      }}
    >
      <Icon name="plus" size={12} />
      <span>Save current filters</span>
    </button>
    <button
      class="pop-action"
      type="button"
      onclick={() => {
        presetsOpen = false;
        onExportCSV();
      }}
    >
      <Icon name="download" size={12} />
      <span>Export filtered CSV</span>
    </button>
    <button
      class="pop-action"
      type="button"
      onclick={() => {
        presetsOpen = false;
        onOpenAlerts();
      }}
    >
      <Icon name="bell" size={12} />
      <span>Alerts &amp; watch sets…</span>
    </button>
  </UiPopover>
{:else}
  <UiPopover
    open={fileOptsOpen}
    onOpenChange={(v) => (fileOptsOpen = v)}
    align="end"
    ariaLabel="File tail options"
    contentClass="log-pop-menu"
  >
    {#snippet trigger({ props })}
      <button {...props} class={['btn btn-sm filter-trigger', { 'is-active': Boolean(isStreaming) }]} type="button">
        {#if isStreaming}<UiStatusDot tone="ok" />{/if}
        <span>File options</span>
        <Icon name="chevron-down" size={12} />
      </button>
    {/snippet}
    <div class="opt-group">
      <span class="opt-label">Parser</span>
      <UiSelect
        items={parserItems}
        value={isMerged ? 'auto' : selectedParser}
        disabled={isMerged}
        compact={true}
        mono={true}
        ariaLabel="Select log parser"
        onValueChange={onParserChange}
      />
      {#if isMerged}
        <span class="opt-hint muted">Merged view uses auto-detection per file.</span>
      {:else if selectedParser.startsWith('plugin:')}
        <span class="opt-hint muted">Plugin log parser active (timeout &amp; redaction enforced).</span>
      {/if}
    </div>
    <div class="opt-group">
      <span class="opt-label">Line cap</span>
      <UiSelect
        items={CAP_ITEMS}
        value={String(lineCap)}
        compact={true}
        mono={true}
        ariaLabel="Log line limit"
        onValueChange={(next) => onLineCapChange(Number(next))}
      />
    </div>
    <div class="pop-divider"></div>
    <button
      class="pop-action"
      type="button"
      disabled={selectedFiles.length === 0 || isMerged}
      onclick={() => {
        onToggleStream();
        fileOptsOpen = false;
      }}
    >
      <Icon name={isStreaming ? 'stop' : 'play'} size={12} />
      <span>{isStreaming ? 'Stop live stream' : 'Stream live into Events'}</span>
    </button>
    <button
      class="pop-action"
      type="button"
      onclick={() => {
        fileOptsOpen = false;
        onOpenAlerts();
      }}
    >
      <Icon name="bell" size={12} />
      <span>Alerts &amp; watch sets…</span>
    </button>
  </UiPopover>
{/if}

<style>
  .filter-trigger {
    gap: 6px;
  }
  .filter-trigger.is-active {
    background: var(--surface-2);
    border-color: var(--border-strong);
    color: var(--text);
  }
  :global(.log-pop-menu) {
    width: 240px;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .pop-head {
    font-size: 0.7857rem;
    color: var(--text-2);
    padding: 0 2px;
  }
  .pop-title {
    font-weight: 600;
  }
  .pop-empty,
  .opt-hint {
    font-size: 0.7857rem;
    padding: 2px;
  }
  .preset-list {
    display: flex;
    flex-direction: column;
    gap: 2px;
    max-height: 200px;
    overflow-y: auto;
  }
  .preset-row {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 3px 6px;
    border-radius: var(--radius-xs);
  }
  .preset-row:hover {
    background: var(--surface-hover);
  }
  .preset-row.selected {
    background: var(--surface-2);
  }
  .preset-apply {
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
  .preset-del {
    opacity: 0.65;
  }
  .preset-row:hover .preset-del,
  .preset-del:focus-visible {
    opacity: 1;
  }
  .pop-divider {
    height: 1px;
    background: var(--border);
    margin: 2px 0;
  }
  .pop-action {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 5px 6px;
    border-radius: var(--radius-xs);
    font-size: 0.8571rem;
    color: var(--text);
    cursor: pointer;
  }
  .pop-action:hover:not(:disabled) {
    background: var(--surface-2);
  }
  .pop-action:disabled {
    opacity: 0.45;
    cursor: not-allowed;
  }
  .opt-group {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .opt-label {
    font-size: 0.7857rem;
    color: var(--text-2);
  }
</style>
