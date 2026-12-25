import { sitesApi } from '../../modules/sites/api';
import type { UiMenuItem, UiTabItem } from '../../components/ui';
import type { CodeEditorLang } from '../../components/ui';
import type { EditorInfo, NodeVersion, PHPVersion, Site, SiteNodeVersion, WatcherStatus } from '../../lib/types';

export function normalizeWatcherPath(raw?: string): string {
  const clean = (raw ?? '').trim().replace(/\\/g, '/').replace(/\/+$/, '');
  if (!clean) return '';
  return /^[a-z]:\//i.test(clean) ? clean.toLowerCase() : clean;
}

export function watcherMatchesSite(w: WatcherStatus, site: Site): boolean {
  if (w.site === site.name) return true;
  const sitePath = normalizeWatcherPath(site.path);
  const watchDir = normalizeWatcherPath(w.workDir);
  if (!sitePath || !watchDir) return false;
  return watchDir === sitePath || watchDir.startsWith(`${sitePath}/`);
}

export function summarizeWorktreeStacks(stacks: { domain: string; siteDomain: string }[]) {
  const domains = new Set<string>();
  const countByParent = new Map<string, number>();
  for (const w of stacks) {
    domains.add(w.domain.toLowerCase());
    const key = w.siteDomain.toLowerCase();
    countByParent.set(key, (countByParent.get(key) ?? 0) + 1);
  }
  return { domains, countByParent };
}

export function filterSitesList(
  sites: Site[],
  query: string,
  worktreeFilter: 'all' | 'worktrees',
  worktreeDomainSet: Set<string>,
): Site[] {
  const base =
    worktreeFilter === 'worktrees' ? sites.filter((s) => worktreeDomainSet.has(s.domain.toLowerCase())) : sites;
  const q = query.trim().toLowerCase();
  if (!q) return base;
  return base.filter(
    (s) =>
      s.domain.toLowerCase().includes(q) ||
      s.name.toLowerCase().includes(q) ||
      s.runtime.toLowerCase().includes(q) ||
      (s.git.branch || '').toLowerCase().includes(q),
  );
}

export function isEditableTarget(el: EventTarget | null): boolean {
  if (!(el instanceof HTMLElement)) return false;
  const tag = el.tagName;
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || el.isContentEditable) return true;
  return Boolean(el.closest('.cm-editor, [role="dialog"]'));
}

export interface SiteMetaProps {
  phpVersions: PHPVersion[];
  nodeVersions: NodeVersion[];
  siteNodeVersion: SiteNodeVersion;
  configuredNodeVersion: string;
  aliases: string[];
  aliasesOpen: boolean;
  aliasesBusy: boolean;
  runtimeBusy: boolean;
  onToggleAliases: () => void;
  onSaveAliases: (next: string[]) => Promise<boolean>;
  onSetPHPVersion: (ver: string) => void;
  onSetNodeVersion: (ver: string) => void;
}

export function createGitWriteHandlers(onRefresh: () => void) {
  return {
    onStageFiles: async (repo: string, paths: string[]) => {
      await sitesApi.gitStageFiles(repo, paths);
      onRefresh();
    },
    onUnstageFiles: async (repo: string, paths: string[]) => {
      await sitesApi.gitUnstageFiles(repo, paths);
      onRefresh();
    },
    onCommit: async (repo: string, msg: string) => {
      const hash = await sitesApi.gitCommit(repo, msg);
      onRefresh();
      return hash;
    },
    onPush: async (repo: string, remote: string, branch: string, setUpstream: boolean) => {
      await sitesApi.gitPush(repo, remote, branch, setUpstream);
      onRefresh();
    },
    onFetch: async (repo: string, remote: string) => {
      await sitesApi.gitFetch(repo, remote);
      onRefresh();
    },
    onDeleteBranch: async (repo: string, branch: string, force: boolean) => {
      await sitesApi.gitDeleteBranch(repo, branch, force);
      onRefresh();
    },
    onRefreshWorktrees: (repo: string) => sitesApi.gitListWorktrees(repo),
    onRemoveWorktree: async (repo: string, wtPath: string, force: boolean) => {
      await sitesApi.gitRemoveWorktree(repo, wtPath, force);
      onRefresh();
    },
  };
}

export type EditorMode = 'env' | 'hosts' | 'manifest' | 'vhost' | 'gitdiff';
export type InspectorTab = EditorMode | 'watchers' | 'worktrees' | 'share';

