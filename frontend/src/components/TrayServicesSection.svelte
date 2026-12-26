<script lang="ts">
  import { UiStatusDot } from './ui';
  import type { ServiceStatus } from '../lib/types';

  interface Props {
    services: ServiceStatus[];
    busy: string;
    onRestart: (svc: ServiceStatus) => void;
    onToggle: (svc: ServiceStatus) => void;
  }

  let { services, busy, onRestart, onToggle }: Props = $props();

  function serviceTone(status: string): 'ok' | 'err' | 'off' | 'idle' {
    if (status === 'running') return 'ok';
    if (status === 'conflict' || status === 'error') return 'err';
    if (status === 'missing') return 'off';
    return 'idle';
  }
</script>

<section class="pop-section">
  <div class="sec-label">Services</div>
  <div class="svc-list">
    {#each services as svc (svc.id)}
      <div class="svc-row">
        <UiStatusDot tone={serviceTone(svc.status)} title={svc.status} />
        <span class="svc-name" title={svc.lastError || svc.name}>{svc.name}</span>
        <span class="svc-port mono muted">{svc.activePort ? `:${svc.activePort}` : ''}</span>
        <div class="svc-btns">
          {#if svc.status === 'running'}
            <button
              class="btn btn-sm"
              type="button"
              disabled={busy !== ''}
              onclick={() => onRestart(svc)}
              title="Restart {svc.name}"
            >
              Restart
            </button>
          {/if}
          <button
            class="btn btn-sm"
            type="button"
            disabled={busy !== '' || svc.status === 'missing'}
            onclick={() => onToggle(svc)}
          >
            {busy === svc.id ? '…' : svc.status === 'running' ? 'Stop' : 'Start'}
          </button>
        </div>
      </div>
    {:else}
      <div class="muted empty">No services configured.</div>
    {/each}
  </div>
</section>

<style>
  .pop-section {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-height: 0;
  }
  .sec-label {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
  }
  .svc-list {
    display: flex;
    flex-direction: column;
    overflow-y: auto;
    max-height: 176px;
  }
  .svc-row {
    display: grid;
    grid-template-columns: auto 1fr auto auto;
    align-items: center;
    gap: 6px;
    padding: 5px 4px;
    border-bottom: 1px solid var(--border);
    font-size: 0.8571rem;
  }
  .svc-row:last-child {
    border-bottom: none;
  }
  .svc-row:hover {
    background: var(--row-hover);
  }
  .svc-btns {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }
  .svc-name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .svc-port {
    font-size: 0.7857rem;
  }
  .empty {
    font-size: 0.8571rem;
    padding: 6px;
  }
</style>
