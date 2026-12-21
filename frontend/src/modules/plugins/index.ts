import type { ModuleSpec } from '../../lib/moduleTypes';
import PluginsIcon from './PluginsIcon.svelte';

const pluginsModule: ModuleSpec = {
  id: 'plugins',
  label: 'Plugins',
  description: 'Declarative packs.d presets and approved out-of-process stdio JSON-RPC plugins',
  icon: 'code',
  iconComponent: PluginsIcon,
  order: 105,
  group: 'inspect',
  groupOrder: 30,
  defaultEnabled: false,
  keepAlive: false,
  load: () => import('./View.svelte'),
};

export default pluginsModule;
