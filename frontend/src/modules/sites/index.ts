import type { ModuleSpec, ShellContext } from '../../lib/moduleTypes';
import type { Config, Site } from '../../lib/types';

const loadSitesApi = () => import('./api').then((m) => m.sitesApi);

function sitesConfigChanged(prev: Config | undefined, next: Config): boolean {
  if (!prev) return true;
  if (prev.tld !== next.tld) return true;
  if (prev.wwwRoots.length !== next.wwwRoots.length) return true;
  return prev.wwwRoots.some((r, i) => r !== next.wwwRoots[i]);
}

async function refreshSites(ctx: ShellContext) {
  await ctx.runDeduped('sites', async () => {
    try {
      const api = await loadSitesApi();
      ctx.setData('sites', await api.listSites());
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
        const api = await loadSitesApi();
        ctx.setData('shareTunnels', await api.listShareTunnels());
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
    {
      id: 'sync-vhosts',
      label: 'Sync vhosts',
      group: 'Sites',
      keywords: ['nginx', 'apache', 'vhost', 'reload'],
      action: async () => {
        try {
          const api = await loadSitesApi();
          const res = await api.syncVhostsNow(true);
          ctx.pushLog(
            'vhosts',
            res.validated ? 'ok' : 'warn',
            `Wrote ${res.sitesCount} vhosts (validated=${res.validated}, reloaded=${res.reloaded})`,
          );
        } catch (err) {
          ctx.pushLog('vhosts', 'err', String(err));
        }
      },
    },
    {
      id: 'sync-hosts-uac',
      label: 'Sync hosts (UAC)',
      group: 'Sites',
      keywords: ['hosts', 'windows', 'uac', 'dns'],
      action: async () => {
        try {
          const api = await loadSitesApi();
          await api.syncHostsElevated();
          ctx.pushLog('hosts', 'ok', 'Synced Windows hosts file');
        } catch (err) {
          ctx.pushLog('hosts', 'err', String(err));
        }
      },
    },
    {
      id: 'trust-root-ca',
      label: 'Trust Root CA (UAC)',
      group: 'Sites',
      keywords: ['tls', 'ssl', 'https', 'cert', 'ca', 'uac'],
      action: async () => {
        try {
          const api = await loadSitesApi();
          await api.trustLocalCA();
          ctx.pushLog('tls', 'ok', 'Root CA trusted');
        } catch (err) {
          ctx.pushLog('tls', 'err', String(err));
        }
      },
    },
  ],
  quickActions: [{ id: 'qa-sites', label: 'Sites', order: 20, onClick: (ctx) => ctx.selectView('sites') }],
  statusItems: [
    {
      id: 'sites-count',
      order: 20,
      label: (ctx) => {
        const n = ctx.getData<Site[]>('sites', []).length;
        return `${n} site${n === 1 ? '' : 's'}`;
      },
      onClick: (ctx) => ctx.selectView('sites'),
    },
  ],
  onBoot: (ctx) => {
    ctx.on('sites:refresh', () => refreshSitesState(ctx));
    ctx.on('shell:refresh', () => refreshSitesState(ctx));
    ctx.on('config:saved', (payload) => {
      const data = payload as { prev?: Config; next?: Config } | undefined;
      if (data?.next && sitesConfigChanged(data.prev, data.next)) {
        void refreshSites(ctx);
      }
    });
  },
};

export default sitesModule;
