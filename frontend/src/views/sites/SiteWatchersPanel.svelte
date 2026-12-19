<script lang="ts">
  import { backend } from '../../lib/backend';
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
    onRunGitAction: (label: string, fn: () => Promise<string>) => Promise<void>;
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
</script>

<div class="split-2">
  <section class="panel">
    <div class="panel-head">
      <span>Process watchers for {selected.name}</span>
      <span class="mono muted">Job Object managed</span>
    </div>
    <div class="panel-body">
      <div class="inline-form" style="flex-wrap:wrap;margin-bottom:8px;">
        {#if selected.runtime === 'php'}
          <button class="btn btn-sm" type="button" onclick={() => onConfirmMigrate(selected)}>artisan migrate</button>
          <button class="btn btn-sm" type="button" onclick={() => onRunQuickTask('optimize:clear', 'php artisan optimize:clear', selected)}>optimize:clear</button>
          <button class="btn btn-sm" type="button" onclick={() => onRunQuickTask('composer install', 'composer install', selected)}>composer install</button>
        {:else if selected.runtime === 'node'}
          <button class="btn btn-sm" type="button" onclick={() => onRunQuickTask('npm install', 'npm install', selected)}>npm install</button>
        {:else if selected.runtime === 'go'}
          <button class="btn btn-sm" type="button" onclick={() => onRunQuickTask('go test', 'go test ./...', selected)}>go test ./...</button>
        {/if}
      </div>
      <div class="inline-form">
        <input type="text" placeholder="Name" style="width:110px;" value={watcherName} oninput={(e) => onWatcherNameChange((e.currentTarget as HTMLInputElement).value)} />
        <input type="text" placeholder="Command (e.g. php artisan queue:work)" style="flex:1;" value={watcherCmd} oninput={(e) => onWatcherCmdChange((e.currentTarget as HTMLInputElement).value)} />
        <button class="btn btn-sm btn-primary" type="button" onclick={onStartWatcher}>Start</button>
      </div>
      {#if selected.git.isRepo}
        <div class="inline-form" style="flex-wrap:wrap;margin-top:10px;padding-top:10px;border-top:1px solid var(--border);">
          <select value={targetBranch} aria-label="Git branch" onchange={(e) => onTargetBranchChange((e.currentTarget as HTMLSelectElement).value)}>
            {#each gitBranches as br (br)}
              <option value={br}>{br}</option>
            {/each}
          </select>
          <button class="btn btn-sm" type="button" onclick={() => onRunGitAction('checkout', () => backend.gitCheckout(selected.path, targetBranch))}>Checkout</button>
          <button class="btn btn-sm" type="button" onclick={() => onRunGitAction('pull', () => backend.gitPull(selected.path))}>Pull</button>
          <button class="btn btn-sm" type="button" onclick={() => onRunGitAction('stash', () => backend.gitStash(selected.path, 'push'))}>Stash</button>
          <button class="btn btn-sm" type="button" onclick={() => onRunGitAction('stash pop', () => backend.gitStash(selected.path, 'pop'))}>Pop</button>
          <input type="text" placeholder="New worktree branch" style="width:150px;" value={worktreeName} oninput={(e) => onWorktreeNameChange((e.currentTarget as HTMLInputElement).value)} />
          <button class="btn btn-sm btn-primary" type="button" disabled={!worktreeName.trim()} onclick={() => onRunGitAction('worktree', () => backend.gitCreateWorktree(selected.path, worktreeName.trim())).then(() => onWorktreeNameChange(''))}>+ Worktree</button>
        </div>
      {/if}
      {#each watchers as w (w.id)}
        <div class="mini-row">
          <span class="mono">{w.name}: {w.command}</span>
          <div class="actions">
            <span class="badge {w.status === 'running' ? 'ok' : 'off'}">{w.status}</span>
            {#if w.status === 'running'}
              <button
                class="btn btn-sm"
                type="button"
                onclick={() => backend.stopWatcher(w.id).then(onRefresh).catch((err) => onLog('watcher', 'err', String(err)))}
              >
                Stop
              </button>
            {/if}
          </div>
        </div>
      {/each}
    </div>
  </section>

  <section class="panel">
    <div class="panel-head">
      <span>HTTPS share tunnel</span>
      <span class="mono muted">{selected.domain}</span>
    </div>
    <div class="panel-body">
      <div class="inline-form">
        <select value={shareProvider} onchange={(e) => onShareProviderChange((e.currentTarget as HTMLSelectElement).value)}>
          <option value="cloudflared">cloudflared</option>
          <option value="ngrok">ngrok</option>
        </select>
        <button class="btn btn-sm btn-primary" type="button" onclick={onStartShare}>Start share</button>
      </div>
      {#each shareTunnels as t (t.site)}
        <div class="mini-row">
          <span class="mono">{t.publicUrl || t.status}</span>
          <button
            class="btn btn-sm"
            type="button"
            onclick={() => backend.stopShareTunnel(t.site).then(onRefresh).catch((err) => onLog('share', 'err', String(err)))}
          >
            Stop
          </button>
        </div>
      {/each}
    </div>
  </section>
</div>

<style>
  .split-2 { display: grid; grid-template-columns: 1.3fr 1fr; gap: 16px; }
  .inline-form { display: flex; gap: 8px; align-items: center; }
  .inline-form input, .inline-form select {
    padding: 7px 10px; border-radius: 5px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text); font-size: 13px;
  }
  .mini-row { display: flex; justify-content: space-between; align-items: center; margin-top: 10px; padding-top: 10px; border-top: 1px solid var(--border); gap: 10px; }
  @media (max-width: 1040px) { .split-2 { grid-template-columns: 1fr; } }
</style>
