<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiDialog, UiDropdownMenu, UiFormField, type UiMenuItem } from '../../components/ui';
  import { isProdEnv } from '../../lib/prodEnv';
  import type { SFTPEntry, SFTPTransferProgress, SSHHost } from '../../lib/types';
  import { fileIconKind, formatSftpSize } from './sshDrawerHelpers';
  import { formatEntryOctalMode } from './sshSftpState.svelte';
  import SshSftpTransferBar from './SshSftpTransferBar.svelte';

  type PromptKind = 'mkdir' | 'rename' | 'chmod';

  interface PromptState {
    kind: PromptKind;
    entry: SFTPEntry | null;
    value: string;
    error: string;
  }

  interface Props {
    activeHost: SSHHost | null;
    sftpDir: string;
    sftpEntries: SFTPEntry[];
    sftpLoading: boolean;
    sftpBusy?: boolean;
    sftpError: string;
    sftpTransfers?: SFTPTransferProgress[];
    sftpErrorEntry?: SFTPEntry | null;
    onSftpDirChange: (v: string) => void;
    onSftpUp: () => void;
    onSftpLoad: () => void;
    onSftpOpen: (entry: SFTPEntry) => void;
    onSftpUpload: () => void;
    onSftpDownload: (entry: SFTPEntry) => void;
    onSftpCancelTransfer?: (id: string) => void;
    onSftpDismissTransfer?: (id: string) => void;
    onSftpOpenTransferFolder?: (localPath: string) => void;
    onSftpMkdir: (name: string) => string | null;
    onSftpRename: (entry: SFTPEntry, nextName: string) => string | null;
    onSftpChmod: (entry: SFTPEntry, modeOctal: string) => string | null;
    onSftpDelete: (entry: SFTPEntry) => void;
  }

  let {
    activeHost,
    sftpDir,
    sftpEntries,
    sftpLoading,
    sftpBusy = false,
    sftpError,
    sftpTransfers = [],
    sftpErrorEntry = null,
    onSftpDirChange,
    onSftpUp,
    onSftpLoad,
    onSftpOpen,
    onSftpUpload,
    onSftpDownload,
    onSftpCancelTransfer = () => {},
    onSftpDismissTransfer = () => {},
    onSftpOpenTransferFolder = () => {},
    onSftpMkdir,
    onSftpRename,
    onSftpChmod,
    onSftpDelete,
  }: Props = $props();

  let prompt = $state<PromptState | null>(null);

  function openMkdirPrompt() {
    prompt = { kind: 'mkdir', entry: null, value: '', error: '' };
  }

  function openRenamePrompt(entry: SFTPEntry) {
    prompt = { kind: 'rename', entry, value: entry.name, error: '' };
  }

  function openChmodPrompt(entry: SFTPEntry) {
    prompt = { kind: 'chmod', entry, value: formatEntryOctalMode(entry.mode, entry.isDir), error: '' };
  }

  function submitPrompt() {
    if (!prompt) return;
    let err: string | null = null;
    if (prompt.kind === 'mkdir') {
      err = onSftpMkdir(prompt.value);
    } else if (prompt.kind === 'rename' && prompt.entry) {
      err = onSftpRename(prompt.entry, prompt.value);
    } else if (prompt.kind === 'chmod' && prompt.entry) {
      err = onSftpChmod(prompt.entry, prompt.value);
    }
    if (err) {
      prompt = { ...prompt, error: err };
      return;
    }
    prompt = null;
  }

  function entryMenuItems(entry: SFTPEntry): UiMenuItem[] {
    const items: UiMenuItem[] = [];
    if (!entry.isDir) {
      items.push({
        id: 'edit',
        label: 'Edit in CodeMirror',
        icon: 'code',
        onSelect: () => onSftpOpen(entry),
      });
      items.push({
        id: 'download',
        label: 'Download…',
        icon: 'download',
        onSelect: () => onSftpDownload(entry),
      });
      items.push({ id: 'sep-1', kind: 'separator' });
    }
    items.push(
      { id: 'rename', label: 'Rename…', icon: 'edit', onSelect: () => openRenamePrompt(entry) },
      { id: 'chmod', label: 'Chmod…', icon: 'shield', onSelect: () => openChmodPrompt(entry) },
      { id: 'sep-2', kind: 'separator' },
      { id: 'delete', label: 'Delete', icon: 'trash', danger: true, onSelect: () => onSftpDelete(entry) },
    );
    return items;
  }

  const promptTitle = $derived.by(() => {
    if (!prompt) return '';
    if (prompt.kind === 'mkdir') return 'New remote folder';
    if (prompt.kind === 'rename') return `Rename "${prompt.entry?.name ?? ''}"`;
    return `Chmod "${prompt.entry?.name ?? ''}"`;
  });

  const promptLabel = $derived.by(() => {
    if (!prompt) return '';
    if (prompt.kind === 'mkdir') return 'Folder name';
    if (prompt.kind === 'rename') return 'New name';
    return 'Octal mode (e.g. 0644, 0755)';
  });
</script>

