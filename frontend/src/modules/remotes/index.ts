import type { ModuleSpec } from '../../lib/moduleTypes';
import RemotesIcon from './RemotesIcon.svelte';

const remotesModule: ModuleSpec = {
  id: 'remotes',
  label: 'Remotes',
  description: 'Remote SSH devboxes, systemd/supervisord control, logs, and loopback tunnel matrix',
  icon: 'server',
  iconComponent: RemotesIcon,
  order: 16,
  group: 'remote',
  groupOrder: 30,
  defaultEnabled: true,
  keepAlive: false,
  load: () => import('./View.svelte'),
};

export default remotesModule;
