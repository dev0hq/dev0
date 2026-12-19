<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import type { PortOwner, ServiceStatus } from '../../lib/types';

  interface Props {
    services: ServiceStatus[];
    portOwners: Record<number, PortOwner>;
    portEditId: string;
    portEditVal: string;
    badgeClass: (status: string) => string;
    onOpenPortEdit: (svc: ServiceStatus) => void;
    onClosePortEdit: () => void;
    onPortValChange: (val: string) => void;
    onSavePort: (id: string) => void;
    onAssignFreePort: (svc: ServiceStatus) => void;
    onRequestKill: (svcName: string, owner: PortOwner) => void;
    onSetBinary: (id: string, binaryPath: string) => void;
    onStart: (id: string) => void;
    onStop: (id: string) => void;
    onRestart: (id: string) => void;
    onOpenInstall: (svc: ServiceStatus) => void;
  }

  let {
    services,
    portOwners,
    portEditId,
    portEditVal,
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
  }: Props = $props();

  let portInputEl: HTMLInputElement | undefined = $state();

  $effect(() => {
    if (portEditId && portInputEl) {
      portInputEl.focus();
      portInputEl.select();
    }
  });
</script>

<div class="table-wrap svc-wrap">
  <table class="svc-table">
    <colgroup>
      <col style="width:24%;" />
      <col style="width:9%;" />
      <col style="width:8%;" />
      <col style="width:9%;" />
      <col style="width:23%;" />
      <col style="width:11%;" />
      <col style="width:16%;" />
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
      {#each services as svc, idx (svc.id)}
        {@const owner = svc.status === 'conflict' ? portOwners[svc.activePort] : undefined}
        <tr>
          <td>
            <strong>{svc.name}</strong>
            {#if svc.status === 'conflict' && owner && !owner.isSelf}
              <div class="conflict-bar">
                <span class="err-hint">Blocked by {owner.processName} (PID {owner.pid})</span>
                <div class="conflict-btns">
                  <button class="btn btn-sm" type="button" onclick={() => onRequestKill(svc.name, owner)}>Stop PID</button>
                  <button class="btn btn-sm" type="button" onclick={() => onAssignFreePort(svc)}>Free port</button>
                </div>
              </div>
            {:else if svc.lastError}
              <div class="err-hint">{svc.lastError}</div>
              {#if svc.status === 'conflict'}
                <div class="conflict-btns">
                  <button class="btn btn-sm" type="button" onclick={() => onAssignFreePort(svc)}>Free port</button>
                </div>
              {/if}
            {/if}
          </td>
          <td class="mono muted">{svc.source}</td>
          <td class="mono">{svc.version || 'auto'}</td>
          <td class="port-td">
            <div class="port-cell">
              <button
                class="mono port-link"
                class:editing={portEditId === svc.id}
                type="button"
                title="Change port"
                onclick={() => (portEditId === svc.id ? onClosePortEdit() : onOpenPortEdit(svc))}
              >
                {svc.activePort || svc.ports.join(', ')}
              </button>
              {#if portEditId === svc.id}
                <div
                  class="port-popover"
                  class:flip={idx >= services.length - 2}
                  role="dialog"
                  aria-label="Edit port for {svc.name}"
                >
                  <input
                    bind:this={portInputEl}
                    class="port-in"
                    type="number"
                    min="1"
                    max="65535"
                    value={portEditVal}
                    oninput={(e) => onPortValChange((e.currentTarget as HTMLInputElement).value)}
                    onkeydown={(e) => {
                      if (e.key === 'Enter') onSavePort(svc.id);
                      if (e.key === 'Escape') onClosePortEdit();
                    }}
                  />
                  <button class="btn btn-sm btn-primary" type="button" onclick={() => onSavePort(svc.id)}>Set</button>
                  <button class="btn btn-sm" type="button" aria-label="Cancel port edit" onclick={onClosePortEdit}><Icon name="close" size={12} /></button>
                </div>
              {/if}
            </div>
          </td>
          <td class="mono muted probe-cell">{(svc.healthProbe || 'none').replace(/^http:/, '')}</td>
          <td><span class="badge {badgeClass(svc.status)}">{svc.status}</span></td>
          <td style="text-align:right;">
            <div class="row-actions">
              {#if svc.candidates && svc.candidates.length > 1}
                <select
                  class="ver-pick"
                  value={svc.binaryPath}
                  onchange={(e) => onSetBinary(svc.id, (e.currentTarget as HTMLSelectElement).value)}
                >
                  {#each svc.candidates as cand (cand.path)}
                    <option value={cand.path}>{cand.source} ({cand.version})</option>
                  {/each}
                </select>
              {/if}
              {#if svc.status === 'running'}
                <button class="btn btn-sm" type="button" onclick={() => onRestart(svc.id)}>Restart</button>
                <button class="btn btn-sm" type="button" onclick={() => onStop(svc.id)}>Stop</button>
              {:else if svc.status === 'missing'}
                <button class="btn btn-sm btn-primary" type="button" onclick={() => onOpenInstall(svc)}>Install</button>
              {:else}
                <button class="btn btn-sm btn-primary" type="button" onclick={() => onStart(svc.id)}>Start</button>
              {/if}
            </div>
          </td>
        </tr>
      {/each}
    </tbody>
  </table>
</div>

<style>
  .svc-wrap { overflow: visible; }
  .svc-table { table-layout: fixed; }
  .probe-cell { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .err-hint { font-size: 12px; color: var(--red); margin-top: 2px; }
  .conflict-bar { display: flex; flex-direction: column; gap: 4px; margin-top: 2px; }
  .conflict-btns { display: inline-flex; gap: 6px; margin-top: 2px; }
  .row-actions { display: inline-flex; align-items: center; gap: 6px; }
  .port-td { overflow: visible; }
  .port-cell { position: relative; display: inline-block; }
  .port-link { color: var(--text); text-decoration: underline dotted var(--border-strong); padding: 2px 4px; border-radius: 4px; }
  .port-link.editing { background: var(--accent-bg); color: var(--accent); text-decoration: none; }
  .port-popover {
    position: absolute;
    top: calc(100% + 6px);
    left: 0;
    z-index: 25;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 8px;
    border-radius: 6px;
    background: var(--surface);
    border: 1px solid var(--border-strong);
    box-shadow: var(--shadow-sm);
    white-space: nowrap;
  }
  .port-popover.flip { top: auto; bottom: calc(100% + 6px); }
  .port-in { width: 84px; height: 28px; padding: 0 8px; border-radius: 4px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text); font-family: var(--font-mono); font-size: 12px; }
  .ver-pick { height: 28px; padding: 0 6px; border-radius: 4px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text); font-size: 12px; }
</style>
