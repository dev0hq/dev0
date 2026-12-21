<script lang="ts">
  import { UiButton } from '../../components/ui';
  import { VIEWER_PREVIEW_LIMIT } from './redisHelpers';

  interface Props {
    selectedId: string;
    cliCmd: string;
    cliOut: string;
    cliRunning: boolean;
    onCliCmdChange: (val: string) => void;
    onRunCli: (explicit?: string) => void;
    onLoadServerInfo: () => void;
    onLoadSlowLog: () => void;
    onCliKeydown: (e: KeyboardEvent) => void;
  }

  let {
    selectedId,
    cliCmd,
    cliOut,
    cliRunning,
    onCliCmdChange,
    onRunCli,
    onLoadServerInfo,
    onLoadSlowLog,
    onCliKeydown,
  }: Props = $props();

  const cliOutPreview = $derived.by(() => {
    if (!cliOut) return '';
    if (cliOut.length <= VIEWER_PREVIEW_LIMIT) return cliOut;
    return `${cliOut.slice(0, VIEWER_PREVIEW_LIMIT)}\n\n… (preview truncated at 64 KiB of ${cliOut.length} chars)`;
  });
</script>

<div class="cli-quick-bar">
  {#each ['PING', 'DBSIZE'] as qCmd (qCmd)}
    <UiButton size="sm" variant="ghost" disabled={!selectedId || cliRunning} onclick={() => onRunCli(qCmd)}>
      {qCmd}
    </UiButton>
  {/each}
  <UiButton size="sm" variant="ghost" disabled={!selectedId} onclick={onLoadServerInfo}>INFO</UiButton>
  <UiButton size="sm" variant="ghost" disabled={!selectedId} onclick={onLoadSlowLog}>SLOWLOG</UiButton>
</div>
<pre class="redis-viewer">{cliOutPreview || 'Run a safe command below (↑/↓ for history).'}</pre>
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
    gap: 4px;
    padding: 5px 10px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
    flex: none;
  }
  .cli-input-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 12px;
    border-top: 1px solid var(--border);
    background: var(--bg-ctx);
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
