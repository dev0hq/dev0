<script lang="ts">
  import { onMount } from 'svelte';
  import ConfirmModal from '../../components/ConfirmModal.svelte';
  import { coreApi } from '../../lib/coreApi';
  import { servicesApi } from '../../modules/services/api';
  import { copyText } from '../../lib/ui';
  import { sitesApi } from '../../modules/sites/api';
  import type { ShareTunnelInfo, Site, WatcherStatus } from '../../lib/types';

  interface Props {
    selected: Site;
    watchers: WatcherStatus[];
    shareTunnels: ShareTunnelInfo[];
    watcherName: string;
    watcherCmd: string;
    gitBranches: string[];
    targetBranch: string;
    worktreeName: string;
    shareProvider: string;
    onWatcherNameChange: (v: string) => void;
    onWatcherCmdChange: (v: string) => void;
    onStartWatcher: () => void;
    onTargetBranchChange: (v: string) => void;
    onWorktreeNameChange: (v: string) => void;
    onShareProviderChange: (v: string) => void;
    onStartShare: () => void;
    onRunQuickTask: (label: string, command: string, target: Site) => void;
    onConfirmMigrate: (target: Site) => void;
    onRunGitAction: (label: string, fn: () => Promise<string>) => Promise<boolean>;
    onRefresh: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    selected,
    watchers,
    shareTunnels,
    watcherName,
    watcherCmd,
    gitBranches,
    targetBranch,
    worktreeName,
    shareProvider,
    onWatcherNameChange,
    onWatcherCmdChange,
    onStartWatcher,
    onTargetBranchChange,
    onWorktreeNameChange,
    onShareProviderChange,
    onStartShare,
    onRunQuickTask,
    onConfirmMigrate,
    onRunGitAction,
    onRefresh,
    onLog,
  }: Props = $props();

  let shareProviders = $state<string[]>(['cloudflared', 'ngrok']);
  let pendingGit = $state<{ label: string; title: string; message: string; fn: () => Promise<string> } | null>(null);

  function requestGitOp(label: string, fn: () => Promise<string>, checkDirty: boolean) {
    if (checkDirty && selected.git.dirty > 0) {
      pendingGit = {
        label,
        title: `Run git ${label} with uncommitted changes?`,
        message: `${selected.domain} has ${selected.git.dirty} uncommitted change${selected.git.dirty === 1 ? '' : 's'}. Running ${label} may fail or overwrite work.`,
        fn,
      };
      return;
    }
    void onRunGitAction(label, fn);
  }

  function isSafeHttpUrl(raw: string): boolean {
    try {
      const u = new URL(raw);
      return u.protocol === 'https:' || u.protocol === 'http:';
    } catch {
      return false;
    }
  }

  async function copyUrl(url: string) {
    const ok = await copyText(url);
    onLog('share', ok ? 'ok' : 'err', ok ? `Copied ${url}` : `Failed to copy ${url}`);
  }

  onMount(async () => {
    try {
      const list = await sitesApi.listShareProviders();
      if (list.length > 0) {
        shareProviders = list;
        if (!list.includes(shareProvider)) {
          onShareProviderChange(list[0]);
        }
      }
    } catch (err) {
      onLog('share', 'warn', `Failed to load share providers: ${String(err)}`);
    }
  });
</script>

