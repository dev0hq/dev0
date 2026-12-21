import type { UiMenuItem, UiTabItem } from '../../components/ui';
import type { CodeEditorLang } from '../../components/ui';
import type { EditorInfo, PHPVersion, Site } from '../../lib/types';

export type EditorMode = 'env' | 'hosts' | 'manifest' | 'vhost' | 'gitdiff';
export type InspectorTab = EditorMode | 'watchers' | 'share';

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
    onCopyUrl: (site: Site) => void;
    onEnableTLS: (site: Site) => void;
    onRemoveManualSite: (site: Site) => void;
  },
): UiMenuItem[] {
  const items: UiMenuItem[] = [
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
  ];
  if (site.manual) {
    items.push(
      { kind: 'separator', id: 'sep-rm' },
      {
        id: 'unregister',
        label: 'Unregister',
        icon: 'trash',
        danger: true,
        onSelect: () => handlers.onRemoveManualSite(site),
      },
    );
  }
  return items;
}
