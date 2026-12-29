import * as wailsSites from '../../../bindings/github.com/dev0hq/dev0/internal/app/sitesapi';
import type * as wapp from '../../../bindings/github.com/dev0hq/dev0/internal/app/models';
import type * as wscaffold from '../../../bindings/github.com/dev0hq/dev0/internal/scaffold/models';
import type * as wstore from '../../../bindings/github.com/dev0hq/dev0/internal/store/models';
import { invoke } from '../../lib/invoke';
import type {
  DNSStatus,
  ProjectTask,
  QuickAppRequest,
  QuickAppResult,
  RegisteredSite,
  ShareProviderStatus,
  ShareTunnelInfo,
  ShareTunnelRequest,
  Site,
  VhostSyncResult,
  WorktreeInfo,
} from '../../lib/types';

export interface WorktreeStackRequest {
  site: string;
  branch: string;
  cloneDb?: boolean;
  dbConnId?: string;
  enableTls?: boolean;
  redisPrefix?: string;
  redisConnId?: string;
  confirmProd?: boolean;
  runHooks?: boolean;
  skipTemplate?: boolean;
}

export interface WorktreeStack {
  id: string;
  siteId: string;
  siteDomain: string;
  repoPath: string;
  branch: string;
  slug: string;
  worktreePath: string;
  domain: string;
  tlsEnabled: boolean;
  certFile?: string;
  keyFile?: string;
  dbConnId?: string;
  dbEngine?: string;
  sourceDb?: string;
  clonedDb?: string;
  clonedDbPath?: string;
  redisPrefix?: string;
  envBackup?: string;
  status: string;
  createdAt: string;
  updatedAt: string;
}

