<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiDropdownMenu, UiEmptyState, UiSelect, UiStatusDot } from '../../components/ui';
  import { copyText } from '../../lib/ui';
  import type { PortOwner, ServiceStatus } from '../../lib/types';
  import ServicePortCell from './ServicePortCell.svelte';
  import { buildRowMenuItems } from './serviceTableHelpers';

  interface Props {
    services: ServiceStatus[];
    filterQuery?: string;
    portOwners: Record<number, PortOwner>;
    portEditId: string;
    portEditVal: string;
    busy: string;
    loading?: boolean;
    badgeClass: (status: string) => string;
    onClearFilter?: () => void;
    onOpenPortEdit: (svc: ServiceStatus) => void;
    onClosePortEdit: () => void;
    onPortValChange: (val: string) => void;
    onSavePort: (id: string) => Promise<boolean>;
    onAssignFreePort: (svc: ServiceStatus) => void;
    onRequestKill: (svcName: string, owner: PortOwner) => void;
    onSetBinary: (id: string, binaryPath: string) => void;
    onStart: (id: string) => void;
    onStop: (id: string) => void;
    onRestart: (id: string) => void;
    onOpenInstall: (svc: ServiceStatus) => void;
    onOpenMailpit: () => void;
    onScan: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    services,
    filterQuery = '',
    portOwners,
    portEditId,
    portEditVal,
    busy,
    loading = false,
    badgeClass,
    onClearFilter,
    onOpenPortEdit,
    onClosePortEdit,
    onPortValChange,
    onSavePort,
    onAssignFreePort,
    onRequestKill,
    onSetBinary,
    onStart,
    onStop,
    onRestart,
    onOpenInstall,
    onOpenMailpit,
    onScan,
    onLog,
  }: Props = $props();

  async function copyAddress(port: number) {
    const addr = `127.0.0.1:${port}`;
    const ok = await copyText(addr);
    onLog('services', ok ? 'ok' : 'err', ok ? `Copied ${addr}` : `Failed to copy ${addr}`);
  }

  function statusTone(status: string): 'ok' | 'warn' | 'err' | 'off' | 'idle' {
    const cls = badgeClass(status);
    if (cls === 'ok') return 'ok';
    if (cls === 'red') return 'err';
    if (cls === 'warn') return 'warn';
    return 'idle';
  }
</script>

