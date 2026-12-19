<script lang="ts">
  import { backend } from '../lib/backend';
  import type { DoctorReport } from '../lib/types';

  interface Props {
    open: boolean;
    onClose: () => void;
  }

  let { open, onClose }: Props = $props();
  let report = $state<DoctorReport | null>(null);
  let busy = $state(false);
  let errorMsg = $state('');
  let runSeq = 0;

  async function run() {
    const seq = ++runSeq;
    busy = true;
    errorMsg = '';
    try {
      const next = await backend.runDoctor();
      if (seq !== runSeq || !open) return;
      report = next;
    } catch (err) {
      if (seq !== runSeq || !open) return;
      errorMsg = String(err);
    } finally {
      if (seq === runSeq) busy = false;
    }
  }

  $effect(() => {
    if (open) {
      run();
    } else {
      runSeq += 1;
      report = null;
      errorMsg = '';
      busy = false;
    }
  });

  function badge(status: string) {
    if (status === 'ok') return 'ok';
    if (status === 'err') return 'red';
    return 'warn';
  }
</script>

<svelte:window
  onkeydown={(e) => {
    if (open && e.key === 'Escape') onClose();
  }}
/>

{#if open}
  <div class="veil" role="presentation" onclick={(e) => { if (e.target === e.currentTarget) onClose(); }}>
    <div class="modal" role="dialog" aria-modal="true" aria-label="dev0 doctor diagnostics">
      <div class="mhead">
        <strong>dev0 doctor</strong>
        <div class="actions">
          <button class="btn btn-sm" type="button" disabled={busy} onclick={run}>{busy ? 'Checking…' : 'Re-run'}</button>
          <button class="btn btn-sm" type="button" onclick={onClose}>Close</button>
        </div>
      </div>
      <div class="body">
        {#if errorMsg}
          <div class="empty-state">
            <p>{errorMsg}</p>
            <button class="btn btn-sm" type="button" onclick={run}>Re-run</button>
          </div>
        {:else if !report}
          {#each [1, 2, 3, 4] as n (n)}
            <div class="row">
              <div style="flex:1;display:flex;flex-direction:column;gap:6px;">
                <div class="skel" style="height:14px;width:36%;"></div>
                <div class="skel" style="height:12px;width:72%;"></div>
              </div>
              <div class="skel" style="height:20px;width:44px;"></div>
            </div>
          {/each}
        {:else if report.checks.length === 0}
          <div class="empty-state">
            <p>Diagnostics require the desktop runtime.</p>
            <button class="btn btn-sm" type="button" onclick={run}>Re-run</button>
          </div>
        {:else}
          {#each report.checks as chk (chk.id)}
            <div class="row">
              <div>
                <strong>{chk.title}</strong>
                <div class="summary">{chk.summary}</div>
                {#if chk.detail}<div class="mono muted detail">{chk.detail}</div>{/if}
              </div>
              <span class="badge {badge(chk.status)}">{chk.status}</span>
            </div>
          {/each}
        {/if}
      </div>
    </div>
  </div>
{/if}

<style>
  .veil { position: fixed; inset: 0; z-index: 95; background: var(--overlay); display: grid; place-items: center; }
  .modal { width: min(600px, 92vw); max-height: 82vh; background: var(--surface); border: 1px solid var(--border-strong); border-radius: 8px; display: flex; flex-direction: column; overflow: hidden; box-shadow: var(--shadow-lg); }
  .mhead { display: flex; justify-content: space-between; align-items: center; padding: 12px 16px; border-bottom: 1px solid var(--border); background: var(--bg-ctx); }
  .body { padding: 14px 16px; overflow-y: auto; display: flex; flex-direction: column; gap: 10px; }
  .row { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; padding: 10px 12px; border: 1px solid var(--border); border-radius: 6px; background: var(--bg-ctx); }
  .summary { font-size: 13px; color: var(--text-2); margin-top: 2px; }
  .detail { font-size: 12px; margin-top: 4px; word-break: break-word; }
</style>
