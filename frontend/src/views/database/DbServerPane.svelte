<script lang="ts">
  import { onDestroy } from 'svelte';
  import { UiAlertDialog, UiButton, UiEmptyState, UiStatusDot, UiTabs, type UiTabItem } from '../../components/ui';
  import { isProdEnv } from '../../lib/prodEnv';
  import type { DBConnection } from '../../lib/types';
  import {
    databaseApi,
    type ServerKV,
    type ServerProcess,
    type ServerSummary,
    type ServerUser,
  } from '../../modules/database/api';

  type ServerSubTab = 'processes' | 'variables' | 'status' | 'users';
  interface Props {
    active: DBConnection | null;
    isReadOnly?: boolean;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let { active, isReadOnly = false, onLog }: Props = $props();
  let subTab = $state<ServerSubTab>('processes');
  let summary = $state.raw<ServerSummary | null>(null);
  let processes = $state.raw<ServerProcess[]>([]);
  let variables = $state.raw<ServerKV[]>([]);
  let statusRows = $state.raw<ServerKV[]>([]);
  let users = $state.raw<ServerUser[]>([]);
  let loading = $state(false);
  let errorMsg = $state('');
  let search = $state('');
  let autoRefresh = $state(false);
  let killTarget = $state.raw<ServerProcess | null>(null);
  let killBusy = $state(false);
  let reqSeq = 0;
  let timer: ReturnType<typeof setInterval> | null = null;

  const isProd = $derived(isProdEnv(active?.env));
  const readOnly = $derived(isReadOnly || Boolean(active?.readOnly) || Boolean(summary?.readOnly));
  const subTabs = $derived<UiTabItem[]>([
    { id: 'processes', label: 'Processes', icon: 'cpu', count: processes.length || undefined },
    { id: 'variables', label: 'Variables', icon: 'sliders', count: variables.length || undefined },
    { id: 'status', label: 'Status', icon: 'info', count: statusRows.length || undefined },
    { id: 'users', label: 'Users', icon: 'key', count: users.length || undefined },
  ]);
  const summaryStats = $derived([
    { label: 'Uptime', value: formatUptime(summary?.uptimeSec ?? 0) },
    { label: 'Conns', value: summary ? String(summary.activeConns) : '—' },
    { label: 'User', value: summary?.currentUser || active?.username || '—' },
    { label: 'Host', value: summary?.hostname || active?.host || 'local' },
  ]);
  const isEmpty = $derived(
    subTab === 'processes'
      ? processes.length === 0
      : subTab === 'variables'
        ? variables.length === 0
        : subTab === 'status'
          ? statusRows.length === 0
          : users.length === 0,
  );
  const filteredKV = $derived.by<ServerKV[]>(() => {
    const src = subTab === 'variables' ? variables : statusRows;
    const q = search.trim().toLowerCase();
    return q ? src.filter((r) => `${r.name} ${r.value} ${r.category ?? ''}`.toLowerCase().includes(q)) : src;
  });

  function formatUptime(sec: number): string {
    if (!Number.isFinite(sec) || sec <= 0) return '—';
    const d = Math.floor(sec / 86400);
    const h = Math.floor((sec % 86400) / 3600);
    const m = Math.floor((sec % 3600) / 60);
    const s = Math.floor(sec % 60);
    if (d > 0) return `${d}d ${h}h ${m}m`;
    return h > 0 ? `${h}h ${m}m ${s}s` : m > 0 ? `${m}m ${s}s` : `${s}s`;
  }

  function stopTimer() {
    if (timer) clearInterval(timer);
    timer = null;
  }

  function loadTab(connId: string, tab: ServerSubTab) {
    if (tab === 'processes') return databaseApi.listDBServerProcesses(connId);
    if (tab === 'variables') return databaseApi.listDBServerVariables(connId, '');
    return tab === 'status' ? databaseApi.listDBServerStatus(connId, '') : databaseApi.listDBServerUsers(connId);
  }

  async function refresh(connId: string, tab: ServerSubTab, quiet = false) {
    const seq = ++reqSeq;
    if (!quiet) loading = true;
    errorMsg = '';
    try {
      const [sumRes, tabRes] = await Promise.all([databaseApi.getDBServerSummary(connId), loadTab(connId, tab)]);
      if (seq !== reqSeq || active?.id !== connId) return;
      summary = sumRes;
      if (tab === 'processes') processes = tabRes as ServerProcess[];
      else if (tab === 'variables') variables = tabRes as ServerKV[];
      else if (tab === 'status') statusRows = tabRes as ServerKV[];
      else users = tabRes as ServerUser[];
    } catch (err) {
      if (seq === reqSeq && active?.id === connId) errorMsg = String(err);
    } finally {
      if (seq === reqSeq && !quiet) loading = false;
    }
  }

  async function confirmKill() {
    if (!active || !killTarget || readOnly || killBusy) return;
    killBusy = true;
    errorMsg = '';
    try {
      await databaseApi.killDBServerProcess(active.id, killTarget.id, isProd);
      onLog?.('db', 'warn', `Killed query process ${killTarget.id} on "${active.label}"`);
      killTarget = null;
      await refresh(active.id, 'processes', true);
    } catch (err) {
      errorMsg = String(err);
      killTarget = null;
    } finally {
      killBusy = false;
    }
  }

  $effect(() => {
    const connId = active?.id ?? '';
    reqSeq++;
    if (!connId) {
      summary = null;
      processes = [];
      variables = [];
      statusRows = [];
      users = [];
      errorMsg = '';
      return;
    }
    void refresh(connId, subTab);
  });

  $effect(() => {
    stopTimer();
    if (autoRefresh && active && subTab === 'processes') {
      const id = active.id;
      timer = setInterval(() => void refresh(id, 'processes', true), 5000);
    }
    return stopTimer;
  });
  onDestroy(stopTimer);
</script>

<div class="srv-root">
  {#if !active}
    <UiEmptyState
      centered
      icon="server"
      title="No connection selected"
      description="Select a database connection to inspect processes, variables, status, and users."
    />
  {:else}
    <div class="srv-summary">
      <div class="srv-meta min-w-0">
        <UiStatusDot tone={errorMsg ? 'err' : 'ok'} label={summary?.engine || active.engine} mono />
        <span class="badge mono">{summary?.version || '—'}</span>
        {#each summaryStats as st (st.label)}
          <span class="srv-kv"><span class="muted">{st.label}</span> <span class="mono">{st.value}</span></span>
        {/each}
        {#if readOnly}<span class="badge mono">Read-only</span>{/if}
      </div>
      <UiButton size="sm" variant="ghost" icon="refresh" {loading} onclick={() => void refresh(active.id, subTab)}>
        Refresh
      </UiButton>
    </div>

    <div class="wb-pane-head srv-bar">
      <UiTabs
        variant="underline"
        size="sm"
        ariaLabel="Server inspection tabs"
        items={subTabs}
        value={subTab}
        onValueChange={(v) => {
          subTab = (v as ServerSubTab) || 'processes';
          search = '';
        }}
      />
      <div class="row-gap-sm">
        {#if subTab === 'processes'}
          <label class="srv-kv">
            <input type="checkbox" bind:checked={autoRefresh} /><span>Auto-refresh (5s)</span>
          </label>
        {:else if subTab !== 'users'}
          <input
            class="ui-input srv-search"
            type="search"
            placeholder={`Filter ${subTab}…`}
            aria-label={`Filter server ${subTab}`}
            bind:value={search}
          />
        {/if}
      </div>
    </div>

    {#if errorMsg}
      <div class="inline-banner err" role="alert">
        <span class="flex-1">{errorMsg}</span>
        <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={() => (errorMsg = '')} />
      </div>
    {/if}

    <div class="srv-body">
      {#if loading && isEmpty}
        <div class="stack-sm srv-skel">
          <div class="skel skel-row"></div>
          <div class="skel skel-row"></div>
          <div class="skel skel-row"></div>
        </div>
      {:else if subTab === 'processes'}
        {#if processes.length === 0}
          <UiEmptyState centered icon="cpu" title="No active processes" description="No active client sessions." />
        {:else}
          <div class="wb-scroll">
            <table class="data-grid srv-table">
              <thead>
                <tr>
                  <th>ID</th><th>User</th><th>Host</th><th>Database</th><th>Command</th>
                  <th class="num-col">Time (s)</th><th>State</th><th>Query</th><th class="num-col">Action</th>
                </tr>
              </thead>
              <tbody>
                {#each processes as proc (proc.id)}
                  <tr>
                    <td class="mono">{proc.id}</td><td class="mono">{proc.user || '—'}</td>
                    <td class="mono muted">{proc.host || '—'}</td><td class="mono">{proc.database || '—'}</td>
                    <td class="mono">{proc.command || '—'}</td><td class="mono num-col">{proc.timeSec}</td>
                    <td class="muted">{proc.state || '—'}</td>
                    <td class="mono query-cell" title={proc.query}>{proc.query || '—'}</td>
                    <td class="num-col">
                      <UiButton
                        size="sm"
                        variant="ghost"
                        disabled={readOnly || !proc.id}
                        title={readOnly ? 'Disabled in read-only mode' : `Terminate query ${proc.id}`}
                        onclick={() => (killTarget = proc)}
                      >
                        Kill Query
                      </UiButton>
                    </td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
      {:else if subTab !== 'users'}
        {#if filteredKV.length === 0}
          <UiEmptyState centered icon="search" title={`No matching ${subTab}`} description="Try clearing the filter." />
        {:else}
          <div class="wb-scroll">
            <table class="data-grid srv-table">
              <thead><tr><th>Name</th><th>Value</th><th>Category</th></tr></thead>
              <tbody>
                {#each filteredKV as row (row.name)}
                  <tr>
                    <td class="mono name-cell">{row.name}</td>
                    <td class="mono val-cell">{row.value}</td>
                    <td class="muted">{row.category || '—'}</td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
      {:else if users.length === 0}
        <UiEmptyState
          centered
          icon="key"
          title="No users returned"
          description="Insufficient privileges to list roles."
        />
      {:else}
        <div class="wb-scroll">
          <table class="data-grid srv-table">
            <thead><tr><th>Name</th><th>Host</th><th>Superuser</th><th>Can login</th><th>Grants</th></tr></thead>
            <tbody>
              {#each users as u (`${u.name}@${u.host ?? ''}`)}
                <tr>
                  <td class="mono name-cell">{u.name}</td>
                  <td class="mono muted">{u.host || '—'}</td>
                  <td><span class="badge mono" class:warn={u.superuser}>{u.superuser ? 'Yes' : 'No'}</span></td>
                  <td><span class="badge mono">{u.canLogin ? 'Yes' : 'No'}</span></td>
                  <td class="mono val-cell">{u.grants || '—'}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    </div>
  {/if}
</div>

<UiAlertDialog
  open={Boolean(killTarget)}
  title={isProd ? 'Kill query on production server?' : 'Kill running query?'}
  description={killTarget
    ? `Terminate process ${killTarget.id} (${killTarget.user || 'unknown'}) on "${active?.label ?? ''}"${isProd ? '. Targets production.' : '.'}`
    : ''}
  dismissible={!killBusy}
  onClose={() => (killTarget = null)}
>
  {#snippet body()}{#if killTarget?.query}<pre class="kill-sql mono">{killTarget.query}</pre>{/if}{/snippet}
  {#snippet actions()}
    <UiButton disabled={killBusy} onclick={() => (killTarget = null)}>Cancel</UiButton>
    <UiButton variant="danger" disabled={killBusy} loading={killBusy} onclick={() => void confirmKill()}>
      Kill Query
    </UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .srv-root,
  .srv-body {
    display: flex;
    flex-direction: column;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }
  .srv-root {
    height: 100%;
  }
  .srv-body {
    flex: 1;
  }
  .srv-summary {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 8px 12px;
    background: var(--surface);
    border-bottom: 1px solid var(--border);
    flex: none;
    flex-wrap: wrap;
  }
  .srv-meta {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
  }
  .srv-kv {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 0.7857rem;
    white-space: nowrap;
  }
  .srv-bar {
    min-height: 36px;
    gap: 8px;
    flex: none;
  }
  .srv-search {
    width: 220px;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
  }
  .srv-table thead th {
    position: sticky;
    top: 0;
    z-index: var(--z-sticky);
    background: var(--bg);
  }
  .num-col {
    text-align: right;
    white-space: nowrap;
  }
  .name-cell {
    color: var(--text);
    font-weight: 600;
    white-space: nowrap;
  }
  .val-cell {
    overflow-wrap: anywhere;
    max-width: 560px;
  }
  .query-cell {
    max-width: 360px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .srv-skel {
    padding: 12px 14px;
  }
  .skel-row {
    height: 24px;
  }
  .kill-sql {
    margin: 0;
    padding: 8px 10px;
    max-height: 140px;
    overflow: auto;
    background: var(--bg-deep);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    font-size: 0.7857rem;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
</style>
