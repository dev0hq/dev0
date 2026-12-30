<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import type { SFTPTransferProgress } from '../../lib/types';
  import {
    formatBytesCompact,
    formatTransferEta,
    formatTransferSpeed,
    isTerminalTransfer,
    summarizeTransferQueue,
  } from './sshTransferHelpers';

  interface Props {
    transfers: SFTPTransferProgress[];
    onCancel: (transferId: string) => void;
    onDismiss: (transferId: string) => void;
    onClearFinished?: () => void;
    onRetry?: (transfer: SFTPTransferProgress) => void;
    onOpenFolder: (localPath: string) => void;
  }

  let { transfers, onCancel, onDismiss, onClearFinished, onRetry, onOpenFolder }: Props = $props();

  const summary = $derived(summarizeTransferQueue(transfers));

  function statusLabel(t: SFTPTransferProgress): string {
    if (t.status === 'completed') return 'Done';
    if (t.status === 'cancelled') return 'Cancelled';
    if (t.status === 'error') return 'Failed';
    if (t.status === 'queued') return 'Queued';
    if (t.status === 'starting') return 'Starting…';
    if (t.totalBytes > 0) return `${Math.min(100, Math.round(t.percent))}%`;
    return formatBytesCompact(t.bytesDone);
  }

  function statsLine(t: SFTPTransferProgress): string {
    if (t.status === 'error' && t.error) return t.error;
    if (t.status === 'cancelled') return 'Transfer cancelled';
    const parts: string[] = [];
    if (t.totalBytes > 0) {
      parts.push(`${formatBytesCompact(t.bytesDone)} / ${formatBytesCompact(t.totalBytes)}`);
    } else if (t.bytesDone > 0) {
      parts.push(formatBytesCompact(t.bytesDone));
    }
    if (t.status === 'running') {
      const spd = formatTransferSpeed(t.bytesPerSecond);
      if (spd) parts.push(spd);
      const eta = formatTransferEta(t.bytesDone, t.totalBytes, t.bytesPerSecond);
      if (eta) parts.push(eta);
    }
    return parts.join(' · ');
  }
</script>

{#if transfers.length > 0}
  <div class="sftp-transfers" aria-label="SFTP transfer queue">
    <div class="tx-queue-head mono">
      <span>
        Queue · {summary.active} active{#if summary.queued > 0}
          · {summary.queued} queued{/if}{#if summary.terminal > 0}
          · {summary.terminal} done{/if}
      </span>
      {#if summary.terminal > 0 && onClearFinished}
        <button class="tx-clear-btn mono" type="button" onclick={onClearFinished}>Clear done</button>
      {/if}
    </div>
    {#each transfers as t (t.transferId)}
      <div class="tx-card" data-status={t.status}>
        <div class="tx-head">
          <span class="tx-lead truncate">
            <Icon name={t.direction === 'upload' ? 'upload' : 'download'} size={12} />
            <span class="mono truncate" title={t.fileName}>{t.fileName}</span>
          </span>
          <span class="tx-right">
            <span class={['tx-pct mono', t.status === 'completed' && 'is-ok', t.status === 'error' && 'is-err']}>
              {statusLabel(t)}
            </span>
            {#if !isTerminalTransfer(t.status)}
              <button
                class="btn-icon sm"
                type="button"
                title="Cancel transfer"
                aria-label="Cancel transfer {t.fileName}"
                onclick={() => onCancel(t.transferId)}
              >
                <Icon name="close" size={12} />
              </button>
            {:else}
              {#if (t.status === 'error' || t.status === 'cancelled') && onRetry}
                <button
                  class="btn-icon sm"
                  type="button"
                  title="Retry transfer"
                  aria-label="Retry transfer {t.fileName}"
                  onclick={() => onRetry(t)}
                >
                  <Icon name="refresh" size={12} />
                </button>
              {/if}
              {#if t.direction === 'download' && t.status === 'completed' && t.localPath}
                <button
                  class="btn-icon sm"
                  type="button"
                  title="Open folder"
                  aria-label="Open folder for {t.fileName}"
                  onclick={() => onOpenFolder(t.localPath)}
                >
                  <Icon name="folder" size={12} />
                </button>
              {/if}
              <button
                class="btn-icon sm"
                type="button"
                title="Dismiss"
                aria-label="Dismiss {t.fileName}"
                onclick={() => onDismiss(t.transferId)}
              >
                <Icon name="close" size={12} />
              </button>
            {/if}
          </span>
        </div>

        <div
          class="tx-track"
          role="progressbar"
          aria-label="{t.direction} progress for {t.fileName}"
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={t.totalBytes > 0 ? Math.min(100, Math.round(t.percent)) : undefined}
        >
          <div
            class={[
              'tx-fill',
              t.status === 'completed' && 'is-ok',
              t.status === 'error' && 'is-err',
              t.status === 'cancelled' && 'is-muted',
              !isTerminalTransfer(t.status) && (t.status === 'starting' || t.totalBytes === 0) && 'is-indet',
            ]}
            style:width={!isTerminalTransfer(t.status) && (t.status === 'starting' || t.totalBytes === 0)
              ? '35%'
              : `${t.totalBytes > 0 ? Math.min(100, Math.max(0, t.percent)) : t.status === 'completed' ? 100 : 0}%`}
          ></div>
        </div>

        <div class={['tx-meta mono truncate', t.status === 'error' && 'is-err']} title={statsLine(t)}>
          {statsLine(t)}
        </div>
      </div>
    {/each}
  </div>
{/if}

<style>
  .sftp-transfers {
    display: flex;
    flex-direction: column;
    gap: 6px;
    flex: none;
  }
  .tx-queue-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 6px;
    font-size: 0.7143rem;
    color: var(--muted);
  }
  .tx-clear-btn {
    border: none;
    background: transparent;
    color: var(--text-2);
    font-size: 0.7143rem;
    padding: 0;
    cursor: pointer;
  }
  .tx-clear-btn:hover {
    color: var(--text);
  }
  .tx-card {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 6px 8px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border);
    background: var(--bg-deep);
  }
  .tx-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 6px;
    min-width: 0;
  }
  .tx-lead {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    min-width: 0;
    font-size: 0.7857rem;
    color: var(--text);
  }
  .tx-right {
    display: inline-flex;
    align-items: center;
    gap: 2px;
    flex: none;
  }
  .tx-pct {
    font-size: 0.7143rem;
    color: var(--text-2);
  }
  .tx-pct.is-ok {
    color: var(--green);
  }
  .tx-pct.is-err,
  .tx-meta.is-err {
    color: var(--red);
  }
  .tx-track {
    height: 4px;
    border-radius: var(--radius-full);
    background: var(--border);
    overflow: hidden;
  }
  .tx-fill {
    height: 100%;
    border-radius: var(--radius-full);
    background: var(--accent);
    transition: width 0.12s linear;
  }
  .tx-fill.is-ok {
    background: var(--green);
  }
  .tx-fill.is-err {
    background: var(--red);
  }
  .tx-fill.is-muted {
    background: var(--muted);
  }
  .tx-fill.is-indet {
    animation: sftp-indet 1.1s ease-in-out infinite;
  }
  .tx-meta {
    font-size: 0.7143rem;
    color: var(--muted);
  }
  @keyframes sftp-indet {
    0% {
      transform: translateX(-100%);
    }
    100% {
      transform: translateX(300%);
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .tx-fill {
      transition: none;
    }
    .tx-fill.is-indet {
      animation: none;
      width: 100%;
      opacity: 0.5;
    }
  }
</style>
