<script lang="ts">
  import { UiButton, UiStatusDot } from '../../components/ui';
  import type { ExecResult } from '../../lib/types';

  interface Props {
    mode: 'interactive' | 'runner';
    history: ExecResult[];
    historyError: string;
    canSendToPTY: boolean;
    collapsed?: boolean;
    onToggleCollapsed?: () => void;
    onRetry: () => void;
    onSelectRunnerItem: (item: ExecResult) => void;
    onSendToPTY: (item: ExecResult, execute: boolean) => void;
  }

  let {
    mode,
    history,
    historyError,
    canSendToPTY,
    collapsed = false,
    onToggleCollapsed,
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
              <span class="mono truncate flex-1">{item.command}</span>
              <UiStatusDot
                tone={item.exitCode === 0 ? 'ok' : 'err'}
                label="exit {item.exitCode} · {item.durationMs} ms"
                mono
              />
            </button>
          {:else}
            <div class="list-row">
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
</style>
