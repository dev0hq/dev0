<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiPopover, UiSelect } from '../../components/ui';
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
</script>

<div class="table-wrap svc-wrap">
  <table class="svc-table">
    <colgroup>
      <col style="width:23%;" />
      <col style="width:8%;" />
      <col style="width:10%;" />
      <col style="width:9%;" />
      <col style="width:14%;" />
      <col style="width:10%;" />
      <col style="width:26%;" />
    </colgroup>
    <thead>
      <tr>
        <th>Service</th>
        <th>Source</th>
        <th>Version</th>
        <th>Port</th>
        <th>Health probe</th>
        <th>Status</th>
        <th style="text-align:right;">Control</th>
      </tr>
    </thead>
    <tbody>
      {#if loading}
        {#each [1, 2, 3, 4] as n (n)}
          <tr>
            <td><div class="skel" style="height:14px;width:72%;"></div></td>
            <td><div class="skel" style="height:14px;width:65%;"></div></td>
            <td><div class="skel" style="height:14px;width:55%;"></div></td>
            <td><div class="skel" style="height:14px;width:60%;"></div></td>
            <td><div class="skel" style="height:14px;width:80%;"></div></td>
            <td><div class="skel" style="height:18px;width:64%;"></div></td>
            <td><div class="skel" style="height:24px;width:82%;margin-left:auto;"></div></td>
          </tr>
        {/each}
      {:else if services.length === 0}
        <tr>
          <td colspan="7">
            <div class="empty-state">
              <p>No services configured yet. Scan installed runtimes or add a manifest in services.d.</p>
              <button class="btn btn-sm btn-primary" type="button" disabled={busy !== ''} onclick={onScan}>
                Scan installed
              </button>
            </div>
          </td>
        </tr>
      {:else}
        {#each services as svc (svc.id)}
          {@const owner = svc.status === 'conflict' ? portOwners[svc.activePort] : undefined}
          {@const displayPort = svc.activePort || svc.ports[0] || 0}
          <tr>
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
            <td class="mono muted text-cell cell-ellipsis" title={svc.source}>{svc.source}</td>
            <td class="mono text-cell cell-ellipsis" title={svc.version || 'auto'}>{svc.version || 'auto'}</td>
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
                      class="btn btn-sm"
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
                    class="copy-port-btn"
                    type="button"
                    aria-label="Copy 127.0.0.1:{displayPort}"
                    title="Copy 127.0.0.1:{displayPort}"
                    onclick={() => copyAddress(displayPort)}
                  >
                    <Icon name="doc" size={12} />
                  </button>
                {/if}
              </div>
            </td>
            <td class="mono muted probe-cell" title={svc.healthProbe || 'none'}>
              {(svc.healthProbe || 'none').replace(/^http:/, '')}
            </td>
            <td>
              <div class="status-cell">
                <span class="badge {badgeClass(svc.status)}">{svc.status}</span>
                {#if svc.status === 'running' && svc.pid > 0}
                  <span class="mono muted pid-hint">PID {svc.pid}</span>
                {/if}
              </div>
            </td>
            <td style="text-align:right;">
              <div class="row-actions">
                {#if svc.candidates && svc.candidates.length > 1}
                  <UiSelect
                    ariaLabel="Select {svc.name} binary"
                    disabled={busy !== ''}
                    compact={true}
                    maxWidth="152px"
                    value={svc.binaryPath}
                    items={svc.candidates.map((cand) => ({
                      value: cand.path,
                      label: `${cand.source} (${cand.version})`,
                    }))}
                    onValueChange={(next) => onSetBinary(svc.id, next)}
                  />
                {/if}
                {#if svc.id === 'mailpit'}
                  <button class="btn btn-sm" type="button" onclick={onOpenMailpit}>Inbox</button>
                {/if}
                {#if svc.status === 'running'}
                  <button class="btn btn-sm" type="button" disabled={busy !== ''} onclick={() => onRestart(svc.id)}>
                    Restart
                  </button>
                  <button class="btn btn-sm" type="button" disabled={busy !== ''} onclick={() => onStop(svc.id)}>
                    Stop
                  </button>
                {:else if svc.status === 'missing'}
                  <button
                    class="btn btn-sm btn-primary"
                    type="button"
                    disabled={busy !== ''}
                    onclick={() => onOpenInstall(svc)}
                  >
                    Install
                  </button>
                {:else}
                  <button
                    class="btn btn-sm btn-primary"
                    type="button"
                    disabled={busy !== ''}
                    onclick={() => onStart(svc.id)}
                  >
                    Start
                  </button>
                {/if}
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
    overflow: visible;
  }
  .svc-table {
    table-layout: fixed;
    width: 100%;
  }
  .text-cell {
    min-width: 0;
  }
  .truncate {
    display: block;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .cell-ellipsis {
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
  .pid-hint {
    font-size: 0.7857rem;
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
    flex-wrap: wrap;
    justify-content: flex-end;
    align-items: center;
    gap: 6px;
    max-width: 100%;
  }
  .port-td {
    overflow: visible;
  }
  .port-cell {
    position: relative;
    display: inline-flex;
    align-items: center;
    gap: 4px;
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
    background: var(--accent-bg);
    color: var(--accent);
    text-decoration: none;
  }
  .copy-port-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 22px;
    height: 22px;
    border-radius: var(--radius-sm);
    color: var(--muted);
    flex: none;
  }
  .copy-port-btn:hover {
    background: var(--surface-hover);
    color: var(--text);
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
  @media (max-width: 980px) {
    .svc-table th,
    .svc-table td {
      padding-left: 8px;
      padding-right: 8px;
    }
  }
</style>
