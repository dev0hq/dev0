<script lang="ts">
  import { UiButton, UiCodeEditor, UiEmptyState, UiSelect, type UiSelectItem } from '../../components/ui';
  import HttpGrpcResponsePane from './HttpGrpcResponsePane.svelte';
  import { httpGrpcApi, type GRPCMethodInfo, type GRPCServiceInfo, type GRPCUnaryResponse } from './httpGrpcApi';

  interface Props {
    onLog?: (source: string, level: string, message: string) => void;
  }

  let { onLog }: Props = $props();

  let target = $state('http://127.0.0.1:50051');
  let plaintext = $state(true);
  let skipVerify = $state(false);
  let timeoutSec = $state(15);
  let service = $state('');
  let method = $state('');
  let payloadFmt = $state<'json' | 'base64' | 'hex'>('json');
  const payloadFmtItems: UiSelectItem[] = [
    { value: 'json', label: 'JSON wire' },
    { value: 'base64', label: 'Base64' },
    { value: 'hex', label: 'Hex' },
  ];
  let payload = $state('{\n  "1": "ping"\n}');
  let metadataText = $state('');
  let busy = $state(false);
  let activeReqId = $state('');
  let errMsg = $state('');
  let reflectWarnings = $state.raw<string[]>([]);
  let protoVersion = $state('');
  let services = $state.raw<GRPCServiceInfo[]>([]);
  let resp = $state.raw<GRPCUnaryResponse | null>(null);
  let reqSeq = 0;

  function streamBadge(m: GRPCMethodInfo): string {
    if (m.clientStreaming && m.serverStreaming) return 'BIDI';
    if (m.clientStreaming) return 'CS';
    if (m.serverStreaming) return 'SS';
    return '';
  }

  async function cancelActive() {
    if (!activeReqId) return;
    const id = activeReqId;
    reqSeq++;
    busy = false;
    activeReqId = '';
    try {
      await httpGrpcApi.cancelRequest(id);
      onLog?.('grpc', 'info', 'Cancelled gRPC request');
    } catch (err) {
      errMsg = String(err);
    }
  }

  function parseMetadata(raw: string): Record<string, string> {
    const out: Record<string, string> = {};
    for (const line of raw.split('\n')) {
      const idx = line.indexOf(':');
      if (idx <= 0) continue;
      const k = line.slice(0, idx).trim();
      const v = line.slice(idx + 1).trim();
      if (k) out[k] = v;
    }
    return out;
  }

  async function runReflect() {
    const seq = ++reqSeq;
    const reqId = `grpc-ref-${Date.now()}-${seq}`;
    activeReqId = reqId;
    busy = true;
    errMsg = '';
    reflectWarnings = [];
    try {
      const res = await httpGrpcApi.reflectServices({
        requestId: reqId,
        target: target.trim(),
        plaintext,
        skipVerify,
        timeoutSec: Math.min(60, Math.max(1, Number(timeoutSec) || 15)),
        metadata: parseMetadata(metadataText),
      });
      if (seq !== reqSeq) return;
      services = res.services ?? [];
      protoVersion = res.protocolVersion;
      reflectWarnings = res.warnings ?? [];
      const firstSvc = services[0];
      if (firstSvc && !service) {
        service = firstSvc.name;
        method = firstSvc.methods?.[0]?.name ?? '';
      }
      onLog?.(
        'grpc',
        'ok',
        `Reflected ${services.length} gRPC service(s) (${res.protocolVersion}) in ${res.durationMs} ms`,
      );
    } catch (err) {
      if (seq === reqSeq) errMsg = String(err);
    } finally {
      if (seq === reqSeq) {
        busy = false;
        activeReqId = '';
      }
    }
  }

  async function runInvoke() {
    const seq = ++reqSeq;
    const reqId = `grpc-call-${Date.now()}-${seq}`;
    activeReqId = reqId;
    busy = true;
    errMsg = '';
    try {
      const res = await httpGrpcApi.invokeUnary({
        requestId: reqId,
        target: target.trim(),
        service: service.trim(),
        method: method.trim(),
        plaintext,
        skipVerify,
        timeoutSec: Math.min(60, Math.max(1, Number(timeoutSec) || 15)),
        metadata: parseMetadata(metadataText),
        payloadFmt,
        payload,
      });
      if (seq !== reqSeq) return;
      resp = res;
      onLog?.(
        'grpc',
        res.grpcStatus === 0 ? 'ok' : 'warn',
        `${res.fullMethod} -> ${res.grpcStatusStr} (${res.durationMs} ms)`,
      );
    } catch (err) {
      if (seq === reqSeq) errMsg = String(err);
    } finally {
      if (seq === reqSeq) {
        busy = false;
        activeReqId = '';
      }
    }
  }

  function pickMethod(svcName: string, methodName: string) {
    service = svcName;
    method = methodName;
  }
</script>

