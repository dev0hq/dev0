import type { ModuleSpec } from '../../lib/moduleTypes';

const sshModule: ModuleSpec = {
  id: 'ssh',
  label: 'SSH',
  description: 'Multi-tab SSH sessions, bastion hosts, SFTP, deploy snippets, share tunnels',
  icon: 'ssh',
  order: 40,
  group: 'remote',
  groupOrder: 20,
  defaultEnabled: true,
  keepAlive: true,
  load: () => import('./View.svelte'),
};

export default sshModule;
