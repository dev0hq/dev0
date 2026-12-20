import type { ModuleSpec } from '../../lib/moduleTypes';

const logsModule: ModuleSpec = {
  id: 'logs',
  label: 'Logs',
  description: 'Unified live tail with level, regex, JSON pretty-print, and stack folding',
  icon: 'logs',
  order: 30,
  defaultEnabled: true,
  load: () => import('./View.svelte'),
  commands: (ctx) => [
    {
      id: 'open-logs',
      label: 'Open Logs',
      group: 'Logs',
      keywords: ['logs', 'events', 'tail', 'errors'],
      action: () => ctx.selectView('logs'),
    },
    {
      id: 'toggle-log-drawer',
      label: 'Toggle system log drawer',
      group: 'Logs',
      shortcut: ctx.cfg.keybindings?.logs || 'Ctrl+`',
      keywords: ['drawer', 'console', 'output', 'logs'],
      action: () => ctx.toggleLogs(),
    },
  ],
  quickActions: [{ id: 'qa-logs', label: 'Logs', order: 50, onClick: (ctx) => ctx.selectView('logs') }],
};

export default logsModule;
