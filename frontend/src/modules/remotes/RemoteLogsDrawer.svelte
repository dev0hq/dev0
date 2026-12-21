<script lang="ts">
  import { UiButton, UiDialog, UiSelect, UiStatusDot, type UiSelectItem } from '../../components/ui';
  import { copyText } from '../../lib/ui';
  import type { RemoteLogsResult } from './api';

  interface Props {
    open: boolean;
    devboxName: string;
    service: string;
    lines: number;
    loading: boolean;
    streaming?: boolean;
    streamBusy?: boolean;
    error: string;
    result: RemoteLogsResult | null;
    onLinesChange: (n: number) => void;
    onRefresh: () => void;
    onToggleLive?: () => void;
    onClose: () => void;
    onLog: (level: string, message: string) => void;
  }

  let {
    open,
    devboxName,
    service,
    lines,
    loading,
    streaming = false,
    streamBusy = false,
    error,
    result,
    onLinesChange,
    onRefresh,
    onToggleLive,
    onClose,
    onLog,
  }: Props = $props();

  let viewerEl: HTMLPreElement | undefined = $state();

  const LINE_OPTIONS: UiSelectItem[] = [
    { value: '50', label: '50 lines' },
    { value: '100', label: '100 lines' },
    { value: '200', label: '200 lines' },
    { value: '500', label: '500 lines' },
    { value: '1000', label: '1000 lines' },
    { value: '2000', label: '2000 lines' },
  ];

  const logText = $derived((result?.lines ?? []).join('\n'));

  $effect(() => {
    if (streaming && logText && viewerEl) {
      viewerEl.scrollTop = viewerEl.scrollHeight;
    }
  });

  async function handleCopy() {
    if (!logText) return;
    const ok = await copyText(logText);
    onLog(ok ? 'ok' : 'warn', ok ? `Copied ${result?.lines.length ?? 0} log lines` : 'Clipboard write failed.');
  }
</script>

<UiDialog
  {open}
  title="Logs: {service}"
  description="{devboxName} · bounded redacted {streaming ? 'live stream (multiplexed into Logs)' : 'tail'}"
  width="780px"
  level="modal"
  {onClose}
>
  <div class="logs-toolbar">
    <div class="row-gap-sm">
      <UiSelect
        items={LINE_OPTIONS}
        value={String(lines)}
        compact
        mono
        disabled={streaming}
        ariaLabel="Tail line count"
        onValueChange={(v) => onLinesChange(Number(v) || 200)}
      />
      {#if onToggleLive}
        <UiButton
          size="sm"
          variant={streaming ? 'danger' : 'primary'}
          icon={streaming ? 'stop' : 'play'}
          loading={streamBusy}
          onclick={onToggleLive}
        >
          {streaming ? 'Stop live' : 'Live tail'}
        </UiButton>
      {/if}
      <UiButton size="sm" icon="refresh" {loading} disabled={streaming} onclick={onRefresh}>Refresh</UiButton>
      <UiButton size="sm" icon="copy" disabled={!logText} onclick={() => void handleCopy()}>Copy</UiButton>
    </div>
    <div class="row-gap-sm">
      {#if streaming}
        <UiStatusDot tone="ok" label="Streaming" />
      {/if}
      {#if result}
        <span class="mono muted logs-meta">{result.supervisor}</span>
        <span class="mono muted logs-meta">{result.lines.length} lines</span>
        {#if !streaming}
          <span class="mono muted logs-meta">{result.durationMs}ms</span>
        {/if}
        {#if result.truncated}
          <span class="badge warn">Truncated</span>
        {/if}
        {#if result.exitCode !== 0}
          <span class="badge err mono">exit {result.exitCode}</span>
        {/if}
      {/if}
    </div>
  </div>

  {#if error}
    <div class="inline-banner err" role="alert">{error}</div>
  {/if}

  {#if loading && !result}
    <div class="logs-state muted">Fetching redacted log tail…</div>
  {:else if result && result.lines.length === 0 && !error}
    <div class="logs-state muted">
      {streaming ? `Waiting for live log lines from ${service}…` : `No log lines returned for ${service}.`}
    </div>
  {:else if result}
    <pre class="logs-viewer mono" bind:this={viewerEl}>{logText}</pre>
  {/if}
</UiDialog>

<style>
  .logs-toolbar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
    margin-bottom: 10px;
  }
  .logs-meta {
    font-size: 0.7857rem;
  }
  .logs-state {
    padding: 28px 14px;
    text-align: center;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--term-bg);
    font-size: 0.8571rem;
  }
  .logs-viewer {
    margin: 0;
    padding: 12px;
    min-height: 220px;
    max-height: 55vh;
    overflow: auto;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--term-bg);
    color: var(--term-fg);
    font-size: 0.7857rem;
    line-height: 1.5;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
</style>
