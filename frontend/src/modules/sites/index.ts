import type { ModuleSpec, ShellContext } from '../../lib/moduleTypes';
import type { Config, Site } from '../../lib/types';
import { sitesApi } from './api';

function sitesConfigChanged(prev: Config | undefined, next: Config): boolean {
  if (!prev) return true;
  if (prev.tld !== next.tld) return true;
  if (prev.wwwRoots.length !== next.wwwRoots.length) return true;
  return prev.wwwRoots.some((r, i) => r !== next.wwwRoots[i]);
}

async function refreshSites(ctx: ShellContext) {
  await ctx.runDeduped('sites', async () => {
    try {
      ctx.setData('sites', await sitesApi.listSites());
    } catch (err) {
      ctx.pushLog('sites', 'err', String(err));
    }
  });
}

async function refreshSitesState(ctx: ShellContext) {
  await Promise.all([
    refreshSites(ctx),
    ctx.runDeduped('tunnels', async () => {
      try {
        ctx.setData('shareTunnels', await sitesApi.listShareTunnels());
      } catch (err) {
        ctx.pushLog('share', 'err', String(err));
      }
    }),
  ]);
  ctx.emit('watchers:refresh');
  ctx.emit('mailpit:refresh');
}

const sitesModule: ModuleSpec = {
  id: 'sites',
  label: 'Sites',
  description: 'Auto-discovered .test projects, Git badges, .env, .dev0.json, watchers',
  icon: 'sites',
  order: 20,
  defaultEnabled: true,
  load: () => import('./View.svelte'),
  commands: (ctx) => [
    {
      id: 'refresh-sites',
      label: 'Refresh discovered sites',
      group: 'Sites',
      action: () => refreshSitesState(ctx),
    },
  ],
  quickActions: [
    { id: 'qa-sites', label: 'Sites', order: 20, onClick: (ctx) => ctx.selectView('sites') },
  ],
  statusItems: [
    {
      id: 'sites-count',
      order: 20,
      label: (ctx) => `${ctx.getData<Site[]>('sites', []).length} sites`,
      onClick: (ctx) => ctx.selectView('sites'),
    },
  ],
  onBoot: (ctx) => {
    ctx.on('sites:refresh', () => refreshSitesState(ctx));
    ctx.on('config:saved', (payload) => {
      const data = payload as { prev?: Config; next?: Config } | undefined;
      if (data?.next && sitesConfigChanged(data.prev, data.next)) {
        void refreshSites(ctx);
      }
    });
  },
};

export default sitesModule;
