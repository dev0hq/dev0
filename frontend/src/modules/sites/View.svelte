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
  onRefresh={refreshAll}
  onLog={ctx.pushLog}
  onOpenPaths={() => ctx.selectView('settings')}
/>
