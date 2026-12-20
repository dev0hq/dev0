<script lang="ts">
  import { untrack } from 'svelte';
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiSelect, UiStatusDot, type UiSelectItem } from '../../components/ui';
  import { copyText } from '../../lib/ui';
  import type { SFTPEntry, Snippet, SSHHost, SSHTunnelStatus } from '../../lib/types';

  interface Props {
    drawerTab: 'sftp' | 'tunnels' | 'snippets';
    hosts?: SSHHost[];
    activeHost: SSHHost | null;
    sftpDir: string;
    sftpEntries: SFTPEntry[];
    sftpLoading?: boolean;
    sftpError?: string;
    sftpFile: string;
    sftpContent: string;
    sftpSavedContent?: string;
    sftpMatchesActive: boolean;
    sftpTargetHost: SSHHost | null;
    tunnels: SSHTunnelStatus[];
    tunLocal: number;
    tunRemote: string;
    snippets: Snippet[];
    snipName: string;
    snipCmd: string;
    snipEnvGuard?: string;
    connStateFor?: (hostId: string) => string;
    envBadgeClass?: (env: string) => string;
    envShort?: (env: string) => string;
    onClose: () => void;
    onSftpDirChange: (v: string) => void;
    onSftpContentChange: (v: string) => void;
    onSftpUp: () => void;
    onSftpLoad: () => void;
    onSftpOpen: (entry: SFTPEntry) => void;
    onSftpSave: () => void;
    onTunLocalChange: (v: number) => void;
    onTunRemoteChange: (v: string) => void;
    onStartTunnel: () => void;
    onStopTunnel: (id: string) => void;
    onSnipNameChange: (v: string) => void;
    onSnipCmdChange: (v: string) => void;
    onSnipEnvGuardChange?: (v: string) => void;
    onSaveSnippet: () => void;
    onRunSnippet: (cmd: string, snip: Snippet) => void;
    onDeleteSnippet: (snip: Snippet) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  const envGuardItems: UiSelectItem[] = [
    { value: 'confirm-prod', label: 'Confirm on production' },
    { value: 'none', label: 'No extra snippet guard' },
  ];

  let {
    drawerTab,
    hosts = [],
    activeHost,
    sftpDir,
    sftpEntries,
    sftpLoading = false,
    sftpError = '',
    sftpFile,
    sftpContent,
    sftpSavedContent = '',
    sftpMatchesActive,
    sftpTargetHost,
    tunnels,
    tunLocal,
    tunRemote,
    snippets,
    snipName,
    snipCmd,
    snipEnvGuard = 'confirm-prod',
    connStateFor = () => 'idle',
    envBadgeClass = () => 'ok',
    envShort = (env) => (env === 'production' ? 'prod' : env === 'staging' ? 'stg' : 'loc'),
    onClose,
    onSftpDirChange,
    onSftpContentChange,
    onSftpUp,
    onSftpLoad,
    onSftpOpen,
    onSftpSave,
    onTunLocalChange,
    onTunRemoteChange,
    onStartTunnel,
    onStopTunnel,
    onSnipNameChange,
    onSnipCmdChange,
    onSnipEnvGuardChange = () => {},
    onSaveSnippet,
    onRunSnippet,
    onDeleteSnippet,
    onLog,
  }: Props = $props();

  let tunLocalDraft = $state(untrack(() => String(tunLocal)));
  let lastTunLocal = untrack(() => tunLocal);
  $effect(() => {
    const incoming = tunLocal;
    untrack(() => {
      if (incoming !== lastTunLocal) {
        lastTunLocal = incoming;
        tunLocalDraft = String(incoming);
      }
    });
  });

  const parsedTunPort = $derived.by(() => {
    const clean = tunLocalDraft.trim();
    if (!/^\d+$/.test(clean)) return null;
    const n = Number(clean);
    if (!Number.isInteger(n) || n < 1 || n > 65535) return null;
    return n;
  });

  const tunnelValidationError = $derived.by(() => {
    if (!activeHost) return 'Select or connect a host first.';
    if (parsedTunPort === null) return 'Local port must be 1–65535.';
    if (!tunRemote.trim()) return 'Enter a remote host:port target.';
    return '';
  });

  const sftpDirty = $derived(Boolean(sftpFile) && sftpContent !== sftpSavedContent);

  function connTone(state: string): 'ok' | 'warn' | 'err' | 'idle' {
    if (state === 'connected') return 'ok';
    if (state === 'connecting') return 'warn';
    if (state === 'error') return 'err';
    return 'idle';
  }

  function hostForId(id: string): SSHHost | null {
    return hosts.find((h) => h.id === id) ?? null;
  }

  function handleTunnelPortInput(val: string) {
    tunLocalDraft = val;
    const clean = val.trim();
    if (/^\d+$/.test(clean)) {
      const n = Number(clean);
      if (Number.isInteger(n) && n >= 1 && n <= 65535) {
        onTunLocalChange(n);
      }
    }
  }

  function handleTunnelSubmit(e: SubmitEvent) {
    e.preventDefault();
    if (tunnelValidationError || parsedTunPort === null) return;
    onTunLocalChange(parsedTunPort);
    onStartTunnel();
  }

  function handleSnippetSubmit(e: SubmitEvent) {
    e.preventDefault();
    if (!snipName.trim() || !snipCmd.trim()) return;
    onSaveSnippet();
  }

  async function copyTunnelAddr(addr: string) {
    const ok = await copyText(addr);
    onLog('ssh', ok ? 'ok' : 'warn', ok ? `Copied ${addr}` : 'Clipboard write failed');
  }

  const SETTINGS_EXTS = new Set(['json', 'yaml', 'yml', 'toml', 'xml', 'ini', 'conf', 'cfg', 'env']);
  const CODE_EXTS = new Set([
    'php',
    'js',
    'mjs',
    'ts',
    'jsx',
    'tsx',
    'go',
    'py',
    'rb',
    'rs',
    'sh',
    'bash',
    'zsh',
    'html',
    'css',
    'scss',
    'svelte',
    'vue',
    'c',
    'h',
    'java',
  ]);
  const DB_EXTS = new Set(['sql', 'db', 'sqlite', 'sqlite3']);
  const IMAGE_EXTS = new Set(['png', 'jpg', 'jpeg', 'gif', 'svg', 'webp', 'ico', 'bmp']);
  const ARCHIVE_EXTS = new Set(['zip', 'tar', 'gz', 'tgz', 'bz2', 'xz', '7z', 'rar']);
  const DOC_EXTS = new Set(['md', 'txt', 'log', 'csv', 'pdf']);

  function fileIconKind(
    entry: SFTPEntry,
  ): 'folder' | 'code' | 'settings' | 'database' | 'image' | 'archive' | 'doc' | 'file' {
    if (entry.isDir) return 'folder';
    const lower = entry.name.toLowerCase();
    const dot = lower.lastIndexOf('.');
    const ext = dot >= 0 ? lower.slice(dot + 1) : '';
    if (lower.startsWith('.env') || lower === '.htaccess' || lower === '.gitignore' || SETTINGS_EXTS.has(ext)) {
      return 'settings';
    }
    if (CODE_EXTS.has(ext)) return 'code';
    if (DB_EXTS.has(ext)) return 'database';
    if (IMAGE_EXTS.has(ext)) return 'image';
    if (ARCHIVE_EXTS.has(ext)) return 'archive';
    if (DOC_EXTS.has(ext)) return 'doc';
    return 'file';
  }

  function formatSize(bytes: number): string {
    if (bytes >= 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
    if (bytes >= 1024) return `${(bytes / 1024).toFixed(1)} KB`;
    return `${bytes} B`;
  }
</script>

<aside class="wt-drawer" aria-label="SSH inspector drawer">
  <div class="wt-drawer-head">
    <strong class="drawer-title">{drawerTab}</strong>
    <UiButton variant="icon" size="sm" icon="close" ariaLabel="Close drawer" onclick={onClose} />
  </div>

  {#if drawerTab === 'sftp'}
    <div class="wt-drawer-body">
      <div class="row-gap-sm">
        <UiButton
          variant="icon"
          size="sm"
          icon="arrow-up"
          ariaLabel="Parent directory"
          disabled={!activeHost}
          onclick={onSftpUp}
        />
        <input
          class="ui-input mono flex-1 drawer-in"
          type="text"
          spellcheck="false"
          aria-label="Remote SFTP directory path"
          value={sftpDir}
          oninput={(e) => onSftpDirChange((e.currentTarget as HTMLInputElement).value)}
          onkeydown={(e) => {
            if (e.key === 'Enter') onSftpLoad();
          }}
        />
        <UiButton size="sm" disabled={!activeHost || sftpLoading} onclick={onSftpLoad}>Go</UiButton>
      </div>

      {#if sftpError}
        <div class="drawer-err" role="alert">
          <span class="truncate">{sftpError}</span>
          <UiButton size="sm" variant="ghost" onclick={onSftpLoad}>Retry</UiButton>
        </div>
      {/if}

      <div class="sftp-list">
        {#if !activeHost}
          <div class="drawer-empty">Select or connect a host to browse files.</div>
        {:else if sftpLoading}
          <div class="skel-stack" aria-label="Loading remote directory">
            <div class="skel skel-sftp"></div>
            <div class="skel skel-sftp"></div>
            <div class="skel skel-sftp"></div>
            <div class="skel skel-sftp"></div>
          </div>
        {:else if sftpEntries.length === 0 && !sftpError}
          <div class="drawer-empty">Directory is empty.</div>
        {:else}
          {#each sftpEntries as e (e.path)}
            {@const kind = fileIconKind(e)}
            <button class="sftp-row mono" type="button" onclick={() => onSftpOpen(e)}>
              <span class="sftp-name truncate">
                <span class="fi fi-{kind}"><Icon name={kind} size={14} /></span>
                <span class="truncate">{e.name}</span>
              </span>
              <span class="muted sftp-size">{e.isDir ? '' : formatSize(e.size)}</span>
            </button>
          {/each}
        {/if}
      </div>

      {#if sftpFile}
        <div class="sftp-edit">
          <div class="row-between">
            <span class="sftp-file-meta truncate">
              {#if sftpDirty}
                <span class="dirty-dot" title="Unsaved changes" aria-label="Unsaved changes"></span>
              {/if}
              <span class="mono sftp-file-path truncate">{sftpFile}</span>
            </span>
            <UiButton size="sm" variant="primary" disabled={!sftpMatchesActive} onclick={onSftpSave}>
              Save{sftpTargetHost ? ` (${sftpTargetHost.label})` : ''}
            </UiButton>
          </div>
          {#if !sftpMatchesActive}
            <div class="drawer-hint">
              Switch back to {sftpTargetHost ? sftpTargetHost.label : 'the original host'} to save changes.
            </div>
          {/if}
          <textarea
            class="mono sftp-ta"
            spellcheck="false"
            aria-label="Remote file editor for {sftpFile}"
            value={sftpContent}
            oninput={(e) => onSftpContentChange((e.currentTarget as HTMLTextAreaElement).value)}></textarea>
        </div>
      {/if}
    </div>
  {:else if drawerTab === 'tunnels'}
    <div class="wt-drawer-body">
      {#if activeHost}
        {@const activeConn = connStateFor(activeHost.id)}
        <div class="host-ctx">
          <UiStatusDot tone={connTone(activeConn)} title={activeConn} />
          <strong class="truncate">{activeHost.label}</strong>
          <span class="env-pill {envBadgeClass(activeHost.env)}">{envShort(activeHost.env)}</span>
        </div>
      {:else}
        <div class="drawer-empty">Select or connect a host to start a port forward.</div>
      {/if}

      <form class="drawer-form" onsubmit={handleTunnelSubmit}>
        <div class="row-gap-sm">
          <input
            class="ui-input mono drawer-in port-in"
            type="text"
            inputmode="numeric"
            aria-label="Local forward port (1–65535)"
            placeholder="15432"
            value={tunLocalDraft}
            aria-invalid={parsedTunPort === null}
            oninput={(e) => handleTunnelPortInput((e.currentTarget as HTMLInputElement).value)}
          />
          <input
            class="ui-input mono flex-1 drawer-in"
            type="text"
            spellcheck="false"
            aria-label="Remote target address (host:port)"
            placeholder="127.0.0.1:5432"
            value={tunRemote}
            oninput={(e) => onTunRemoteChange((e.currentTarget as HTMLInputElement).value)}
          />
        </div>
        {#if tunnelValidationError && activeHost}
          <div class="drawer-hint text-err">{tunnelValidationError}</div>
        {/if}
        <UiButton size="sm" variant="primary" type="submit" disabled={Boolean(tunnelValidationError)}>
          Start forward
        </UiButton>
      </form>

      <div class="sftp-list">
        {#if tunnels.length === 0}
          <div class="drawer-empty">No active port forwards.</div>
        {:else}
          {#each tunnels as t (t.id)}
            {@const th = hostForId(t.hostId)}
            <div class="list-row drawer-item">
              <div class="list-row-main">
                <div class="tun-head">
                  <UiStatusDot tone={t.active ? 'ok' : 'off'} title={t.active ? 'active' : 'inactive'} />
                  <strong class="truncate">{th ? th.label : t.hostId}</strong>
                  {#if th}
                    <span class="env-pill {envBadgeClass(th.env)}">{envShort(th.env)}</span>
                  {/if}
                </div>
                <div class="mono item-sub truncate">{t.localAddr} → {t.remoteAddr}</div>
              </div>
              <div class="row-hover-actions">
                <button
                  class="btn-icon sm"
                  type="button"
                  title="Copy local address"
                  aria-label="Copy {t.localAddr}"
                  onclick={() => void copyTunnelAddr(t.localAddr)}
                >
                  <Icon name="copy" size={12} />
                </button>
                <button
                  class="btn-icon sm danger"
                  type="button"
                  title="Stop tunnel"
                  aria-label="Stop tunnel {t.localAddr}"
                  onclick={() => onStopTunnel(t.id)}
                >
                  <Icon name="stop" size={12} />
                </button>
              </div>
            </div>
          {/each}
        {/if}
      </div>
    </div>
  {:else}
    <div class="wt-drawer-body">
      <form class="drawer-form" onsubmit={handleSnippetSubmit}>
        <input
          class="ui-input drawer-in"
          type="text"
          aria-label="Snippet name"
          placeholder="Snippet name"
          value={snipName}
          oninput={(e) => onSnipNameChange((e.currentTarget as HTMLInputElement).value)}
        />
        <input
          class="ui-input mono drawer-in"
          type="text"
          spellcheck="false"
          aria-label="Snippet command"
          placeholder="Command"
          value={snipCmd}
          oninput={(e) => onSnipCmdChange((e.currentTarget as HTMLInputElement).value)}
        />
        <UiSelect
          compact
          fullWidth
          ariaLabel="Production safety guard"
          items={envGuardItems}
          value={snipEnvGuard}
          onValueChange={onSnipEnvGuardChange}
        />
        <UiButton size="sm" variant="primary" type="submit" disabled={!snipName.trim() || !snipCmd.trim()}>
          Add snippet
        </UiButton>
      </form>

      <div class="sftp-list">
        {#if snippets.length === 0}
          <div class="drawer-empty">No snippets saved yet.</div>
        {:else}
          {#each snippets as s (s.id)}
            <div class="list-row drawer-item">
              <div class="list-row-main">
                <div class="tun-head">
                  <strong class="truncate">{s.name}</strong>
                  {#if s.envGuard === 'confirm-prod'}
                    <span class="env-pill warn">prod-guard</span>
                  {/if}
                </div>
                <div class="mono muted item-sub truncate">{s.command}</div>
              </div>
              <div class="row-hover-actions">
                <button
                  class="btn-icon sm"
                  type="button"
                  title="Run snippet"
                  aria-label="Run {s.name}"
                  disabled={!activeHost}
                  onclick={() => onRunSnippet(s.command, s)}
                >
                  <Icon name="play" size={12} />
                </button>
                <button
                  class="btn-icon sm danger"
                  type="button"
                  title="Delete snippet"
                  aria-label="Delete {s.name}"
                  onclick={() => onDeleteSnippet(s)}
                >
                  <Icon name="trash" size={12} />
                </button>
              </div>
            </div>
          {/each}
        {/if}
      </div>
    </div>
  {/if}
</aside>

<style>
  .wt-drawer {
    width: 290px;
    flex: none;
    border-left: 1px solid var(--border);
    background: var(--bg-ctx);
    display: flex;
    flex-direction: column;
    min-height: 0;
  }
  .wt-drawer-head {
    height: 34px;
    padding: 0 8px 0 12px;
    border-bottom: 1px solid var(--border);
    display: flex;
    align-items: center;
    justify-content: space-between;
    background: var(--bg-ctx);
    flex: none;
  }
  .drawer-title {
    text-transform: uppercase;
    font-size: 0.7857rem;
    letter-spacing: 0.06em;
  }
  .wt-drawer-body {
    flex: 1;
    padding: var(--panel-pad);
    display: flex;
    flex-direction: column;
    gap: var(--control-gap);
    min-height: 0;
    overflow-y: auto;
  }
  .drawer-form {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .drawer-in {
    height: var(--input-h-sm);
    padding: 0 8px;
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
  }
  .port-in {
    width: 76px;
    flex: none;
  }
  .host-ctx {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 0.8571rem;
    padding: 6px 8px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border);
    background: var(--surface);
  }
  .tun-head {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 0.8571rem;
    min-width: 0;
  }
  .item-sub {
    font-size: 0.7857rem;
  }
  .dirty-dot {
    width: 7px;
    height: 7px;
    border-radius: var(--radius-full);
    background: var(--accent);
    flex: none;
  }
  .sftp-file-meta {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    min-width: 0;
  }
  .sftp-file-path {
    font-size: 0.8571rem;
  }
  .env-pill {
    font-family: var(--font-mono);
    font-size: 0.7857rem;
    padding: 0 4px;
    border-radius: var(--radius-xs);
    text-transform: uppercase;
    margin-left: auto;
    flex: none;
  }
  .env-pill.red {
    background: var(--red-bg);
    color: var(--red);
  }
  .env-pill.warn {
    background: var(--accent-bg);
    color: var(--accent);
  }
  .env-pill.ok {
    background: var(--teal-bg);
    color: var(--teal);
  }
  .drawer-empty {
    font-size: 0.8571rem;
    color: var(--muted);
    padding: 8px 4px;
  }
  .drawer-hint {
    font-size: 0.7857rem;
    color: var(--muted);
  }
  .drawer-err {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 6px;
    padding: 6px 8px;
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
    color: var(--red);
    background: var(--red-bg);
    border: 1px solid var(--red-border);
  }
  .skel-stack {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .skel-sftp {
    height: 24px;
    width: 100%;
  }
  .sftp-list {
    flex: 1;
    display: flex;
    flex-direction: column;
    min-height: 0;
    overflow-y: auto;
  }
  .sftp-row {
    width: 100%;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 6px;
    padding: var(--list-row-pad);
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
    text-align: left;
    color: var(--text);
    content-visibility: auto;
    contain-intrinsic-size: 0 28px;
  }
  .sftp-row:hover {
    background: var(--surface-hover);
  }
  .sftp-name {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  .sftp-size {
    font-size: 0.7857rem;
    flex: none;
  }
  .fi {
    display: inline-flex;
    flex: none;
    color: var(--text-2);
  }
  .fi-folder {
    color: var(--accent);
  }
  .fi-code {
    color: var(--teal);
  }
  .sftp-edit {
    display: flex;
    flex-direction: column;
    gap: 6px;
    border-top: 1px solid var(--border);
    padding-top: 8px;
  }
  .sftp-ta {
    width: 100%;
    min-height: 120px;
    padding: 6px 8px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-strong);
    background: var(--term-bg);
    color: var(--term-fg);
    font-size: 0.8571rem;
    resize: vertical;
  }
  .drawer-item {
    padding: 8px 6px;
  }
  @media (max-width: 980px) {
    .wt-drawer {
      position: absolute;
      top: 0;
      right: 0;
      bottom: 0;
      z-index: var(--z-popover);
      width: min(300px, 88vw);
      box-shadow: var(--shadow-lg);
    }
  }
</style>
