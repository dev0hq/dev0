import { coreApi } from '../../lib/coreApi';
import { isProdEnv } from '../../lib/prodEnv';
import { sshApi } from '../../modules/ssh/api';
import type { SFTPEntry, SFTPTransferProgress, SSHHost } from '../../lib/types';
import type { ConfirmState } from './sshHelpers';
import {
  clearTerminalTransfers,
  parentLocalDir,
  sanitizeDownloadName,
  toggleSelectedPath,
  upsertSftpTransfer,
} from './sshTransferHelpers';

export interface SftpControllerDeps {
  getActiveHost: () => SSHHost | null;
  onHostKeyChanged: (msg: string) => void;
  onConfirm: (state: ConfirmState) => void;
  onLog: (source: string, level: string, message: string) => void;
}

export function joinRemotePath(dir: string, name: string): string {
  const cleanName = name.trim().replace(/^\/+/, '');
  const cleanDir = dir.trim();
  if (!cleanDir || cleanDir === '.') return cleanName;
  if (cleanDir === '/') return `/${cleanName}`;
  return `${cleanDir.replace(/\/+$/, '')}/${cleanName}`;
}

export function parentRemoteDir(path: string): string {
  const trimmed = path.replace(/\/+$/, '');
  const idx = trimmed.lastIndexOf('/');
  if (idx < 0) return '.';
  if (idx === 0) return '/';
  return trimmed.slice(0, idx);
}

export function basenameLocalPath(localPath: string): string {
  const parts = localPath.replace(/[/\\]+$/, '').split(/[/\\]/);
  return parts[parts.length - 1] ?? '';
}

export function joinLocalPath(dir: string, name: string): string {
  const sep = dir.includes('\\') ? '\\' : '/';
  const cleanDir = dir.replace(/[/\\]+$/, '');
  return `${cleanDir}${sep}${name}`;
}

export function parseOctalMode(raw: string): number | null {
  const trimmed = raw.trim();
  if (!/^[0-7]{3,4}$/.test(trimmed)) return null;
  const parsed = Number.parseInt(trimmed, 8);
  return Number.isFinite(parsed) && parsed >= 0 && parsed <= 0o7777 ? parsed : null;
}

export function formatEntryOctalMode(modeStr: string, isDir: boolean): string {
  if (/^[0-7]{3,4}$/.test(modeStr.trim())) return modeStr.trim();
  const perms = modeStr.trim().slice(-9);
  if (perms.length === 9 && /^[rwxstST-]+$/.test(perms)) {
    const triad = (s: string) =>
      (s[0] === 'r' ? 4 : 0) + (s[1] === 'w' ? 2 : 0) + (s[2] === 'x' || s[2] === 's' || s[2] === 't' ? 1 : 0);
    return `0${triad(perms.slice(0, 3))}${triad(perms.slice(3, 6))}${triad(perms.slice(6, 9))}`;
  }
  return isDir ? '0755' : '0644';
}

