<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import { UiAlertDialog, UiButton } from '../ui';
  import { coreApi } from '../../lib/coreApi';
  import { mcpApi, type MCPPendingWrite } from '../../lib/mcpApi';

  interface Props {
    onLog?: (source: string, level: string, message: string) => void;
  }

  let { onLog }: Props = $props();

  let queue = $state.raw<MCPPendingWrite[]>([]);
  let busyId = $state('');
  let errMsg = $state('');
  let nowMs = $state(Date.now());
  let countdownTimer: ReturnType<typeof setInterval> | null = null;
  let offPending: (() => void) | null = null;
  let offUpdated: (() => void) | null = null;

  const current = $derived(queue[0] ?? null);

  const remainingSec = $derived.by(() => {
    if (!current) return 0;
    const created = Date.parse(current.createdAt);
    if (Number.isNaN(created)) return 60;
    return Math.max(0, Math.ceil((created + 60_000 - nowMs) / 1000));
  });

  const formattedArgs = $derived.by(() => {
    if (!current) return '';
    try {
      return JSON.stringify(JSON.parse(current.argsJSON), null, 2);
    } catch {
      return current.argsJSON;
    }
  });

  function syncCountdown() {
    if (queue.length > 0 && !countdownTimer) {
      nowMs = Date.now();
      countdownTimer = setInterval(() => {
        nowMs = Date.now();
      }, 1000);
    } else if (queue.length === 0 && countdownTimer) {
      clearInterval(countdownTimer);
      countdownTimer = null;
    }
  }

  $effect(() => {
    void queue.length;
    syncCountdown();
  });

  async function hydratePending() {
    try {
      const list = await mcpApi.listPendingMCPWrites();
      queue = list ?? [];
    } catch {
      // Ignore when hub has not started.
    }
  }

  function enqueueItem(item: MCPPendingWrite) {
    if (!item?.id) return;
    errMsg = '';
    if (queue.some((x) => x.id === item.id)) return;
    queue = [...queue, item];
  }

  async function decide(approve: boolean) {
    const item = current;
    if (!item || busyId) return;
    busyId = item.id;
    errMsg = '';
    try {
      await mcpApi.resolveMCPWrite(item.id, approve);
      queue = queue.filter((x) => x.id !== item.id);
      onLog?.('mcp', approve ? 'ok' : 'warn', `${approve ? 'Approved' : 'Rejected'} MCP write: ${item.tool}`);
    } catch (err) {
      errMsg = String(err);
      onLog?.('mcp', 'err', errMsg);
      await hydratePending();
    } finally {
      busyId = '';
    }
  }

  onMount(() => {
    if (!coreApi.isDesktop()) return;
    void hydratePending();
    offPending = Events.On('mcp:write-pending', (ev) => {
      if (ev.data && typeof ev.data === 'object') {
        enqueueItem(ev.data as MCPPendingWrite);
      } else {
        void hydratePending();
      }
    });
    offUpdated = Events.On('mcp:hub-updated', () => {
      void hydratePending();
    });
  });

  onDestroy(() => {
    offPending?.();
    offPending = null;
    offUpdated?.();
    offUpdated = null;
    if (countdownTimer) {
      clearInterval(countdownTimer);
      countdownTimer = null;
    }
  });
</script>

<UiAlertDialog
  open={current !== null}
  title="Approve MCP write request?"
  description="An external MCP client requested a mutating tool call. Review the redacted arguments before approving. Requests fail closed after 60 seconds."
  dismissible={false}
  onClose={() => void decide(false)}
>
  {#snippet body()}
    {#if current}
      <div class="mcp-ap-stack">
        <div class="mcp-ap-head">
          <span class="badge warn mono">{current.tool}</span>
          <span class="mono muted mcp-ap-meta">{remainingSec}s remaining</span>
          {#if queue.length > 1}
            <span class="badge off mono">+{queue.length - 1} queued</span>
          {/if}
        </div>
        <pre class="mcp-ap-args mono">{formattedArgs}</pre>
        {#if errMsg}
          <div class="inline-banner err" role="alert">{errMsg}</div>
        {/if}
      </div>
    {/if}
  {/snippet}
  {#snippet actions()}
    <UiButton size="sm" variant="danger" icon="close" disabled={busyId !== ''} onclick={() => void decide(false)}>
      Reject
    </UiButton>
    <UiButton size="sm" variant="primary" icon="check" loading={busyId !== ''} onclick={() => void decide(true)}>
      Approve write
    </UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .mcp-ap-stack {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .mcp-ap-head {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .mcp-ap-meta {
    font-size: 0.7857rem;
  }
  .mcp-ap-args {
    margin: 0;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.7857rem;
    max-height: 220px;
    overflow: auto;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
</style>
