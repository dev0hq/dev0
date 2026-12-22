import type { CommandEntry, ModuleSpec } from '../../lib/moduleTypes';
import type { Site } from '../../lib/types';

const terminalModule: ModuleSpec = {
  id: 'terminal',
  label: 'Terminal',
  description: 'Local interactive shell tabs rooted at any project directory',
  icon: 'terminal',
  order: 90,
  group: 'remote',
  groupOrder: 10,
  defaultEnabled: true,
  keepAlive: true,
  load: () => import('./View.svelte'),
  commands: (ctx) => {
    const sites = ctx.getData<Site[]>('sites', []);
    const base: CommandEntry[] = [
      {
        id: 'terminal-open',
        label: 'Open Terminal',
        group: 'Terminal',
        keywords: ['shell', 'console', 'pty', 'cli'],
        action: () => ctx.selectView('terminal'),
      },
      {
        id: 'terminal-new-tab',
        label: 'Terminal: New shell tab',
        group: 'Terminal',
        shortcut: 'Ctrl+Shift+T',
        keywords: ['tab', 'shell', 'pty'],
        action: async () => {
          await ctx.selectView('terminal');
          ctx.emit('terminal:action', 'new-tab');
        },
      },
      {
        id: 'terminal-split',
        label: 'Terminal: Toggle split pane',
        group: 'Terminal',
        shortcut: 'Ctrl+Shift+\\',
        keywords: ['split', 'pane', 'horizontal'],
        action: async () => {
          await ctx.selectView('terminal');
          ctx.emit('terminal:action', 'split-horizontal');
        },
      },
      {
        id: 'terminal-clear',
        label: 'Terminal: Clear active buffer',
        group: 'Terminal',
        shortcut: 'Ctrl+Shift+K',
        keywords: ['clear', 'scrollback', 'reset'],
        action: async () => {
          await ctx.selectView('terminal');
          ctx.emit('terminal:action', 'clear');
        },
      },
      {
        id: 'terminal-find',
        label: 'Terminal: Find in scrollback',
        group: 'Terminal',
        shortcut: 'Ctrl+F',
        keywords: ['search', 'find', 'scrollback'],
        action: async () => {
          await ctx.selectView('terminal');
          ctx.emit('terminal:action', 'find');
        },
      },
      {
        id: 'terminal-dispatch-git-status',
        label: 'Terminal: Run git status in active shell',
        group: 'Terminal',
        keywords: ['git', 'status', 'task', 'dispatch'],
        action: async () => {
          await ctx.selectView('terminal');
          ctx.emit('terminal:dispatch', { command: 'git status', execute: true });
        },
      },
    ];
    const siteOpenCmds: CommandEntry[] = sites.slice(0, 8).map((s) => ({
      id: `terminal-site-${s.id || s.domain}`,
      label: `Terminal: Open shell at ${s.domain || s.name}`,
      group: 'Terminal',
      keywords: [s.name, s.domain, s.path, 'shell'],
      action: async () => {
        await ctx.selectView('terminal');
        ctx.emit('terminal:open', { workDir: s.path, title: s.name || s.domain });
      },
    }));
    return [...base, ...siteOpenCmds];
  },
};

export default terminalModule;
