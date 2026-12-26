<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import { UiAlertDialog, UiButton } from '../ui';
  import { coreApi } from '../../lib/coreApi';
  import { mcpApi, type MCPPendingWrite } from '../../lib/mcpApi';

  interface Props {
    onLog?: (source: string, level: string, message: string) => void;
  }

  type PendingWriteV25 = MCPPendingWrite & {
    expiresAt?: string;
    isProd?: boolean;
  };

  const DEFAULT_SESSION_TTL_MIN = 30;

  let { onLog }: Props = $props();

  let queue = $state.raw<PendingWriteV25[]>([]);
  let busyId = $state('');
  let errMsg = $state('');
  let nowMs = $state(Date.now());
  let countdownTimer: ReturnType<typeof setInterval> | null = null;
  let offPending: (() => void) | null = null;
  let offUpdated: (() => void) | null = null;

  const current = $derived(queue[0] ?? null);
  const currentIsProd = $derived(Boolean(current?.isProd));

  const remainingSec = $derived.by(() => {
    if (!current) return 0;
    const expMs = current.expiresAt ? Date.parse(current.expiresAt) : Number.NaN;
    if (!Number.isNaN(expMs)) {
      return Math.max(0, Math.ceil((expMs - nowMs) / 1000));
    }
    const created = Date.parse(current.createdAt);
    if (Number.isNaN(created)) return 0;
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
      queue = (list ?? []) as PendingWriteV25[];
    } catch {
      // Ignore when hub has not started.
    }
  }

  function enqueueItem(item: PendingWriteV25) {
    if (!item?.id) return;
    errMsg = '';
    if (queue.some((x) => x.id === item.id)) return;
    queue = [...queue, item];
  }

  async function decide(approve: boolean, allowSession = false) {
    const item = current;
    if (!item || busyId) return;
    if (allowSession && item.isProd) return;
    busyId = item.id;
    errMsg = '';
    try {
      if (approve && allowSession) {
        const rule = await coreApi.setMCPToolSessionRuleWithTTL(item.tool, 'session', DEFAULT_SESSION_TTL_MIN);
        onLog?.(
          'mcp',
          'ok',
          `Allowed non-prod session rule for ${item.tool} (${rule.ttlMinutes ?? DEFAULT_SESSION_TTL_MIN}m TTL)`,
        );
      }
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
        enqueueItem(ev.data as PendingWriteV25);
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
  title={currentIsProd ? 'Approve PRODUCTION MCP write request?' : 'Approve MCP write request?'}
  description="An external MCP client requested a mutating tool call. Review the redacted arguments before approving. Requests fail closed when the timer expires."
  dismissible={false}
  onClose={() => void decide(false)}
>
  {#snippet body()}
    {#if current}
      <div class="mcp-ap-stack">
        <div class="mcp-ap-head">
          {#if currentIsProd}
            <span class="badge err mono mcp-ap-prod">PROD</span>
          {/if}
          <span class="badge {currentIsProd ? 'err' : 'warn'} mono">{current.tool}</span>
          <span class="mono muted mcp-ap-meta">{remainingSec}s remaining</span>
          {#if !currentIsProd}
            <span class="badge off mono">non-prod</span>
          {/if}
          {#if queue.length > 1}
            <span class="badge off mono">+{queue.length - 1} queued</span>
          {/if}
        </div>
        {#if currentIsProd}
          <div class="inline-banner err" role="alert">
            Production target detected. Session approval rules are disabled for PROD requests and require explicit
            confirmation.
          </div>
        {:else}
          <p class="form-hint mcp-ap-hint">
            Session allowance applies only to exact tool <code>{current.tool}</code> for non-prod calls and expires
            automatically after {DEFAULT_SESSION_TTL_MIN}m TTL.
          </p>
        {/if}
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
    {#if !currentIsProd}
      <UiButton size="sm" variant="ghost" disabled={busyId !== ''} onclick={() => void decide(true, true)}>
        Allow for session ({DEFAULT_SESSION_TTL_MIN}m)
      </UiButton>
    {/if}
    <UiButton size="sm" variant="primary" icon="check" loading={busyId !== ''} onclick={() => void decide(true)}>
      {currentIsProd ? 'Approve PROD write' : 'Allow once'}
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
  .mcp-ap-prod {
    font-weight: 700;
    letter-spacing: 0.04em;
  }
  .mcp-ap-meta {
    font-size: 0.7857rem;
  }
  .mcp-ap-hint {
    margin: 0;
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
