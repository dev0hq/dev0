import * as wailsSites from '../../../bindings/github.com/dev0hq/dev0/internal/app/sitesapi';
import * as wailsWorkspaces from '../../../bindings/github.com/dev0hq/dev0/internal/app/workspacesapi';
import type * as wws from '../../../bindings/github.com/dev0hq/dev0/internal/workspace/models';
import { invoke } from '../../lib/invoke';
import type {
  BundleExportResult as BaseBundleExportResult,
  BundleImportResult as BaseBundleImportResult,
  Site,
  WorkspaceOverlayInfo,
  WorkspaceOverlayResult,
} from '../../lib/types';

export type BundleExportResult = BaseBundleExportResult & {
  workspaceQueries?: number;
};

export type BundleConflictPolicy = 'overwrite' | 'skip' | 'keep_both';
export type VaultConflictPolicy = 'overwrite' | 'keep_local' | 'merge';

export interface BundleImportOptions {
  conflictPolicy?: BundleConflictPolicy;
  skipIds?: string[];
  onlyIds?: string[];
}

export interface VaultUnsealOptions {
  conflictPolicy?: VaultConflictPolicy;
  keepRemoved?: boolean;
  selectedKeys?: string[];
}

export type BundleImportResult = BaseBundleImportResult & {
  created?: number;
  updated?: number;
  unchanged?: number;
  skipped?: number;
};

export type { WorkspaceOverlayInfo, WorkspaceOverlayResult };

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

export interface WorkspaceVaultDiff {
  path: string;
  added: string[];
  removed: string[];
  changed: string[];
  unchanged: string[];
}

export interface BundleDiffItem {
  section: string;
  id: string;
  label: string;
  action: 'create' | 'update' | 'unchanged' | 'info' | 'drift' | string;
  changes?: string[];
}

export interface BundleDiffPreview {
  name: string;
  digestSha256: string;
  created: number;
  updated: number;
  unchanged: number;
  workspaceQueries: number;
  items: BundleDiffItem[];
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
      wailsWorkspaces.GenerateWorkspaceLockPortable(projectDir),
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
  unsealWorkspaceVaultWithOptions: (projectDir: string, passphrase: string, opts: VaultUnsealOptions) =>
    invoke<WorkspaceVaultResult>('WorkspacesAPI', 'UnsealWorkspaceVaultWithOptions', () =>
      wailsWorkspaces.UnsealWorkspaceVaultWithOptions(projectDir, passphrase, opts),
    ),
  deleteWorkspaceVaultKey: (projectDir: string, key: string) =>
    invoke<WorkspaceVaultStatus>('WorkspacesAPI', 'DeleteWorkspaceVaultKey', () =>
      wailsWorkspaces.DeleteWorkspaceVaultKey(projectDir, key),
    ),
  lockWorkspaceVault: (projectDir: string) =>
    invoke<WorkspaceVaultStatus>('WorkspacesAPI', 'LockWorkspaceVault', () =>
      wailsWorkspaces.LockWorkspaceVault(projectDir),
    ),
  rotateWorkspaceVaultPassphrase: (projectDir: string, oldPassphrase: string, newPassphrase: string) =>
    invoke<WorkspaceVaultResult>('WorkspacesAPI', 'RotateWorkspaceVaultPassphrase', () =>
      wailsWorkspaces.RotateWorkspaceVaultPassphrase(projectDir, oldPassphrase, newPassphrase),
    ),
  diffWorkspaceVault: (projectDir: string, passphrase: string) =>
    invoke<WorkspaceVaultDiff>('WorkspacesAPI', 'DiffWorkspaceVault', () =>
      wailsWorkspaces.DiffWorkspaceVault(projectDir, passphrase),
    ),
  getDaemonStatus: () =>
    invoke<DaemonBridgeStatus>(
      'WorkspacesAPI',
      'GetDaemonStatus',
      () => wailsWorkspaces.GetDaemonStatus(),
      () => ({ enabled: false, autoStart: false, reachable: false, endpoint: '' }),
    ),
  startDaemon: () => invoke<DaemonBridgeStatus>('WorkspacesAPI', 'StartDaemon', () => wailsWorkspaces.StartDaemon()),
  stopDaemon: () => invoke<DaemonBridgeStatus>('WorkspacesAPI', 'StopDaemon', () => wailsWorkspaces.StopDaemon()),
  listWorkspaceOverlays: (projectDir = '') =>
    invoke<WorkspaceOverlayInfo[]>(
      'WorkspacesAPI',
      'ListWorkspaceOverlays',
      () => wailsWorkspaces.ListWorkspaceOverlays(projectDir),
      () => [],
    ),
  applyWorkspaceOverlay: (projectDir: string, name: string, confirmProd = false) =>
    invoke<WorkspaceOverlayResult>('WorkspacesAPI', 'ApplyWorkspaceOverlay', () =>
      wailsWorkspaces.ApplyWorkspaceOverlay(projectDir, name, confirmProd),
    ),
  exportDev0Bundle: (projectDir: string, outPath: string) =>
    invoke<BundleExportResult>('WorkspacesAPI', 'ExportDev0Bundle', () =>
      wailsWorkspaces.ExportDev0Bundle(projectDir, outPath),
    ),
  previewDev0Bundle: (inPath: string, expectedSHA256: string) =>
    invoke<BundleDiffPreview>('WorkspacesAPI', 'PreviewDev0Bundle', () =>
      wailsWorkspaces.PreviewDev0Bundle(inPath, expectedSHA256),
    ),
  importDev0Bundle: (inPath: string, expectedSHA256: string) =>
    invoke<BundleImportResult>('WorkspacesAPI', 'ImportDev0Bundle', () =>
      wailsWorkspaces.ImportDev0Bundle(inPath, expectedSHA256),
    ),
  importDev0BundleWithOptions: (inPath: string, expectedSHA256: string, opts: BundleImportOptions) =>
    invoke<BundleImportResult>('WorkspacesAPI', 'ImportDev0BundleWithOptions', () =>
      wailsWorkspaces.ImportDev0BundleWithOptions(inPath, expectedSHA256, opts),
    ),
};
