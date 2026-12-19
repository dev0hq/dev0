<script lang="ts">
  import SitesView from '../../views/SitesView.svelte';
  import { sitesApi } from './api';
  import type { ShellContext } from '../../lib/moduleTypes';
  import type { ShareTunnelInfo, Site, WatcherStatus } from '../../lib/types';

  let { ctx }: { ctx: ShellContext } = $props();

  const sites = $derived(ctx.getData<Site[]>('sites', []));
  const watchers = $derived(ctx.getData<WatcherStatus[]>('watchers', []));
  const shareTunnels = $derived(ctx.getData<ShareTunnelInfo[]>('shareTunnels', []));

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
  onRefresh={refreshAll}
  onLog={ctx.pushLog}
  onOpenPaths={() => ctx.selectView('settings')}
  onJumpTerminal={(path) => {
    ctx.emit('terminal:open', { cwd: path });
    void ctx.selectView('terminal');
  }}
  onJumpHttp={(url) => {
    ctx.emit('http:prefill', { url });
    void ctx.selectView('http');
  }}
  onJumpLogs={() => {
    ctx.emit('shell:navigate', { view: 'logs' });
    void ctx.selectView('logs');
  }}
/>
