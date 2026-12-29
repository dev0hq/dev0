<script lang="ts">
  import { UiButton, UiDropdownMenu, UiMetaRow, UiStatusDot, type UiMenuItem } from '../../components/ui';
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

  const overflowMenuItems = $derived<UiMenuItem[]>([
    ...(trusted
      ? [{ id: 'revoke', label: 'Revoke trust…', icon: 'shield', onSelect: onRevoke }]
      : [{ id: 'check-untrusted', label: 'Check status', icon: 'refresh', onSelect: onCheckStatus }]),
    { id: 'edit', label: 'Edit devbox…', icon: 'edit', onSelect: onEdit },
    { id: 'sep-del', kind: 'separator' },
    { id: 'delete', label: 'Delete devbox…', icon: 'trash', danger: true, onSelect: onDelete },
  ]);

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

  function isServiceRunning(live: RemoteService | null): boolean {
    if (!live) return false;
    const st = (live.state || '').toLowerCase();
    return st === 'running' || st === 'active';
  }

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
          <span class="muted rm-env-text">{devbox.env || 'dev'}</span>
        {/if}
        <span class="mono muted rm-env-text">{devbox.supervisor}</span>
      </div>
      <div class="rm-endpoint mono muted">
        <UiMetaRow
          items={[
            `${devbox.user}@${devbox.host}:${devbox.port}`,
            devbox.sshHostId ? `ssh:${devbox.sshHostId}` : 'No SSH host linked',
          ]}
        />
      </div>
    </div>
    <div class="row-gap-sm">
      {#if trusted}
        <UiButton size="sm" variant="primary" icon="refresh" loading={checkingStatus} onclick={onCheckStatus}>
          Check status
        </UiButton>
      {:else}
        <UiButton size="sm" variant="primary" icon="shield" onclick={onTrust}>Trust…</UiButton>
      {/if}
      <UiDropdownMenu
        align="end"
        triggerClass="btn-icon sm"
        triggerIcon="more-horizontal"
        triggerIconSize={14}
        ariaLabel="More devbox actions"
        items={overflowMenuItems}
      />
    </div>
  </header>

  {#if trusted}
    <div class="rm-trust-strip" role="status">
      <UiStatusDot tone="ok" />
      <span class="rm-trust-label">Trusted</span>
      <span class="mono muted rm-sha" title={activeSha}>{shortSha(activeSha)}</span>
      {#if devbox.sshHostFingerprint}
        <span class="mono muted rm-sha" title="Pinned SSH host key fingerprint: {devbox.sshHostFingerprint}">
          key:{shortSha(devbox.sshHostFingerprint)}
        </span>
      {/if}
      {#if trust?.approvedAt}
        <span class="muted rm-sha">Approved {new Date(trust.approvedAt).toLocaleDateString()}</span>
      {/if}
    </div>
  {:else}
    <div class="rm-trust-strip untrusted" role="status">
      <UiStatusDot tone={trust ? 'err' : 'warn'} />
      <span class="rm-trust-label">Approval required</span>
      <span class="mono muted rm-sha" title={activeSha}>{shortSha(activeSha)}</span>
      <span class="rm-trust-reason">{trust?.reason || 'Approve this host spec before running remote actions.'}</span>
    </div>
  {/if}

  {#if report?.error}
    <div class="inline-banner err" role="alert">{report.error}</div>
  {/if}

  <section class="rm-section">
    <div class="section-head">
      <div class="row-gap-sm">
        <h3 class="section-title">Services ({devbox.supervisor})</h3>
        <span class="mono muted rm-count">{serviceRows.length}</span>
        {#if report && !report.error}
          <span class="mono muted rm-count">{report.durationMs}ms</span>
        {/if}
      </div>
      {#if !trusted}
        <span class="badge warn">Approval required</span>
      {:else if prod}
        <span class="badge err">Production confirm active</span>
      {/if}
    </div>

    {#if serviceRows.length === 0}
      <p class="form-hint rm-empty-hint">
        No services listed yet. Edit this devbox to add service units, or check status once approved.
      </p>
    {:else}
      <div class="rm-svc-list">
        {#each serviceRows as row (row.name)}
          {const running = $derived(isServiceRunning(row.live))}
          <div class="rm-svc-row">
            <div class="rm-svc-main">
              <div class="row-gap-sm">
                {#if running || serviceTone(row.live) === 'err' || serviceTone(row.live) === 'warn'}
                  <UiStatusDot tone={serviceTone(row.live)} />
                {/if}
                <span class="mono rm-svc-name">{row.name}</span>
                {#if !row.declared}
                  <span class="muted rm-svc-sub">discovered</span>
                {/if}
              </div>
              <span class="rm-svc-sub mono muted">
                {#if row.live}
                  {row.live.state}{row.live.subState ? ` (${row.live.subState})` : ''}{row.live.pid
                    ? ` PID ${row.live.pid}`
                    : ''}
                {:else}
                  Not queried yet
                {/if}
              </span>
            </div>
            <div class="row-gap-sm rm-svc-actions">
              {#if running}
                <UiButton
                  size="sm"
                  variant="ghost"
                  icon="refresh"
                  disabled={!trusted || !row.declared || busyService === row.name}
                  onclick={() => onServiceAction(row.name, 'restart')}
                >
                  Restart
                </UiButton>
                <UiButton
                  size="sm"
                  variant="ghost"
                  icon="stop"
                  disabled={!trusted || !row.declared || busyService === row.name}
                  onclick={() => onServiceAction(row.name, 'stop')}
                >
                  Stop
                </UiButton>
              {:else}
                <UiButton
                  size="sm"
                  variant="ghost"
                  icon="play"
                  disabled={!trusted || !row.declared || busyService === row.name}
                  onclick={() => onServiceAction(row.name, 'start')}
                >
                  Start
                </UiButton>
              {/if}
              <UiButton
                variant="icon"
                size="sm"
                icon="file-text"
                title="View logs for {row.name}"
                ariaLabel="View logs for {row.name}"
                disabled={!trusted || !row.declared}
                onclick={() => onViewLogs(row.name)}
              />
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
    gap: 16px;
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
    font-family: var(--font-ui);
    font-size: 1.1429rem;
    font-weight: 600;
  }
  .rm-id,
  .rm-env-text,
  .rm-count,
  .rm-sha,
  .rm-svc-sub {
    font-size: 0.7857rem;
  }
  .rm-endpoint {
    margin-top: 3px;
    font-size: 0.8571rem;
    overflow-wrap: anywhere;
  }
  .rm-trust-strip {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    padding: 7px 0;
    border-top: 1px solid var(--border);
    border-bottom: 1px solid var(--border);
    font-size: 0.8571rem;
  }
  .rm-trust-strip.untrusted {
    border-color: var(--accent-border);
  }
  .rm-trust-label {
    font-weight: 600;
    color: var(--text);
  }
  .rm-trust-reason {
    font-size: 0.7857rem;
    color: var(--text-2);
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
    border-top: 1px solid var(--border);
    border-bottom: 1px solid var(--border);
  }
  .rm-svc-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px 12px;
    padding: 8px 4px;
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
    font-weight: 600;
    overflow-wrap: anywhere;
  }
  .rm-svc-actions {
    flex: none;
  }
</style>
