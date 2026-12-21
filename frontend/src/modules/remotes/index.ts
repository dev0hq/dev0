import type { ModuleSpec } from '../../lib/moduleTypes';

const remotesModule: ModuleSpec = {
  id: 'remotes',
  label: 'Remotes',
  description: 'Remote SSH devboxes, systemd/supervisord control, logs, and loopback tunnel matrix',
  icon: 'server',
  order: 16,
  defaultEnabled: true,
  keepAlive: false,
  load: () => import('./View.svelte'),
};

export default remotesModule;
