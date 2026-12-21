import type { ModuleSpec } from '../../lib/moduleTypes';

const databaseModule: ModuleSpec = {
  id: 'database',
  label: 'Databases',
  description: 'MySQL, PostgreSQL, SQLite over SSH with backups and schema diff',
  icon: 'database',
  order: 50,
  group: 'data',
  groupOrder: 10,
  defaultEnabled: true,
  keepAlive: true,
  load: () => import('./View.svelte'),
  commands: (ctx) => [
    {
      id: 'open-database',
      label: 'Open Databases',
      group: 'Navigation',
      keywords: ['db', 'sql', 'sqlite', 'postgres', 'mysql', 'query'],
      action: () => ctx.selectView('database'),
    },
  ],
};

export default databaseModule;
