<script lang="ts">
  import { UiButton, UiStatusDot } from '../../components/ui';
  import type { SSHTunnelStatus } from '../../lib/types';
  import RemoteTunnelsPanel from './RemoteTunnelsPanel.svelte';
  import {
    isProdEnv,
    shortSha,
    type Devbox,
    type RemoteService,
    type RemoteStatusReport,
    type TrustStatus,
    type TunnelValidationResult,
  } from './api';

  interface Props {
    devbox: Devbox;
    trust: TrustStatus | null;
    computedSha: string;
    report: RemoteStatusReport | null;
    checkingStatus: boolean;
    busyService: string;
    validatingTunnels: boolean;
    startingTunnels?: boolean;
    stoppingTunnels?: boolean;
    activeTunnels?: SSHTunnelStatus[];
    tunnelValidation: TunnelValidationResult | null;
    onTrust: () => void;
    onRevoke: () => void;
    onCheckStatus: () => void;
    onEdit: () => void;
    onDelete: () => void;
    onServiceAction: (service: string, action: 'start' | 'stop' | 'restart') => void;
    onViewLogs: (service: string) => void;
    onValidateTunnels: () => void;
    onStartTunnels?: () => void;
    onStopTunnels?: () => void;
  }

  let {
    devbox,
    trust,
    computedSha,
    report,
    checkingStatus,
    busyService,
    validatingTunnels,
    startingTunnels = false,
    stoppingTunnels = false,
    activeTunnels = [],
    tunnelValidation,
    onTrust,
    onRevoke,
    onCheckStatus,
    onEdit,
    onDelete,
    onServiceAction,
    onViewLogs,
    onValidateTunnels,
    onStartTunnels = () => {},
    onStopTunnels = () => {},
  }: Props = $props();

  const prod = $derived(isProdEnv(devbox.env));
  const trusted = $derived(Boolean(trust?.trusted));
  const activeSha = $derived(trust?.currentSha256 || computedSha);

  const serviceRows = $derived.by(() => {
    const liveMap = new Map<string, RemoteService>();
    for (const s of report?.services ?? []) liveMap.set(s.name, s);
    const seen = new Set<string>();
    const out: { name: string; declared: boolean; live: RemoteService | null }[] = [];
    for (const name of devbox.services ?? []) {
      seen.add(name);
      out.push({ name, declared: true, live: liveMap.get(name) ?? null });
    }
    for (const s of report?.services ?? []) {
      if (!seen.has(s.name)) out.push({ name: s.name, declared: false, live: s });
    }
    return out;
  });

  function serviceTone(live: RemoteService | null): 'ok' | 'warn' | 'err' | 'off' {
    if (!live) return 'off';
    const st = (live.state || '').toLowerCase();
    if (st === 'running' || st === 'active') return 'ok';
    if (st === 'failed' || st === 'error' || st === 'fatal') return 'err';
    if (st === 'starting' || st === 'reloading' || st === 'stopping') return 'warn';
    return 'off';
  }
</script>