<div class="svc-wrap">
  <table class="svc-table">
    <colgroup>
      <col class="col-service" />
      <col class="col-source" />
      <col class="col-version" />
      <col class="col-port" />
      <col class="col-probe" />
      <col class="col-status" />
      <col class="col-ctrl" />
    </colgroup>
    <thead>
      <tr>
        <th>Service</th>
        <th>Source</th>
        <th>Version</th>
        <th>Port</th>
        <th>Health probe</th>
        <th>Status</th>
        <th class="col-right">Control</th>
      </tr>
    </thead>
    <tbody>
      {#if loading}
        {#each [1, 2, 3, 4] as n (n)}
          <tr>
            <td><div class="skel skel-name"></div></td>
            <td><div class="skel skel-src"></div></td>
            <td><div class="skel skel-ver"></div></td>
            <td><div class="skel skel-port"></div></td>
            <td><div class="skel skel-probe"></div></td>
            <td><div class="skel skel-status"></div></td>
            <td><div class="skel skel-ctrl"></div></td>
          </tr>
        {/each}
      {:else if services.length === 0}
        <tr>
          <td colspan="7" class="empty-td">
            {#if filterQuery.trim()}
              <UiEmptyState
                icon="search"
                title="No matching services"
                description="No services match “{filterQuery.trim()}”."
                centered={true}
              >
                {#snippet action()}
                  {#if onClearFilter}
                    <button class="btn btn-sm" type="button" onclick={onClearFilter}>Clear filter</button>
                  {/if}
                {/snippet}
              </UiEmptyState>
            {:else}
              <UiEmptyState
                icon="server"
                title="No services configured"
                description="Scan installed runtimes or add a manifest in services.d."
                centered={true}
              >
                {#snippet action()}
                  <button class="btn btn-sm btn-primary" type="button" disabled={busy !== ''} onclick={onScan}>
                    Scan installed
                  </button>
                {/snippet}
              </UiEmptyState>
            {/if}
          </td>
        </tr>
      {:else}
        {#each services as svc (svc.id)}
          {@const owner = svc.status === 'conflict' ? portOwners[svc.activePort] : undefined}
          {@const displayPort = svc.activePort || svc.ports[0] || 0}
          <tr class="svc-row">
            <td class="text-cell">
              <strong class="truncate" title={svc.name}>{svc.name}</strong>
              {#if svc.status === 'conflict' && owner && !owner.isSelf}
                <div class="conflict-bar">
                  <span class="err-hint">Blocked by {owner.processName} (PID {owner.pid})</span>
                  <div class="conflict-btns">
                    <button
                      class="btn btn-sm"
                      type="button"
                      disabled={busy !== ''}
                      onclick={() => onRequestKill(svc.name, owner)}
                    >
                      Stop PID
                    </button>
                    <button
                      class="btn btn-sm"
                      type="button"
                      disabled={busy !== ''}
                      onclick={() => onAssignFreePort(svc)}
                    >
                      Free port
                    </button>
                  </div>
                </div>
              {:else if svc.lastError}
                <div class="err-hint">{svc.lastError}</div>
                {#if svc.status === 'conflict'}
                  <div class="conflict-btns">
                    <button
                      class="btn btn-sm"
                      type="button"
                      disabled={busy !== ''}
                      onclick={() => onAssignFreePort(svc)}
                    >
                      Free port
                    </button>
                  </div>
                {/if}
              {/if}
            </td>
            <td class="mono muted text-cell ellipsis-cell" title={svc.source}>{svc.source}</td>
            <td class="mono text-cell ellipsis-cell" title={svc.version || 'auto'}>{svc.version || 'auto'}</td>
            <td class="port-td">
              <ServicePortCell
                {svc}
                {displayPort}
                {portEditId}
                {portEditVal}
                {busy}
                {onOpenPortEdit}
                {onClosePortEdit}
                {onPortValChange}
                {onSavePort}
                onCopyAddress={(port) => void copyAddress(port)}
              />
            </td>
            <td class="mono muted probe-cell" title={svc.healthProbe || 'none'}>
              {(svc.healthProbe || 'none').replace(/^http:/, '')}
            </td>
            <td>
              <div class="status-cell">
                {#if svc.status === 'stopped'}
                  <span class="mono muted status-stopped">{svc.status}</span>
                {:else}
                  <UiStatusDot tone={statusTone(svc.status)} label={svc.status} mono={true} />
                {/if}
                {#if svc.status === 'running' && svc.pid > 0}
                  <span class="mono muted pid-hint">PID {svc.pid}</span>
                {/if}
                {#if svc.status === 'running' && (svc.memoryMb || svc.cpuPercent)}
                  <div class="telemetry-row mono muted">
                    <span class="telemetry-text">{(svc.memoryMb ?? 0).toFixed(1)} MB</span>
                    <span class="telemetry-text">{(svc.cpuPercent ?? 0).toFixed(1)}%</span>
                  </div>
                {/if}
              </div>
            </td>
            <td class="col-right">
              <div class="row-actions">
                {#if svc.candidates && svc.candidates.length > 1}
                  <UiSelect
                    ariaLabel="Select {svc.name} binary"
                    disabled={busy !== ''}
                    compact={true}
                    maxWidth="140px"
                    value={svc.binaryPath}
                    items={svc.candidates.map((cand) => ({
                      value: cand.path,
                      label: `${cand.source} (${cand.version})`,
                    }))}
                    onValueChange={(next) => onSetBinary(svc.id, next)}
                  />
                {/if}
                {#if svc.status === 'running'}
                  <button
                    class="btn-icon"
                    type="button"
                    disabled={busy !== ''}
                    title="Restart {svc.name}"
                    aria-label="Restart {svc.name}"
                    onclick={() => onRestart(svc.id)}
                  >
                    <Icon name="rotate-cw" size={13} />
                  </button>
                  <button
                    class="btn-icon"
                    type="button"
                    disabled={busy !== ''}
                    title="Stop {svc.name}"
                    aria-label="Stop {svc.name}"
                    onclick={() => onStop(svc.id)}
                  >
                    <Icon name="stop" size={13} />
                  </button>
                {:else if svc.status === 'missing'}
                  <button
                    class="btn-icon install-ico"
                    type="button"
                    disabled={busy !== ''}
                    title="Install {svc.name}"
                    aria-label="Install {svc.name}"
                    onclick={() => onOpenInstall(svc)}
                  >
                    <Icon name="download" size={13} />
                  </button>
                {:else}
                  <button
                    class="btn-icon"
                    type="button"
                    disabled={busy !== ''}
                    title="Start {svc.name}"
                    aria-label="Start {svc.name}"
                    onclick={() => onStart(svc.id)}
                  >
                    <Icon name="play" size={13} />
                  </button>
                {/if}
                <UiDropdownMenu
                  triggerClass="btn-icon"
                  triggerIcon="more-horizontal"
                  triggerIconSize={14}
                  align="end"
                  ariaLabel="More actions for {svc.name}"
                  items={buildRowMenuItems(svc, owner, displayPort, {
                    busy,
                    onOpenInstall,
                    onOpenMailpit,
                    onOpenPortEdit,
                    onCopyAddress: (port) => void copyAddress(port),
                    onAssignFreePort,
                    onRequestKill,
                  })}
                />
              </div>
            </td>
          </tr>
        {/each}
      {/if}
    </tbody>
  </table>
</div>

<style>
  .svc-wrap {
    width: 100%;
    min-width: 0;
  }
  .svc-table {
    table-layout: fixed;
    width: 100%;
    border-collapse: collapse;
  }
  .col-service {
    width: 24%;
  }
  .col-source {
    width: 9%;
  }
  .col-version {
    width: 10%;
  }
  .col-port {
    width: 10%;
  }
  .col-probe {
    width: 14%;
  }
  .col-status {
    width: 12%;
  }
  .col-ctrl {
    width: 21%;
  }
  .col-right {
    text-align: right;
  }
  .svc-table thead th {
    position: sticky;
    top: 0;
    z-index: var(--z-sticky);
    background: var(--bg);
    border-bottom: 1px solid var(--border);
    padding: 8px 14px;
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
  }
  .svc-table tbody td {
    padding: var(--row-pad-y) 14px;
    border-bottom: 1px solid var(--border);
    vertical-align: middle;
  }
  .svc-row:hover {
    background: var(--surface-hover);
  }
  .empty-td {
    padding: 0;
    border-bottom: none;
  }
  .text-cell {
    min-width: 0;
  }
  .ellipsis-cell {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .truncate {
    display: block;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .probe-cell {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .status-cell {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 2px;
  }
  .status-stopped {
    font-size: 0.8571rem;
  }
  .telemetry-row {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    padding-left: 13px;
  }
  .telemetry-text {
    font-size: 0.7857rem;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .pid-hint {
    font-size: 0.7857rem;
    padding-left: 13px;
  }
  .err-hint {
    font-size: 0.8571rem;
    color: var(--red);
    margin-top: 2px;
    overflow-wrap: anywhere;
  }
  .conflict-bar {
    display: flex;
    flex-direction: column;
    gap: 4px;
    margin-top: 2px;
  }
  .conflict-btns {
    display: inline-flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-top: 2px;
  }
  .row-actions {
    display: inline-flex;
    align-items: center;
    justify-content: flex-end;
    gap: 2px;
    max-width: 100%;
  }
  .install-ico {
    color: var(--accent);
  }
  .install-ico:hover:not(:disabled) {
    background: var(--accent-bg);
    color: var(--accent);
  }
  .port-td {
    overflow: visible;
  }
  .skel-name {
    height: 14px;
    width: 72%;
  }
  .skel-src {
    height: 14px;
    width: 65%;
  }
  .skel-ver {
    height: 14px;
    width: 55%;
  }
  .skel-port {
    height: 14px;
    width: 60%;
  }
  .skel-probe {
    height: 14px;
    width: 80%;
  }
  .skel-status {
    height: 16px;
    width: 64%;
  }
  .skel-ctrl {
    height: 24px;
    width: 78%;
    margin-left: auto;
  }
  @media (max-width: 980px) {
    .svc-table thead th,
    .svc-table tbody td {
      padding-left: 10px;
      padding-right: 10px;
    }
  }
</style>
