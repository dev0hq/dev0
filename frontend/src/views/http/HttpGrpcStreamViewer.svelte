<script lang="ts">
  import { UiButton, UiEmptyState, UiMetaRow, UiTabs, type UiTabItem } from '../../components/ui';
  import type { GRPCStreamFrame, GRPCStreamResult } from './httpGrpcApi';

  interface Props {
    frames: GRPCStreamFrame[];
    result?: GRPCStreamResult | null;
    streaming?: boolean;
    warnings?: string[];
    onClear?: () => void;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let { frames, result = null, streaming = false, warnings = [], onClear, onLog }: Props = $props();

  let selectedIndex = $state(0);
  let filter = $state('');
  let viewTab = $state<'json' | 'wire' | 'raw'>('json');

  const filteredFrames = $derived.by(() => {
    const q = filter.trim().toLowerCase();
    if (!q) return frames;
    return frames.filter((f) => {
      if (`#${f.index}`.includes(q)) return true;
      const body = JSON.stringify(f.decodedJson ?? f.decodedFields ?? '');
      return body.toLowerCase().includes(q) || (f.payloadBase64 ?? '').toLowerCase().includes(q);
    });
  });

  const activeFrame = $derived(filteredFrames.find((f) => f.index === selectedIndex) ?? filteredFrames[0] ?? null);

  const totalBytes = $derived(result?.totalBytes ?? frames.reduce((acc, f) => acc + (f.payloadBytes || 0), 0));
  const statusLabel = $derived(streaming ? 'STREAMING' : (result?.grpcStatusStr ?? (frames.length ? 'OK' : 'IDLE')));
  const statusOk = $derived(streaming || !result || result.grpcStatus === 0);
  const allWarnings = $derived([...warnings, ...(result?.warnings ?? [])]);

  const tabs = $derived<UiTabItem[]>([
    { id: 'json', label: 'Decoded' },
    { id: 'wire', label: 'Wire', count: activeFrame?.decodedFields?.length || undefined },
    { id: 'raw', label: 'Raw' },
  ]);

  async function copyFrame(frame: GRPCStreamFrame) {
    const text =
      viewTab === 'raw'
        ? (frame.payloadBase64 ?? '')
        : JSON.stringify(
            viewTab === 'wire' ? (frame.decodedFields ?? []) : (frame.decodedJson ?? frame.decodedFields ?? {}),
            null,
            2,
          );
    try {
      await navigator.clipboard.writeText(text);
      onLog?.('grpc', 'ok', `Copied stream frame #${frame.index}`);
    } catch (err) {
      onLog?.('grpc', 'err', String(err));
    }
  }
</script>

<div class="gsv-root" aria-label="gRPC stream frame viewer">
  <div class="gsv-head">
    <span class={['badge mono', { ok: statusOk, err: !statusOk }]}>
      {statusLabel}{result ? ` (${result.grpcStatus})` : ''}
    </span>
    <UiMetaRow
      mono
      items={[
        `${frames.length} frame(s)`,
        `${totalBytes} B`,
        result ? `${result.durationMs} ms` : null,
        result?.truncated ? 'truncated' : null,
      ]}
    />
    <input
      class="ui-input mono gsv-filter"
      type="text"
      aria-label="Filter stream frames"
      placeholder="Filter frames…"
      bind:value={filter}
    />
    {#if onClear && frames.length > 0}
      <UiButton size="sm" variant="ghost" onclick={onClear}>Clear</UiButton>
    {/if}
  </div>

  {#if result?.grpcMessage}
    <div class="inline-banner warn">{result.grpcMessage}</div>
  {/if}
  {#if allWarnings.length > 0}
    <div class="inline-banner warn">{allWarnings.join(' · ')}</div>
  {/if}

  {#if frames.length === 0}
    <UiEmptyState
      centered
      icon="layers"
      title={streaming ? 'Waiting for frames…' : 'No stream frames'}
      description="Invoke a server-streaming RPC to inspect decoded frames one by one."
    />
  {:else}
    <div class="gsv-split">
      <div class="gsv-list" role="listbox" aria-label="Received gRPC stream frames">
        {#each filteredFrames as frame (frame.index)}
          <button
            type="button"
            role="option"
            aria-selected={activeFrame?.index === frame.index}
            class={['gsv-item mono', { active: activeFrame?.index === frame.index }]}
            onclick={() => (selectedIndex = frame.index)}
          >
            <span class="gsv-idx">#{frame.index}</span>
            <span class="muted">+{frame.receivedMs} ms</span>
            <span class="gsv-bytes">{frame.payloadBytes} B</span>
          </button>
        {/each}
      </div>

      <div class="gsv-detail">
        {#if activeFrame}
          <div class="gsv-detail-head">
            <span class="mono gsv-title">Frame #{activeFrame.index}</span>
            <UiTabs
              variant="underline"
              size="sm"
              ariaLabel="Stream frame view"
              items={tabs}
              value={viewTab}
              onValueChange={(v) => (viewTab = v as 'json' | 'wire' | 'raw')}
            />
            <UiButton size="sm" variant="ghost" onclick={() => void copyFrame(activeFrame)}>Copy</UiButton>
          </div>
          {#if viewTab === 'json'}
            <pre class="gsv-pre mono">{JSON.stringify(
                activeFrame.decodedJson ?? activeFrame.decodedFields ?? {},
                null,
                2,
              )}</pre>
          {:else if viewTab === 'wire'}
            <pre class="gsv-pre mono">{JSON.stringify(activeFrame.decodedFields ?? [], null, 2)}</pre>
          {:else}
            <pre class="gsv-pre mono">{activeFrame.payloadBase64 || '(empty frame)'}</pre>
          {/if}
        {:else}
          <div class="gsv-empty muted">No frames match filter.</div>
        {/if}
      </div>
    </div>
  {/if}
</div>

<style>
  .gsv-root {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    overflow: hidden;
    background: var(--bg-deep);
  }
  .gsv-head {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 5px 10px;
    border-bottom: 1px solid var(--border);
    background: var(--surface);
    flex-wrap: wrap;
  }
  .gsv-filter {
    margin-left: auto;
    width: 150px;
    height: var(--input-h-sm);
    padding: 0 6px;
  }
  .gsv-split {
    display: grid;
    grid-template-columns: 190px 1fr;
    flex: 1;
    min-height: 0;
    overflow: hidden;
  }
  .gsv-list {
    display: flex;
    flex-direction: column;
    overflow-y: auto;
    border-right: 1px solid var(--border);
    background: var(--bg);
  }
  .gsv-item {
    display: grid;
    grid-template-columns: 42px 1fr auto;
    align-items: center;
    gap: 6px;
    width: 100%;
    padding: 6px 8px;
    border: 0;
    border-bottom: 1px solid var(--border);
    background: transparent;
    color: var(--text);
    font-size: 0.7857rem;
    text-align: left;
    cursor: pointer;
  }
  .gsv-item:hover,
  .gsv-item.active {
    background: var(--surface-2);
  }
  .gsv-idx {
    font-weight: 700;
    color: var(--accent);
  }
  .gsv-bytes {
    color: var(--text-2);
  }
  .gsv-detail {
    display: flex;
    flex-direction: column;
    min-height: 0;
    overflow: hidden;
  }
  .gsv-detail-head {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 3px 10px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex-wrap: wrap;
  }
  .gsv-title {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--text);
    margin-right: auto;
  }
  .gsv-pre {
    flex: 1;
    margin: 0;
    padding: 10px;
    overflow: auto;
    background: var(--bg-deep);
    color: var(--term-text);
    font-size: 0.7857rem;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .gsv-empty {
    padding: 16px;
    font-size: 0.7857rem;
  }
</style>
