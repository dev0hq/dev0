<script lang="ts">
  import SitesView from '../../views/SitesView.svelte';
  import { sitesApi } from './api';
  import type { ShellContext } from '../../lib/moduleTypes';
  import type { ShareTunnelInfo, Site, WatcherStatus } from '../../lib/types';

  let { ctx }: { ctx: ShellContext } = $props();

  const sites = $derived(ctx.getData<Site[]>('sites', []));
  const watchers = $derived(ctx.getData<WatcherStatus[]>('watchers', []));
  const shareTunnels = $derived(ctx.getData<ShareTunnelInfo[]>('shareTunnels', []));
  const hasStartingTunnel = $derived(shareTunnels.some((t) => t.status === 'starting'));

  $effect(() => {
    if (!hasStartingTunnel) return;
    const timer = window.setInterval(() => {
      void sitesApi
        .listShareTunnels()
        .then((list) => ctx.setData('shareTunnels', list))
        .catch((err) => ctx.pushLog('share', 'warn', String(err)));
    }, 1500);
    return () => window.clearInterval(timer);
  });

  async function refreshAll() {
    await Promise.all([
      ctx.runDeduped('sites', async () => {
        try {
          ctx.setData('sites', await sitesApi.listSites());
        } catch (err) {
          ctx.pushLog('sites', 'err', String(err));
        }
      }),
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
</script>

<SitesView
  {sites}
  {watchers}
  {shareTunnels}
  defaultEditor={ctx.cfg.defaultEditor}
  tld={ctx.cfg.tld}
  wwwRoot={ctx.cfg.wwwRoots[0] ?? ''}
  siteNodeVersions={ctx.cfg.siteNodeVersions ?? {}}
  onRefresh={refreshAll}
  onLog={ctx.pushLog}
  onOpenPaths={() => ctx.selectView('settings')}
  onJumpTerminal={async (path) => {
    await ctx.selectView('terminal');
    ctx.emit('terminal:open', { cwd: path });
  }}
  onJumpHttp={async (url) => {
    await ctx.selectView('http');
    ctx.emit('http:prefill', { url });
  }}
  onJumpLogs={() => {
    void ctx.selectView('logs');
  }}
/>