export function worktreeSlug(branch: string): string {
  const lower = branch.trim().toLowerCase();
  let out = '';
  let prevDash = false;
  for (const ch of lower) {
    if ((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9')) {
      out += ch;
      prevDash = false;
    } else if (!prevDash && out.length > 0) {
      out += '-';
      prevDash = true;
    }
  }
  const trimmed = out
    .replace(/^-+|-+$/g, '')
    .slice(0, 50)
    .replace(/-+$/g, '');
  return trimmed || 'wt';
}

export function isProdDbEnv(env?: string): boolean {
  const low = (env ?? '').trim().toLowerCase();
  if (!low) return false;
  return (
    low === 'prod' ||
    low === 'production' ||
    low.startsWith('prod-') ||
    low.startsWith('prod_') ||
    low.startsWith('production-') ||
    low.startsWith('production_')
  );
}

export const SITE_RUNTIME_OPTIONS = [
  { value: 'php', label: 'php' },
  { value: 'proxy', label: 'proxy' },
  { value: 'static', label: 'static' },
];

export function resolveSitePHPPort(site: Site, phpVersions: PHPVersion[]): number {
  if (site.runtime !== 'php' || phpVersions.length === 0) return 0;
  const pinned = site.manifest?.phpVersion?.trim() ?? '';
  if (pinned) {
    const exact = phpVersions.find((v) => v.version === pinned || v.version.startsWith(pinned));
    if (exact && exact.port > 0) return exact.port;
  }
  return phpVersions[0]?.port ?? 0;
}

export function isSafeHostname(domain: string): boolean {
  const d = domain.trim();
  if (!d || d.length > 253) return false;
  return /^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(\.[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$/.test(d);
}

export function buildInspectorTabs(
  selected: Site | null,
  watchersCount: number,
  shareTunnelsCount: number,
  worktreesCount = 0,
): UiTabItem[] {
  const items: UiTabItem[] = [{ id: 'env', label: '.env' }];
  if (selected?.git.isRepo) {
    items.push({ id: 'gitdiff', label: 'Diff' });
  }
  items.push(
    { id: 'vhost', label: 'Vhost' },
    { id: 'manifest', label: '.dev0.json' },
    { id: 'hosts', label: 'Hosts' },
    {
      id: 'watchers',
      label: 'Watchers & Git',
      count: watchersCount > 0 ? watchersCount : undefined,
    },
    {
      id: 'worktrees',
      label: 'Worktrees',
      count: worktreesCount > 0 ? worktreesCount : undefined,
    },
    {
      id: 'share',
      label: 'Share',
      count: shareTunnelsCount > 0 ? shareTunnelsCount : undefined,
    },
  );
  return items;
}

export function getEditorAriaLabel(editorMode: EditorMode, selected: Site | null): string {
  if (editorMode === 'hosts') return 'Windows hosts block preview (read-only)';
  if (editorMode === 'gitdiff') return `Git diff for ${selected?.name ?? 'site'} (read-only)`;
  if (editorMode === 'vhost') return `Nginx vhost for ${selected?.domain ?? 'site'} (read-only)`;
  if (editorMode === 'manifest') return `.dev0.json manifest for ${selected?.name ?? 'site'} (read-only)`;
  return `.env file for ${selected?.domain ?? 'site'}`;
}

export function getEditorLang(editorMode: EditorMode): CodeEditorLang {
  if (editorMode === 'env') return 'env';
  if (editorMode === 'gitdiff') return 'diff';
  if (editorMode === 'manifest') return 'json';
  if (editorMode === 'vhost' || editorMode === 'hosts') return 'conf';
  return 'text';
}

export function buildManifestPreview(
  selected: Site,
  phpVersions: PHPVersion[],
  defaultEditor: string,
  foundEditors: EditorInfo[],
): string {
  return selected.manifest
    ? JSON.stringify(selected.manifest, null, 2)
    : JSON.stringify(
        {
          name: selected.name,
          runtime: selected.runtime,
          phpVersion: phpVersions[0]?.version ?? '8.3',
          editor: defaultEditor || foundEditors[0]?.id || 'vscode',
          services: ['nginx', 'php'],
          watchers: [{ name: 'dev', command: 'npm run dev' }],
        },
        null,
        2,
      );
}

export function buildSiteMenuItems(
  site: Site,
  handlers: {
    onOpenShell?: (site: Site) => void;
    onOpenExplorer?: (site: Site) => void;
    onJumpHttp?: (url: string) => void;
    onJumpLogs?: () => void;
    onToggleAliases?: (site: Site) => void;
    onCopyUrl: (site: Site) => void;
    onEnableTLS: (site: Site) => void;
    onRemoveManualSite: (site: Site) => void;
  },
): UiMenuItem[] {
  const siteUrl = `${site.tlsEnabled ? 'https' : 'http'}://${site.domain}`;
  const items: UiMenuItem[] = [];
  if (handlers.onOpenShell) {
    items.push({
      id: 'stack-shell',
      label: 'Stack Shell',
      icon: 'terminal',
      onSelect: () => handlers.onOpenShell?.(site),
    });
  }
  if (handlers.onOpenExplorer) {
    items.push({
      id: 'explorer',
      label: 'Open in Explorer',
      icon: 'folder',
      onSelect: () => handlers.onOpenExplorer?.(site),
    });
  }
  if (handlers.onJumpHttp) {
    items.push({
      id: 'http',
      label: 'HTTP tester',
      icon: 'http',
      onSelect: () => handlers.onJumpHttp?.(siteUrl),
    });
  }
  if (handlers.onJumpLogs) {
    items.push({
      id: 'logs',
      label: 'Logs',
      icon: 'logs',
      onSelect: () => handlers.onJumpLogs?.(),
    });
  }
  if (items.length > 0) {
    items.push({ kind: 'separator', id: 'sep-nav' });
  }
  if (handlers.onToggleAliases) {
    items.push({
      id: 'aliases',
      label: 'Aliases',
      icon: 'link',
      onSelect: () => handlers.onToggleAliases?.(site),
    });
  }
  items.push(
    {
      id: 'copy-url',
      label: 'Copy URL',
      icon: 'copy',
      onSelect: () => handlers.onCopyUrl(site),
    },
    {
      id: 'tls',
      label: site.tlsEnabled ? 'Renew TLS' : 'Enable TLS',
      icon: 'lock',
      onSelect: () => handlers.onEnableTLS(site),
    },
  );
  if (site.manual) {
    items.push(
      { kind: 'separator', id: 'sep-rm' },
      {
        id: 'unregister',
        label: 'Remove',
        icon: 'trash',
        danger: true,
        onSelect: () => handlers.onRemoveManualSite(site),
      },
    );
  }
  return items;
}
