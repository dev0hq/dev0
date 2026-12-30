import type { ModuleSpec } from '../../lib/moduleTypes';
import WorkspacesIcon from './WorkspacesIcon.svelte';

const workspacesModule: ModuleSpec = {
  id: 'workspaces',
  label: 'Workspaces',
  description: 'Declarative .dev0.json v10 manifests, lockfile drift, and fail-closed trust approval',
  icon: 'layers',
  iconComponent: WorkspacesIcon,
  order: 15,
  group: 'stack',
  groupOrder: 30,
  defaultEnabled: true,
  keepAlive: false,
  load: () => import('./View.svelte'),
};

export default workspacesModule;
