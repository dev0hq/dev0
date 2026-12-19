<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { copyText } from '../../lib/ui';
  import type { SFTPEntry, Snippet, SSHHost, SSHTunnelStatus } from '../../lib/types';

  interface Props {
    drawerTab: 'sftp' | 'tunnels' | 'snippets';
    activeHost: SSHHost | null;
    sftpDir: string;
    sftpEntries: SFTPEntry[];
    sftpFile: string;
    sftpContent: string;
    sftpMatchesActive: boolean;
    sftpTargetHost: SSHHost | null;
    tunnels: SSHTunnelStatus[];
    tunLocal: number;
    tunRemote: string;
    snippets: Snippet[];
    snipName: string;
    snipCmd: string;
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
    onSaveSnippet: () => void;
    onRunSnippet: (cmd: string, snip: Snippet) => void;
    onDeleteSnippet: (snip: Snippet) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    drawerTab,
    activeHost,
    sftpDir,
    sftpEntries,
    sftpFile,
    sftpContent,
    sftpMatchesActive,
    sftpTargetHost,
    tunnels,
    tunLocal,
    tunRemote,
    snippets,
    snipName,
    snipCmd,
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
    onSaveSnippet,
    onRunSnippet,
    onDeleteSnippet,
    onLog,
  }: Props = $props();

  function fileIconKind(entry: SFTPEntry): 'folder' | 'code' | 'settings' | 'database' | 'image' | 'archive' | 'doc' | 'file' {
    if (entry.isDir) return 'folder';
    const lower = entry.name.toLowerCase();
    const dot = lower.lastIndexOf('.');
    const ext = dot >= 0 ? lower.slice(dot + 1) : '';
    if (lower.startsWith('.env') || lower === '.htaccess' || lower === '.gitignore' || ['json', 'yaml', 'yml', 'toml', 'xml', 'ini', 'conf', 'cfg', 'env'].includes(ext)) {
      return 'settings';
    }
    if (['php', 'js', 'mjs', 'ts', 'jsx', 'tsx', 'go', 'py', 'rb', 'rs', 'sh', 'bash', 'zsh', 'html', 'css', 'scss', 'svelte', 'vue', 'c', 'h', 'java'].includes(ext)) {
      return 'code';
    }
    if (['sql', 'db', 'sqlite', 'sqlite3'].includes(ext)) return 'database';
    if (['png', 'jpg', 'jpeg', 'gif', 'svg', 'webp', 'ico', 'bmp'].includes(ext)) return 'image';
    if (['zip', 'tar', 'gz', 'tgz', 'bz2', 'xz', '7z', 'rar'].includes(ext)) return 'archive';
    if (['md', 'txt', 'log', 'csv', 'pdf'].includes(ext)) return 'doc';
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
    <strong style="text-transform:uppercase;font-size:11px;letter-spacing:0.06em;">{drawerTab}</strong>
    <button class="ico-btn" type="button" aria-label="Close drawer" onclick={onClose}><Icon name="close" size={13} /></button>
  </div>
  {#if drawerTab === 'sftp'}
    <div class="wt-drawer-body">
      <div class="inline">
        <button class="btn btn-sm" type="button" aria-label="Parent directory" onclick={onSftpUp}><Icon name="arrow-up" size={13} /></button>
        <input
          class="mono"
          style="flex:1;min-width:0;"
          value={sftpDir}
          oninput={(e) => onSftpDirChange((e.currentTarget as HTMLInputElement).value)}
          onkeydown={(e) => { if (e.key === 'Enter') onSftpLoad(); }}
        />
        <button class="btn btn-sm" type="button" onclick={onSftpLoad}>Go</button>
      </div>
      <div class="sftp-list">
        {#if !activeHost}
          <div class="muted" style="font-size:12px;">Select or connect a host to browse files.</div>
        {:else}
          {#each sftpEntries as e (e.path)}
            {@const kind = fileIconKind(e)}
            <button class="sftp-row mono" type="button" onclick={() => onSftpOpen(e)}>
              <span class="sftp-name trunc">
                <span class="fi fi-{kind}"><Icon name={kind} size={14} /></span>
                <span class="trunc">{e.name}</span>
              </span>
              <span class="muted sftp-size">{e.isDir ? '' : formatSize(e.size)}</span>
            </button>
          {/each}
        {/if}
      </div>
      {#if sftpFile}
        <div class="sftp-edit">
          <div class="inline" style="justify-content:space-between;">
            <span class="mono trunc" style="font-size:12px;">{sftpFile}</span>
            <button class="btn btn-sm btn-primary" type="button" disabled={!sftpMatchesActive} onclick={onSftpSave}>
              Save{sftpTargetHost ? ` (${sftpTargetHost.label})` : ''}
            </button>
          </div>
          <textarea
            class="mono sftp-ta"
            value={sftpContent}
            oninput={(e) => onSftpContentChange((e.currentTarget as HTMLTextAreaElement).value)}
          ></textarea>
        </div>
      {/if}
    </div>
  {:else if drawerTab === 'tunnels'}
    <div class="wt-drawer-body">
      <div class="inline">
        <input type="number" style="width:74px;" value={tunLocal} oninput={(e) => onTunLocalChange(Number((e.currentTarget as HTMLInputElement).value))} />
        <input placeholder="127.0.0.1:5432" style="flex:1;min-width:0;" value={tunRemote} oninput={(e) => onTunRemoteChange((e.currentTarget as HTMLInputElement).value)} />
      </div>
      <button class="btn btn-sm btn-primary" type="button" disabled={!activeHost} onclick={onStartTunnel}>Start forward</button>
      <div class="sftp-list">
        {#each tunnels as t (t.id)}
          <div class="tun-card">
            <div class="mono" style="font-size:12px;">{t.localAddr} → {t.remoteAddr}</div>
            <div class="actions" style="margin-top:4px;">
              <button class="btn btn-sm" type="button" onclick={() => copyText(t.localAddr).then(() => onLog('ssh', 'ok', `Copied ${t.localAddr}`))}>Copy</button>
              <button class="btn btn-sm" type="button" onclick={() => onStopTunnel(t.id)}>Stop</button>
            </div>
          </div>
        {/each}
      </div>
    </div>
  {:else}
    <div class="wt-drawer-body">
      <input placeholder="Snippet name" value={snipName} oninput={(e) => onSnipNameChange((e.currentTarget as HTMLInputElement).value)} />
      <input class="mono" placeholder="Command" value={snipCmd} oninput={(e) => onSnipCmdChange((e.currentTarget as HTMLInputElement).value)} />
      <button class="btn btn-sm btn-primary" type="button" onclick={onSaveSnippet}>Add snippet</button>
      <div class="sftp-list">
        {#each snippets as s (s.id)}
          <div class="tun-card">
            <strong>{s.name}</strong>
            <div class="mono muted trunc" style="font-size:12px;">{s.command}</div>
            <div class="actions" style="margin-top:4px;">
              <button class="btn btn-sm btn-primary" type="button" disabled={!activeHost} onclick={() => onRunSnippet(s.command, s)}>Run</button>
              <button class="btn btn-sm" type="button" onclick={() => onDeleteSnippet(s)}>Delete</button>
            </div>
          </div>
        {/each}
      </div>
    </div>
  {/if}
</aside>

<style>
  .wt-drawer { width: 290px; border-left: 1px solid var(--border); background: var(--bg-deep); display: flex; flex-direction: column; min-height: 0; }
  .wt-drawer-head { height: 34px; padding: 0 10px; border-bottom: 1px solid var(--border); display: flex; align-items: center; justify-content: space-between; background: var(--bg-ctx); }
  .wt-drawer-body { flex: 1; padding: 10px; display: flex; flex-direction: column; gap: 8px; min-height: 0; overflow-y: auto; }
  .wt-drawer-body input { height: 28px; padding: 0 8px; border-radius: 4px; border: 1px solid var(--border-strong); background: var(--surface); color: var(--text); font-size: 12px; }
  .sftp-list { flex: 1; display: flex; flex-direction: column; gap: 3px; min-height: 0; overflow-y: auto; }
  .sftp-row { width: 100%; display: flex; justify-content: space-between; align-items: center; gap: 6px; padding: 5px 6px; border-radius: 4px; font-size: 12px; text-align: left; color: var(--text); }
  .sftp-row:hover { background: var(--surface); }
  .sftp-name { display: inline-flex; align-items: center; gap: 6px; min-width: 0; }
  .sftp-size { font-size: 11px; flex: none; }
  .fi { display: inline-flex; flex: none; color: var(--text-2); }
  .fi-folder { color: var(--accent); }
  .fi-code { color: var(--teal); }
  .sftp-edit { display: flex; flex-direction: column; gap: 6px; border-top: 1px solid var(--border); padding-top: 8px; }
  .sftp-ta { width: 100%; min-height: 120px; padding: 6px 8px; border-radius: 4px; border: 1px solid var(--border-strong); background: var(--term-bg); color: var(--term-fg); font-size: 12px; resize: vertical; }
  .tun-card { padding: 8px; border-radius: 5px; border: 1px solid var(--border); background: var(--surface); display: flex; flex-direction: column; gap: 3px; }
  .ico-btn { width: 22px; height: 22px; display: grid; place-items: center; border-radius: 4px; color: var(--text-2); }
  .ico-btn:hover { background: var(--surface-2); color: var(--text); }
  .inline { display: flex; gap: 6px; align-items: center; }
  .trunc { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  @media (max-width: 980px) { .wt-drawer { width: 230px; } }
</style>