<div class="grpc-root">
  <div class="grpc-bar">
    <input
      class="ui-input mono grpc-target"
      type="text"
      aria-label="gRPC target URL"
      placeholder={'grpc://127.0.0.1:50051 or {{grpcHost}}'}
      bind:value={target}
    />
    <label class="grpc-opt">
      <input type="checkbox" bind:checked={plaintext} />
      <span>h2c</span>
    </label>
    <label class="grpc-opt">
      <input type="checkbox" bind:checked={skipVerify} />
      <span>Local TLS</span>
    </label>
    <input
      class="ui-input mono grpc-timeout"
      type="number"
      min="1"
      max="60"
      title="Timeout (seconds)"
      aria-label="gRPC timeout seconds"
      bind:value={timeoutSec}
    />
    <UiButton size="sm" variant="default" icon="search" disabled={busy || !target.trim()} onclick={runReflect}>
      Reflect
    </UiButton>
    {#if busy}
      <UiButton size="sm" variant="default" icon="stop" onclick={() => void cancelActive()}>Cancel</UiButton>
    {:else}
      <UiButton
        size="sm"
        variant="primary"
        icon="play"
        disabled={!service.trim() || !method.trim()}
        onclick={runInvoke}
      >
        Invoke
      </UiButton>
    {/if}
  </div>

  {#if errMsg}
    <div class="inline-banner err" role="alert">{errMsg}</div>
  {/if}

  <div class="grpc-grid">
    <aside class="grpc-side">
      <div class="wb-pane-head grpc-head">
        <span>Services</span>
        {#if protoVersion}<span class="badge mono">{protoVersion}</span>{/if}
      </div>
      {#if services.length === 0}
        <UiEmptyState
          centered
          icon="layers"
          title="No services"
          description="Run Reflect to discover gRPC services via ServerReflection v1/v1alpha."
        />
      {:else}
        <div class="grpc-list">
          {#each services as svc (svc.name)}
            <div class="grpc-svc">
              <div class="grpc-svc-name mono truncate">{svc.name}</div>
              {#each svc.methods ?? [] as m (m.fullMethod)}
                {@const sb = streamBadge(m)}
                <button
                  type="button"
                  class="grpc-method mono"
                  class:active={service === svc.name && method === m.name}
                  onclick={() => pickMethod(svc.name, m.name)}
                >
                  <span class="truncate">{m.name}</span>
                  {#if sb}<span class="badge grpc-sflag">{sb}</span>{/if}
                </button>
              {/each}
            </div>
          {/each}
        </div>
      {/if}
    </aside>

    <section class="grpc-main">
      <div class="grpc-row">
        <input
          class="ui-input mono"
          type="text"
          aria-label="gRPC service"
          placeholder="package.Service"
          bind:value={service}
        />
        <input class="ui-input mono" type="text" aria-label="gRPC method" placeholder="Method" bind:value={method} />
        <UiSelect
          compact
          ariaLabel="Payload format"
          items={payloadFmtItems}
          value={payloadFmt}
          onValueChange={(v) => (payloadFmt = v as 'json' | 'base64' | 'hex')}
          className="grpc-fmt"
        />
      </div>
      <div class="grpc-editor">
        <UiCodeEditor
          ariaLabel="gRPC request payload"
          bind:value={payload}
          lang={payloadFmt === 'json' ? 'json' : 'text'}
          minHeight="136px"
        />
      </div>
      <textarea
        class="ui-input mono grpc-meta"
        rows="2"
        aria-label="gRPC metadata headers"
        placeholder={'Metadata (key: value per line; supports {{var}}; secrets redacted in logs)'}
        bind:value={metadataText}></textarea>
      <HttpGrpcResponsePane {resp} {reflectWarnings} />
    </section>
  </div>
</div>

<style>
  .grpc-root {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
    overflow: hidden;
    background: var(--bg);
  }
  .grpc-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 10px;
    border-bottom: 1px solid var(--border);
    flex-wrap: wrap;
  }
  .grpc-target {
    flex: 1;
    min-width: 200px;
  }
  .grpc-opt {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 0.7857rem;
    color: var(--text-2);
    white-space: nowrap;
  }
  .grpc-grid {
    display: grid;
    grid-template-columns: 220px 1fr;
    flex: 1;
    min-height: 0;
    overflow: hidden;
  }
  .grpc-side {
    display: flex;
    flex-direction: column;
    min-height: 0;
    border-right: 1px solid var(--border);
    background: var(--bg-deep);
  }
  .grpc-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 0 10px;
    min-height: 32px;
  }
  .grpc-list {
    flex: 1;
    overflow-y: auto;
    padding: 6px;
  }
  .grpc-svc-name {
    font-size: 0.7857rem;
    color: var(--text-2);
    padding: 4px 6px;
  }
  .grpc-timeout {
    width: 58px;
    flex: none;
    height: var(--input-h-sm);
    padding: 0 6px;
  }
  .grpc-method {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 6px;
    width: 100%;
    text-align: left;
    background: transparent;
    color: var(--text);
    border: 0;
    border-radius: var(--radius-xs);
    padding: 4px 10px;
    font-size: 0.7857rem;
    cursor: pointer;
  }
  .grpc-sflag {
    font-size: 0.6429rem;
    padding: 0 4px;
    flex: none;
  }
  .grpc-method:hover,
  .grpc-method.active {
    background: var(--surface-2);
  }
  .grpc-main {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 8px 10px;
    min-height: 0;
    overflow: hidden;
  }
  .grpc-row {
    display: grid;
    grid-template-columns: 1fr 1fr 110px;
    gap: 8px;
  }
  :global(.grpc-fmt) {
    min-width: 0;
  }
  .grpc-editor {
    height: 140px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    overflow: hidden;
    flex: none;
  }
  .grpc-meta {
    flex: none;
    resize: none;
  }
</style>
