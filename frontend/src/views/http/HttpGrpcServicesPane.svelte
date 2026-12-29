<script lang="ts">
  import { UiEmptyState } from '../../components/ui';
  import type { GRPCMethodInfo, GRPCServiceInfo } from './httpGrpcApi';

  interface Props {
    protoVersion: string;
    services: GRPCServiceInfo[];
    service: string;
    method: string;
    onPick: (svcName: string, methodName: string) => void;
  }

  let { protoVersion, services, service, method, onPick }: Props = $props();

  function streamBadge(m: GRPCMethodInfo): string {
    if (m.clientStreaming && m.serverStreaming) return 'BIDI';
    if (m.clientStreaming) return 'CS';
    if (m.serverStreaming) return 'SS';
    return '';
  }
</script>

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
            {const sb = $derived(streamBadge(m))}
            <button
              type="button"
              class={['grpc-method mono', { active: Boolean(service === svc.name && method === m.name) }]}
              onclick={() => onPick(svc.name, m.name)}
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

<style>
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
</style>
