import * as wailsSSH from '../../../bindings/github.com/dev0hq/dev0/internal/app/sshapi';
import type * as wstore from '../../../bindings/github.com/dev0hq/dev0/internal/store/models';
import { invoke } from '../../lib/invoke';
import type { SFTPEntry, Snippet, SSHCommandResult, SSHHost, SSHTunnelStatus } from '../../lib/types';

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
  trustSSHHostKey: (line: string) => invoke<void>('SSHAPI', 'TrustSSHHostKey', () => wailsSSH.TrustSSHHostKey(line)),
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
  sftpWriteFile: (hostId: string, path: string, content: string) =>
    invoke<void>('SSHAPI', 'SFTPWriteFile', () => wailsSSH.SFTPWriteFile(hostId, path, content)),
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
};
