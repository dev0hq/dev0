<script lang="ts">
  import { onMount } from 'svelte';
  import { UiButton, UiSelect, type UiSelectItem } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import type { MCPAuditEntry } from '../../lib/mcpApi';
  import type { MCPToolSessionRule } from '../../lib/types';

  interface Props {
    auditLog: MCPAuditEntry[];
    onRefresh?: () => void | Promise<void>;
    onLog: (source: string, level: string, message: string) => void;
  }

  const MAX_AUDIT_ROWS = 1000;
  const SUGGESTED_TOOLS = [
    'service_restart',
    'workspace_up',
    'db_write_query',
    'redis_write_cmd',
    'worktree_provision',
    'worktree_teardown',
    'http_run_collection',
  ];

  const SCOPE_ITEMS: UiSelectItem[] = [
    { value: 'once', label: 'Allow once (non-prod)' },
    { value: 'session', label: 'Allow for session (non-prod)' },
  ];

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

  let { auditLog, onRefresh, onLog }: Props = $props();

  let rules = $state.raw<MCPToolSessionRule[]>([]);
  let toolDraft = $state('');
  let scopeDraft = $state<'once' | 'session'>('once');
  let ruleErr = $state('');
  let ruleBusy = $state(false);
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

  function formatTTL(rule: MCPToolSessionRule): string {
    if (rule.expiresAt) {
      const ms = new Date(rule.expiresAt).getTime() - Date.now();
      if (!Number.isNaN(ms)) {
        if (ms <= 0) return 'expired';
        const mins = Math.ceil(ms / 60000);
        return `${mins}m left`;
      }
    }
    if (rule.ttlMinutes && rule.ttlMinutes > 0) return `${rule.ttlMinutes}m TTL`;
    return rule.scope === 'once' ? 'single use' : 'session';
  }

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

  async function refreshRules() {
    try {
      rules = await coreApi.listMCPToolSessionRules();
    } catch (err) {
      ruleErr = String(err);
    }
  }

  async function addRule(e: SubmitEvent) {
    e.preventDefault();
    const clean = toolDraft.trim();
    if (!clean) {
      ruleErr = 'Enter an exact MCP tool name.';
      return;
    }
    if (clean.includes('*')) {
      ruleErr = 'Wildcard rules are blocked. Specify an exact tool name.';
      return;
    }
    ruleBusy = true;
    ruleErr = '';
    try {
      await coreApi.setMCPToolSessionRule(clean, scopeDraft);
      toolDraft = '';
      await refreshRules();
      await onRefresh?.();
      onLog('mcp', 'ok', `Added non-prod ${scopeDraft} rule for ${clean}`);
    } catch (err) {
      ruleErr = String(err);
      onLog('mcp', 'err', ruleErr);
    } finally {
      ruleBusy = false;
    }
  }

  async function clearRule(tool = '') {
    ruleBusy = true;
    ruleErr = '';
    try {
      await coreApi.clearMCPToolSessionRules(tool);
      await refreshRules();
      onLog('mcp', 'info', tool ? `Cleared MCP session rule for ${tool}` : 'Cleared all MCP session rules');
    } catch (err) {
      ruleErr = String(err);
      onLog('mcp', 'err', ruleErr);
    } finally {
      ruleBusy = false;
    }
  }

  async function exportAudit(format: 'json' | 'csv') {
    if (exportBusy) return;
    exportBusy = format;
    exportNote = '';
    ruleErr = '';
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
      ruleErr = String(err);
      onLog('mcp', 'err', ruleErr);
    } finally {
      exportBusy = '';
    }
  }

  onMount(() => {
    void refreshRules();
  });
</script>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Session Approval Rules (Non-Prod Only)</h2>
    <div class="row-gap-sm">
      <span class="badge off mono">{rules.length} active</span>
      {#if rules.length > 0}
        <UiButton size="sm" variant="ghost" disabled={ruleBusy} onclick={() => void clearRule('')}>Clear all</UiButton>
      {/if}
    </div>
  </div>
  <div class="section-body form-stack">
    <p class="form-hint">
      In-memory only and cleared on restart. Rules never bypass production confirmation (<code>confirmProd</code>) or
      headless fail-closed approval guards.
    </p>
    <form class="rule-form" onsubmit={addRule}>
      <input
        class="ui-input mono rule-input"
        type="text"
        list="mcp-tool-suggestions"
        aria-label="Exact MCP tool name"
        placeholder="e.g. db_write_query"
        bind:value={toolDraft}
        disabled={ruleBusy}
      />
      <datalist id="mcp-tool-suggestions">
        {#each SUGGESTED_TOOLS as t (t)}
          <option value={t}></option>
        {/each}
      </datalist>
      <UiSelect
        items={SCOPE_ITEMS}
        value={scopeDraft}
        compact={true}
        disabled={ruleBusy}
        ariaLabel="Rule scope"
        onValueChange={(v) => {
          if (v === 'once' || v === 'session') scopeDraft = v;
        }}
      />
      <UiButton size="sm" variant="primary" type="submit" icon="plus" loading={ruleBusy} disabled={ruleBusy}>
        Add rule
      </UiButton>
    </form>
    {#if ruleErr}
      <div class="inline-banner err" role="alert"><span>{ruleErr}</span></div>
    {/if}
    {#if rules.length === 0}
      <p class="form-hint">No active session rules. Every mutating tool call prompts for interactive approval.</p>
    {:else}
      <div class="hub-table-scroll">
        <table class="hub-table hub-sm">
          <thead>
            <tr><th>Tool</th><th>Scope</th><th>Guard</th><th>TTL / Remaining</th><th></th></tr>
          </thead>
          <tbody>
            {#each rules as rule (rule.tool)}
              <tr>
                <td class="mono">{rule.tool}</td>
                <td><span class="badge {rule.scope === 'once' ? 'warn' : 'ok'} mono">{rule.scope}</span></td>
                <td><span class="badge off mono">{rule.nonProdOnly ? 'non-prod' : 'strict'}</span></td>
                <td class="mono muted">{formatTTL(rule)}</td>
                <td class="align-right">
                  <UiButton
                    size="sm"
                    variant="ghost"
                    icon="trash"
                    ariaLabel={`Remove rule for ${rule.tool}`}
                    disabled={ruleBusy}
                    onclick={() => void clearRule(rule.tool)}
                  />
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  </div>
</section>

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
  .rule-form,
  .audit-filters {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
  }
  .rule-input,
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
  .align-right {
    text-align: right;
  }
  .break-word {
    word-break: break-word;
  }
  .export-ok {
    font-size: 0.7857rem;
    color: var(--teal);
  }
</style>