<div class="split-2">
  <section class="panel">
    <div class="panel-head">
      <span>Process watchers for {selected.name}</span>
      <span class="mono muted">Stops with dev0</span>
    </div>
    <div class="panel-body">
      <div class="inline-form" style="flex-wrap:wrap;margin-bottom:8px;">
        {#if selected.runtime === 'php'}
          <button class="btn btn-sm" type="button" onclick={() => onConfirmMigrate(selected)}>artisan migrate</button>
          <button
            class="btn btn-sm"
            type="button"
            onclick={() => onRunQuickTask('optimize:clear', 'php artisan optimize:clear', selected)}
          >
            optimize:clear
          </button>
          <button
            class="btn btn-sm"
            type="button"
            onclick={() => onRunQuickTask('composer install', 'composer install', selected)}
          >
            composer install
          </button>
        {:else if selected.runtime === 'node'}
          <button
            class="btn btn-sm"
            type="button"
            onclick={() => onRunQuickTask('npm install', 'npm install', selected)}
          >
            npm install
          </button>
        {:else if selected.runtime === 'go'}
          <button class="btn btn-sm" type="button" onclick={() => onRunQuickTask('go test', 'go test ./...', selected)}>
            go test ./...
          </button>
        {/if}
      </div>
      <div class="inline-form" style="flex-wrap:wrap;">
        <input
          type="text"
          aria-label="Watcher name"
          placeholder="Name"
          style="width:110px;"
          value={watcherName}
          oninput={(e) => onWatcherNameChange((e.currentTarget as HTMLInputElement).value)}
        />
        <input
          type="text"
          aria-label="Watcher command"
          placeholder="Command (e.g. php artisan queue:work)"
          style="flex:1;min-width:160px;"
          value={watcherCmd}
          oninput={(e) => onWatcherCmdChange((e.currentTarget as HTMLInputElement).value)}
        />
        <button class="btn btn-sm btn-primary" type="button" onclick={onStartWatcher}>Start</button>
      </div>
      {#if selected.git.isRepo}
        <div
          class="inline-form"
          style="flex-wrap:wrap;margin-top:10px;padding-top:10px;border-top:1px solid var(--border);"
        >
          <select
            value={targetBranch}
            aria-label="Git branch"
            onchange={(e) => onTargetBranchChange((e.currentTarget as HTMLSelectElement).value)}
          >
            {#each gitBranches as br (br)}
              <option value={br}>{br}</option>
            {/each}
          </select>
          <button
            class="btn btn-sm"
            type="button"
            onclick={() => requestGitOp('checkout', () => sitesApi.gitCheckout(selected.path, targetBranch), true)}
          >
            Checkout
          </button>
          <button
            class="btn btn-sm"
            type="button"
            onclick={() => requestGitOp('pull', () => sitesApi.gitPull(selected.path), true)}
          >
            Pull
          </button>
          <button
            class="btn btn-sm"
            type="button"
            onclick={() => void onRunGitAction('stash', () => sitesApi.gitStash(selected.path, 'push'))}
          >
            Stash
          </button>
          <button
            class="btn btn-sm"
            type="button"
            onclick={() => void onRunGitAction('stash pop', () => sitesApi.gitStash(selected.path, 'pop'))}
          >
            Pop
          </button>
          <input
            type="text"
            aria-label="New worktree branch name"
            placeholder="New worktree branch"
            style="width:150px;"
            value={worktreeName}
            oninput={(e) => onWorktreeNameChange((e.currentTarget as HTMLInputElement).value)}
          />
          <button
            class="btn btn-sm btn-primary"
            type="button"
            disabled={!worktreeName.trim()}
            onclick={async () => {
              const ok = await onRunGitAction('worktree', () =>
                sitesApi.gitCreateWorktree(selected.path, worktreeName.trim()),
              );
              if (ok) onWorktreeNameChange('');
            }}
          >
            + Worktree
          </button>
        </div>
      {/if}
      {#if watchers.length === 0}
        <p class="empty-hint">No active watchers for {selected.name}.</p>
      {:else}
        {#each watchers as w (w.id)}
          <div class="mini-row">
            <div class="row-main">
              <span class="mono">{w.name}: {w.command}</span>
              {#if w.pid > 0}
                <span class="mono muted meta-hint">PID {w.pid}</span>
              {/if}
              {#if w.lastError}
                <span class="err-hint">{w.lastError}</span>
              {/if}
            </div>
            <div class="actions">
              <span class="badge {w.status === 'running' ? 'ok' : w.lastError ? 'red' : 'off'}">{w.status}</span>
              {#if w.status === 'running'}
                <button
                  class="btn btn-sm"
                  type="button"
                  onclick={() =>
                    servicesApi
                      .stopWatcher(w.id)
                      .then(onRefresh)
                      .catch((err) => onLog('watchers', 'err', String(err)))}
                >
                  Stop
                </button>
              {/if}
            </div>
          </div>
        {/each}
      {/if}
    </div>
  </section>

  <section class="panel">
    <div class="panel-head">
      <span>HTTPS share tunnel</span>
      <span class="mono muted">{selected.domain}</span>
    </div>
    <div class="panel-body">
      <div class="inline-form">
        <select
          aria-label="Share tunnel provider"
          value={shareProvider}
          onchange={(e) => onShareProviderChange((e.currentTarget as HTMLSelectElement).value)}
        >
          {#each shareProviders as provider (provider)}
            <option value={provider}>{provider}</option>
          {/each}
        </select>
        <button class="btn btn-sm btn-primary" type="button" onclick={onStartShare}>Start share</button>
      </div>
      {#if shareTunnels.length === 0}
        <p class="empty-hint">No active share tunnels for {selected.domain}.</p>
      {:else}
        {#each shareTunnels as t (t.site)}
          <div class="mini-row">
            <div class="row-main">
              {#if t.publicUrl && isSafeHttpUrl(t.publicUrl)}
                <button
                  class="link-btn mono"
                  type="button"
                  title="Open {t.publicUrl}"
                  onclick={() =>
                    void coreApi.openURL(t.publicUrl).catch((err) => onLog('share', 'err', String(err)))}
                >
                  {t.publicUrl}
                </button>
              {:else}
                <span class="mono">{t.publicUrl || t.status}</span>
              {/if}
              {#if t.pid > 0}
                <span class="mono muted meta-hint">PID {t.pid}</span>
              {/if}
              {#if t.lastError}
                <span class="err-hint">{t.lastError}</span>
              {/if}
            </div>
            <div class="actions">
              {#if t.publicUrl}
                <button class="btn btn-sm" type="button" onclick={() => void copyUrl(t.publicUrl)}>Copy URL</button>
              {/if}
              <button
                class="btn btn-sm"
                type="button"
                onclick={() =>
                  sitesApi
                    .stopShareTunnel(t.site)
                    .then(onRefresh)
                    .catch((err) => onLog('share', 'err', String(err)))}
              >
                Stop
              </button>
            </div>
          </div>
        {/each}
      {/if}
    </div>
  </section>
</div>

<ConfirmModal
  open={pendingGit !== null}
  title={pendingGit?.title ?? 'Proceed with git action?'}
  message={pendingGit?.message ?? ''}
  confirmLabel="Proceed"
  danger={true}
  onCancel={() => (pendingGit = null)}
  onConfirm={() => {
    const op = pendingGit;
    pendingGit = null;
    if (op) void onRunGitAction(op.label, op.fn);
  }}
/>

<style>
  .split-2 {
    display: grid;
    grid-template-columns: 1.3fr 1fr;
    gap: 16px;
    min-width: 0;
  }
  .inline-form {
    display: flex;
    gap: var(--control-gap);
    align-items: center;
  }
  .inline-form input,
  .inline-form select {
    padding: 7px 10px;
    border-radius: 5px;
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 13px;
  }
  .mini-row {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    margin-top: var(--row-pad-y);
    padding-top: var(--row-pad-y);
    border-top: 1px solid var(--border);
    gap: var(--control-gap);
  }
  .row-main {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .meta-hint {
    font-size: 11px;
  }
  .err-hint {
    font-size: 12px;
    color: var(--red);
  }
  .empty-hint {
    margin: 12px 0 0;
    font-size: 13px;
    color: var(--muted);
  }
  .link-btn {
    color: var(--accent);
    text-align: left;
    text-decoration: underline;
    overflow-wrap: anywhere;
  }
  @media (max-width: 1220px) {
    .split-2 {
      grid-template-columns: 1fr;
    }
  }
</style>
