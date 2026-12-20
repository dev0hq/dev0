<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiDropdownMenu, UiEmptyState, UiPopover, UiSelect, UiStatusDot, type UiMenuItem } from '../../components/ui';
  import { copyText } from '../../lib/ui';
  import type { PortOwner, ServiceStatus } from '../../lib/types';

  interface Props {
    services: ServiceStatus[];
    portOwners: Record<number, PortOwner>;
    portEditId: string;
    portEditVal: string;
    busy: string;
    loading?: boolean;
    badgeClass: (status: string) => string;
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
    portOwners,
    portEditId,
    portEditVal,
    busy,
    loading = false,
    badgeClass,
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

  let portInputEl: HTMLInputElement | undefined = $state();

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

  function sparklinePoints(history: number[] | undefined): string {
    if (!history || history.length < 2) return '';
    const w = 52;
    const h = 14;
    const maxV = Math.max(...history, 1);
    const minV = Math.min(...history, 0);
    const span = Math.max(maxV - minV, 1);
    return history
      .map((val, idx) => {
        const x = (idx / (history.length - 1)) * w;
        const y = h - 1 - ((val - minV) / span) * (h - 2);
        return `${x.toFixed(1)},${y.toFixed(1)}`;
      })
      .join(' ');
  }

  function rowMenuItems(svc: ServiceStatus, owner: PortOwner | undefined, displayPort: number): UiMenuItem[] {
    const items: UiMenuItem[] = [];
    if (svc.status === 'missing') {
      items.push({
        id: 'install',
        label: 'Install runtime…',
        icon: 'download',
        disabled: busy !== '',
        onSelect: () => onOpenInstall(svc),
      });
    }
    if (svc.id === 'mailpit') {
      items.push({
        id: 'mailpit',
        label: 'Open inbox',
        icon: 'mail',
        onSelect: onOpenMailpit,
      });
    }
    items.push({
      id: 'edit-port',
      label: 'Edit port',
      icon: 'sliders',
      disabled: busy !== '',
      onSelect: () => onOpenPortEdit(svc),
    });
    if (displayPort > 0) {
      items.push({
        id: 'copy-addr',
        label: `Copy 127.0.0.1:${displayPort}`,
        icon: 'copy',
        onSelect: () => void copyAddress(displayPort),
      });
    }
    if (svc.status === 'conflict') {
      items.push(
        { kind: 'separator', id: 'sep-conflict' },
        {
          id: 'free-port',
          label: 'Assign free port',
          icon: 'zap',
          disabled: busy !== '',
          onSelect: () => onAssignFreePort(svc),
        },
      );
      if (owner && !owner.isSelf) {
        items.push({
          id: 'kill-pid',
          label: `Stop PID ${owner.pid}`,
          icon: 'stop',
          danger: true,
          disabled: busy !== '',
          onSelect: () => onRequestKill(svc.name, owner),
        });
      }
    }
    return items;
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
              <div class="port-cell">
                <UiPopover
                  open={portEditId === svc.id}
                  onOpenChange={(next) => {
                    if (next) {
                      onOpenPortEdit(svc);
                    } else if (portEditId === svc.id) {
                      onClosePortEdit();
                    }
                  }}
                  ariaLabel="Edit port for {svc.name}"
                  contentClass="port-popover-inner"
                  onOpenAutoFocus={(e) => {
                    e.preventDefault();
                    queueMicrotask(() => {
                      portInputEl?.focus();
                      portInputEl?.select();
                    });
                  }}
                >
                  {#snippet trigger({ props })}
                    <button
                      {...props}
                      class="mono port-link"
                      class:editing={portEditId === svc.id}
                      type="button"
                      disabled={busy !== ''}
                      title="Change port"
                    >
                      {svc.activePort || svc.ports.join(', ')}
                    </button>
                  {/snippet}
                  <div class="port-edit-row">
                    <input
                      bind:this={portInputEl}
                      class="port-in ui-input"
                      type="number"
                      aria-label="Port number for {svc.name}"
                      min="1"
                      max="65535"
                      disabled={busy !== ''}
                      value={portEditVal}
                      oninput={(e) => onPortValChange((e.currentTarget as HTMLInputElement).value)}
                      onkeydown={(e) => {
                        if (e.key === 'Enter') {
                          e.preventDefault();
                          void onSavePort(svc.id);
                        }
                      }}
                    />
                    <button
                      class="btn btn-sm btn-primary"
                      type="button"
                      disabled={busy !== ''}
                      onclick={() => void onSavePort(svc.id)}
                    >
                      Set
                    </button>
                    <button
                      class="btn-icon sm"
                      type="button"
                      aria-label="Cancel port edit"
                      onclick={() => onClosePortEdit()}
                    >
                      <Icon name="close" size={12} />
                    </button>
                  </div>
                </UiPopover>
                {#if displayPort > 0}
                  <button
                    class="btn-icon sm"
                    type="button"
                    aria-label="Copy 127.0.0.1:{displayPort}"
                    title="Copy 127.0.0.1:{displayPort}"
                    onclick={() => copyAddress(displayPort)}
                  >
                    <Icon name="copy" size={12} />
                  </button>
                {/if}
              </div>
            </td>
            <td class="mono muted probe-cell" title={svc.healthProbe || 'none'}>
              {(svc.healthProbe || 'none').replace(/^http:/, '')}
            </td>
            <td>
              <div class="status-cell">
                <UiStatusDot tone={statusTone(svc.status)} label={svc.status} mono={true} />
                {#if svc.status === 'running' && svc.pid > 0}
                  <span class="mono muted pid-hint">PID {svc.pid}</span>
                {/if}
                {#if svc.status === 'running' && (svc.memoryMb || svc.cpuPercent)}
                  <div class="telemetry-row">
                    <span class="mono muted telemetry-text">
                      {(svc.memoryMb ?? 0).toFixed(1)} MB · {(svc.cpuPercent ?? 0).toFixed(1)}%
                    </span>
                    {#if svc.memoryHistory && svc.memoryHistory.length >= 2}
                      <svg class="sparkline" viewBox="0 0 52 14" width="52" height="14" aria-hidden="true">
                        <polyline points={sparklinePoints(svc.memoryHistory)} />
                      </svg>
                    {/if}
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
                  items={rowMenuItems(svc, owner, displayPort)}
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
    background: var(--bg-ctx);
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
  .telemetry-row {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .telemetry-text {
    font-size: 0.7857rem;
    white-space: nowrap;
  }
  .sparkline {
    display: block;
    overflow: visible;
  }
  .sparkline polyline {
    fill: none;
    stroke: var(--teal);
    stroke-width: 1.5;
    stroke-linecap: round;
    stroke-linejoin: round;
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
  .port-cell {
    position: relative;
    display: inline-flex;
    align-items: center;
    gap: 2px;
    max-width: 100%;
  }
  .port-link {
    color: var(--text);
    text-decoration: underline dotted var(--border-strong);
    text-underline-offset: 2px;
    padding: 2px 4px;
    border-radius: var(--radius-sm);
  }
  .port-link:disabled {
    opacity: 0.45;
    cursor: not-allowed;
  }
  .port-link.editing {
    background: var(--surface-2);
    color: var(--accent);
    text-decoration: none;
  }
  .port-edit-row {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    white-space: nowrap;
  }
  .port-in {
    width: 84px;
    height: var(--input-h-sm);
    padding: 0 8px;
    font-family: var(--font-mono);
    font-size: 0.8571rem;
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
