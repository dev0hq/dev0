<script lang="ts">
  import { UiButton } from '../../components/ui';
  import { buildProtoSampleJSON, httpGrpcApi, type GRPCProtoSchemaSummary } from './httpGrpcApi';

  interface Props {
    protoSchema: string;
    inputType: string;
    outputType: string;
    streamMode: boolean;
    maxMessages: number;
    onProtoSchemaChange: (next: string) => void;
    onInputTypeChange: (next: string) => void;
    onOutputTypeChange: (next: string) => void;
    onStreamModeChange: (next: boolean) => void;
    onMaxMessagesChange: (next: number) => void;
    onSamplePayload?: (json: string) => void;
    onSelectMethod?: (
      svc: string,
      method: string,
      inputType: string,
      outputType: string,
      serverStreaming: boolean,
    ) => void;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let p: Props = $props();
  let parsing = $state(false);
  let parseErr = $state('');
  let summary = $state.raw<GRPCProtoSchemaSummary | null>(null);

  async function parseProto() {
    if (!p.protoSchema.trim() || parsing) return;
    parsing = true;
    parseErr = '';
    try {
      const res = await httpGrpcApi.parseProtoSchema(p.protoSchema);
      summary = res;
      const firstMsg = res.messages?.[0]?.name ?? '';
      if (firstMsg && !p.inputType) p.onInputTypeChange(firstMsg);
      if (firstMsg && !p.outputType) p.onOutputTypeChange(firstMsg);
      const firstSvc = res.services?.[0];
      const firstMethod = firstSvc?.methods?.[0];
      if (firstSvc && firstMethod && p.onSelectMethod) {
        p.onSelectMethod(
          firstSvc.name,
          firstMethod.name,
          firstMethod.inputType ?? '',
          firstMethod.outputType ?? '',
          Boolean(firstMethod.serverStreaming),
        );
      }
      p.onLog?.(
        'grpc',
        'ok',
        `Parsed .proto: ${res.messages?.length ?? 0} message(s), ${res.services?.length ?? 0} service(s)`,
      );
    } catch (err) {
      parseErr = String(err);
    } finally {
      parsing = false;
    }
  }
</script>

<div class="proto-bar">
  <div class="proto-head">
    <span class="proto-title">gRPC v2 Schema &amp; Streaming</span>
    <label class="proto-opt">
      <input
        type="checkbox"
        checked={p.streamMode}
        onchange={(e) => p.onStreamModeChange((e.currentTarget as HTMLInputElement).checked)}
      />
      <span>Server-stream</span>
    </label>
    {#if p.streamMode}
      <input
        class="ui-input mono proto-max"
        type="number"
        min="1"
        max="200"
        title="Max stream frames (1-200)"
        aria-label="Max stream frames"
        value={p.maxMessages}
        oninput={(e) => p.onMaxMessagesChange(Number((e.currentTarget as HTMLInputElement).value) || 50)}
      />
    {/if}
    <UiButton size="sm" variant="default" disabled={parsing || !p.protoSchema.trim()} onclick={() => void parseProto()}>
      Parse .proto
    </UiButton>
    {#if summary && p.inputType && p.onSamplePayload}
      <UiButton
        size="sm"
        variant="ghost"
        onclick={() => p.onSamplePayload?.(buildProtoSampleJSON(summary!, p.inputType))}
      >
        Sample JSON
      </UiButton>
    {/if}
  </div>
  <textarea
    class="ui-input mono proto-src"
    rows="3"
    aria-label=".proto schema source"
    placeholder="Paste proto2/proto3 schema (syntax, message, enum, service) for named JSON field mapping"
    value={p.protoSchema}
    oninput={(e) => p.onProtoSchemaChange((e.currentTarget as HTMLTextAreaElement).value)}></textarea>
  <div class="proto-types">
    <input
      class="ui-input mono"
      type="text"
      aria-label="Input message type"
      placeholder="Input message (e.g. EchoRequest)"
      value={p.inputType}
      oninput={(e) => p.onInputTypeChange((e.currentTarget as HTMLInputElement).value)}
    />
    <input
      class="ui-input mono"
      type="text"
      aria-label="Output message type"
      placeholder="Output message (e.g. EchoResponse)"
      value={p.outputType}
      oninput={(e) => p.onOutputTypeChange((e.currentTarget as HTMLInputElement).value)}
    />
  </div>
  {#if parseErr}
    <div class="inline-banner err" role="alert">{parseErr}</div>
  {:else if summary}
    <div class="proto-meta mono muted">
      {summary.package ? `package ${summary.package} · ` : ''}{summary.messages?.length ?? 0} messages ·
      {summary.services?.length ?? 0} services
    </div>
  {/if}
</div>

<style>
  .proto-bar {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 8px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
    flex: none;
  }
  .proto-head {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .proto-title {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--text);
    margin-right: auto;
  }
  .proto-opt {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 0.7857rem;
    color: var(--text-2);
  }
  .proto-max {
    width: 64px;
    height: var(--input-h-sm);
    padding: 0 6px;
  }
  .proto-src {
    resize: vertical;
    min-height: 54px;
    font-size: 0.7857rem;
  }
  .proto-types {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 8px;
  }
  .proto-meta {
    font-size: 0.7143rem;
  }
</style>
