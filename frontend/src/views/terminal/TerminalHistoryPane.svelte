<script lang="ts">
  import { UiButton, UiStatusDot } from '../../components/ui';
  import type { ExecResult } from '../../lib/types';

  interface Props {
    mode: 'interactive' | 'runner';
    history: ExecResult[];
    historyError: string;
    showPreview?: boolean;
    previewLoading?: boolean;
    canSendToPTY: boolean;
    collapsed?: boolean;
    onToggleCollapsed?: () => void;
    onTogglePreview?: () => void;
    onRetry: () => void;
    onSelectRunnerItem: (item: ExecResult) => void;
    onSendToPTY: (item: ExecResult, execute: boolean) => void;
  }

  let {
    mode,
    history,
    historyError,
    showPreview = false,
    previewLoading = false,
    canSendToPTY,
    collapsed = false,
    onToggleCollapsed,
    onTogglePreview,
    onRetry,
    onSelectRunnerItem,
    onSendToPTY,
  }: Props = $props();
</script>

{#if (historyError || history.length > 0) && !collapsed}
  <div class="hist-pane">
    <div class="wb-pane-head hist-head">
      <span>Recent commands</span>
      <div class="row-gap-sm">
        <span class="muted hist-count">{history.length}</span>
        {#if onTogglePreview}
          <UiButton
            size="sm"
            variant="ghost"
            disabled={previewLoading}
            loading={previewLoading}
            ariaLabel={showPreview ? 'Hide command output previews' : 'Show command output previews'}
            onclick={onTogglePreview}
          >
            {showPreview ? 'Hide output' : 'Preview'}
          </UiButton>
        {/if}
        {#if onToggleCollapsed}
          <UiButton
            size="sm"
            variant="icon"
            icon="chevron-down"
            ariaLabel="Collapse recent commands"
            onclick={onToggleCollapsed}
          />
        {/if}
      </div>
    </div>
    {#if historyError}
      <div class="inline-banner err">
        <span class="truncate">Could not load command history: {historyError}</span>
        <UiButton size="sm" variant="ghost" onclick={onRetry}>Retry</UiButton>
      </div>
    {/if}
    {#if history.length > 0}
      <div class="hist">
        {#each history as item, idx (`${idx}-${item.command}-${item.workDir}`)}
          {#if mode === 'runner'}
            <button class="list-row hrow-btn" type="button" onclick={() => onSelectRunnerItem(item)}>
              <div class="hrow-main">
                <div class="hrow-top">
                  <span class="mono truncate flex-1">{item.command}</span>
                  <UiStatusDot
                    tone={item.exitCode === 0 ? 'ok' : 'err'}
                    label="exit {item.exitCode} · {item.durationMs} ms"
                    mono
                  />
                </div>
                {#if showPreview && item.output}
                  <pre class="hist-preview mono">{item.output}</pre>
                {/if}
              </div>
            </button>
          {:else}
            <div class="list-row">
              <div class="hrow-main">
                <div class="hrow-top">
                  <span class="mono truncate flex-1" title={item.command}>{item.command}</span>
                  <UiStatusDot
                    tone={item.exitCode === 0 ? 'ok' : 'err'}
                    label="exit {item.exitCode} · {item.durationMs} ms"
                    mono
                  />
                  <div class="row-hover-actions">
                    <UiButton
                      size="sm"
                      variant="ghost"
                      ariaLabel="Paste {item.command} into terminal"
                      disabled={!canSendToPTY}
                      onclick={() => onSendToPTY(item, false)}
                    >
                      Paste
                    </UiButton>
                    <UiButton
                      size="sm"
                      ariaLabel="Send and run {item.command} in terminal"
                      disabled={!canSendToPTY}
                      onclick={() => onSendToPTY(item, true)}
                    >
                      Send
                    </UiButton>
                  </div>
                </div>
                {#if showPreview && item.output}
                  <pre class="hist-preview mono">{item.output}</pre>
                {/if}
              </div>
            </div>
          {/if}
        {/each}
      </div>
    {/if}
  </div>
{/if}

<style>
  .hist-pane {
    flex: none;
    border-top: 1px solid var(--border);
    background: var(--bg);
  }
  .hist-head {
    min-height: 30px;
  }
  .hist-count {
    font-size: 0.8571rem;
    font-weight: 400;
  }
  .hist {
    max-height: 148px;
    overflow-y: auto;
  }
  .hrow-btn {
    width: 100%;
    text-align: left;
  }
  .hrow-main {
    display: flex;
    flex-direction: column;
    gap: 4px;
    flex: 1;
    min-width: 0;
  }
  .hrow-top {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .hist-preview {
    margin: 0;
    padding: 4px 6px;
    max-height: 72px;
    overflow: auto;
    white-space: pre-wrap;
    word-break: break-word;
    font-size: 0.7857rem;
    line-height: 1.4;
    color: var(--text-2);
    background: var(--bg-deep);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
  }
</style>
