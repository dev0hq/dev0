<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import { UiButton, UiFormField, UiSelect, UiStatusDot, type UiSelectItem } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import {
    buildMcpClientJson,
    mcpApi,
    type MCPAuditEntry,
    type MCPClientKind,
    type MCPHubStatus,
    type MCPPendingWrite,
  } from '../../lib/mcpApi';
  import { copyText, loadPref, savePref } from '../../lib/ui';
  import type { Config } from '../../lib/types';
  import { validateMcpPort } from './settingsHelpers';

  interface Props {
    draft: Config;
    onDraftChange: (next: Config) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  const MODE_ITEMS: UiSelectItem[] = [
    { value: 'read-only', label: 'Read-only (default)' },
    { value: 'interactive-write', label: 'Interactive write (approve each)' },
  ];

  const EMPTY_STATUS: MCPHubStatus = {
    running: false,
    url: '',
    port: 0,
    mode: 'read-only',
    tokenPreview: '',
    auditCount: 0,
    pendingCount: 0,
  };

  let { draft, onDraftChange, onLog }: Props = $props();

  let status = $state<MCPHubStatus>({ ...EMPTY_STATUS });
  let selectedMode = $state<'read-only' | 'interactive-write'>('read-only');
  let portDraft = $state(loadPref('mcpHubPort', ''));
  let sessionToken = $state('');
  let pendingWrites = $state.raw<MCPPendingWrite[]>([]);
  let auditLog = $state.raw<MCPAuditEntry[]>([]);
  let busy = $state(false);
  let resolvingId = $state('');
  let errorMsg = $state('');

  const portError = $derived(validateMcpPort(portDraft));
  const mcpEnabled = $derived(Boolean(draft.mcpEnabled));

  let offUpdated: (() => void) | null = null;
  let offPending: (() => void) | null = null;

  async function refreshAll() {
    try {
      const [nextStatus, nextPending, nextAudit] = await Promise.all([
        mcpApi.getMCPHubStatus(),
        mcpApi.listPendingMCPWrites(),
        mcpApi.listMCPAuditLog(),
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

  async function toggleServer(start: boolean) {
    if (busy || (start && (!mcpEnabled || Boolean(portError)))) return;
    busy = true;
    errorMsg = '';
    try {
      if (start) {
        const portNum = portDraft.trim() ? Number(portDraft.trim()) : 0;
        savePref('mcpHubPort', portDraft.trim());
        const [nextStatus, token] = await mcpApi.startMCPLoopbackServerOnPort(selectedMode, portNum);
        status = nextStatus;
        sessionToken = token ?? '';
        onLog('mcp', 'ok', `Started loopback MCP hub at ${nextStatus.url} (${nextStatus.mode})`);
      } else {
        await mcpApi.stopMCPLoopbackServer();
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
      await mcpApi.resolveMCPWrite(item.id, approve);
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

  async function copyClientConfig(client: MCPClientKind, label: string) {
    const snippet = buildMcpClientJson(client, status.url, sessionToken);
    const ok = await copyText(snippet);
    onLog('mcp', ok ? 'ok' : 'warn', ok ? `Copied ${label} MCP JSON config.` : 'Clipboard write failed.');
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
    return st === 'denied' || st === 'timeout' || st === 'error' ? 'err' : 'off';
  }

  onMount(() => {
    void refreshAll();
    if (coreApi.isDesktop()) {
      offUpdated = Events.On('mcp:hub-updated', () => void refreshAll());
      offPending = Events.On('mcp:write-pending', () => void refreshAll());
    }
  });

  onDestroy(() => {
    offUpdated?.();
    offUpdated = null;
    offPending?.();
    offPending = null;
  });
</script>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Local MCP Bridge</h2>
    <UiStatusDot tone={status.running ? 'ok' : 'off'} label={status.running ? `Running (${status.mode})` : 'Stopped'} />
  </div>
  <div class="check-list">
    <label class="check-row">
      <span class="check-row-meta">
        <span class="check-row-title">Enable opt-in local MCP bridge</span>
        <span class="check-row-desc">
          Allows <code>dev0 --mcp</code> over stdio and the loopback HTTP hub below. Disabled by default with zero
          telemetry. Mutating tools (<code>service_restart</code>, <code>workspace_up</code>,
          <code>db_write_query</code>, <code>redis_write_cmd</code>) are blocked in read-only mode and require
          interactive approval + Safe Mode + <code>confirmProd</code>.
        </span>
      </span>
      <input
        type="checkbox"
        checked={mcpEnabled}
        onchange={(e) => onDraftChange({ ...draft, mcpEnabled: (e.currentTarget as HTMLInputElement).checked })}
      />
    </label>
  </div>

  <div class="section-body form-stack">
    {#if !mcpEnabled}
      <div class="inline-banner warn" role="status">
        <span>Enable the MCP bridge toggle above and save settings before starting the loopback HTTP hub.</span>
      </div>
    {/if}
    {#if errorMsg || status.error}
      <div class="inline-banner err" role="alert"><span>{errorMsg || status.error}</span></div>
    {/if}

    <div class="form-grid-2">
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
      <UiFormField
        label="Pinned loopback port (optional)"
        forId="mcp-hub-port"
        hint="Strictly 127.0.0.1 only. Leave blank or 0 for ephemeral."
        error={portError || undefined}
      >
        <input
          id="mcp-hub-port"
          class="ui-input mono"
          type="text"
          inputmode="numeric"
          placeholder="0 (ephemeral)"
          disabled={status.running || busy}
          aria-invalid={Boolean(portError)}
          value={portDraft}
          oninput={(e) => (portDraft = (e.currentTarget as HTMLInputElement).value)}
        />
      </UiFormField>
    </div>

    <div class="row-wrap">
      <UiButton
        variant={status.running ? 'danger' : 'primary'}
        size="sm"
        icon={status.running ? 'stop' : 'play'}
        disabled={busy || (!status.running && (!mcpEnabled || Boolean(portError)))}
        onclick={() => void toggleServer(!status.running)}
      >
        {status.running ? 'Stop hub' : 'Start hub'}
      </UiButton>
      <UiButton size="sm" variant="ghost" icon="refresh" onclick={() => void refreshAll()}>Refresh</UiButton>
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
        <div class="row-gap-sm row-wrap hub-clients">
          <span class="hub-k muted">Copy client JSON</span>
          <UiButton
            size="sm"
            variant="ghost"
            icon="copy"
            onclick={() => void copyClientConfig('claude', 'Claude Desktop')}
          >
            Claude Desktop
          </UiButton>
          <UiButton size="sm" variant="ghost" icon="copy" onclick={() => void copyClientConfig('cursor', 'Cursor')}>
            Cursor
          </UiButton>
          <UiButton size="sm" variant="ghost" icon="copy" onclick={() => void copyClientConfig('vscode', 'VS Code')}>
            VS Code
          </UiButton>
        </div>
      </div>
    {/if}
  </div>
</section>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Pending Write Approvals</h2>
    <span class="badge {pendingWrites.length > 0 ? 'warn' : 'off'} mono">{pendingWrites.length}</span>
  </div>
  <div class="section-body form-stack">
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
  </div>
</section>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Redacted Audit Log</h2>
    <span class="badge off mono">{auditLog.length} / 200</span>
  </div>
  <div class="section-body">
    {#if auditLog.length === 0}
      <p class="form-hint">No MCP activity recorded yet.</p>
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
  .check-list {
    display: flex;
    flex-direction: column;
  }
  .check-row {
    cursor: pointer;
  }
  .check-row input[type='checkbox'] {
    flex: none;
    accent-color: var(--accent);
  }
  .hub-endpoints {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding-top: 10px;
    border-top: 1px solid var(--border);
  }
  .hub-clients {
    padding-top: 4px;
  }
  .hub-k {
    width: 112px;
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
