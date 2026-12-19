import type { ModuleSpec } from '../../lib/moduleTypes';
import { coreApi } from '../../lib/coreApi';

const settingsModule: ModuleSpec = {
  id: 'settings',
  label: 'Settings',
  description: 'Theme, density, modules, config.json, services.d manifests, directories',
  icon: 'settings',
  order: 999,
  defaultEnabled: true,
  pinnedBottom: true,
  required: true,
  load: () => import('./View.svelte'),
  commands: (ctx) => [
    {
      id: 'run-doctor',
      label: 'Run dev0 doctor diagnostics',
      group: 'Diagnostics',
      action: () => ctx.openModal('doctor'),
    },
    {
      id: 'open-base',
      label: 'Open dev0 config folder',
      group: 'Directory',
      action: () => coreApi.openPath('base'),
    },
  ],
  quickActions: [
    { id: 'qa-settings', label: 'Settings', order: 30, onClick: (ctx) => ctx.selectView('settings') },
    { id: 'qa-doctor', label: 'Doctor', order: 40, onClick: (ctx) => ctx.openModal('doctor') },
  ],
  modals: [
    { id: 'doctor', load: () => import('./DoctorModalHost.svelte') },
  ],
};

export default settingsModule;
