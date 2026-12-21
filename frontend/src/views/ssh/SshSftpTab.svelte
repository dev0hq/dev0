<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton } from '../../components/ui';
  import type { SFTPEntry, SSHHost } from '../../lib/types';
  import { fileIconKind, formatSftpSize } from './sshDrawerHelpers';

  interface Props {
    activeHost: SSHHost | null;
    sftpDir: string;
    sftpEntries: SFTPEntry[];
    sftpLoading: boolean;
    sftpError: string;
    sftpFile: string;
    sftpContent: string;
    sftpSavedContent: string;
    sftpMatchesActive: boolean;
    sftpTargetHost: SSHHost | null;
    onSftpDirChange: (v: string) => void;
    onSftpContentChange: (v: string) => void;
    onSftpUp: () => void;
    onSftpLoad: () => void;
    onSftpOpen: (entry: SFTPEntry) => void;
    onSftpSave: () => void;
  }

  let {
    activeHost,
    sftpDir,
    sftpEntries,
    sftpLoading,
    sftpError,
    sftpFile,
    sftpContent,
    sftpSavedContent,
    sftpMatchesActive,
    sftpTargetHost,
    onSftpDirChange,
    onSftpContentChange,
    onSftpUp,
    onSftpLoad,
    onSftpOpen,
    onSftpSave,
  }: Props = $props();

  const sftpDirty = $derived(Boolean(sftpFile) && sftpContent !== sftpSavedContent);
</script>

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
          <span class="muted sftp-size">{e.isDir ? '' : formatSftpSize(e.size)}</span>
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

<style>
  .wt-drawer-body {
    flex: 1;
    padding: var(--panel-pad);
    display: flex;
    flex-direction: column;
    gap: var(--control-gap);
    min-height: 0;
    overflow-y: auto;
  }
  .drawer-in {
    height: var(--input-h-sm);
    padding: 0 8px;
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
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
</style>