export const sitesApi = {
  listSites: () =>
    invoke<Site[]>(
      'SitesAPI',
      'ListSites',
      () => wailsSites.ListSites(),
      () => [],
    ),
  listRegisteredSites: () =>
    invoke<RegisteredSite[]>(
      'SitesAPI',
      'ListRegisteredSites',
      () => wailsSites.ListRegisteredSites(),
      () => [],
    ),
  registerSite: (site: RegisteredSite) =>
    invoke<RegisteredSite>('SitesAPI', 'RegisterSite', () =>
      wailsSites.RegisterSite(site as unknown as wstore.RegisteredSite),
    ),
  removeRegisteredSite: (id: string) =>
    invoke<void>('SitesAPI', 'RemoveRegisteredSite', () => wailsSites.RemoveRegisteredSite(id)),
  readSiteEnv: (dir: string) =>
    invoke<string>(
      'SitesAPI',
      'ReadSiteEnv',
      () => wailsSites.ReadSiteEnv(dir),
      () => '',
    ),
  writeSiteEnv: (dir: string, content: string) =>
    invoke<string>('SitesAPI', 'WriteSiteEnv', () => wailsSites.WriteSiteEnv(dir, content)),
  enableSiteTLS: (domain: string) =>
    invoke<string>('SitesAPI', 'EnableSiteTLS', () => wailsSites.EnableSiteTLS(domain)),
  trustLocalCA: () => invoke<void>('SitesAPI', 'TrustLocalCA', () => wailsSites.TrustLocalCA()),
  previewHostsBlock: () =>
    invoke<string>(
      'SitesAPI',
      'PreviewHostsBlock',
      () => wailsSites.PreviewHostsBlock(),
      () => '# BEGIN DEV0\n# END DEV0',
    ),
  syncHostsElevated: () => invoke<void>('SitesAPI', 'SyncHostsElevated', () => wailsSites.SyncHostsElevated()),
  renderSiteNginxVhost: (domain: string) =>
    invoke<string>(
      'SitesAPI',
      'RenderSiteNginxVhost',
      () => wailsSites.RenderSiteNginxVhost(domain),
      () => '',
    ),
  syncVhostsNow: (reload = true) =>
    invoke<VhostSyncResult>('SitesAPI', 'SyncVhostsNow', () => wailsSites.SyncVhostsNow(reload)),
  quickCreateApp: (req: QuickAppRequest) =>
    invoke<QuickAppResult>('SitesAPI', 'QuickCreateApp', () =>
      wailsSites.QuickCreateApp(req as unknown as wscaffold.Request),
    ),
  gitDiff: (dir: string) =>
    invoke<string>(
      'SitesAPI',
      'GitDiff',
      () => wailsSites.GitDiff(dir),
      () => '',
    ),
  gitBranches: (dir: string) =>
    invoke<string[]>(
      'SitesAPI',
      'GitBranches',
      () => wailsSites.GitBranches(dir),
      () => [],
    ),
  gitCheckout: (dir: string, branch: string) =>
    invoke<string>('SitesAPI', 'GitCheckout', () => wailsSites.GitCheckout(dir, branch)),
  gitPull: (dir: string) => invoke<string>('SitesAPI', 'GitPull', () => wailsSites.GitPull(dir)),
  gitStash: (dir: string, action: 'push' | 'pop') =>
    invoke<string>('SitesAPI', 'GitStash', () => wailsSites.GitStash(dir, action)),
  gitCreateWorktree: (repoDir: string, branch: string) =>
    invoke<string>('SitesAPI', 'GitCreateWorktree', () => wailsSites.GitCreateWorktree(repoDir, branch)),
  listShareProviders: () =>
    invoke<string[]>(
      'SitesAPI',
      'ListShareProviders',
      () => wailsSites.ListShareProviders(),
      () => ['cloudflared', 'ngrok'],
    ),
  listShareProviderStatuses: () =>
    invoke<ShareProviderStatus[]>(
      'SitesAPI',
      'ListShareProviderStatuses',
      () => wailsSites.ListShareProviderStatuses(),
      () => [
        { name: 'cloudflared', binaryName: 'cloudflared', installed: true },
        { name: 'ngrok', binaryName: 'ngrok', installed: false },
        { name: 'zrok', binaryName: 'zrok', installed: false },
        { name: 'localtunnel', binaryName: 'lt', installed: false },
      ],
    ),
  startShareTunnel: (site: string, provider: string, localUrl: string) =>
    invoke<ShareTunnelInfo>('SitesAPI', 'StartShareTunnel', () =>
      wailsSites.StartShareTunnel(site, provider, localUrl),
    ),
  stopShareTunnel: (site: string) =>
    invoke<void>('SitesAPI', 'StopShareTunnel', () => wailsSites.StopShareTunnel(site)),
  listShareTunnels: () =>
    invoke<ShareTunnelInfo[]>(
      'SitesAPI',
      'ListShareTunnels',
      () => wailsSites.ListShareTunnels(),
      () => [],
    ),
  getSiteAliases: (siteID: string) =>
    invoke<string[]>(
      'SitesAPI',
      'GetSiteAliases',
      () => wailsSites.GetSiteAliases(siteID),
      () => [],
    ),
  setSiteAliases: (siteID: string, aliases: string[]) =>
    invoke<void>('SitesAPI', 'SetSiteAliases', () => wailsSites.SetSiteAliases(siteID, aliases)),
  getDNSStatus: () =>
    invoke<DNSStatus>(
      'SitesAPI',
      'GetDNSStatus',
      () => wailsSites.GetDNSStatus(),
      () => ({ running: false, listenAddr: '', port: 5353, tld: 'test', queries: 0 }),
    ),
  setLoopbackDNS: (enabled: boolean, port: number) =>
    invoke<DNSStatus>('SitesAPI', 'SetLoopbackDNS', () => wailsSites.SetLoopbackDNS(enabled, port)),
  generateWebServerConfig: (server: string) =>
    invoke<string>('SitesAPI', 'GenerateWebServerConfig', () => wailsSites.GenerateWebServerConfig(server)),
  gitStageFiles: (repoPath: string, paths: string[]) =>
    invoke<void>('SitesAPI', 'GitStageFiles', () => wailsSites.GitStageFiles(repoPath, paths)),
  gitUnstageFiles: (repoPath: string, paths: string[]) =>
    invoke<void>('SitesAPI', 'GitUnstageFiles', () => wailsSites.GitUnstageFiles(repoPath, paths)),
  gitCommit: (repoPath: string, message: string) =>
    invoke<string>('SitesAPI', 'GitCommit', () => wailsSites.GitCommit(repoPath, message)),
  gitPush: (repoPath: string, remote: string, branch: string, setUpstream: boolean) =>
    invoke<void>('SitesAPI', 'GitPush', () => wailsSites.GitPush(repoPath, remote, branch, setUpstream)),
  gitFetch: (repoPath: string, remote: string) =>
    invoke<void>('SitesAPI', 'GitFetch', () => wailsSites.GitFetch(repoPath, remote)),
  gitDeleteBranch: (repoPath: string, branch: string, force: boolean) =>
    invoke<void>('SitesAPI', 'GitDeleteBranch', () => wailsSites.GitDeleteBranch(repoPath, branch, force)),
  gitListWorktrees: (repoPath: string) =>
    invoke<WorktreeInfo[]>(
      'SitesAPI',
      'GitListWorktrees',
      () => wailsSites.GitListWorktrees(repoPath),
      () => [],
    ),
  gitRemoveWorktree: (repoPath: string, wtPath: string, force: boolean) =>
    invoke<void>('SitesAPI', 'GitRemoveWorktree', () => wailsSites.GitRemoveWorktree(repoPath, wtPath, force)),
  setTunnelToken: (provider: string, token: string) =>
    invoke<void>('SitesAPI', 'SetTunnelToken', () => wailsSites.SetTunnelToken(provider, token)),
  deleteTunnelToken: (provider: string) =>
    invoke<void>('SitesAPI', 'DeleteTunnelToken', () => wailsSites.DeleteTunnelToken(provider)),
  hasTunnelToken: (provider: string) =>
    invoke<boolean>(
      'SitesAPI',
      'HasTunnelToken',
      () => wailsSites.HasTunnelToken(provider),
      () => false,
    ),
  startShareWithOptions: (req: ShareTunnelRequest) =>
    invoke<ShareTunnelInfo>('SitesAPI', 'StartShareWithOptions', () =>
      wailsSites.StartShareWithOptions(req as unknown as wapp.ShareTunnelRequest),
    ),
  listSiteTasks: (sitePath: string) =>
    invoke<ProjectTask[]>(
      'SitesAPI',
      'ListSiteTasks',
      () => wailsSites.ListSiteTasks(sitePath),
      () => [],
    ),
  setSitePHPVersion: (sitePath: string, phpVersion: string) =>
    invoke<void>('SitesAPI', 'SetSitePHPVersion', () => wailsSites.SetSitePHPVersion(sitePath, phpVersion)),
  provisionWorktreeStack: (req: WorktreeStackRequest) =>
    invoke<WorktreeStack>('SitesAPI', 'ProvisionWorktreeStack', () =>
      wailsSites.ProvisionWorktreeStack(req as unknown as wapp.WorktreeStackRequest),
    ),
  listWorktreeStacks: (siteFilter = '') =>
    invoke<WorktreeStack[]>(
      'SitesAPI',
      'ListWorktreeStacks',
      () => wailsSites.ListWorktreeStacks(siteFilter),
      () => [],
    ),
  teardownWorktreeStack: (stackId: string, force = false) =>
    invoke<void>('SitesAPI', 'TeardownWorktreeStack', () => wailsSites.TeardownWorktreeStack(stackId, force)),
  getWorktreeTeardownPrompt: (stackId: string, prClosed = false) =>
    invoke<wapp.WorktreeTeardownPrompt>(
      'SitesAPI',
      'GetWorktreeTeardownPrompt',
      () => wailsSites.GetWorktreeTeardownPrompt(stackId, prClosed),
      () => ({
        stackId,
        domain: '',
        branch: '',
        promptOnPrClose: false,
        hasClonedDb: false,
        hasRedisPrefix: false,
        hasPreTeardown: false,
        requiresConfirm: false,
        message: 'Tear down worktree stack?',
      }),
    ),
  teardownWorktreeStackWithOptions: (
    stackId: string,
    force = false,
    confirmProd = false,
    runHooks = false,
    redisConnId = '',
  ) =>
    invoke<void>('SitesAPI', 'TeardownWorktreeStackWithOptions', () =>
      wailsSites.TeardownWorktreeStackWithOptions(stackId, force, confirmProd, runHooks, redisConnId),
    ),
};
