import type { ModuleSpec } from '../../lib/moduleTypes';

const logsModule: ModuleSpec = {
  id: 'logs',
  label: 'Logs',
  description: 'Unified live tail with level, regex, JSON pretty-print, and stack folding',
  icon: 'logs',
  order: 30,
  defaultEnabled: true,
  load: () => import('./View.svelte'),
  quickActions: [
    { id: 'qa-logs', label: 'Logs', order: 50, onClick: (ctx) => ctx.toggleLogs() },
  ],
};

export default logsModule;
