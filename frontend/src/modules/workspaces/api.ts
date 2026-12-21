import * as wailsSites from '../../../bindings/github.com/dev0hq/dev0/internal/app/sitesapi';
import * as wailsWorkspaces from '../../../bindings/github.com/dev0hq/dev0/internal/app/workspacesapi';
import type * as wws from '../../../bindings/github.com/dev0hq/dev0/internal/workspace/models';
import { invoke } from '../../lib/invoke';
import type { Site } from '../../lib/types';

export type WorkspaceInspection = wws.Inspection;
export type WorkspaceTrustRecord = wws.TrustRecord;
export type WorkspaceTrustStatus = wws.TrustStatus;
export type WorkspaceDoctorReport = wws.DoctorReport;
export type WorkspaceDoctorCheck = wws.DoctorCheck;
export type WorkspaceLockfile = wws.Lockfile;
export type WorkspaceDriftItem = wws.DriftItem;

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
};