<div class="rm-detail">
  <header class="rm-head">
    <div class="min-w-0">
      <div class="row-wrap rm-title-row">
        <h2 class="rm-title">{devbox.name}</h2>
        <span class="mono muted rm-id">{devbox.id}</span>
        {#if prod}
          <span class="badge err">{devbox.env}</span>
        {:else}
          <span class="badge">{devbox.env || 'dev'}</span>
        {/if}
        <span class="badge mono">{devbox.supervisor}</span>
      </div>
      <div class="rm-endpoint mono muted">
        {devbox.user}@{devbox.host}:{devbox.port}
        {#if devbox.sshHostId}
          <span>· ssh:{devbox.sshHostId}</span>
        {:else}
          <span class="rm-warn-text">· no SSH host linked</span>
        {/if}
      </div>
    </div>
    <div class="row-wrap">
      <UiButton size="sm" icon="refresh" loading={checkingStatus} onclick={onCheckStatus}>Check status</UiButton>
      <UiButton size="sm" icon="edit" onclick={onEdit}>Edit</UiButton>
      <UiButton size="sm" variant="danger" icon="trash" ariaLabel="Delete devbox" onclick={onDelete}>Delete</UiButton>
    </div>
  </header>

  <section class="rm-trust-card" class:trusted>
    <div class="rm-trust-head">
      <div class="row-wrap">
        <UiStatusDot tone={trusted ? 'ok' : trust ? 'err' : 'warn'} />
        <strong>{trusted ? 'Trusted (SHA-256 pinned)' : 'Untrusted (fail-closed)'}</strong>
        <span class="mono muted rm-sha" title={activeSha}>spec: {shortSha(activeSha)}</span>
      </div>
      <div class="row-gap-sm">
        {#if !trusted}
          <UiButton size="sm" variant="primary" icon="shield" onclick={onTrust}>Trust…</UiButton>
        {:else}
          <UiButton size="sm" onclick={onRevoke}>Revoke</UiButton>
        {/if}
      </div>
    </div>
    {#if trusted && trust?.approvedAt}
      <div class="rm-trust-sub muted mono">Approved {new Date(trust.approvedAt).toLocaleString()}</div>
    {:else if trust?.reason}
      <div class="rm-trust-sub rm-err-text">{trust.reason}</div>
    {:else}
      <div class="rm-trust-sub muted">
        Remote status, service control, and log tailing stay blocked until this exact canonical spec hash is approved.
      </div>
    {/if}
  </section>

  {#if report?.error}
    <div class="inline-banner err" role="alert">{report.error}</div>
  {/if}

  <section class="rm-section">
    <div class="section-head">
      <div class="row-gap-sm">
        <h3 class="section-title">Services ({devbox.supervisor})</h3>
        <span class="mono muted rm-count">{serviceRows.length}</span>
        {#if report && !report.error}
          <span class="mono muted rm-count">· {report.durationMs}ms</span>
        {/if}
      </div>
      {#if !trusted}
        <span class="badge warn">Trust required to control</span>
      {:else if prod}
        <span class="badge err">Prod confirm active</span>
      {/if}
    </div>

    {#if serviceRows.length === 0}
      <p class="form-hint rm-empty-hint">
        No services declared yet. Edit this devbox to pin systemd or supervisord units, or check status once trusted.
      </p>
    {:else}
      <div class="rm-svc-list">
        {#each serviceRows as row (row.name)}
          <div class="rm-svc-row">
            <div class="rm-svc-main">
              <div class="row-gap-sm">
                <UiStatusDot tone={serviceTone(row.live)} />
                <span class="mono rm-svc-name">{row.name}</span>
                {#if !row.declared}
                  <span class="badge">discovered</span>
                {/if}
              </div>
              <span class="rm-svc-sub mono muted">
                {#if row.live}
                  {row.live.state}{row.live.subState ? ` (${row.live.subState})` : ''}{row.live.pid
                    ? ` · PID ${row.live.pid}`
                    : ''}
                {:else}
                  Not queried yet
                {/if}
              </span>
            </div>
            <div class="row-wrap rm-svc-actions">
              <UiButton
                size="sm"
                icon="play"
                disabled={!trusted || !row.declared || busyService === row.name}
                onclick={() => onServiceAction(row.name, 'start')}
              >
                Start
              </UiButton>
              <UiButton
                size="sm"
                icon="stop"
                disabled={!trusted || !row.declared || busyService === row.name}
                onclick={() => onServiceAction(row.name, 'stop')}
              >
                Stop
              </UiButton>
              <UiButton
                size="sm"
                icon="refresh"
                disabled={!trusted || !row.declared || busyService === row.name}
                onclick={() => onServiceAction(row.name, 'restart')}
              >
                Restart
              </UiButton>
              <UiButton
                size="sm"
                icon="file-text"
                disabled={!trusted || !row.declared}
                onclick={() => onViewLogs(row.name)}
              >
                Logs
              </UiButton>
            </div>
          </div>
        {/each}
      </div>
    {/if}
  </section>

  <RemoteTunnelsPanel
    {devbox}
    {trusted}
    {activeTunnels}
    validation={tunnelValidation}
    validating={validatingTunnels}
    starting={startingTunnels}
    stopping={stoppingTunnels}
    onValidate={onValidateTunnels}
    onStart={onStartTunnels}
    onStop={onStopTunnels}
  />
</div>

<style>
  .rm-detail {
    display: flex;
    flex-direction: column;
    gap: 18px;
    padding: 16px 18px 24px;
    min-width: 0;
  }
  .rm-head {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 10px 14px;
  }
  .rm-title-row {
    gap: 6px 8px;
  }
  .rm-title {
    margin: 0;
    font-family: var(--font-display);
    font-size: 1.2857rem;
    font-weight: 700;
    letter-spacing: -0.02em;
  }
  .rm-id,
  .rm-count,
  .rm-sha,
  .rm-trust-sub,
  .rm-svc-sub {
    font-size: 0.7857rem;
  }
  .rm-endpoint {
    margin-top: 3px;
    font-size: 0.8571rem;
    overflow-wrap: anywhere;
  }
  .rm-warn-text {
    color: var(--banner-warn-fg);
  }
  .rm-err-text {
    color: var(--red);
  }
  .rm-trust-card {
    border: 1px solid var(--accent-border);
    background: var(--accent-bg);
    border-radius: var(--radius-lg);
    padding: 10px 12px;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .rm-trust-card.trusted {
    border-color: color-mix(in srgb, var(--teal) 40%, var(--border));
    background: var(--teal-bg);
  }
  .rm-trust-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
  }
  .rm-section {
    display: flex;
    flex-direction: column;
    gap: 10px;
    min-width: 0;
  }
  .rm-empty-hint {
    margin: 0;
  }
  .rm-svc-list {
    display: flex;
    flex-direction: column;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--surface);
  }
  .rm-svc-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px 12px;
    padding: 10px 12px;
    border-bottom: 1px solid var(--border);
    min-width: 0;
  }
  .rm-svc-row:last-child {
    border-bottom: none;
  }
  .rm-svc-main {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .rm-svc-name {
    font-weight: 500;
    overflow-wrap: anywhere;
  }
  .rm-svc-actions {
    gap: 6px;
  }
</style>
