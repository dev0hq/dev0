<script lang="ts">
  import { UiButton, UiDialog, UiEmptyState, UiStatusDot } from '../../components/ui';
  import type { PTYSessionInfo } from '../../modules/terminal/api';

  interface Props {
    open: boolean;
    sessions: PTYSessionInfo[];
    loading: boolean;
    error: string;
    onClose: () => void;
    onRefresh: () => void;
    onAttach: (session: PTYSessionInfo) => void;
    onKill: (sessionId: string) => void;
  }

  let { open, sessions, loading, error, onClose, onRefresh, onAttach, onKill }: Props = $props();

  function formatBytes(n: number): string {
    if (n < 1024) return `${n} B`;
    return `${(n / 1024).toFixed(1)} KiB`;
  }
</script>

<UiDialog
  {open}
  {onClose}
  title="Daemon PTY Sessions"
  description="Persistent shell sessions hosted by dev0d across reloads and windows."
  width="600px"
>
  <div class="dpty-bar">
    <span class="dpty-count">{sessions.length} session{sessions.length === 1 ? '' : 's'}</span>
    <UiButton variant="ghost" size="sm" icon="refresh" {loading} onclick={onRefresh}>Refresh</UiButton>
  </div>

  {#if error}
    <div class="dpty-err" role="alert">{error}</div>
  {/if}

  {#if sessions.length === 0 && !loading}
    <UiEmptyState icon="terminal" title="No daemon PTY sessions" />
  {:else}
    <ul class="dpty-list" aria-label="Hosted daemon PTY sessions">
      {#each sessions as s (s.id)}
        <li class="dpty-row">
          <div class="dpty-main">
            <div class="dpty-title-line">
              <UiStatusDot
                tone={s.running ? 'ok' : 'off'}
                title={s.running ? 'Running' : `Exited (${s.exitCode ?? 0})`}
              />
              <span class="dpty-id mono">{s.id}</span>
              <span class="dpty-pill">{s.shell}</span>
              {#if s.overlay}
                <span class="dpty-pill">{s.overlay}</span>
              {/if}
              {#if s.safeMode}
                <span class="dpty-pill warn">safe</span>
              {/if}
            </div>
            <div class="dpty-meta mono">
              <span>{s.workDir || '.'}</span>
              <span>{s.attachedCount} attached</span>
              <span>{formatBytes(s.scrollbackBytes)}</span>
              {#if !s.running}
                <span>exit {s.exitCode ?? 0}</span>
              {/if}
            </div>
          </div>
          <div class="dpty-acts">
            <UiButton variant="ghost" size="sm" onclick={() => onAttach(s)}>Attach</UiButton>
            <UiButton variant="danger" size="sm" onclick={() => onKill(s.id)}>Kill</UiButton>
          </div>
        </li>
      {/each}
    </ul>
  {/if}
</UiDialog>

<style>
  .dpty-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    margin-bottom: 10px;
  }
  .dpty-count {
    font-size: 0.8571rem;
    color: var(--muted);
  }
  .dpty-err {
    margin-bottom: 10px;
    padding: 8px 10px;
    border-radius: var(--radius-xs);
    background: var(--red-bg);
    color: var(--red);
    font-size: 0.8571rem;
  }
  .dpty-list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 8px;
    max-height: 360px;
    overflow-y: auto;
  }
  .dpty-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 10px 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--surface);
  }
  .dpty-main {
    min-width: 0;
    flex: 1;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .dpty-title-line {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
    flex-wrap: wrap;
  }
  .dpty-id {
    font-size: 0.8571rem;
    font-weight: 600;
    color: var(--text);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .dpty-pill {
    font-size: 0.7143rem;
    padding: 1px 6px;
    border-radius: var(--radius-xs);
    background: var(--surface-2);
    color: var(--text-2);
  }
  .dpty-pill.warn {
    background: var(--accent-bg);
    color: var(--banner-warn-fg);
  }
  .dpty-meta {
    display: flex;
    flex-wrap: wrap;
    gap: 10px;
    font-size: 0.7857rem;
    color: var(--muted);
  }
  .dpty-acts {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    flex: none;
  }
</style>
