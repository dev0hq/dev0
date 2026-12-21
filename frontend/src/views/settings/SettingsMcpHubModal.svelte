<script lang="ts">
  import { Call } from '@wailsio/runtime';
  import { UiButton, UiDialog, UiFormField, UiSelect, type UiSelectItem } from '../../components/ui';
  import { invoke } from '../../lib/invoke';
  import { copyText } from '../../lib/ui';

  interface MCPAuditEntry {
    id: string;
    time: string;
    tool: string;
    mode: string;
    status: string;
    summary: string;
  }

  interface MCPPendingWrite {
    id: string;
    tool: string;
    argsJSON: string;
    createdAt: string;
  }

  interface MCPHubStatus {
    running: boolean;
    url: string;
    mode: string;
    tokenPreview: string;
    auditCount: number;
    pendingCount: number;
    error?: string;
  }

  interface Props {
    open: boolean;
    mcpEnabled: boolean;
    onClose: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  const SVC = 'github.com/dev0hq/dev0/internal/app.ShellAPI';
  const MODE_ITEMS: UiSelectItem[] = [
    { value: 'read-only', label: 'Read-only (default)' },
    { value: 'interactive-write', label: 'Interactive write (approve each)' },
  ];
  const EMPTY_STATUS: MCPHubStatus = {
    running: false,
    url: '',
    mode: 'read-only',
    tokenPreview: '',
    auditCount: 0,
    pendingCount: 0,
  };

  let { open, mcpEnabled, onClose, onLog }: Props = $props();

  let status = $state<MCPHubStatus>({ ...EMPTY_STATUS });
  let selectedMode = $state<'read-only' | 'interactive-write'>('read-only');
  let sessionToken = $state('');
  let pendingWrites = $state<MCPPendingWrite[]>([]);
  let auditLog = $state<MCPAuditEntry[]>([]);
  let busy = $state(false);
  let resolvingId = $state('');
  let errorMsg = $state('');

  function rpc<T>(method: string, args: unknown[] = [], fallback?: () => T): Promise<T> {
    return invoke<T>('ShellAPI', method, () => Call.ByName(`${SVC}.${method}`, ...args), fallback);
  }

  async function refreshAll() {
    try {
      const [nextStatus, nextPending, nextAudit] = await Promise.all([
        rpc<MCPHubStatus>('GetMCPHubStatus', [], () => ({ ...EMPTY_STATUS })),
        rpc<MCPPendingWrite[]>('ListPendingMCPWrites', [], () => []),
        rpc<MCPAuditEntry[]>('ListMCPAuditLog', [], () => []),
      ]);
      status = nextStatus;
      pendingWrites = nextPending ?? [];
      auditLog = nextAudit ?? [];
      if (nextStatus.running && (nextStatus.mode === 'read-only' || nextStatus.mode === 'interactive-write')) {
        selectedMode = nextStatus.mode;
      } else if (!nextStatus.running) {
        sessionToken = '';
      }
    } catch (err) {
      errorMsg = String(err);
    }
  }

  $effect(() => {
    if (!open) return;
    errorMsg = '';
    void refreshAll();
    const timer = setInterval(() => void refreshAll(), 2000);
    return () => clearInterval(timer);
  });

  async function toggleServer(start: boolean) {
    if (busy || (start && !mcpEnabled)) return;
    busy = true;
    errorMsg = '';
    try {
      if (start) {
        const [nextStatus, token] = await rpc<[MCPHubStatus, string]>('StartMCPLoopbackServer', [selectedMode]);
        status = nextStatus;
        sessionToken = token ?? '';
        onLog('mcp', 'ok', `Started loopback MCP hub at ${nextStatus.url} (${nextStatus.mode})`);
      } else {
        await rpc<void>('StopMCPLoopbackServer');
        sessionToken = '';
        onLog('mcp', 'info', 'Stopped loopback MCP hub');
      }
      await refreshAll();
    } catch (err) {
      errorMsg = String(err);
      onLog('mcp', 'err', errorMsg);
    } finally {
      busy = false;
    }
  }

  async function resolveWrite(item: MCPPendingWrite, approve: boolean) {
    if (resolvingId) return;
    resolvingId = item.id;
    errorMsg = '';
    try {
      await rpc<void>('ResolveMCPWrite', [item.id, approve]);
      onLog('mcp', approve ? 'ok' : 'warn', `${approve ? 'Approved' : 'Rejected'} MCP write for ${item.tool}`);
      await refreshAll();
    } catch (err) {
      errorMsg = String(err);
      onLog('mcp', 'err', errorMsg);
    } finally {
      resolvingId = '';
    }
  }

  async function copyField(value: string, label: string) {
    if (!value) return;
    const ok = await copyText(value);
    onLog('mcp', ok ? 'ok' : 'warn', ok ? `Copied ${label}.` : 'Clipboard write failed.');
  }

  function formatTime(iso: string): string {
    const dt = new Date(iso);
    return Number.isNaN(dt.getTime())
      ? iso
      : dt.toLocaleTimeString([], { hour12: false, hour: '2-digit', minute: '2-digit', second: '2-digit' });
  }

  function badgeClass(st: string): string {
    if (st === 'ok' || st === 'approved' || st === 'started') return 'ok';
    if (st === 'pending') return 'warn';
    return st === 'denied' || st === 'timeout' || st === 'error' ? 'red' : 'off';
  }
</script>

<UiDialog
  {open}
  {onClose}
  title="Local MCP Hub"
  description="Loopback HTTP server (127.0.0.1) with ephemeral Bearer auth, live write approvals, and redacted audit log."
  level="modal"
  width="760px"
>
  <div class="hub-stack">
    {#if !mcpEnabled}
      <div class="inline-banner warn" role="status">
        <span>Enable the opt-in local MCP bridge toggle and save settings before starting the HTTP hub.</span>
      </div>
    {/if}
    {#if errorMsg || status.error}
      <div class="inline-banner err" role="alert"><span>{errorMsg || status.error}</span></div>
    {/if}

    <div class="hub-controls">
      <div class="row-gap-sm">
        <span class="status-dot {status.running ? 'ok' : 'off'}" aria-hidden="true"></span>
        <strong class="hub-label">{status.running ? 'Running' : 'Stopped'}</strong>
        {#if status.running}<span class="badge ok mono">{status.mode}</span>{/if}
        <span class="flex-1"></span>
        <UiButton
          variant="icon"
          size="sm"
          icon="refresh"
          title="Refresh"
          ariaLabel="Refresh MCP hub"
          onclick={() => void refreshAll()}
        />
      </div>

      <div class="hub-action-row">
        <div class="hub-mode-field">
          <UiFormField label="Policy mode" forId="mcp-hub-mode">
            <UiSelect
              id="mcp-hub-mode"
              items={MODE_ITEMS}
              value={selectedMode}
              disabled={status.running || busy}
              fullWidth
              onValueChange={(v) => {
                if (v === 'read-only' || v === 'interactive-write') selectedMode = v;
              }}
            />
          </UiFormField>
        </div>
        <UiButton
          variant={status.running ? 'danger' : 'primary'}
          size="sm"
          icon={status.running ? 'stop' : 'play'}
          disabled={busy || (!status.running && !mcpEnabled)}
          onclick={() => void toggleServer(!status.running)}
        >
          {status.running ? 'Stop hub' : 'Start hub'}
        </UiButton>
      </div>

      {#if status.running}
        <div class="hub-endpoints">
          <div class="row-gap-sm row-wrap">
            <span class="hub-k muted">Endpoint</span>
            <span class="mono hub-v">{status.url}</span>
            <UiButton size="sm" variant="ghost" icon="copy" onclick={() => void copyField(status.url, 'MCP URL')}>
              Copy URL
            </UiButton>
          </div>
          <div class="row-gap-sm row-wrap">
            <span class="hub-k muted">Bearer token</span>
            <span class="mono hub-v">
              {status.tokenPreview || '••••'}
              <span class="muted hub-note">{sessionToken ? 'in memory' : 'restart hub to copy again'}</span>
            </span>
            <UiButton
              size="sm"
              variant="ghost"
              icon="copy"
              disabled={!sessionToken}
              onclick={() => void copyField(sessionToken, 'ephemeral Bearer token')}
            >
              Copy token
            </UiButton>
          </div>
        </div>
        {#if status.mode === 'interactive-write'}
          <p class="form-hint">Mutating tool calls pause here for up to 60s and fail closed on timeout or stop.</p>
        {/if}
      {/if}
    </div>

    <section class="stack-sm">
      <div class="row-gap-sm">
        <h3 class="hub-label">Pending Write Approvals</h3>
        <span class="badge {pendingWrites.length > 0 ? 'warn' : 'off'} mono">{pendingWrites.length}</span>
      </div>
      {#if pendingWrites.length === 0}
        <p class="form-hint">No pending write requests.</p>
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
                onclick={() => void resolveWrite(item, true)}
              >
                Approve
              </UiButton>
              <UiButton
                variant="danger"
                size="sm"
                icon="close"
                disabled={resolvingId === item.id}
                onclick={() => void resolveWrite(item, false)}
              >
                Reject
              </UiButton>
            </div>
            <pre class="pending-args mono hub-xs">{item.argsJSON}</pre>
          </div>
        {/each}
      {/if}
    </section>

    <section class="stack-sm">
      <div class="row-gap-sm">
        <h3 class="hub-label">Recent Audit Log</h3>
        <span class="badge off mono">{auditLog.length} / 200</span>
      </div>
      {#if auditLog.length === 0}
        <p class="form-hint">No MCP activity recorded yet.</p>
      {:else}
        <div class="table-wrap hub-table-wrap">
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
    </section>

    <div class="hub-footer"><UiButton size="sm" onclick={onClose}>Close</UiButton></div>
  </div>
</UiDialog>

<style>
  .hub-stack,
  .hub-controls,
  .hub-endpoints,
  .pending-card {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .hub-stack {
    gap: 14px;
  }
  .hub-controls {
    padding: 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--surface);
  }
  .hub-label {
    margin: 0;
    font-size: 0.9286rem;
    font-weight: 600;
  }
  .hub-action-row {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-end;
    gap: 10px;
  }
  .hub-mode-field {
    flex: 1;
    min-width: 220px;
  }
  .hub-endpoints {
    gap: 6px;
    padding-top: 8px;
    border-top: 1px solid var(--border);
  }
  .hub-k {
    width: 92px;
    font-size: 0.8571rem;
    flex: none;
  }
  .hub-v {
    flex: 1;
    min-width: 0;
    font-size: 0.8571rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .hub-note {
    margin-left: 8px;
    font-family: var(--font-sans);
    font-size: 0.7857rem;
  }
  .pending-card {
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
  .hub-table-wrap {
    max-height: 220px;
    overflow: auto;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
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
  .hub-footer {
    display: flex;
    justify-content: flex-end;
    padding-top: 4px;
  }
</style>
