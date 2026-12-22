<script lang="ts">
  import { UiButton } from '../../components/ui';
  import { matchRedisHint } from './redisCommandHints';
  import { VIEWER_PREVIEW_LIMIT } from './redisHelpers';

  interface Props {
    selectedId: string;
    cliCmd: string;
    cliOut: string;
    cliRunning: boolean;
    cliHistory?: string[];
    onCliCmdChange: (val: string) => void;
    onRunCli: (explicit?: string) => void;
    onLoadServerInfo: () => void;
    onLoadSlowLog: () => void;
    onClearHistory?: () => void;
    onCliKeydown: (e: KeyboardEvent) => void;
  }

  let {
    selectedId,
    cliCmd,
    cliOut,
    cliRunning,
    cliHistory = [],
    onCliCmdChange,
    onRunCli,
    onLoadServerInfo,
    onLoadSlowLog,
    onClearHistory,
    onCliKeydown,
  }: Props = $props();

  let historyOpen = $state(false);

  const activeHint = $derived(matchRedisHint(cliCmd));

  const cliOutPreview = $derived.by(() => {
    if (!cliOut) return '';
    if (cliOut.length <= VIEWER_PREVIEW_LIMIT) return cliOut;
    return `${cliOut.slice(0, VIEWER_PREVIEW_LIMIT)}\n\n… (preview truncated at 64 KiB of ${cliOut.length} chars)`;
  });
</script>

<div class="cli-quick-bar">
  <div class="row-gap-sm">
    {#each ['PING', 'DBSIZE'] as qCmd (qCmd)}
      <UiButton size="sm" variant="ghost" disabled={!selectedId || cliRunning} onclick={() => onRunCli(qCmd)}>
        {qCmd}
      </UiButton>
    {/each}
    <UiButton size="sm" variant="ghost" disabled={!selectedId} onclick={onLoadServerInfo}>INFO</UiButton>
    <UiButton size="sm" variant="ghost" disabled={!selectedId} onclick={onLoadSlowLog}>SLOWLOG</UiButton>
  </div>
  <div class="row-gap-sm">
    <UiButton
      size="sm"
      variant="ghost"
      icon="history"
      ariaPressed={historyOpen}
      disabled={!selectedId}
      onclick={() => (historyOpen = !historyOpen)}
    >
      History{cliHistory.length > 0 ? ` (${cliHistory.length})` : ''}
    </UiButton>
  </div>
</div>

{#if historyOpen}
  <div class="cli-hist-drawer" role="region" aria-label="Redis command history">
    <div class="cli-hist-head">
      <span class="muted hist-lbl">Saved commands (redacted, last 200)</span>
      {#if onClearHistory && cliHistory.length > 0}
        <UiButton size="sm" variant="ghost" icon="trash" onclick={onClearHistory}>Clear</UiButton>
      {/if}
    </div>
    {#if cliHistory.length === 0}
      <div class="muted hist-empty">No persisted commands for this connection yet.</div>
    {:else}
      <div class="cli-hist-list">
        {#each cliHistory.slice(0, 40) as cmd, idx (`${cmd}-${idx}`)}
          <button
            type="button"
            class="hist-row mono truncate"
            title={cmd}
            onclick={() => {
              onCliCmdChange(cmd);
              historyOpen = false;
            }}
          >
            {cmd}
          </button>
        {/each}
      </div>
    {/if}
  </div>
{/if}

<pre class="redis-viewer">{cliOutPreview || 'Run a safe command below (↑/↓ for persisted history).'}</pre>

{#if activeHint}
  <div class="cli-hint-bar">
    <span class="mono hint-syntax">{activeHint.syntax}</span>
    <span class="muted hint-summary">{activeHint.summary}</span>
  </div>
{/if}

<div class="cli-input-bar">
  <span class="mono muted cli-prompt" aria-hidden="true">&gt;</span>
  <input
    class="ui-input mono flex-1 cli-in"
    aria-label="Redis CLI command"
    placeholder="PING, INFO, GET user:1 (↑/↓ history)"
    value={cliCmd}
    oninput={(e) => onCliCmdChange((e.currentTarget as HTMLInputElement).value)}
    onkeydown={onCliKeydown}
  />
  <UiButton
    variant="primary"
    size="sm"
    icon="play"
    disabled={!selectedId || cliRunning || !cliCmd.trim()}
    loading={cliRunning}
    onclick={() => onRunCli()}
  >
    Run
  </UiButton>
</div>

<style>
  .redis-viewer {
    margin: 0;
    padding: 12px 14px;
    flex: 1;
    min-height: 0;
    background: var(--bg-deep);
    color: var(--term-text);
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    line-height: 1.5;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    overflow: auto;
  }
  .cli-quick-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 5px 10px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
  }
  .cli-hist-drawer {
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    max-height: 160px;
    display: flex;
    flex-direction: column;
    flex: none;
  }
  .cli-hist-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 4px 10px;
    border-bottom: 1px solid var(--border);
  }
  .hist-lbl,
  .hist-empty {
    font-size: 0.7857rem;
  }
  .hist-empty {
    padding: 8px 10px;
  }
  .cli-hist-list {
    overflow: auto;
    padding: 4px 6px;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .hist-row {
    border: none;
    background: transparent;
    color: var(--text);
    text-align: left;
    padding: 4px 6px;
    border-radius: var(--radius-sm);
    font-size: 0.7857rem;
    cursor: pointer;
  }
  .hist-row:hover {
    background: var(--surface-2);
  }
  .cli-hint-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 4px 12px;
    border-top: 1px solid var(--border);
    background: var(--bg);
    font-size: 0.7857rem;
    flex: none;
  }
  .hint-syntax {
    color: var(--text-2);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .hint-summary {
    flex: none;
    white-space: nowrap;
  }
  .cli-input-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 12px;
    border-top: 1px solid var(--border);
    background: var(--bg);
    flex: none;
  }
  .cli-prompt {
    font-weight: 700;
    flex: none;
  }
  .cli-in {
    height: var(--input-h-sm);
    font-size: 0.8571rem;
  }
</style>
