export interface ModuleDefinition {
  id: string;
  label: string;
  description: string;
  icon:
    | 'services'
    | 'sites'
    | 'logs'
    | 'ssh'
    | 'database'
    | 'redis'
    | 'http'
    | 'reviews'
    | 'terminal'
    | 'settings';
  pinnedBottom?: boolean;
  keepAlive?: boolean;
}

// Single source of truth for left rail tabs, module toggles in Settings, and Ctrl+K palette.
// Adding a future module (e.g., Mailpit inbox, Queues, Webhooks) requires one entry here.
export const MODULE_REGISTRY: ModuleDefinition[] = [
  {
    id: 'services',
    label: 'Services',
    description: 'Managed local daemons declared in services.d/*.json',
    icon: 'services',
  },
  {
    id: 'sites',
    label: 'Sites',
    description: 'Auto-discovered .test projects, Git badges, .env, .dev0.json, watchers',
    icon: 'sites',
  },
  {
    id: 'logs',
    label: 'Logs',
    description: 'Unified live tail with level, regex, JSON pretty-print, and stack folding',
    icon: 'logs',
  },
  {
    id: 'ssh',
    label: 'SSH',
    description: 'Multi-tab SSH sessions, bastion hosts, SFTP, deploy snippets, share tunnels',
    icon: 'ssh',
    keepAlive: true,
  },
  {
    id: 'database',
    label: 'Databases',
    description: 'MySQL, PostgreSQL, SQLite over SSH with backups and schema diff',
    icon: 'database',
  },
  {
    id: 'redis',
    label: 'Redis',
    description: 'Cursor-based SCAN namespace viewer, TTL editor, safe-mode console',
    icon: 'redis',
  },
  {
    id: 'http',
    label: 'HTTP',
    description: 'Local API request tester and webhook catcher/replayer',
    icon: 'http',
  },
  {
    id: 'reviews',
    label: 'Reviews',
    description: 'Read-only GitHub and GitLab PR/MR inbox via PAT in Credential Manager',
    icon: 'reviews',
  },
  {
    id: 'terminal',
    label: 'Terminal',
    description: 'Local Windows ConPTY tabs rooted at any project directory',
    icon: 'terminal',
    keepAlive: true,
  },
  {
    id: 'settings',
    label: 'Settings',
    description: 'Theme, density, modules, config.json, services.d manifests, directories',
    icon: 'settings',
    pinnedBottom: true,
  },
];

export interface CommandEntry {
  id: string;
  label: string;
  group: string;
  action: () => void;
}
