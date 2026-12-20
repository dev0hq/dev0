<script lang="ts">
  import { onDestroy } from 'svelte';
  import { runtimeApi } from '../lib/coreApi';
  import { copyText } from '../lib/ui';
  import { UiDialog } from './ui';
  import type { DoctorReport } from '../lib/types';

  interface Props {
    open: boolean;
    onClose: () => void;
    onNavigate?: (view: string) => void;
  }

  let { open, onClose, onNavigate }: Props = $props();
  let report = $state<DoctorReport | null>(null);
  let busy = $state(false);
  let errorMsg = $state('');
  let copyNote = $state('');
  let copyTimer: ReturnType<typeof setTimeout> | undefined;
  let runSeq = 0;

  function clearCopyTimer() {
    if (copyTimer) {
      clearTimeout(copyTimer);
      copyTimer = undefined;
    }
  }

  const okCount = $derived(report?.checks.filter((c) => c.status === 'ok').length ?? 0);
  const warnCount = $derived(report?.checks.filter((c) => c.status === 'warn').length ?? 0);
  const errCount = $derived(report?.checks.filter((c) => c.status === 'err').length ?? 0);

  async function run() {
    const seq = ++runSeq;
    busy = true;
    errorMsg = '';
    try {
      const next = await runtimeApi.runDoctor();
      if (seq !== runSeq || !open) return;
      report = next;
    } catch (err) {
      if (seq !== runSeq || !open) return;
      errorMsg = String(err);
    } finally {
      if (seq === runSeq) busy = false;
    }
  }

  async function copyReport() {
    if (!report) return;
    const text = report.checks
      .map((c) => `[${c.status.toUpperCase()}] ${c.title}: ${c.summary}${c.detail ? `\n  ${c.detail}` : ''}`)
      .join('\n');
    const ok = await copyText(text);
    copyNote = ok ? 'Copied report' : 'Clipboard unavailable';
    clearCopyTimer();
    copyTimer = setTimeout(() => {
      copyNote = '';
      copyTimer = undefined;
    }, 1800);
  }

  function actionFor(chkId: string): { label: string; view: string } | null {
    const id = chkId.toLowerCase();
    if (
      id.includes('service') ||
      id.includes('port') ||
      id.includes('nginx') ||
      id.includes('php') ||
      id.includes('mailpit')
    ) {
      return { label: 'Open Services', view: 'services' };
    }
    if (
      id.includes('cert') ||
      id.includes('tls') ||
      id.includes('host') ||
      id.includes('site') ||
      id.includes('vhost')
    ) {
      return { label: 'Open Sites', view: 'sites' };
    }
    if (
      id.includes('ssh') ||
      id.includes('known') ||
      id.includes('backup') ||
      id.includes('secret') ||
      id.includes('config') ||
      id.includes('path')
    ) {
      return { label: 'Open Settings', view: 'settings' };
    }
    return null;
  }

  $effect(() => {
    if (open) {
      run();
    } else {
      runSeq += 1;
      report = null;
      errorMsg = '';
      busy = false;
      clearCopyTimer();
      copyNote = '';
    }
  });

  onDestroy(clearCopyTimer);

  function formatBytes(b: number | undefined): string {
    const n = b ?? 0;
    if (n >= 1 << 30) return `${(n / (1 << 30)).toFixed(1)} GB`;
    if (n >= 1 << 20) return `${(n / (1 << 20)).toFixed(1)} MB`;
    if (n >= 1 << 10) return `${(n / (1 << 10)).toFixed(1)} KB`;
    return `${n} B`;
  }

  function badge(status: string) {
    if (status === 'ok') return 'ok';
    if (status === 'err') return 'red';
    return 'warn';
  }
</script>

<UiDialog
  {open}
  {onClose}
  ariaLabel="dev0 doctor diagnostics"
  ariaBusy={busy}
  level="top"
  width="640px"
  padding="0"
  overflow="hidden"
>
  <div class="modal-inner">
    <div class="mhead">
      <div class="head-left">
        <strong>dev0 doctor</strong>
        {#if report && report.checks.length > 0}
          <div class="pills">
            <span class="badge ok">{okCount} ok</span>
            {#if warnCount > 0}<span class="badge warn">{warnCount} warn</span>{/if}
            {#if errCount > 0}<span class="badge red">{errCount} err</span>{/if}
          </div>
        {/if}
      </div>
      <div class="actions">
        {#if report && report.checks.length > 0}
          <button class="btn btn-sm" type="button" onclick={copyReport}>
            {copyNote || 'Copy report'}
          </button>
        {/if}
        <button class="btn btn-sm" type="button" disabled={busy} onclick={run}>
          {busy ? 'Checking…' : 'Re-run'}
        </button>
        <button class="btn btn-sm" type="button" onclick={onClose}>Close</button>
      </div>
    </div>
    <div class="body" class:dimmed={busy && Boolean(report)}>
      {#if errorMsg}
        <div class="empty-state" role="alert">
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
        <div class="storage-strip mono muted">
          <span>Logs: {formatBytes(report.logsBytes)}</span>
          <span>Backups: {formatBytes(report.backupsBytes)}</span>
          {#if report.runtimesBytes !== undefined}
            <span>Runtimes: {formatBytes(report.runtimesBytes)}</span>
          {/if}
          {#if report.certExpiry}
            <span>CA expires: {report.certExpiry}</span>
          {/if}
        </div>
        {#each report.checks as chk (chk.id)}
          {@const fix = chk.status !== 'ok' && onNavigate ? actionFor(chk.id) : null}
          <div class="row">
            <div class="row-copy">
              <strong>{chk.title}</strong>
              <div class="summary">{chk.summary}</div>
              {#if chk.detail}<div class="mono muted detail">{chk.detail}</div>{/if}
            </div>
            <div class="row-right">
              <span class="badge {badge(chk.status)}">{chk.status}</span>
              {#if fix}
                <button
                  class="btn btn-sm"
                  type="button"
                  onclick={() => {
                    onNavigate?.(fix.view);
                    onClose();
                  }}
                >
                  {fix.label}
                </button>
              {/if}
            </div>
          </div>
        {/each}
      {/if}
    </div>
  </div>
</UiDialog>

<style>
  .modal-inner {
    max-height: min(84vh, calc(100dvh - 32px));
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }
  .mhead {
    display: flex;
    justify-content: space-between;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    padding: 12px 16px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
  }
  .head-left {
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  }
  .pills {
    display: inline-flex;
    gap: 6px;
  }
  .body {
    padding: 14px 16px;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .body.dimmed {
    opacity: 0.6;
  }
  .row {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 12px;
    padding: 10px 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    background: var(--bg-ctx);
  }
  .row-copy {
    min-width: 0;
    flex: 1;
  }
  .row-right {
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    gap: 6px;
    flex: none;
  }
  .summary {
    font-size: 0.9286rem;
    color: var(--text-2);
    margin-top: 2px;
  }
  .detail {
    font-size: 0.8571rem;
    margin-top: 4px;
    word-break: break-word;
  }
  .storage-strip {
    display: flex;
    flex-wrap: wrap;
    gap: 12px;
    padding: 8px 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg-deep);
    font-size: 0.8571rem;
  }
</style>
