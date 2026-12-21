import { Call as $Call } from '@wailsio/runtime';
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
export type WorkspaceLockfile = wws.Lockfile;
export type WorkspaceDriftItem = wws.DriftItem;

export interface WorkspaceActionResult {
  action: string;
  path: string;
  active: boolean;
  trusted: boolean;
  servicesStarted: string[];
  watchersStarted: string[];
  watchersStopped: string[];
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
      () => $Call.ByName('github.com/dev0hq/dev0/internal/app.WorkspacesAPI.ActiveWorkspace'),
      () => '',
    ),
  workspaceUp: (projectDir: string) =>
    invoke<WorkspaceActionResult>('WorkspacesAPI', 'WorkspaceUp', () =>
      $Call.ByName('github.com/dev0hq/dev0/internal/app.WorkspacesAPI.WorkspaceUp', projectDir),
    ),
  workspaceDown: (projectDir: string) =>
    invoke<WorkspaceActionResult>('WorkspacesAPI', 'WorkspaceDown', () =>
      $Call.ByName('github.com/dev0hq/dev0/internal/app.WorkspacesAPI.WorkspaceDown', projectDir),
    ),
  workspaceSwitch: (projectDir: string) =>
    invoke<WorkspaceActionResult>('WorkspacesAPI', 'WorkspaceSwitch', () =>
      $Call.ByName('github.com/dev0hq/dev0/internal/app.WorkspacesAPI.WorkspaceSwitch', projectDir),
    ),
  getWorkspaceVaultStatus: (projectDir: string) =>
    invoke<WorkspaceVaultStatus>(
      'WorkspacesAPI',
      'GetWorkspaceVaultStatus',
      () => $Call.ByName('github.com/dev0hq/dev0/internal/app.WorkspacesAPI.GetWorkspaceVaultStatus', projectDir),
      () => ({ path: projectDir, vaultExists: false, unsealedKeys: [] }),
    ),
  sealWorkspaceVault: (projectDir: string, passphrase: string, secrets: Record<string, string>) =>
    invoke<WorkspaceVaultResult>('WorkspacesAPI', 'SealWorkspaceVault', () =>
      $Call.ByName(
        'github.com/dev0hq/dev0/internal/app.WorkspacesAPI.SealWorkspaceVault',
        projectDir,
        passphrase,
        secrets,
      ),
    ),
  unsealWorkspaceVault: (projectDir: string, passphrase: string) =>
    invoke<WorkspaceVaultResult>('WorkspacesAPI', 'UnsealWorkspaceVault', () =>
      $Call.ByName('github.com/dev0hq/dev0/internal/app.WorkspacesAPI.UnsealWorkspaceVault', projectDir, passphrase),
    ),
};
