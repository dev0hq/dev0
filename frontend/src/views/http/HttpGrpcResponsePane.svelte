<script lang="ts">
  import { UiEmptyState, UiMetaRow, UiTabs, type UiTabItem } from '../../components/ui';
  import type { GRPCUnaryResponse } from './httpGrpcApi';

  interface Props {
    resp: GRPCUnaryResponse | null;
    reflectWarnings?: string[];
  }

  let { resp, reflectWarnings = [] }: Props = $props();
  let tab = $state<'fields' | 'headers' | 'trailers' | 'raw'>('fields');

  const headerEntries = $derived(Object.entries(resp?.headers ?? {}));
  const trailerEntries = $derived(Object.entries(resp?.trailers ?? {}));
  const allWarnings = $derived([...reflectWarnings, ...(resp?.warnings ?? [])]);

  const tabs = $derived<UiTabItem[]>([
    { id: 'fields', label: 'Fields', count: resp?.decodedFields?.length || undefined },
    { id: 'headers', label: 'Headers', count: headerEntries.length || undefined },
    { id: 'trailers', label: 'Trailers', count: trailerEntries.length || undefined },
    { id: 'raw', label: 'Raw' },
  ]);
</script>

<div class="grpc-resp">
  {#if !resp}
    {#if reflectWarnings.length > 0}
      <div class="inline-banner warn">{reflectWarnings.join(' · ')}</div>
    {/if}
    <UiEmptyState
      centered
      icon="terminal"
      title="Ready for unary call"
      description={'Uses pooled HTTP/2 with netguard SSRF rules, TLS 1.2+, {{var}} interpolation, and 4 MiB frame cap.'}
    />
  {:else}
    <div class="grpc-resp-head">
      <span class={['badge mono', { ok: Boolean(resp.grpcStatus === 0), err: Boolean(resp.grpcStatus !== 0) }]}>
        {resp.grpcStatusStr} ({resp.grpcStatus})
      </span>
      <UiMetaRow
        mono
        items={[
          `HTTP ${resp.httpStatus}`,
          `${resp.payloadBytes} B`,
          `${resp.durationMs} ms`,
          resp.truncated ? 'truncated' : null,
        ]}
      />
      <div class="grpc-resp-tabs">
        <UiTabs
          variant="underline"
          size="sm"
          ariaLabel="gRPC response section"
          items={tabs}
          value={tab}
          onValueChange={(v) => (tab = v as 'fields' | 'headers' | 'trailers' | 'raw')}
        />
      </div>
    </div>
    {#if resp.grpcMessage}
      <div class="inline-banner warn">{resp.grpcMessage}</div>
    {/if}
    {#if allWarnings.length > 0}
      <div class="inline-banner warn">{allWarnings.join(' · ')}</div>
    {/if}
    {#if tab === 'fields'}
      <pre class="grpc-pre mono">{JSON.stringify(resp.decodedJson ?? resp.decodedFields ?? [], null, 2)}</pre>
    {:else if tab === 'headers'}
      {#if headerEntries.length === 0}
        <div class="grpc-empty muted">No response headers</div>
      {:else}
        <div class="grpc-kv mono">
          {#each headerEntries as [k, v] (k)}
            <div class="grpc-kv-row"><span class="grpc-kv-k">{k}</span><span class="grpc-kv-v">{v}</span></div>
          {/each}
        </div>
      {/if}
    {:else if tab === 'trailers'}
      {#if trailerEntries.length === 0}
        <div class="grpc-empty muted">No response trailers</div>
      {:else}
        <div class="grpc-kv mono">
          {#each trailerEntries as [k, v] (k)}
            <div class="grpc-kv-row"><span class="grpc-kv-k">{k}</span><span class="grpc-kv-v">{v}</span></div>
          {/each}
        </div>
      {/if}
    {:else}
      <pre class="grpc-pre mono">{resp.payloadBase64 || '(empty payload)'}</pre>
    {/if}
  {/if}
</div>

<style>
  .grpc-resp {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    overflow: hidden;
  }
  .grpc-resp-head {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 4px 10px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-deep);
    flex-wrap: wrap;
  }
  .grpc-resp-tabs {
    margin-left: auto;
  }
  .grpc-pre {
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
  .grpc-kv {
    flex: 1;
    overflow: auto;
    background: var(--bg-deep);
    font-size: 0.7857rem;
  }
  .grpc-kv-row {
    display: grid;
    grid-template-columns: 180px 1fr;
    gap: 8px;
    padding: 4px 10px;
    border-bottom: 1px solid var(--border);
  }
  .grpc-kv-k {
    color: var(--text-2);
    overflow-wrap: anywhere;
  }
  .grpc-kv-v {
    color: var(--term-text);
    overflow-wrap: anywhere;
  }
  .grpc-empty {
    padding: 16px;
    font-size: 0.7857rem;
  }
</style>