export function createSftpState(deps: SftpControllerDeps) {
  let hostId = $state('');
  let dir = $state('.');
  let entries = $state.raw<SFTPEntry[]>([]);
  let loading = $state(false);
  let busy = $state(false);
  let error = $state('');
  let file = $state('');
  let content = $state('');
  let editModalOpen = $state(false);
  let editMtime = $state(0);
  let transfers = $state.raw<SFTPTransferProgress[]>([]);
  let selectedPaths = $state.raw<string[]>([]);
  let errorDownloadEntry = $state<SFTPEntry | null>(null);
  let seq = 0;
  let txSeq = 0;
  let lastSyncedHostId = '';
  let cancelledQueuedIds = new Set<string>();

  function resetForHostChange(curId: string, isSftpOpen: boolean) {
    if (hostId && curId !== hostId) {
      seq++;
      hostId = '';
      dir = '.';
      entries = [];
      selectedPaths = [];
      error = '';
      errorDownloadEntry = null;
      file = '';
      content = '';
      editModalOpen = false;
      transfers = [];
      cancelledQueuedIds = new Set();
    }
    if (isSftpOpen && curId && curId !== lastSyncedHostId) {
      lastSyncedHostId = curId;
      dir = '.';
      void load();
    } else if (!isSftpOpen || !curId) {
      lastSyncedHostId = '';
    }
  }

  function handleTransferProgress(ev: SFTPTransferProgress) {
    const activeId = deps.getActiveHost()?.id ?? '';
    if (!ev || !ev.transferId) return;
    if (activeId && ev.hostId && ev.hostId !== activeId) return;
    transfers = upsertSftpTransfer(transfers, ev);
  }

  function dismissTransfer(transferId: string) {
    transfers = transfers.filter((t) => t.transferId !== transferId);
  }

  function clearFinishedTransfers() {
    transfers = clearTerminalTransfers(transfers);
  }

  function cancelTransfer(transferId: string) {
    const target = transfers.find((t) => t.transferId === transferId);
    if (target?.status === 'queued') {
      cancelledQueuedIds.add(transferId);
      transfers = upsertSftpTransfer(transfers, { ...target, status: 'cancelled' });
      return;
    }
    void sshApi.cancelSftpTransfer(transferId).catch((err) => deps.onLog('sftp', 'warn', String(err)));
  }

  function toggleSelectEntry(path: string) {
    selectedPaths = toggleSelectedPath(selectedPaths, path);
  }

  function selectAllFiles() {
    const filePaths = entries.filter((e) => !e.isDir).map((e) => e.path);
    selectedPaths = selectedPaths.length === filePaths.length ? [] : filePaths;
  }

  function clearSelection() {
    selectedPaths = [];
  }

  function openTransferFolder(localPath: string) {
    const folder = parentLocalDir(localPath);
    if (!folder) return;
    void coreApi.openAbsoluteDir(folder).catch((err) => deps.onLog('sftp', 'err', String(err)));
  }

  async function load() {
    const activeHost = deps.getActiveHost();
    if (!activeHost) return;
    const targetHostId = activeHost.id;
    const targetDir = dir;
    const mySeq = ++seq;
    loading = true;
    error = '';
    errorDownloadEntry = null;
    try {
      const list = await sshApi.sftpList(targetHostId, targetDir);
      if (mySeq !== seq || deps.getActiveHost()?.id !== targetHostId) return;
      if (hostId !== targetHostId) {
        file = '';
        content = '';
        editModalOpen = false;
      }
      hostId = targetHostId;
      selectedPaths = [];
      entries = [...list].sort((a, b) => {
        if (a.isDir !== b.isDir) return a.isDir ? -1 : 1;
        return a.name.localeCompare(b.name);
      });
    } catch (err) {
      if (mySeq !== seq) return;
      const msg = String(err);
      error = msg;
      deps.onHostKeyChanged(msg);
      deps.onLog('sftp', 'err', msg);
    } finally {
      if (mySeq === seq) loading = false;
    }
  }

  async function up() {
    if (dir === '.' || dir === '/') return;
    const parts = dir.replace(/\/+$/, '').split('/');
    parts.pop();
    dir = parts.join('/') || (dir.startsWith('/') ? '/' : '.');
    await load();
  }

  async function openEntry(entry: SFTPEntry) {
    const activeHost = deps.getActiveHost();
    if (!activeHost) return;
    const targetHostId = activeHost.id;
    if (entry.isDir) {
      dir = entry.path;
      await load();
      return;
    }
    const mySeq = ++seq;
    error = '';
    errorDownloadEntry = null;
    try {
      const txt = await sshApi.sftpReadText(targetHostId, entry.path);
      if (mySeq !== seq || deps.getActiveHost()?.id !== targetHostId) return;
      hostId = targetHostId;
      file = entry.path;
      content = txt.content;
      editMtime = txt.modTimeUnix;
      editModalOpen = true;
    } catch (err) {
      if (mySeq !== seq) return;
      const msg = String(err);
      error = msg;
      if (/binary|limit/i.test(msg)) {
        errorDownloadEntry = entry;
      }
      deps.onLog('sftp', 'err', msg);
    }
  }

  function runWithProdGuard(
    host: SSHHost,
    opts: { title: string; message: string; detail: string; confirmLabel: string; alwaysConfirm?: boolean },
    fn: () => Promise<void>,
  ) {
    const execute = async () => {
      busy = true;
      error = '';
      try {
        await fn();
      } catch (err) {
        const msg = String(err);
        error = msg;
        deps.onHostKeyChanged(msg);
        deps.onLog('sftp', 'err', msg);
      } finally {
        busy = false;
      }
    };
    if (opts.alwaysConfirm || isProdEnv(host.env)) {
      deps.onConfirm({
        title: opts.title,
        message: isProdEnv(host.env) ? `${opts.message} This host is tagged production.` : opts.message,
        detail: opts.detail,
        confirmLabel: opts.confirmLabel,
        danger: true,
        run: execute,
      });
      return;
    }
    void execute();
  }

  async function uploadFile() {
    const host = deps.getActiveHost();
    if (!host) return;
    let localPath: string;
    try {
      localPath = await coreApi.pickFile(`Upload file to ${host.label}`);
    } catch (err) {
      if (!/cancel/i.test(String(err))) deps.onLog('sftp', 'err', String(err));
      return;
    }
    if (!localPath.trim()) return;
    const base = basenameLocalPath(localPath);
    if (!base) return;
    const remotePath = joinRemotePath(dir, base);
    const executeUpload = async () => {
      const transferId = `sftp-up-${Date.now()}-${++txSeq}`;
      const seed: SFTPTransferProgress = {
        transferId,
        hostId: host.id,
        direction: 'upload',
        remotePath,
        localPath,
        fileName: base,
        bytesDone: 0,
        totalBytes: 0,
        percent: 0,
        bytesPerSecond: 0,
        status: 'starting',
        error: '',
      };
      transfers = upsertSftpTransfer(transfers, seed);
      error = '';
      errorDownloadEntry = null;
      try {
        await sshApi.sftpUploadFileWithId(transferId, host.id, localPath, remotePath, isProdEnv(host.env));
        const cur = transfers.find((t) => t.transferId === transferId);
        if (cur && cur.status !== 'completed') {
          transfers = upsertSftpTransfer(transfers, { ...cur, status: 'completed', percent: 100 });
        }
        deps.onLog('sftp', 'ok', `Uploaded ${base} to ${remotePath} on ${host.label}`);
        await load();
      } catch (err) {
        const msg = String(err);
        if (/cancel/i.test(msg)) {
          transfers = upsertSftpTransfer(transfers, { ...seed, status: 'cancelled' });
          deps.onLog('sftp', 'info', `Upload cancelled: ${base}`);
          return;
        }
        transfers = upsertSftpTransfer(transfers, { ...seed, status: 'error', error: msg });
        error = msg;
        deps.onHostKeyChanged(msg);
        deps.onLog('sftp', 'err', msg);
      }
    };
    if (isProdEnv(host.env)) {
      deps.onConfirm({
        title: `Upload to production (${host.label})?`,
        message: 'Confirm uploading a local file over SFTP. This host is tagged production.',
        detail: `${localPath} → ${remotePath}`,
        confirmLabel: 'Upload file',
        danger: true,
        run: executeUpload,
      });
      return;
    }
    void executeUpload();
  }

  async function runDownloadTransfer(host: SSHHost, entry: SFTPEntry, localPath: string, transferId: string) {
    if (cancelledQueuedIds.delete(transferId)) return;
    const seed: SFTPTransferProgress = {
      transferId,
      hostId: host.id,
      direction: 'download',
      remotePath: entry.path,
      localPath,
      fileName: basenameLocalPath(localPath) || entry.name,
      bytesDone: 0,
      totalBytes: entry.size > 0 ? entry.size : 0,
      percent: 0,
      bytesPerSecond: 0,
      status: 'starting',
      error: '',
    };
    transfers = upsertSftpTransfer(transfers, seed, 8);
    error = '';
    errorDownloadEntry = null;
    try {
      await sshApi.sftpDownloadFileWithId(transferId, host.id, entry.path, localPath);
      const cur = transfers.find((t) => t.transferId === transferId);
      if (cur && cur.status !== 'completed') {
        transfers = upsertSftpTransfer(
          transfers,
          {
            ...cur,
            status: 'completed',
            bytesDone: cur.totalBytes || entry.size,
            totalBytes: cur.totalBytes || entry.size,
            percent: 100,
          },
          8,
        );
      }
      deps.onLog('sftp', 'ok', `Downloaded ${entry.name} to ${localPath}`);
    } catch (err) {
      const msg = String(err);
      if (/cancel/i.test(msg)) {
        transfers = upsertSftpTransfer(transfers, { ...seed, status: 'cancelled' }, 8);
        deps.onLog('sftp', 'info', `Download cancelled: ${entry.name}`);
        return;
      }
      transfers = upsertSftpTransfer(transfers, { ...seed, status: 'error', error: msg }, 8);
      error = msg;
      deps.onLog('sftp', 'err', msg);
    }
  }

  async function downloadEntry(entry: SFTPEntry) {
    const host = deps.getActiveHost();
    if (!host || entry.isDir) return;
    // Yield one tick so bits-ui DropdownMenu closes cleanly before the native OS dialog opens.
    await new Promise<void>((resolve) => window.setTimeout(resolve, 0));
    let localPath: string;
    try {
      localPath = await coreApi.pickSavePath(`Save "${entry.name}"`, sanitizeDownloadName(entry.name));
    } catch (err) {
      if (!/cancel/i.test(String(err))) deps.onLog('sftp', 'err', String(err));
      return;
    }
    if (!localPath.trim()) return;
    const transferId = `sftp-dl-${Date.now()}-${++txSeq}`;
    await runDownloadTransfer(host, entry, localPath, transferId);
  }

  async function downloadSelected() {
    const host = deps.getActiveHost();
    if (!host || selectedPaths.length === 0) return;
    const targets = entries.filter((e) => !e.isDir && selectedPaths.includes(e.path));
    if (targets.length === 0) return;
    if (targets.length === 1) {
      await downloadEntry(targets[0]);
      selectedPaths = [];
      return;
    }
    let destDir: string;
    try {
      destDir = await coreApi.pickDirectory(`Save ${targets.length} files from ${host.label}`, '');
    } catch (err) {
      if (!/cancel/i.test(String(err))) deps.onLog('sftp', 'err', String(err));
      return;
    }
    if (!destDir.trim()) return;
    const queue = targets.map((entry) => {
      const localPath = joinLocalPath(destDir, sanitizeDownloadName(entry.name));
      const transferId = `sftp-dl-${Date.now()}-${++txSeq}`;
      return { entry, localPath, transferId };
    });
    for (const item of queue) {
      transfers = upsertSftpTransfer(
        transfers,
        {
          transferId: item.transferId,
          hostId: host.id,
          direction: 'download',
          remotePath: item.entry.path,
          localPath: item.localPath,
          fileName: sanitizeDownloadName(item.entry.name),
          bytesDone: 0,
          totalBytes: item.entry.size > 0 ? item.entry.size : 0,
          percent: 0,
          bytesPerSecond: 0,
          status: 'queued',
          error: '',
        },
        8,
      );
    }
    selectedPaths = [];
    for (const item of queue) {
      if (deps.getActiveHost()?.id !== host.id) break;
      await runDownloadTransfer(host, item.entry, item.localPath, item.transferId);
    }
  }

  async function retryTransfer(transfer: SFTPTransferProgress) {
    const host = deps.getActiveHost();
    if (!host || host.id !== transfer.hostId) return;
    if (transfer.direction === 'download') {
      const fakeEntry: SFTPEntry = {
        name: transfer.fileName,
        path: transfer.remotePath,
        size: transfer.totalBytes,
        isDir: false,
        mode: '',
        modTime: '',
      };
      await runDownloadTransfer(host, fakeEntry, transfer.localPath, transfer.transferId);
      return;
    }
    const execUpload = async () => {
      const next: SFTPTransferProgress = {
        ...transfer,
        bytesDone: 0,
        percent: 0,
        bytesPerSecond: 0,
        status: 'starting',
        error: '',
      };
      transfers = upsertSftpTransfer(transfers, next, 8);
      try {
        await sshApi.sftpUploadFileWithId(
          transfer.transferId,
          host.id,
          transfer.localPath,
          transfer.remotePath,
          isProdEnv(host.env),
        );
        const cur = transfers.find((t) => t.transferId === transfer.transferId);
        if (cur && cur.status !== 'completed') {
          transfers = upsertSftpTransfer(transfers, { ...cur, status: 'completed', percent: 100 }, 8);
        }
        await load();
      } catch (err) {
        transfers = upsertSftpTransfer(transfers, { ...next, status: 'error', error: String(err) }, 8);
      }
    };
    if (isProdEnv(host.env)) {
      deps.onConfirm({
        title: `Retry upload to production (${host.label})?`,
        message: 'Confirm re-uploading this file over SFTP. This host is tagged production.',
        detail: `${transfer.localPath} → ${transfer.remotePath}`,
        confirmLabel: 'Upload file',
        danger: true,
        run: execUpload,
      });
      return;
    }
    await execUpload();
  }

  function mkdir(name: string): string | null {
    const host = deps.getActiveHost();
    if (!host) return 'No active host selected.';
    const clean = name.trim();
    if (!clean || clean === '.' || clean === '..' || /[/\\]/.test(clean)) {
      return 'Enter a valid folder name without slashes.';
    }
    const target = joinRemotePath(dir, clean);
    runWithProdGuard(
      host,
      {
        title: `Create folder on production (${host.label})?`,
        message: 'Confirm creating a remote directory over SFTP.',
        detail: target,
        confirmLabel: 'Create folder',
      },
      async () => {
        await sshApi.sftpMkdir(host.id, target, isProdEnv(host.env));
        deps.onLog('sftp', 'ok', `Created directory ${target} on ${host.label}`);
        await load();
      },
    );
    return null;
  }

  function renameEntry(entry: SFTPEntry, nextName: string): string | null {
    const host = deps.getActiveHost();
    if (!host) return 'No active host selected.';
    const clean = nextName.trim();
    if (!clean || clean === '.' || clean === '..' || /[/\\]/.test(clean)) {
      return 'Enter a valid name without slashes.';
    }
    if (clean === entry.name) return null;
    const target = joinRemotePath(parentRemoteDir(entry.path), clean);
    runWithProdGuard(
      host,
      {
        title: `Rename on production (${host.label})?`,
        message: 'Confirm renaming this remote path over SFTP.',
        detail: `${entry.path} → ${target}`,
        confirmLabel: 'Rename',
      },
      async () => {
        await sshApi.sftpRename(host.id, entry.path, target, isProdEnv(host.env));
        deps.onLog('sftp', 'ok', `Renamed ${entry.path} to ${target} on ${host.label}`);
        await load();
      },
    );
    return null;
  }

  function chmodEntry(entry: SFTPEntry, modeOctal: string): string | null {
    const host = deps.getActiveHost();
    if (!host) return 'No active host selected.';
    const parsed = parseOctalMode(modeOctal);
    if (parsed === null) {
      return 'Enter a 3- or 4-digit octal permission (e.g. 0644 or 0755).';
    }
    const formatted = parsed.toString(8).padStart(4, '0');
    runWithProdGuard(
      host,
      {
        title: `Change permissions on production (${host.label})?`,
        message: `Confirm chmod ${formatted} over SFTP.`,
        detail: entry.path,
        confirmLabel: 'Apply chmod',
      },
      async () => {
        await sshApi.sftpChmod(host.id, entry.path, parsed, isProdEnv(host.env));
        deps.onLog('sftp', 'ok', `Changed mode of ${entry.path} to ${formatted} on ${host.label}`);
        await load();
      },
    );
    return null;
  }

  function deleteEntry(entry: SFTPEntry) {
    const host = deps.getActiveHost();
    if (!host) return;
    runWithProdGuard(
      host,
      {
        title: `Delete ${entry.isDir ? 'folder' : 'file'} on ${host.label}?`,
        message: entry.isDir
          ? 'Permanently delete this remote directory (must be empty) over SFTP.'
          : 'Permanently delete this remote file over SFTP.',
        detail: entry.path,
        confirmLabel: 'Delete',
        alwaysConfirm: true,
      },
      async () => {
        await sshApi.sftpDelete(host.id, entry.path, entry.isDir, isProdEnv(host.env));
        if (file === entry.path) {
          file = '';
          content = '';
          editModalOpen = false;
        }
        deps.onLog('sftp', 'ok', `Deleted ${entry.path} on ${host.label}`);
        await load();
      },
    );
  }

  function markSynced(id: string) {
    lastSyncedHostId = id;
  }

  return {
    get hostId() {
      return hostId;
    },
    get dir() {
      return dir;
    },
    set dir(v: string) {
      dir = v;
    },
    get entries() {
      return entries;
    },
    get loading() {
      return loading;
    },
    get busy() {
      return busy;
    },
    get error() {
      return error;
    },
    get file() {
      return file;
    },
    get content() {
      return content;
    },
    set content(v: string) {
      content = v;
    },
    get editModalOpen() {
      return editModalOpen;
    },
    set editModalOpen(v: boolean) {
      editModalOpen = v;
    },
    get editMtime() {
      return editMtime;
    },
    set editMtime(v: number) {
      editMtime = v;
    },
    get transfers() {
      return transfers;
    },
    get selectedPaths() {
      return selectedPaths;
    },
    get errorDownloadEntry() {
      return errorDownloadEntry;
    },
    resetForHostChange,
    handleTransferProgress,
    dismissTransfer,
    clearFinishedTransfers,
    cancelTransfer,
    retryTransfer,
    openTransferFolder,
    toggleSelectEntry,
    selectAllFiles,
    clearSelection,
    markSynced,
    load,
    up,
    openEntry,
    uploadFile,
    downloadEntry,
    downloadSelected,
    mkdir,
    renameEntry,
    chmodEntry,
    deleteEntry,
  };
}
