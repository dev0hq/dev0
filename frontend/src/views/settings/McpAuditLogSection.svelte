<script lang="ts">
  import { UiButton, UiSelect, type UiSelectItem } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import type { MCPAuditEntry } from '../../lib/mcpApi';

  interface Props {
    auditLog: MCPAuditEntry[];
    onLog: (source: string, level: string, message: string) => void;
    onError: (msg: string) => void;
  }

  const MAX_AUDIT_ROWS = 1000;
  const STATUS_FILTER_ITEMS: UiSelectItem[] = [
    { value: 'all', label: 'All statuses' },
    { value: 'ok', label: 'ok' },
    { value: 'approved', label: 'approved' },
    { value: 'pending', label: 'pending' },
    { value: 'denied', label: 'denied' },
    { value: 'timeout', label: 'timeout' },
    { value: 'error', label: 'error' },
    { value: 'updated', label: 'updated' },
  ];

  let { auditLog, onLog, onError }: Props = $props();

  let exportBusy = $state<'json' | 'csv' | ''>('');
  let exportNote = $state('');
  let auditQuery = $state('');
  let auditStatus = $state('all');
  let queriedEntries = $state.raw<MCPAuditEntry[] | null>(null);
  let queriedTotal = $state<number | null>(null);
  let auditLoading = $state(false);
  let querySeq = 0;

  const filteredAudit = $derived.by(() => {
    if (queriedEntries !== null) return queriedEntries;
    const q = auditQuery.trim().toLowerCase();
    return auditLog.filter((entry) => {
      if (auditStatus !== 'all' && entry.status !== auditStatus) return false;
      if (!q) return true;
      return (
        entry.tool.toLowerCase().includes(q) ||
        entry.mode.toLowerCase().includes(q) ||
        entry.status.toLowerCase().includes(q) ||
        entry.summary.toLowerCase().includes(q)
      );
    });
  });

  $effect(() => {
    const q = auditQuery.trim();
    const st = auditStatus;
    if (!q && st === 'all') {
      queriedEntries = null;
      queriedTotal = null;
      return;
    }
    const seq = ++querySeq;
    const timer = setTimeout(() => {
      auditLoading = true;
      void coreApi
        .queryMCPAuditLog({
          query: q || undefined,
          status: st === 'all' ? undefined : st,
          limit: 200,
          offset: 0,
        })
        .then((page) => {
          if (seq === querySeq) {
            queriedEntries = page.entries ?? [];
            queriedTotal = page.total ?? page.entries?.length ?? 0;
          }
        })
        .catch(() => {
          if (seq === querySeq) {
            queriedEntries = null;
            queriedTotal = null;
          }
        })
        .finally(() => {
          if (seq === querySeq) auditLoading = false;
        });
    }, 150);
    return () => clearTimeout(timer);
  });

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

  async function exportAudit(format: 'json' | 'csv') {
    if (exportBusy) return;
    exportBusy = format;
    exportNote = '';
    onError('');
    try {
      const content = await coreApi.exportMCPAuditLog(format);
      const filename = format === 'csv' ? 'dev0-mcp-audit.csv' : 'dev0-mcp-audit.json';
      const label = format === 'csv' ? 'CSV files' : 'JSON files';
      const pattern = format === 'csv' ? '*.csv' : '*.json';
      const saved = await coreApi.saveFileWithDialog(
        'Export redacted MCP audit log',
        filename,
        label,
        pattern,
        content,
      );
      if (saved) {
        exportNote = `Exported ${format.toUpperCase()}`;
        onLog('mcp', 'ok', `Exported redacted MCP audit log (${format.toUpperCase()})`);
      }
    } catch (err) {
      const msg = String(err);
      onError(msg);
      onLog('mcp', 'err', msg);
    } finally {
      exportBusy = '';
    }
  }
</script>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Redacted Audit Log (SQLite)</h2>
    <div class="row-gap-sm">
      {#if exportNote}
        <span class="mono export-ok" role="status">{exportNote}</span>
      {/if}
      <span class="badge off mono">
        {auditLoading ? '…' : filteredAudit.length} / {queriedTotal ?? auditLog.length} (max {MAX_AUDIT_ROWS})
      </span>
      <UiButton
        size="sm"
        variant="ghost"
        icon="download"
        loading={exportBusy === 'json'}
        disabled={exportBusy !== '' || auditLog.length === 0}
        onclick={() => void exportAudit('json')}
      >
        JSON
      </UiButton>
      <UiButton
        size="sm"
        variant="ghost"
        icon="download"
        loading={exportBusy === 'csv'}
        disabled={exportBusy !== '' || auditLog.length === 0}
        onclick={() => void exportAudit('csv')}
      >
        CSV
      </UiButton>
    </div>
  </div>
  <div class="section-body form-stack">
    <div class="audit-filters">
      <input
        class="ui-input audit-search"
        type="text"
        aria-label="Filter MCP audit log"
        placeholder="Filter by tool, mode, or summary…"
        bind:value={auditQuery}
      />
      <UiSelect
        items={STATUS_FILTER_ITEMS}
        value={auditStatus}
        compact={true}
        mono={true}
        ariaLabel="Filter audit log by status"
        onValueChange={(v) => (auditStatus = v || 'all')}
      />
    </div>
    {#if auditLog.length === 0}
      <p class="form-hint">No MCP activity recorded yet. Entries persist across restarts (capped at 1,000 rows).</p>
    {:else if filteredAudit.length === 0}
      <p class="form-hint">No audit entries match the current filter.</p>
    {:else}
      <div class="hub-table-scroll">
        <table class="hub-table hub-sm">
          <thead>
            <tr><th>Time</th><th>Tool</th><th>Mode</th><th>Status</th><th>Summary</th></tr>
          </thead>
          <tbody>
            {#each filteredAudit as entry (entry.id)}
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
    gap: 12px;
  }
  .audit-filters {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
  }
  .audit-search {
    flex: 1;
    min-width: 180px;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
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
  .nowrap {
    white-space: nowrap;
  }
  .break-word {
    word-break: break-word;
  }
  .export-ok {
    font-size: 0.7857rem;
    color: var(--teal);
  }
</style>
