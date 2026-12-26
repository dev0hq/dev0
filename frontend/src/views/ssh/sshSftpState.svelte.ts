import { coreApi } from '../../lib/coreApi';
import { isProdEnv } from '../../lib/prodEnv';
import { sshApi } from '../../modules/ssh/api';
import type { SFTPEntry, SSHHost } from '../../lib/types';
import type { ConfirmState } from './sshHelpers';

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
  let seq = 0;
  let lastSyncedHostId = '';

  function resetForHostChange(curId: string, isSftpOpen: boolean) {
    if (hostId && curId !== hostId) {
      seq++;
      hostId = '';
      dir = '.';
      entries = [];
      error = '';
      file = '';
      content = '';
      editModalOpen = false;
    }
    if (isSftpOpen && curId && curId !== lastSyncedHostId) {
      lastSyncedHostId = curId;
      dir = '.';
      void load();
    } else if (!isSftpOpen || !curId) {
      lastSyncedHostId = '';
    }
  }

  async function load() {
    const activeHost = deps.getActiveHost();
    if (!activeHost) return;
    const targetHostId = activeHost.id;
    const targetDir = dir;
    const mySeq = ++seq;
    loading = true;
    error = '';
    try {
      const list = await sshApi.sftpList(targetHostId, targetDir);
      if (mySeq !== seq || deps.getActiveHost()?.id !== targetHostId) return;
      if (hostId !== targetHostId) {
        file = '';
        content = '';
        editModalOpen = false;
      }
      hostId = targetHostId;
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
    if (!host || busy) return;
    let localPath: string;
    try {
      localPath = await coreApi.pickFile(`Upload file to ${host.label}`);
    } catch (err) {
      deps.onLog('sftp', 'err', String(err));
      return;
    }
    if (!localPath.trim()) return;
    const base = basenameLocalPath(localPath);
    if (!base) return;
    const remotePath = joinRemotePath(dir, base);
    runWithProdGuard(
      host,
      {
        title: `Upload to production (${host.label})?`,
        message: 'Confirm uploading a local file over SFTP.',
        detail: `${localPath} → ${remotePath}`,
        confirmLabel: 'Upload file',
      },
      async () => {
        await sshApi.sftpUploadFile(host.id, localPath, remotePath);
        deps.onLog('sftp', 'ok', `Uploaded ${base} to ${remotePath} on ${host.label}`);
        await load();
      },
    );
  }

  async function downloadEntry(entry: SFTPEntry) {
    const host = deps.getActiveHost();
    if (!host || entry.isDir || busy) return;
    let destDir: string;
    try {
      destDir = await coreApi.pickDirectory(`Download "${entry.name}" to folder`);
    } catch (err) {
      deps.onLog('sftp', 'err', String(err));
      return;
    }
    if (!destDir.trim()) return;
    const localPath = joinLocalPath(destDir, entry.name);
    busy = true;
    error = '';
    try {
      await sshApi.sftpDownloadFile(host.id, entry.path, localPath);
      deps.onLog('sftp', 'ok', `Downloaded ${entry.path} to ${localPath}`);
    } catch (err) {
      const msg = String(err);
      error = msg;
      deps.onLog('sftp', 'err', msg);
    } finally {
      busy = false;
    }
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
        await sshApi.sftpMkdir(host.id, target);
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
        await sshApi.sftpRename(host.id, entry.path, target);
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
        await sshApi.sftpChmod(host.id, entry.path, parsed);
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
        await sshApi.sftpDelete(host.id, entry.path, entry.isDir);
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
    resetForHostChange,
    markSynced,
    load,
    up,
    openEntry,
    uploadFile,
    downloadEntry,
    mkdir,
    renameEntry,
    chmodEntry,
    deleteEntry,
  };
}
