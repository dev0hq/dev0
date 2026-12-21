import type { ModuleSpec, ShellContext } from '../../lib/moduleTypes';
import type { ServiceStatus } from '../../lib/types';
import { coreApi } from '../../lib/coreApi';

const loadServicesApi = () => import('./api').then((m) => m.servicesApi);

async function refreshMailpit(ctx: ShellContext) {
  await ctx.runDeduped('mailpit', async () => {
    try {
      const api = await loadServicesApi();
      ctx.setData('mailpitUnread', await api.mailpitUnread());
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
  group: 'stack',
  groupOrder: 10,
  defaultEnabled: true,
  load: () => import('./View.svelte'),
  badge: (ctx) => {
    const list = ctx.getData<ServiceStatus[]>('services', []);
    const conflicts = list.filter((s) => s.status === 'conflict').length;
    if (conflicts > 0) {
      return {
        tone: 'err',
        title: `${conflicts} port conflict${conflicts === 1 ? '' : 's'}`,
      };
    }
    const unread = ctx.getData<number>('mailpitUnread', 0);
    if (unread > 0) {
      return {
        tone: 'warn',
        title: `${unread} unread Mailpit message${unread === 1 ? '' : 's'}`,
      };
    }
    return null;
  },
  commands: (ctx) => {
    const list = ctx.getData<ServiceStatus[]>('services', []);
    const perService = list
      .filter((s) => s.status !== 'missing')
      .flatMap((s) => {
        const items = [
          {
            id: `svc-nav-${s.id}`,
            label: `Service: ${s.name} (${s.status}${s.activePort ? ` :${s.activePort}` : ''})`,
            group: 'Services',
            keywords: [s.id, s.category],
            action: () => {
              void ctx.selectView('services');
            },
          },
        ];
        if (s.status === 'running') {
          items.push(
            {
              id: `svc-stop-${s.id}`,
              label: `Service: Stop ${s.name}`,
              group: 'Services',
              keywords: ['stop', s.id, s.name],
              action: async () => {
                try {
                  const api = await loadServicesApi();
                  await api.stopService(s.id);
                  ctx.emit('services:refresh');
                  ctx.pushLog('services', 'ok', `Stopped ${s.name}`);
                } catch (err) {
                  ctx.pushLog('services', 'err', String(err));
                }
              },
            },
            {
              id: `svc-restart-${s.id}`,
              label: `Service: Restart ${s.name}`,
              group: 'Services',
              keywords: ['restart', s.id, s.name],
              action: async () => {
                try {
                  const api = await loadServicesApi();
                  await api.restartService(s.id);
                  ctx.emit('services:refresh');
                  ctx.pushLog('services', 'ok', `Restarted ${s.name}`);
                } catch (err) {
                  ctx.pushLog('services', 'err', String(err));
                }
              },
            },
          );
        } else {
          items.push({
            id: `svc-start-${s.id}`,
            label: `Service: Start ${s.name}`,
            group: 'Services',
            keywords: ['start', s.id, s.name],
            action: async () => {
              try {
                const api = await loadServicesApi();
                await api.startService(s.id);
                ctx.emit('services:refresh');
                ctx.pushLog('services', 'ok', `Started ${s.name}`);
              } catch (err) {
                ctx.pushLog('services', 'err', String(err));
              }
            },
          });
        }
        return items;
      });
    return [
      ...perService,
      {
        id: 'start-all-services',
        label: 'Start all services',
        group: 'Services',
        keywords: ['start', 'all', 'daemons', 'run'],
        action: async () => {
          try {
            const api = await loadServicesApi();
            ctx.setData('services', await api.startAllServices());
            ctx.pushLog('services', 'ok', 'Started all services');
          } catch (err) {
            ctx.pushLog('services', 'err', String(err));
          }
        },
      },
      {
        id: 'stop-all-services',
        label: 'Stop all services',
        group: 'Services',
        keywords: ['stop', 'all', 'daemons', 'halt'],
        action: async () => {
          try {
            const api = await loadServicesApi();
            ctx.setData('services', await api.stopAllServices());
            ctx.pushLog('services', 'ok', 'Stopped all services');
          } catch (err) {
            ctx.pushLog('services', 'err', String(err));
          }
        },
      },
      {
        id: 'scan-runtimes',
        label: 'Scan installed runtimes',
        group: 'Services',
        keywords: ['scan', 'detect', 'php', 'nginx', 'mysql', 'binaries'],
        action: async () => {
          try {
            const api = await loadServicesApi();
            ctx.setData('services', await api.scanRuntimes());
            ctx.pushLog('services', 'ok', 'Scanned installed runtimes');
          } catch (err) {
            ctx.pushLog('services', 'err', String(err));
          }
        },
      },
      {
        id: 'reload-svc',
        label: 'Reload services.d manifests',
        group: 'Services',
        action: async () => {
          const api = await loadServicesApi();
          ctx.setData('services', await api.reloadManifests());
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
    ];
  },
  statusItems: [
    {
      id: 'services-running',
      order: 10,
      tone: (ctx) =>
        ctx.getData<ServiceStatus[]>('services', []).some((s) => s.status === 'running') ? 'ok' : 'muted',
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
      visible: (ctx) => {
        const unread = ctx.getData<number>('mailpitUnread', 0);
        if (unread > 0) return true;
        return ctx.getData<ServiceStatus[]>('services', []).some((s) => s.id === 'mailpit' && s.status === 'running');
      },
      tone: (ctx) => (ctx.getData<number>('mailpitUnread', 0) > 0 ? 'warn' : 'muted'),
      label: (ctx) => {
        const unread = ctx.getData<number>('mailpitUnread', 0);
        return unread > 0 ? `Mailpit: ${unread} unread` : 'Mailpit';
      },
      onClick: (ctx) => ctx.openModal('mailpit'),
    },
    {
      id: 'services-conflicts',
      order: 90,
      tone: () => 'err',
      visible: (ctx) => ctx.getData<ServiceStatus[]>('services', []).some((s) => s.status === 'conflict'),
      tooltip: () => 'Jump to Services to resolve port conflicts',
      label: (ctx) => {
        const n = ctx.getData<ServiceStatus[]>('services', []).filter((s) => s.status === 'conflict').length;
        return `${n} port conflict${n === 1 ? '' : 's'}`;
      },
      onClick: (ctx) => ctx.selectView('services'),
    },
  ],
  modals: [{ id: 'mailpit', load: () => import('./MailpitModalHost.svelte') }],
  onBoot: (ctx) => {
    ctx.on('services:refresh', async () => {
      await ctx.runDeduped('services', async () => {
        const api = await loadServicesApi();
        ctx.setData('services', await api.listServices());
      });
    });
    ctx.on('watchers:refresh', async () => {
      await ctx.runDeduped('watchers', async () => {
        try {
          const api = await loadServicesApi();
          ctx.setData('watchers', await api.listWatchers());
        } catch (err) {
          ctx.pushLog('watchers', 'err', String(err));
        }
      });
    });
    ctx.on('mailpit:refresh', () => refreshMailpit(ctx));
    ctx.on('shell:refresh', () => {
      ctx.emit('services:refresh');
      ctx.emit('watchers:refresh');
      ctx.emit('mailpit:refresh');
    });
  },
};

export default servicesModule;
