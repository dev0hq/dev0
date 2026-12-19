import * as wailsSites from '../../../wailsjs/go/app/SitesAPI';
import type { scaffold as wscaffold } from '../../../wailsjs/go/models';
import { invoke } from '../../lib/invoke';
import type { QuickAppRequest, QuickAppResult, ShareTunnelInfo, Site, VhostSyncResult } from '../../lib/types';

export const sitesApi = {
  listSites: () => invoke<Site[]>('SitesAPI', 'ListSites', () => wailsSites.ListSites(), () => []),
  readSiteEnv: (dir: string) => invoke<string>('SitesAPI', 'ReadSiteEnv', () => wailsSites.ReadSiteEnv(dir), () => ''),
  writeSiteEnv: (dir: string, content: string) => invoke<string>('SitesAPI', 'WriteSiteEnv', () => wailsSites.WriteSiteEnv(dir, content)),
  enableSiteTLS: (domain: string) => invoke<string>('SitesAPI', 'EnableSiteTLS', () => wailsSites.EnableSiteTLS(domain)),
  trustLocalCA: () => invoke<void>('SitesAPI', 'TrustLocalCA', () => wailsSites.TrustLocalCA()),
  previewHostsBlock: () => invoke<string>('SitesAPI', 'PreviewHostsBlock', () => wailsSites.PreviewHostsBlock(), () => '# BEGIN DEV0\n# END DEV0'),
  syncHostsElevated: () => invoke<void>('SitesAPI', 'SyncHostsElevated', () => wailsSites.SyncHostsElevated()),
  renderSiteNginxVhost: (domain: string) => invoke<string>('SitesAPI', 'RenderSiteNginxVhost', () => wailsSites.RenderSiteNginxVhost(domain), () => ''),
  syncVhostsNow: (reload = true) => invoke<VhostSyncResult>('SitesAPI', 'SyncVhostsNow', () => wailsSites.SyncVhostsNow(reload)),
  createSiteScaffold: (name: string, kind: string) => invoke<Site>('SitesAPI', 'CreateSiteScaffold', () => wailsSites.CreateSiteScaffold(name, kind)),
  quickCreateApp: (req: QuickAppRequest) => invoke<QuickAppResult>('SitesAPI', 'QuickCreateApp', () => wailsSites.QuickCreateApp(req as wscaffold.Request)),
  gitDiff: (dir: string) => invoke<string>('SitesAPI', 'GitDiff', () => wailsSites.GitDiff(dir), () => ''),
  gitBranches: (dir: string) => invoke<string[]>('SitesAPI', 'GitBranches', () => wailsSites.GitBranches(dir), () => []),
  gitCheckout: (dir: string, branch: string) => invoke<string>('SitesAPI', 'GitCheckout', () => wailsSites.GitCheckout(dir, branch)),
  gitPull: (dir: string) => invoke<string>('SitesAPI', 'GitPull', () => wailsSites.GitPull(dir)),
  gitStash: (dir: string, action: 'push' | 'pop') => invoke<string>('SitesAPI', 'GitStash', () => wailsSites.GitStash(dir, action)),
  gitCreateWorktree: (repoDir: string, branch: string) => invoke<string>('SitesAPI', 'GitCreateWorktree', () => wailsSites.GitCreateWorktree(repoDir, branch)),
  listShareProviders: () => invoke<string[]>('SitesAPI', 'ListShareProviders', () => wailsSites.ListShareProviders(), () => ['cloudflared', 'ngrok']),
  startShareTunnel: (site: string, provider: string, localUrl: string) =>
    invoke<ShareTunnelInfo>('SitesAPI', 'StartShareTunnel', () => wailsSites.StartShareTunnel(site, provider, localUrl)),
  stopShareTunnel: (site: string) => invoke<void>('SitesAPI', 'StopShareTunnel', () => wailsSites.StopShareTunnel(site)),
  listShareTunnels: () => invoke<ShareTunnelInfo[]>('SitesAPI', 'ListShareTunnels', () => wailsSites.ListShareTunnels(), () => []),
};
