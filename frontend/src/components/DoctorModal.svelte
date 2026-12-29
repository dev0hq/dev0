<script lang="ts">
  import { onDestroy } from 'svelte';
  import { runtimeApi } from '../lib/coreApi';
  import { servicesApi } from '../modules/services/api';
  import { copyText } from '../lib/ui';
  import { UiButton, UiDialog } from './ui';
  import type { DoctorCheck, DoctorReport } from '../lib/types';

  interface Props {
    open: boolean;
    onClose: () => void;
    onNavigate?: (view: string, section?: string) => void;
    onReport?: (report: DoctorReport) => void;
  }

  let { open, onClose, onNavigate, onReport }: Props = $props();
  let report = $state<DoctorReport | null>(null);
  let stackRamMb = $state(0);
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

  const storageSummary = $derived.by(() => {
    if (!report) return '';
    const parts = [`Logs ${formatBytes(report.logsBytes)}`, `Backups ${formatBytes(report.backupsBytes)}`];
    if (report.runtimesBytes !== undefined) parts.push(`Runtimes ${formatBytes(report.runtimesBytes)}`);
    if (stackRamMb > 0) parts.push(`Stack RAM ${stackRamMb.toFixed(1)} MB`);
    if (report.certExpiry) parts.push(`CA expires ${report.certExpiry}`);
    return parts.join(' · ');
  });

  async function run() {
    const seq = ++runSeq;
    busy = true;
    errorMsg = '';
    try {
      const [next, svcs] = await Promise.all([runtimeApi.runDoctor(), servicesApi.listServices().catch(() => [])]);
      if (seq !== runSeq || !open) return;
      report = next;
      onReport?.(next);
      stackRamMb = svcs.reduce((sum, s) => sum + (s.status === 'running' ? (s.memoryMb ?? 0) : 0), 0);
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
    copyNote = ok ? 'Copied' : 'Failed';
    clearCopyTimer();
    copyTimer = setTimeout(() => {
      copyNote = '';
      copyTimer = undefined;
    }, 1800);
  }

  function actionFor(chk: DoctorCheck): { label: string; view: string; section?: string } | null {
    const view = chk.actionView?.trim();
    if (view) {
      const label = chk.actionLabel?.trim() || `Open ${view[0].toUpperCase() + view.slice(1)}`;
      return { label, view, section: chk.actionSection?.trim() || undefined };
    }
    const id = chk.id.toLowerCase();
    if (id.includes('plugin')) {
      return { label: 'Open Plugins', view: 'plugins' };
    }
    if (id.includes('remote')) {
      return { label: 'Open Remotes', view: 'remotes' };
    }
    if (id.includes('daemon')) {
      return { label: 'Open General & Daemon', view: 'settings', section: 'general' };
    }
    if (id.includes('proxy')) {
      return { label: 'Open Stack & Network', view: 'settings', section: 'stack' };
    }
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
      id.includes('keyring') ||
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
      stackRamMb = 0;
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
    if (status === 'err') return 'err';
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
        <strong class="modal-title">dev0 doctor</strong>
        {#if report && report.checks.length > 0}
          <div class="pills">
            <span class="badge ok">{okCount} ok</span>
            {#if warnCount > 0}<span class="badge warn">{warnCount} warn</span>{/if}
            {#if errCount > 0}<span class="badge err">{errCount} err</span>{/if}
          </div>
        {/if}
      </div>
      <div class="row-gap-sm">
        {#if report && report.checks.length > 0}
          <UiButton size="sm" icon={copyNote === 'Copied' ? 'check' : 'copy'} onclick={copyReport}>
            {copyNote || 'Copy report'}
          </UiButton>
        {/if}
        <UiButton
          variant="icon"
          size="sm"
          icon="refresh"
          disabled={busy}
          title={busy ? 'Checking…' : 'Re-run checks'}
          ariaLabel="Re-run diagnostics"
          onclick={run}
        />
        <UiButton variant="icon" size="sm" icon="close" title="Close" ariaLabel="Close diagnostics" onclick={onClose} />
      </div>
    </div>
    <div class={['body', { dimmed: Boolean(busy && Boolean(report)) }]}>
      {#if errorMsg}
        <div class="wb-empty" role="alert">
          <p class="wb-empty-desc">{errorMsg}</p>
          <UiButton size="sm" icon="refresh" onclick={run}>Re-run</UiButton>
        </div>
      {:else if !report}
        <div class="check-list">
          {#each [1, 2, 3, 4] as n (n)}
            <div class="check-row">
              <div class="skel-copy">
                <div class="skel skel-title"></div>
                <div class="skel skel-sub"></div>
              </div>
              <div class="skel skel-badge"></div>
            </div>
          {/each}
        </div>
      {:else if report.checks.length === 0}
        <div class="wb-empty">
          <p class="wb-empty-desc">Diagnostics require the desktop runtime.</p>
          <UiButton size="sm" icon="refresh" onclick={run}>Re-run</UiButton>
        </div>
      {:else}
        <div class="storage-summary mono muted">{storageSummary}</div>
        <div class="check-list">
          {#each report.checks as chk (chk.id)}
            {const fix = $derived(chk.status !== 'ok' && onNavigate ? actionFor(chk) : null)}
            <div class="check-row">
              <div class="check-row-meta">
                <span class="check-row-title">{chk.title}</span>
                <span class="check-row-desc">{chk.summary}</span>
                {#if chk.detail}
                  <span class="mono muted detail">{chk.detail}</span>
                {/if}
              </div>
              <div class="row-right">
                <span class="badge {badge(chk.status)}">{chk.status}</span>
                {#if fix}
                  <UiButton
                    size="sm"
                    variant="ghost"
                    onclick={() => {
                      onNavigate?.(fix.view, fix.section);
                      onClose();
                    }}
                  >
                    {fix.label}
                  </UiButton>
                {/if}
              </div>
            </div>
          {/each}
        </div>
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
    padding: 10px 14px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
  }
  .modal-title {
    font-family: var(--font-display);
    font-size: 1.0714rem;
    font-weight: 700;
    letter-spacing: -0.02em;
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
    padding: 12px 16px 16px;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
  }
  .body.dimmed {
    opacity: 0.6;
  }
  .storage-summary {
    font-size: 0.7857rem;
    padding-bottom: 10px;
    border-bottom: 1px solid var(--border);
  }
  .check-list {
    display: flex;
    flex-direction: column;
  }
  .row-right {
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    gap: 4px;
    flex: none;
  }
  .detail {
    font-size: 0.7857rem;
    margin-top: 2px;
    word-break: break-word;
  }
  .skel-copy {
    flex: 1;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .skel-title {
    height: 14px;
    width: 36%;
  }
  .skel-sub {
    height: 12px;
    width: 72%;
  }
  .skel-badge {
    height: 20px;
    width: 44px;
    flex: none;
  }
</style>
