import type { ModuleSpec } from '../../lib/moduleTypes';

const databaseModule: ModuleSpec = {
  id: 'database',
  label: 'Databases',
  description: 'MySQL, PostgreSQL, SQLite over SSH with backups and schema diff',
  icon: 'database',
  order: 50,
  defaultEnabled: true,
  load: () => import('./View.svelte'),
};

export default databaseModule;
