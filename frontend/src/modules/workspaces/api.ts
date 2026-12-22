import { Call } from '@wailsio/runtime';
import * as wailsSites from '../../../bindings/github.com/dev0hq/dev0/internal/app/sitesapi';
import * as wailsWorkspaces from '../../../bindings/github.com/dev0hq/dev0/internal/app/workspacesapi';
import type * as wws from '../../../bindings/github.com/dev0hq/dev0/internal/workspace/models';
import { invoke } from '../../lib/invoke';
import type { Site } from '../../lib/types';

export type WorkspaceInspection = wws.Inspection & {
  vaultExists?: boolean;
  vaultSizeBytes?: number;
};
export type WorkspaceTrustRecord = wws.TrustRecord;
export type WorkspaceTrustStatus = wws.TrustStatus;
export type WorkspaceDoctorReport = wws.DoctorReport;
export type WorkspaceDoctorCheck = wws.DoctorCheck;
export type WorkspaceLockfile = wws.Lockfile & {
  portable?: boolean;
};
export type WorkspaceDriftItem = wws.DriftItem;

export interface WorkspaceActionResult {
  action: string;
  path: string;
  active: boolean;
  trusted: boolean;
  servicesStarted: string[];
  watchersStarted: string[];
  watchersStopped: string[];
  remoteTunnelsStarted?: string[];
  proxyApplied?: string;
  hooksRun?: string[];
  errors: string[];
}

export interface WorkspaceVaultStatus {
  path: string;
  vaultExists: boolean;
  sizeBytes?: number;
  unsealedKeys: string[];
}

export interface WorkspaceVaultResult {
  path: string;
  vaultPath: string;
  secretCount: number;
  keys: string[];
  storedInRing: boolean;
}

export interface DaemonBridgeStatus {
  enabled: boolean;
  autoStart: boolean;
  reachable: boolean;
  endpoint: string;
  version?: string;
  protocolVersion?: number;
  pid?: number;
  uptimeSeconds?: number;
  clients?: number;
  subscribers?: number;
  memoryAllocMb?: number;
  error?: string;
}

const WS_SVC = 'github.com/dev0hq/dev0/internal/app.WorkspacesAPI';

export const workspacesApi = {
  listLocalSites: () =>
    invoke<Site[]>(
      'SitesAPI',
      'ListSites',
      () => wailsSites.ListSites(),
      () => [],
    ),
  inspectWorkspace: (projectDir: string) =>
    invoke<WorkspaceInspection>('WorkspacesAPI', 'InspectWorkspace', () =>
      wailsWorkspaces.InspectWorkspace(projectDir),
    ),
  trustWorkspace: (projectDir: string) =>
    invoke<WorkspaceTrustRecord>('WorkspacesAPI', 'TrustWorkspace', () => wailsWorkspaces.TrustWorkspace(projectDir)),
  revokeWorkspaceTrust: (projectDir: string) =>
    invoke<void>('WorkspacesAPI', 'RevokeWorkspaceTrust', () => wailsWorkspaces.RevokeWorkspaceTrust(projectDir)),
  workspaceDoctor: (projectDir: string) =>
    invoke<WorkspaceDoctorReport>('WorkspacesAPI', 'WorkspaceDoctor', () =>
      wailsWorkspaces.WorkspaceDoctor(projectDir),
    ),
  generateWorkspaceLock: (projectDir: string) =>
    invoke<WorkspaceLockfile>('WorkspacesAPI', 'GenerateWorkspaceLock', () =>
      wailsWorkspaces.GenerateWorkspaceLock(projectDir),
    ),
  generateWorkspaceLockPortable: (projectDir: string) =>
    invoke<WorkspaceLockfile>('WorkspacesAPI', 'GenerateWorkspaceLockPortable', () =>
      Call.ByName(`${WS_SVC}.GenerateWorkspaceLockPortable`, projectDir),
    ),
  migrateWorkspaceManifest: (projectDir: string) =>
    invoke<void>('WorkspacesAPI', 'MigrateWorkspaceManifest', () =>
      wailsWorkspaces.MigrateWorkspaceManifest(projectDir),
    ),
  workspaceStatus: (projectDir: string) =>
    invoke<WorkspaceTrustStatus>('WorkspacesAPI', 'WorkspaceStatus', () => wailsWorkspaces.WorkspaceStatus(projectDir)),
  activeWorkspace: () =>
    invoke<string>(
      'WorkspacesAPI',
      'ActiveWorkspace',
      () => wailsWorkspaces.ActiveWorkspace(),
      () => '',
    ),
  workspaceUp: (projectDir: string) =>
    invoke<WorkspaceActionResult>('WorkspacesAPI', 'WorkspaceUp', () => wailsWorkspaces.WorkspaceUp(projectDir)),
  workspaceDown: (projectDir: string) =>
    invoke<WorkspaceActionResult>('WorkspacesAPI', 'WorkspaceDown', () => wailsWorkspaces.WorkspaceDown(projectDir)),
  workspaceSwitch: (projectDir: string) =>
    invoke<WorkspaceActionResult>('WorkspacesAPI', 'WorkspaceSwitch', () =>
      wailsWorkspaces.WorkspaceSwitch(projectDir),
    ),
  getWorkspaceVaultStatus: (projectDir: string) =>
    invoke<WorkspaceVaultStatus>(
      'WorkspacesAPI',
      'GetWorkspaceVaultStatus',
      () => wailsWorkspaces.GetWorkspaceVaultStatus(projectDir),
      () => ({ path: projectDir, vaultExists: false, unsealedKeys: [] }),
    ),
  sealWorkspaceVault: (projectDir: string, passphrase: string, secrets: Record<string, string>) =>
    invoke<WorkspaceVaultResult>('WorkspacesAPI', 'SealWorkspaceVault', () =>
      wailsWorkspaces.SealWorkspaceVault(projectDir, passphrase, secrets),
    ),
  unsealWorkspaceVault: (projectDir: string, passphrase: string) =>
    invoke<WorkspaceVaultResult>('WorkspacesAPI', 'UnsealWorkspaceVault', () =>
      wailsWorkspaces.UnsealWorkspaceVault(projectDir, passphrase),
    ),
  getDaemonStatus: () =>
    invoke<DaemonBridgeStatus>(
      'WorkspacesAPI',
      'GetDaemonStatus',
      () => Call.ByName(`${WS_SVC}.GetDaemonStatus`),
      () => ({ enabled: false, autoStart: false, reachable: false, endpoint: '' }),
    ),
  startDaemon: () =>
    invoke<DaemonBridgeStatus>('WorkspacesAPI', 'StartDaemon', () => Call.ByName(`${WS_SVC}.StartDaemon`)),
  stopDaemon: () =>
    invoke<DaemonBridgeStatus>('WorkspacesAPI', 'StopDaemon', () => Call.ByName(`${WS_SVC}.StopDaemon`)),
};
