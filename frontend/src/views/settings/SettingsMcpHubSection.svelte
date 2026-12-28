<script lang="ts">
  import { isProdEnv } from '../../lib/prodEnv';
  import { UiButton, UiStatusDot } from '../../components/ui';
  import type { MCPPendingWrite } from '../../lib/mcpApi';

  interface Props {
    pendingWrites: MCPPendingWrite[];
    approverConnected: boolean;
    resolvingId: string;
    onResolveWrite: (item: MCPPendingWrite, approve: boolean) => void | Promise<void>;
  }

  let { pendingWrites, approverConnected, resolvingId, onResolveWrite }: Props = $props();

  function isPendingProd(item: MCPPendingWrite): boolean {
    if (item.isProd === true) return true;
    try {
      const parsed = JSON.parse(item.argsJSON || '{}') as Record<string, unknown>;
      if (typeof parsed.env === 'string' && isProdEnv(parsed.env)) return true;
      if (parsed.isProd === true) return true;
    } catch {
      // Ignore malformed JSON.
    }
    return false;
  }

  function formatTime(iso: string): string {
    const dt = new Date(iso);
    return Number.isNaN(dt.getTime())
      ? iso
      : dt.toLocaleTimeString([], { hour12: false, hour: '2-digit', minute: '2-digit', second: '2-digit' });
  }
</script>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Pending Write Approvals</h2>
    <div class="row-gap-sm">
      <UiStatusDot
        tone={approverConnected ? 'ok' : 'warn'}
        label={approverConnected ? 'GUI approver connected' : 'Headless (writes blocked)'}
      />
      <span class="badge {pendingWrites.length > 0 ? 'warn' : 'off'} mono">{pendingWrites.length}</span>
    </div>
  </div>
  <div class="section-body form-stack">
    {#if !approverConnected}
      <div class="inline-banner warn" role="status">
        <span>
          No GUI approver is attached. Mutating <code>interactive-write</code> tool calls fail closed immediately instead
          of blocking.
        </span>
      </div>
    {/if}
    {#if pendingWrites.length === 0}
      <p class="form-hint">No pending write requests. Live requests also trigger the global approval dialog.</p>
    {:else}
      {#each pendingWrites as item (item.id)}
        <div class="pending-card">
          <div class="row-wrap">
            <strong class="mono hub-sm">{item.tool}</strong>
            {#if isPendingProd(item)}
              <span class="badge err mono">prod</span>
            {/if}
            <span class="mono muted hub-xs">{formatTime(item.createdAt)}</span>
            <span class="flex-1"></span>
            <UiButton
              variant="primary"
              size="sm"
              icon="check"
              disabled={resolvingId === item.id}
              onclick={() => void onResolveWrite(item, true)}
            >
              Approve
            </UiButton>
            <UiButton
              variant="danger"
              size="sm"
              icon="close"
              disabled={resolvingId === item.id}
              onclick={() => void onResolveWrite(item, false)}
            >
              Reject
            </UiButton>
          </div>
          <pre class="pending-args mono hub-xs">{item.argsJSON}</pre>
        </div>
      {/each}
    {/if}
  </div>
</section>

<style>
  .settings-section {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .section-body {
    padding-top: 12px;
  }
  .form-stack {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .pending-card {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 10px;
    border: 1px solid var(--border-strong);
    border-radius: var(--radius-md);
    background: var(--bg-deep);
  }
  .pending-args {
    margin: 0;
    padding: 8px;
    border-radius: var(--radius-sm);
    background: var(--surface);
    max-height: 110px;
    overflow: auto;
    white-space: pre-wrap;
    word-break: break-word;
  }
  .hub-sm {
    font-size: 0.8571rem;
  }
  .hub-xs {
    font-size: 0.7857rem;
  }
</style>
