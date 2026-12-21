import { sshApi } from '../../modules/ssh/api';
import type { SFTPEntry, SSHHost } from '../../lib/types';
import type { ConfirmState } from './sshHelpers';

export interface SftpControllerDeps {
  getActiveHost: () => SSHHost | null;
  onHostKeyChanged: (msg: string) => void;
  onConfirm: (state: ConfirmState) => void;
  onLog: (source: string, level: string, message: string) => void;
}

export function createSftpState(deps: SftpControllerDeps) {
  let hostId = $state('');
  let dir = $state('.');
  let entries = $state.raw<SFTPEntry[]>([]);
  let loading = $state(false);
  let error = $state('');
  let file = $state('');
  let content = $state('');
  let savedContent = $state('');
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
      savedContent = '';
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
        savedContent = '';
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
      savedContent = txt.content;
      editMtime = txt.modTimeUnix;
      editModalOpen = true;
    } catch (err) {
      if (mySeq !== seq) return;
      const msg = String(err);
      error = msg;
      deps.onLog('sftp', 'err', msg);
    }
  }

  function saveFile() {
    const activeHost = deps.getActiveHost();
    if (!activeHost || !file || !hostId || activeHost.id !== hostId) return;
    const host = activeHost;
    const targetPath = file;
    const targetContent = content;
    const performWrite = async () => {
      if (hostId !== host.id) return;
      try {
        await sshApi.sftpWriteFile(host.id, targetPath, targetContent);
        if (hostId === host.id && file === targetPath) {
          savedContent = targetContent;
        }
        deps.onLog('sftp', 'ok', `Saved ${targetPath} on ${host.label}`);
      } catch (err) {
        deps.onLog('sftp', 'err', String(err));
      }
    };
    if (host.env === 'production') {
      deps.onConfirm({
        title: `Overwrite file on production (${host.label})?`,
        message: 'This host is tagged production. Confirm before saving changes over SFTP.',
        detail: targetPath,
        confirmLabel: 'Save file',
        danger: true,
        run: performWrite,
      });
      return;
    }
    void performWrite();
  }

  function markSynced(id: string) {
    lastSyncedHostId = id;
  }

  function markContentSaved(nextContent: string) {
    savedContent = nextContent;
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
    get savedContent() {
      return savedContent;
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
    markContentSaved,
    load,
    up,
    openEntry,
    saveFile,
  };
}