<div class="wt-drawer-body">
  <div class="row-gap-sm">
    <UiButton
      variant="icon"
      size="sm"
      icon="arrow-up"
      ariaLabel="Parent directory"
      disabled={!activeHost || sftpBusy}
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
    <UiButton size="sm" disabled={!activeHost || sftpLoading || sftpBusy} onclick={onSftpLoad}>Go</UiButton>
  </div>

  <div class="sftp-actions">
    <UiButton size="sm" variant="ghost" icon="upload" disabled={!activeHost || sftpBusy} onclick={onSftpUpload}>
      Upload
    </UiButton>
    <UiButton size="sm" variant="ghost" icon="folder" disabled={!activeHost || sftpBusy} onclick={openMkdirPrompt}>
      New folder
    </UiButton>
    {#if isProdEnv(activeHost?.env)}
      <span class="badge err sftp-prod-tag">PROD</span>
    {/if}
  </div>

  <SshSftpTransferBar
    transfers={sftpTransfers}
    onCancel={onSftpCancelTransfer}
    onDismiss={onSftpDismissTransfer}
    onOpenFolder={onSftpOpenTransferFolder}
  />

  {#if sftpError}
    <div class="drawer-err" role="alert">
      <span class="truncate">{sftpError}</span>
      <span class="row-gap-sm">
        {#if sftpErrorEntry}
          <UiButton size="sm" variant="ghost" icon="download" onclick={() => onSftpDownload(sftpErrorEntry)}>
            Download
          </UiButton>
        {/if}
        <UiButton size="sm" variant="ghost" onclick={onSftpLoad}>Retry</UiButton>
      </span>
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
        <div class="sftp-item">
          <button
            class="sftp-row mono"
            type="button"
            disabled={sftpBusy}
            title={e.mode ? `${e.path} (${e.mode})` : e.path}
            onclick={() => onSftpOpen(e)}
          >
            <span class="sftp-name truncate">
              <span class="fi fi-{kind}"><Icon name={kind} size={14} /></span>
              <span class="truncate">{e.name}</span>
            </span>
            <span class="muted sftp-size">{e.isDir ? '' : formatSftpSize(e.size)}</span>
          </button>
          <div class="sftp-row-menu">
            {#if !e.isDir}
              <button
                class="btn-icon sm"
                type="button"
                title="Download {e.name}"
                aria-label="Download {e.name}"
                onclick={() => onSftpDownload(e)}
              >
                <Icon name="download" size={13} />
              </button>
            {/if}
            <UiDropdownMenu
              align="end"
              triggerClass="btn-icon sm"
              triggerIcon="more-horizontal"
              triggerIconSize={13}
              ariaLabel="Actions for {e.name}"
              items={entryMenuItems(e)}
            />
          </div>
        </div>
      {/each}
    {/if}
  </div>
</div>

<UiDialog open={prompt !== null} title={promptTitle} width="400px" onClose={() => (prompt = null)}>
  {#if prompt}
    <form
      class="sftp-prompt-form"
      onsubmit={(e) => {
        e.preventDefault();
        submitPrompt();
      }}
    >
      <UiFormField label={promptLabel} forId="sftp-prompt-input" error={prompt.error || undefined}>
        <input
          id="sftp-prompt-input"
          class="ui-input mono w-full"
          type="text"
          spellcheck="false"
          value={prompt.value}
          oninput={(e) => {
            if (prompt) prompt = { ...prompt, value: (e.currentTarget as HTMLInputElement).value, error: '' };
          }}
        />
      </UiFormField>
      <div class="sftp-prompt-actions">
        <UiButton size="sm" variant="ghost" onclick={() => (prompt = null)}>Cancel</UiButton>
        <UiButton type="submit" size="sm" variant="primary" disabled={!prompt.value.trim()}>Apply</UiButton>
      </div>
    </form>
  {/if}
</UiDialog>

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
  .sftp-actions {
    display: flex;
    align-items: center;
    gap: 4px;
    flex-wrap: wrap;
  }
  .sftp-prod-tag {
    margin-left: auto;
  }
  .drawer-empty {
    font-size: 0.8571rem;
    color: var(--muted);
    padding: 8px 4px;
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
    gap: 2px;
    min-height: 0;
    overflow-y: auto;
  }
  .sftp-item {
    display: flex;
    align-items: center;
    gap: 2px;
    border-radius: var(--radius-sm);
    content-visibility: auto;
    contain-intrinsic-size: 0 28px;
  }
  .sftp-item:hover,
  .sftp-item:focus-within {
    background: var(--surface-hover);
  }
  .sftp-row {
    flex: 1;
    min-width: 0;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 6px;
    padding: var(--list-row-pad);
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
    text-align: left;
    color: var(--text);
  }
  .sftp-row-menu {
    display: inline-flex;
    align-items: center;
    gap: 1px;
    flex: none;
    opacity: 0.45;
    transition: opacity 0.12s ease;
  }
  .sftp-item:hover .sftp-row-menu,
  .sftp-item:focus-within .sftp-row-menu {
    opacity: 1;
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
  .sftp-prompt-form {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .sftp-prompt-actions {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
  }
</style>
