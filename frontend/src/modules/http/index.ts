import type { ModuleSpec } from '../../lib/moduleTypes';

const httpModule: ModuleSpec = {
  id: 'http',
  label: 'HTTP',
  description: 'Local API request tester and webhook catcher/replayer',
  icon: 'http',
  order: 70,
  group: 'data',
  groupOrder: 30,
  defaultEnabled: true,
  keepAlive: true,
  load: () => import('./View.svelte'),
};

export default httpModule;
