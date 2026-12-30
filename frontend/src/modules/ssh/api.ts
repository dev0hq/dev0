import * as wailsSSH from '../../../bindings/github.com/dev0hq/dev0/internal/app/sshapi';
import type * as wapp from '../../../bindings/github.com/dev0hq/dev0/internal/app/models';
import type * as wstore from '../../../bindings/github.com/dev0hq/dev0/internal/store/models';
import { invoke } from '../../lib/invoke';
import type {
  GeneratedKeyInfo,
  MultiHostResult,
  SavedTunnel,
  SFTPEntry,
  SFTPTextFile,
  Snippet,
  SSHCommandResult,
  SSHConfigHost,
  SSHHost,
  SSHTunnelStatus,
} from '../../lib/types';

export const sshApi = {
  listSSHHosts: () =>
    invoke<SSHHost[]>(
      'SSHAPI',
      'ListSSHHosts',
      () => wailsSSH.ListSSHHosts(),
      () => [],
    ),
  saveSSHHost: (h: SSHHost, secret: string) =>
    invoke<SSHHost>('SSHAPI', 'SaveSSHHost', () => wailsSSH.SaveSSHHost(h as unknown as wstore.SSHHost, secret)),
  deleteSSHHost: (id: string) => invoke<void>('SSHAPI', 'DeleteSSHHost', () => wailsSSH.DeleteSSHHost(id)),
  trustSSHHostChallenge: (challengeId: string) =>
    invoke<void>('SSHAPI', 'TrustSSHHostChallenge', () => wailsSSH.TrustSSHHostChallenge(challengeId)),
  runSSHCommand: (hostId: string, cmd: string) =>
    invoke<SSHCommandResult>('SSHAPI', 'RunSSHCommand', () => wailsSSH.RunSSHCommand(hostId, cmd)),
  startSSHTunnel: (id: string, hostId: string, localPort: number, remoteAddr: string) =>
    invoke<SSHTunnelStatus>('SSHAPI', 'StartSSHTunnel', () =>
      wailsSSH.StartSSHTunnel(id, hostId, localPort, remoteAddr),
    ),
  stopSSHTunnel: (id: string) => invoke<void>('SSHAPI', 'StopSSHTunnel', () => wailsSSH.StopSSHTunnel(id)),
  listSSHTunnels: () =>
    invoke<SSHTunnelStatus[]>(
      'SSHAPI',
      'ListSSHTunnels',
      () => wailsSSH.ListSSHTunnels(),
      () => [],
    ),
  sftpList: (hostId: string, dir: string) =>
    invoke<SFTPEntry[]>(
      'SSHAPI',
      'SFTPList',
      () => wailsSSH.SFTPList(hostId, dir),
      () => [],
    ),
  sftpReadFile: (hostId: string, path: string) =>
    invoke<string>('SSHAPI', 'SFTPReadFile', () => wailsSSH.SFTPReadFile(hostId, path)),
  sftpWriteFile: (hostId: string, path: string, content: string, confirmProd = false) =>
    invoke<void>('SSHAPI', 'SFTPWriteFile', () => wailsSSH.SFTPWriteFile(hostId, path, content, confirmProd)),
  listSnippets: () =>
    invoke<Snippet[]>(
      'SSHAPI',
      'ListSnippets',
      () => wailsSSH.ListSnippets(),
      () => [],
    ),
  saveSnippet: (s: Snippet) =>
    invoke<Snippet>('SSHAPI', 'SaveSnippet', () => wailsSSH.SaveSnippet(s as unknown as wstore.Snippet)),
  deleteSnippet: (id: string) => invoke<void>('SSHAPI', 'DeleteSnippet', () => wailsSSH.DeleteSnippet(id)),
  startSSHPTY: (sessionId: string, hostId: string, cols: number, rows: number) =>
    invoke<void>('SSHAPI', 'StartSSHPTY', () => wailsSSH.StartSSHPTY(sessionId, hostId, cols, rows)),
  writeSSHPTY: (sessionId: string, data: string) =>
    invoke<void>('SSHAPI', 'WriteSSHPTY', () => wailsSSH.WriteSSHPTY(sessionId, data)),
  resizeSSHPTY: (sessionId: string, cols: number, rows: number) =>
    invoke<void>('SSHAPI', 'ResizeSSHPTY', () => wailsSSH.ResizeSSHPTY(sessionId, cols, rows)),
  closeSSHPTY: (sessionId: string) =>
    invoke<void>(
      'SSHAPI',
      'CloseSSHPTY',
      () => wailsSSH.CloseSSHPTY(sessionId),
      () => undefined,
    ),
  importSSHConfig: () =>
    invoke<SSHHost[]>(
      'SSHAPI',
      'ImportSSHConfig',
      () => wailsSSH.ImportSSHConfig(),
      () => [],
    ),
  listSSHConfigHosts: () =>
    invoke<SSHConfigHost[]>(
      'SSHAPI',
      'ListSSHConfigHosts',
      () => wailsSSH.ListSSHConfigHosts(),
      () => [],
    ),
  runSSHCommandChecked: (hostId: string, cmd: string, confirmProd: boolean) =>
    invoke<SSHCommandResult>('SSHAPI', 'RunSSHCommandChecked', () =>
      wailsSSH.RunSSHCommandChecked(hostId, cmd, confirmProd),
    ),
  startRemoteSSHTunnel: (id: string, hostId: string, remotePort: number, localAddr: string) =>
    invoke<SSHTunnelStatus>('SSHAPI', 'StartRemoteSSHTunnel', () =>
      wailsSSH.StartRemoteSSHTunnel(id, hostId, remotePort, localAddr),
    ),
  startSOCKSTunnel: (id: string, hostId: string, localPort: number) =>
    invoke<SSHTunnelStatus>('SSHAPI', 'StartSOCKSTunnel', () => wailsSSH.StartSOCKSTunnel(id, hostId, localPort)),
  listSavedTunnels: () =>
    invoke<SavedTunnel[]>(
      'SSHAPI',
      'ListSavedTunnels',
      () => wailsSSH.ListSavedTunnels(),
      () => [],
    ),
  saveTunnelProfile: (tunnel: SavedTunnel) =>
    invoke<SavedTunnel>('SSHAPI', 'SaveTunnelProfile', () =>
      wailsSSH.SaveTunnelProfile(tunnel as unknown as wapp.SavedTunnel),
    ),
  deleteTunnelProfile: (id: string) =>
    invoke<void>('SSHAPI', 'DeleteTunnelProfile', () => wailsSSH.DeleteTunnelProfile(id)),
  sftpMkdir: (hostId: string, dir: string, confirmProd = false) =>
    invoke<void>('SSHAPI', 'SFTPMkdir', () => wailsSSH.SFTPMkdir(hostId, dir, confirmProd)),
  sftpRename: (hostId: string, oldPath: string, newPath: string, confirmProd = false) =>
    invoke<void>('SSHAPI', 'SFTPRename', () => wailsSSH.SFTPRename(hostId, oldPath, newPath, confirmProd)),
  sftpDelete: (hostId: string, path: string, isDir: boolean, confirmProd = false) =>
    invoke<void>('SSHAPI', 'SFTPDelete', () => wailsSSH.SFTPDelete(hostId, path, isDir, confirmProd)),
  sftpChmod: (hostId: string, path: string, mode: number, confirmProd = false) =>
    invoke<void>('SSHAPI', 'SFTPChmod', () => wailsSSH.SFTPChmod(hostId, path, mode, confirmProd)),
  sftpUploadFile: (hostId: string, localPath: string, remotePath: string) =>
    invoke<void>('SSHAPI', 'SFTPUploadFile', () => wailsSSH.SFTPUploadFile(hostId, localPath, remotePath)),
  sftpUploadFileWithId: (
    transferId: string,
    hostId: string,
    localPath: string,
    remotePath: string,
    confirmProd = false,
  ) =>
    invoke<void>('SSHAPI', 'SFTPUploadFileWithID', () =>
      wailsSSH.SFTPUploadFileWithID(transferId, hostId, localPath, remotePath, confirmProd),
    ),
  sftpDownloadFile: (hostId: string, remotePath: string, localPath: string) =>
    invoke<void>('SSHAPI', 'SFTPDownloadFile', () => wailsSSH.SFTPDownloadFile(hostId, remotePath, localPath)),
  sftpDownloadFileWithId: (transferId: string, hostId: string, remotePath: string, localPath: string) =>
    invoke<void>('SSHAPI', 'SFTPDownloadFileWithID', () =>
      wailsSSH.SFTPDownloadFileWithID(transferId, hostId, remotePath, localPath),
    ),
  cancelSftpTransfer: (transferId: string) =>
    invoke<boolean>(
      'SSHAPI',
      'CancelSFTPTransfer',
      () => wailsSSH.CancelSFTPTransfer(transferId),
      () => false,
    ),
  sftpReadText: (hostId: string, remotePath: string) =>
    invoke<SFTPTextFile>('SSHAPI', 'SFTPReadText', () => wailsSSH.SFTPReadText(hostId, remotePath)),
  sftpWriteText: (hostId: string, remotePath: string, content: string, expectedModTime: number, confirmProd: boolean) =>
    invoke<number>('SSHAPI', 'SFTPWriteText', () =>
      wailsSSH.SFTPWriteText(hostId, remotePath, content, expectedModTime, confirmProd),
    ),
  generateSSHKey: (name: string, passphrase: string, comment: string) =>
    invoke<GeneratedKeyInfo>('SSHAPI', 'GenerateSSHKey', () => wailsSSH.GenerateSSHKey(name, passphrase, comment)),
  runMultiHostSnippet: (hostIds: string[], command: string, confirmProd: boolean) =>
    invoke<MultiHostResult[]>('SSHAPI', 'RunMultiHostSnippet', () =>
      wailsSSH.RunMultiHostSnippet(hostIds, command, confirmProd),
    ),
};
