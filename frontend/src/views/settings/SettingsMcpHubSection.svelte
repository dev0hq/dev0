<script lang="ts">
  import { UiButton, UiStatusDot } from '../../components/ui';
  import type { MCPAuditEntry, MCPPendingWrite } from '../../lib/mcpApi';

  interface Props {
    pendingWrites: MCPPendingWrite[];
    auditLog: MCPAuditEntry[];
    approverConnected: boolean;
    resolvingId: string;
    onResolveWrite: (item: MCPPendingWrite, approve: boolean) => void | Promise<void>;
  }

  const MAX_AUDIT_ROWS = 1000;

  let { pendingWrites, auditLog, approverConnected, resolvingId, onResolveWrite }: Props = $props();

  function formatTime(iso: string): string {
    const dt = new Date(iso);
    return Number.isNaN(dt.getTime())
      ? iso
      : dt.toLocaleTimeString([], { hour12: false, hour: '2-digit', minute: '2-digit', second: '2-digit' });
  }

  function badgeClass(st: string): string {
    if (st === 'ok' || st === 'approved' || st === 'started') return 'ok';
    if (st === 'pending') return 'warn';
    return st === 'denied' || st === 'timeout' || st === 'error' ? 'err' : 'off';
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

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Redacted Audit Log (SQLite)</h2>
    <span class="badge off mono">{auditLog.length} / {MAX_AUDIT_ROWS}</span>
  </div>
  <div class="section-body">
    {#if auditLog.length === 0}
      <p class="form-hint">No MCP activity recorded yet. Entries persist across restarts (capped at 1,000 rows).</p>
    {:else}
      <div class="hub-table-scroll">
        <table class="hub-table hub-sm">
          <thead>
            <tr><th>Time</th><th>Tool</th><th>Mode</th><th>Status</th><th>Summary</th></tr>
          </thead>
          <tbody>
            {#each auditLog as entry (entry.id)}
              <tr>
                <td class="mono muted nowrap">{formatTime(entry.time)}</td>
                <td class="mono nowrap">{entry.tool}</td>
                <td class="mono muted nowrap">{entry.mode}</td>
                <td class="nowrap"><span class="badge {badgeClass(entry.status)} mono">{entry.status}</span></td>
                <td class="break-word">{entry.summary}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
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
  .hub-table-scroll {
    max-height: 240px;
    overflow: auto;
    border-top: 1px solid var(--border);
    border-bottom: 1px solid var(--border);
  }
  .hub-table {
    width: 100%;
    border-collapse: collapse;
  }
  .hub-table th,
  .hub-table td {
    padding: 6px 10px;
    text-align: left;
    border-bottom: 1px solid var(--border);
    vertical-align: top;
  }
  .hub-table th {
    position: sticky;
    top: 0;
    background: var(--surface);
    color: var(--muted);
    font-weight: 600;
    font-size: 0.7857rem;
  }
  .hub-sm {
    font-size: 0.8571rem;
  }
  .hub-xs {
    font-size: 0.7857rem;
  }
  .nowrap {
    white-space: nowrap;
  }
  .break-word {
    word-break: break-word;
  }
</style>
