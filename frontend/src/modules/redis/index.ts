import type { ModuleSpec } from '../../lib/moduleTypes';

const redisModule: ModuleSpec = {
  id: 'redis',
  label: 'Redis',
  description: 'Cursor-based SCAN namespace viewer, TTL inspector, and safe-mode console',
  icon: 'redis',
  order: 60,
  defaultEnabled: true,
  keepAlive: true,
  load: () => import('./View.svelte'),
};

export default redisModule;
