import type { ModuleSpec } from '../../lib/moduleTypes';

const terminalModule: ModuleSpec = {
  id: 'terminal',
  label: 'Terminal',
  description: 'Local Windows ConPTY tabs rooted at any project directory',
  icon: 'terminal',
  order: 90,
  group: 'remote',
  groupOrder: 10,
  defaultEnabled: true,
  keepAlive: true,
  load: () => import('./View.svelte'),
};

export default terminalModule;
