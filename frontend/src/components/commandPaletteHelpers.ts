import type { CommandEntry } from '../lib/moduleTypes';
import type { GlobalSearchHit, Site } from '../lib/types';

export const KIND_ORDER = ['site', 'service', 'db_conn', 'db_query', 'http_request', 'ssh_host', 'workspace'];

export const KIND_META: Record<string, { badge: string; group: string }> = {
  site: { badge: 'site', group: 'Search · Sites' },
  service: { badge: 'service', group: 'Search · Services' },
  db_conn: { badge: 'db', group: 'Search · Databases' },
  db_query: { badge: 'query', group: 'Search · Queries' },
  http_request: { badge: 'http', group: 'Search · HTTP' },
  ssh_host: { badge: 'ssh', group: 'Search · SSH' },
  workspace: { badge: 'workspace', group: 'Search · Workspaces' },
};

export type PaletteRow =
  | { key: string; group: string; kind: 'cmd'; cmd: CommandEntry }
  | { key: string; group: string; kind: 'hit'; hit: GlobalSearchHit; badge: string };

export function buildPaletteCommands(opts: {
  pickerMode: 'commands' | 'workspaces';
  commands: CommandEntry[];
  wsSites: Site[];
  wsActiveDir: string;
  onEnterWorkspacePicker: () => void;
  onSwitchWorkspace: (site: Site) => void;
}): CommandEntry[] {
  if (opts.pickerMode === 'workspaces') {
    return opts.wsSites.map((site) => {
      const isCurrent = Boolean(opts.wsActiveDir && opts.wsActiveDir.toLowerCase() === site.path.toLowerCase());
      return {
        id: `ws-switch-${site.path}`,
        label: isCurrent ? `${site.domain || site.name} (active)` : site.domain || site.name,
        group: 'Switch workspace',
        shortcut: site.runtime || undefined,
        keywords: [site.name, site.domain, site.path, site.runtime],
        action: () => opts.onSwitchWorkspace(site),
      };
    });
  }
  if (opts.commands.some((c) => c.id === 'switch-workspace')) return opts.commands;
  return [
    {
      id: 'switch-workspace',
      label: 'Switch workspace…',
      group: 'Workspaces',
      keywords: ['workspace', 'switch', 'project', 'dev0.json', 'up'],
      action: opts.onEnterWorkspacePicker,
    },
    ...opts.commands,
  ];
}

export function filterPaletteCommands(allCommands: CommandEntry[], query: string): CommandEntry[] {
  const q = query.trim().toLowerCase();
  if (!q) return allCommands;
  const parts = q.split(/\s+/);
  return allCommands.filter((cmd) => {
    const hay = [cmd.label, cmd.group, ...(cmd.keywords ?? [])].join(' ').toLowerCase();
    return parts.every((part) => hay.includes(part));
  });
}

export function buildPaletteRows(
  filtered: CommandEntry[],
  pickerMode: 'commands' | 'workspaces',
  query: string,
  searchHits: GlobalSearchHit[],
): PaletteRow[] {
  const out: PaletteRow[] = filtered.map((cmd) => ({ key: `cmd:${cmd.id}`, group: cmd.group, kind: 'cmd', cmd }));
  if (pickerMode !== 'commands' || query.trim().length < 2 || searchHits.length === 0) return out;
  const rank = (k: string) => (KIND_ORDER.indexOf(k) === -1 ? KIND_ORDER.length : KIND_ORDER.indexOf(k));
  const sorted = [...searchHits].sort((a, b) => rank(a.kind) - rank(b.kind) || b.score - a.score);
  for (const hit of sorted) {
    const meta = KIND_META[hit.kind] ?? { badge: hit.kind, group: 'Search · Results' };
    out.push({ key: `hit:${hit.kind}:${hit.id}`, group: meta.group, kind: 'hit', hit, badge: meta.badge });
  }
  return out;
}
