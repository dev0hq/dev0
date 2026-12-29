<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import { UiButton, UiCodeEditor, UiSelect, type UiSelectItem } from '../../components/ui';
  import { isDesktop } from '../../lib/invoke';
  import HttpGrpcResponsePane from './HttpGrpcResponsePane.svelte';
  import HttpGrpcServicesPane from './HttpGrpcServicesPane.svelte';
  import {
    findReflectedMethod,
    httpGrpcApi,
    parseGRPCMetadata,
    type GRPCServiceInfo,
    type GRPCStreamFrame,
    type GRPCStreamResult,
    type GRPCUnaryResponse,
  } from './httpGrpcApi';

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
  let streamResult = $state.raw<GRPCStreamResult | null>(null);
  let liveFrames = $state.raw<GRPCStreamFrame[]>([]);
  let showProto = $state(false);
  let protoBarComp = $state.raw<typeof import('./HttpGrpcProtoBar.svelte').default | null>(null);
  let streamViewerComp = $state.raw<typeof import('./HttpGrpcStreamViewer.svelte').default | null>(null);
  let protoSchema = $state('');
  let inputType = $state('');
  let outputType = $state('');
  let streamMode = $state(false);
  let maxMessages = $state(50);
  let reqSeq = 0;
  let offStreamFrame: (() => void) | null = null;

  onMount(() => {
    if (!isDesktop('HTTPAPI')) return;
    offStreamFrame = Events.On('grpc:stream-frame', (ev) => {
      const data = ev.data as { requestId?: string; frame?: GRPCStreamFrame } | null;
      if (!data?.frame || !activeReqId || data.requestId !== activeReqId) return;
      liveFrames = [...liveFrames, data.frame];
    });
  });

  onDestroy(() => {
    offStreamFrame?.();
    offStreamFrame = null;
  });

  $effect(() => {
    if (showProto && !protoBarComp) {
      void import('./HttpGrpcProtoBar.svelte').then((mod) => {
        protoBarComp = mod.default;
      });
    }
  });

  $effect(() => {
    if ((streamMode || liveFrames.length > 0 || streamResult) && !streamViewerComp) {
      void import('./HttpGrpcStreamViewer.svelte').then((mod) => {
        streamViewerComp = mod.default;
      });
    }
  });

  function applyReflectedMethod(svcName: string, methodName: string) {
    service = svcName;
    method = methodName;
    const mi = findReflectedMethod(services, svcName, methodName);
    if (!mi) return;
    if (mi.inputType) inputType = mi.inputType.replace(/^\./, '');
    if (mi.outputType) outputType = mi.outputType.replace(/^\./, '');
    streamMode = Boolean(mi.serverStreaming);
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
        metadata: parseGRPCMetadata(metadataText),
      });
      if (seq !== reqSeq) return;
      services = res.services ?? [];
      protoVersion = res.protocolVersion;
      reflectWarnings = res.warnings ?? [];
      const firstSvc = services[0];
      if (firstSvc && !service) {
        applyReflectedMethod(firstSvc.name, firstSvc.methods?.[0]?.name ?? '');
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
      const common = {
        requestId: reqId,
        target: target.trim(),
        service: service.trim(),
        method: method.trim(),
        plaintext,
        skipVerify,
        timeoutSec: Math.min(60, Math.max(1, Number(timeoutSec) || 15)),
        metadata: parseGRPCMetadata(metadataText),
        payloadFmt,
        payload,
      };
      if (streamMode) {
        liveFrames = [];
        streamResult = null;
        resp = null;
        const sres = await httpGrpcApi.invokeServerStream({
          ...common,
          maxMessages: Math.min(200, Math.max(1, Number(maxMessages) || 50)),
          protoSchema,
          inputType,
          outputType,
        });
        if (seq !== reqSeq) return;
        liveFrames = sres.frames ?? [];
        streamResult = sres;
        onLog?.(
          'grpc',
          sres.grpcStatus === 0 ? 'ok' : 'warn',
          `stream ${sres.fullMethod} -> ${sres.frameCount} frame(s), ${sres.grpcStatusStr}`,
        );
        return;
      }
      streamResult = null;
      liveFrames = [];
      const res = await httpGrpcApi.invokeUnary({
        ...common,
        protoSchema: protoSchema || undefined,
        inputType: inputType || undefined,
        outputType: outputType || undefined,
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
    <UiButton size="sm" variant={showProto ? 'default' : 'ghost'} onclick={() => (showProto = !showProto)}>
      .proto
    </UiButton>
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
    <HttpGrpcServicesPane {protoVersion} {services} {service} {method} onPick={applyReflectedMethod} />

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
      {#if showProto && protoBarComp}
        {const ProtoBar = $derived(protoBarComp)}
        <ProtoBar
          {protoSchema}
          {inputType}
          {outputType}
          {streamMode}
          {maxMessages}
          onProtoSchemaChange={(v) => (protoSchema = v)}
          onInputTypeChange={(v) => (inputType = v)}
          onOutputTypeChange={(v) => (outputType = v)}
          onStreamModeChange={(v) => (streamMode = v)}
          onMaxMessagesChange={(v) => (maxMessages = v)}
          onSamplePayload={(sample) => {
            payloadFmt = 'json';
            payload = sample;
          }}
          onSelectMethod={(s, m, inT, outT, ss) => {
            service = s;
            method = m;
            inputType = inT;
            outputType = outT;
            streamMode = ss;
          }}
          {onLog}
        />
      {/if}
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
      {#if streamMode || streamResult || liveFrames.length > 0}
        {#if streamViewerComp}
          {const StreamViewer = $derived(streamViewerComp)}
          <StreamViewer
            frames={liveFrames}
            result={streamResult}
            streaming={busy && streamMode}
            warnings={reflectWarnings}
            onClear={() => {
              liveFrames = [];
              streamResult = null;
            }}
            {onLog}
          />
        {:else}
          <div class="muted grpc-loading">Loading stream frame viewer…</div>
        {/if}
      {:else}
        <HttpGrpcResponsePane {resp} {reflectWarnings} />
      {/if}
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
  .grpc-timeout {
    width: 58px;
    flex: none;
    height: var(--input-h-sm);
    padding: 0 6px;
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
  .grpc-loading {
    padding: 12px;
    font-size: 0.7857rem;
  }
</style>
