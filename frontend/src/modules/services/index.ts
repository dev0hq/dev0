import type { ModuleSpec, ShellContext } from '../../lib/moduleTypes';
import type { ServiceStatus } from '../../lib/types';
import { coreApi } from '../../lib/coreApi';
import { servicesApi } from './api';

async function refreshMailpit(ctx: ShellContext) {
  await ctx.runDeduped('mailpit', async () => {
    try {
      ctx.setData('mailpitUnread', await servicesApi.mailpitUnread());
    } catch {
      // Mailpit may be stopped; keep last count.
    }
  });
}

const servicesModule: ModuleSpec = {
  id: 'services',
  label: 'Services',
  description: 'Managed local daemons declared in services.d/*.json',
  icon: 'services',
  order: 10,
  defaultEnabled: true,
  load: () => import('./View.svelte'),
  commands: (ctx) => [
    {
      id: 'reload-svc',
      label: 'Reload services.d manifests',
      group: 'Services',
      action: async () => {
        ctx.setData('services', await servicesApi.reloadManifests());
      },
    },
    {
      id: 'open-mailpit',
      label: 'Open Mailpit inbox viewer',
      group: 'Tools',
      action: () => ctx.openModal('mailpit'),
    },
    {
      id: 'open-services',
      label: 'Open services.d folder',
      group: 'Directory',
      action: () => coreApi.openPath('services'),
    },
  ],
  quickActions: [
    { id: 'qa-services', label: 'Services', order: 10, onClick: (ctx) => ctx.selectView('services') },
  ],
  statusItems: [
    {
      id: 'services-running',
      order: 10,
      tone: () => 'ok',
      label: (ctx) => {
        const list = ctx.getData<ServiceStatus[]>('services', []);
        const running = list.filter((s) => s.status === 'running').length;
        return `${running}/${list.length} running`;
      },
      onClick: (ctx) => ctx.selectView('services'),
    },
    {
      id: 'services-mailpit',
      order: 30,
      label: (ctx) => `Mailpit: ${ctx.getData<number>('mailpitUnread', 0)} unread`,
      onClick: (ctx) => ctx.openModal('mailpit'),
    },
    {
      id: 'services-conflicts',
      order: 90,
      tone: () => 'warn',
      visible: (ctx) => ctx.getData<ServiceStatus[]>('services', []).some((s) => s.status === 'conflict'),
      label: (ctx) => {
        const n = ctx.getData<ServiceStatus[]>('services', []).filter((s) => s.status === 'conflict').length;
        return `${n} port conflict`;
      },
    },
  ],
  modals: [
    { id: 'mailpit', load: () => import('./MailpitModalHost.svelte') },
  ],
  onBoot: (ctx) => {
    ctx.on('services:refresh', async () => {
      await ctx.runDeduped('services', async () => {
        ctx.setData('services', await servicesApi.listServices());
      });
    });
    ctx.on('watchers:refresh', async () => {
      await ctx.runDeduped('watchers', async () => {
        try {
          ctx.setData('watchers', await servicesApi.listWatchers());
        } catch (err) {
          ctx.pushLog('watchers', 'err', String(err));
        }
      });
    });
    ctx.on('mailpit:refresh', () => refreshMailpit(ctx));
  },
};

export default servicesModule;
