<script lang="ts">
  import { onMount } from 'svelte';
  import BrandMark from './BrandMark.svelte';
  import TraySitesList from './shell/TraySitesList.svelte';
  import WorkspaceSwitcher from './shell/WorkspaceSwitcher.svelte';
  import { UiStatusDot } from './ui';
  import { coreApi, runtimeApi } from '../lib/coreApi';
  import { copyText } from '../lib/ui';
  import { servicesApi } from '../modules/services/api';
  import { sitesApi } from '../modules/sites/api';
  import type { ServiceStatus, ShareTunnelInfo, Site, WatcherStatus } from '../lib/types';

  let services = $state<ServiceStatus[]>([]);
  let sites = $state<Site[]>([]);
  let watchers = $state<WatcherStatus[]>([]);
  let tunnels = $state<ShareTunnelInfo[]>([]);
  let mailpitUnread = $state(0);
  let busy = $state('');
  let loadErr = $state('');
  let notice = $state('');
  let noticeTimer: ReturnType<typeof setTimeout> | null = null;
  let refreshSeq = 0;
  let refreshInFlight = false;
  let unmounted = false;

  const runningCount = $derived(services.filter((s) => s.status === 'running').length);
  const allRunning = $derived(services.length > 0 && runningCount === services.length);
  const conflictCount = $derived(services.filter((s) => s.status === 'conflict' || s.status === 'error').length);
  const mailpitRunning = $derived(services.some((s) => s.id === 'mailpit' && s.status === 'running'));
  const runningWatchers = $derived(watchers.filter((w) => w.status === 'running').length);

  function serviceTone(status: string): 'ok' | 'err' | 'off' | 'idle' {
    if (status === 'running') return 'ok';
    if (status === 'conflict' || status === 'error') return 'err';
    if (status === 'missing') return 'off';
    return 'idle';
  }

  function flashNotice(msg: string) {
    notice = msg;
    if (noticeTimer) clearTimeout(noticeTimer);
    noticeTimer = setTimeout(() => {
      notice = '';
      noticeTimer = null;
    }, 2200);
  }

  async function refresh(force = false) {
    if (!force && refreshInFlight) return;
    const seq = ++refreshSeq;
    refreshInFlight = true;
    loadErr = '';
    try {
      const [svcs, siteList, watcherList, tunnelList] = await Promise.all([
        servicesApi.listServices(),
        sitesApi.listSites(),
        servicesApi.listWatchers(),
        sitesApi.listShareTunnels(),
      ]);
      if (unmounted || seq !== refreshSeq) return;
      services = svcs;
      sites = siteList;
      watchers = watcherList;
      tunnels = tunnelList;
      if (svcs.some((s) => s.id === 'mailpit' && s.status === 'running')) {
        const unread = await servicesApi.mailpitUnread().catch(() => 0);
        if (unmounted || seq !== refreshSeq) return;
        mailpitUnread = unread;
      } else {
        mailpitUnread = 0;
      }
    } catch (err) {
      if (unmounted || seq !== refreshSeq) return;
      loadErr = String(err);
    } finally {
      if (seq === refreshSeq) refreshInFlight = false;
    }
  }

  async function toggleService(svc: ServiceStatus) {
    if (busy) return;
    busy = svc.id;
    loadErr = '';
    try {
      if (svc.status === 'running') {
        await servicesApi.stopService(svc.id);
      } else {
        await servicesApi.startService(svc.id);
      }
      services = await servicesApi.listServices();
    } catch (err) {
      loadErr = String(err);
    } finally {
      busy = '';
    }
  }

  async function restartService(svc: ServiceStatus) {
    if (busy) return;
    busy = svc.id;
    loadErr = '';
    try {
      await servicesApi.restartService(svc.id);
      services = await servicesApi.listServices();
      flashNotice(`Restarted ${svc.name}`);
    } catch (err) {
      loadErr = String(err);
    } finally {
      busy = '';
    }
  }

  async function runAll(start: boolean) {
    if (busy) return;
    busy = '__all';
    loadErr = '';
    try {
      services = start ? await servicesApi.startAllServices() : await servicesApi.stopAllServices();
    } catch (err) {
      loadErr = String(err);
    } finally {
      busy = '';
    }
  }

  async function copySiteURL(site: Site) {
    const url = `${site.tlsEnabled ? 'https' : 'http'}://${site.domain}`;
    const ok = await copyText(url);
    flashNotice(ok ? `Copied ${site.domain}` : 'Clipboard write failed');
  }

  async function openInEditor(site: Site) {
    try {
      await runtimeApi.openInEditor(site.path, '');
      flashNotice(`Opened ${site.name}`);
    } catch (err) {
      loadErr = String(err);
    }
  }

  onMount(() => {
    void refresh();
    const timer = setInterval(() => {
      if (document.visibilityState === 'visible') void refresh();
    }, 5000);
    return () => {
      unmounted = true;
      clearInterval(timer);
      if (noticeTimer) clearTimeout(noticeTimer);
    };
  });
</script>

<div class="popover">
  <header class="pop-head">
    <div class="brand">
      <BrandMark size={18} status={conflictCount > 0 ? 'err' : runningCount > 0 ? 'ok' : 'off'} />
      <div>
        <strong>dev0</strong>
        <div class="sub mono">
          <span>{runningCount}/{services.length} running</span>
          {#if conflictCount > 0}
            <span class="err-inline">
              {conflictCount}
              {conflictCount === 1 ? 'issue' : 'issues'}
            </span>
          {/if}
          {#if tunnels.length > 0}
            <span>{tunnels.length} tunnel{tunnels.length === 1 ? '' : 's'}</span>
          {/if}
          {#if runningWatchers > 0}
            <span>{runningWatchers} watch</span>
          {/if}
        </div>
      </div>
    </div>
    <div class="head-btns">
      {#if mailpitRunning || mailpitUnread > 0}
        <button
          class="btn btn-sm"
          class:pill-warn={mailpitUnread > 0}
          type="button"
          title="Open Mailpit inbox"
          onclick={() => void coreApi.openModuleWindow('mailpit')}
        >
          Mail{mailpitUnread > 0 ? ` (${mailpitUnread})` : ''}
        </button>
      {/if}
      <button
        class="btn btn-sm"
        type="button"
        onclick={() => void refresh(true)}
        disabled={Boolean(busy)}
        title="Refresh status"
        aria-label="Refresh"
      >
        Refresh
      </button>
    </div>
  </header>

  {#if loadErr}
    <div class="pop-err" role="alert">
      <span>{loadErr}</span>
      <button class="btn btn-sm" type="button" onclick={() => void refresh(true)}>Retry</button>
    </div>
  {:else if notice}
    <div class="pop-notice" role="status">{notice}</div>
  {/if}

  <div class="pop-ws-row">
    <WorkspaceSwitcher
      align="start"
      {sites}
      onSwitched={(res) => {
        flashNotice(res.action === 'down' ? 'Workspace stopped' : 'Workspace switched');
        void refresh(true);
      }}
      onError={(msg) => (loadErr = msg)}
      onOpenWorkspaces={coreApi.isDesktop() ? () => void coreApi.openModuleWindow('workspaces') : undefined}
    />
    <button
      class="btn btn-sm"
      class:btn-primary={!allRunning}
      type="button"
      onclick={() => void runAll(!allRunning)}
      disabled={Boolean(busy) || services.length === 0}
    >
      {allRunning ? 'Stop all' : 'Start all'}
    </button>
  </div>

  <section class="pop-section">
    <div class="sec-label">Services</div>
    <div class="svc-list">
      {#each services as svc (svc.id)}
        <div class="svc-row">
          <UiStatusDot tone={serviceTone(svc.status)} title={svc.status} />
          <span class="svc-name" title={svc.lastError || svc.name}>{svc.name}</span>
          <span class="svc-port mono muted">{svc.activePort ? `:${svc.activePort}` : ''}</span>
          <div class="svc-btns">
            {#if svc.status === 'running'}
              <button
                class="btn btn-sm"
                type="button"
                disabled={busy !== ''}
                onclick={() => restartService(svc)}
                title="Restart {svc.name}"
              >
                Restart
              </button>
            {/if}
            <button
              class="btn btn-sm"
              type="button"
              disabled={busy !== '' || svc.status === 'missing'}
              onclick={() => toggleService(svc)}
            >
              {busy === svc.id ? '…' : svc.status === 'running' ? 'Stop' : 'Start'}
            </button>
          </div>
        </div>
      {:else}
        <div class="muted empty">No services configured.</div>
      {/each}
    </div>
  </section>

  {#if sites.length > 0}
    <TraySitesList {sites} onCopyURL={(s) => void copySiteURL(s)} onOpenInEditor={(s) => void openInEditor(s)} />
  {/if}

  <footer class="pop-foot">
    <div class="foot-links">
      <button class="btn btn-sm" type="button" onclick={() => void coreApi.restoreWindow()}>Open dev0</button>
      {#if coreApi.isDesktop()}
        <button class="btn btn-sm" type="button" onclick={() => void coreApi.openModuleWindow('logs')}>Logs</button>
        <button class="btn btn-sm" type="button" onclick={() => void coreApi.openModuleWindow('terminal')}>
          Terminal
        </button>
      {/if}
    </div>
    <div class="foot-quit">
      <button
        class="btn btn-sm"
        type="button"
        title="Close GUI only (keep dev0d stack running)"
        onclick={() => void coreApi.quitGUIOnly()}
      >
        Quit GUI
      </button>
      <button
        class="btn btn-sm btn-danger"
        type="button"
        title="Quit GUI and stop dev0d stack"
        onclick={() => void coreApi.quitAndStopStack()}
      >
        Quit &amp; stop
      </button>
    </div>
  </footer>
</div>

<style>
  .popover {
    display: flex;
    flex-direction: column;
    height: 100dvh;
    background: var(--bg);
    color: var(--text);
    border: 1px solid var(--border);
    padding: 10px 12px;
    gap: 8px;
    overflow: hidden;
  }
  .pop-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }
  .head-btns {
    display: flex;
    align-items: center;
    gap: 4px;
  }
  .pill-warn {
    border-color: var(--accent-border);
    background: var(--accent-bg);
    color: var(--accent);
  }
  .brand {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .sub {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 0.7857rem;
    color: var(--muted);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .err-inline {
    color: var(--red);
  }
  .pop-err {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    font-size: 0.8571rem;
    color: var(--red);
    background: var(--red-bg);
    border: 1px solid var(--red-border);
    border-radius: var(--radius-sm);
    padding: 6px 8px;
  }
  .pop-notice {
    font-size: 0.8571rem;
    color: var(--teal);
    background: var(--teal-bg);
    border-radius: var(--radius-sm);
    padding: 4px 8px;
  }
  .pop-ws-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }
  .pop-section {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-height: 0;
  }
  .sec-label {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
  }
  .svc-list {
    display: flex;
    flex-direction: column;
    overflow-y: auto;
    max-height: 176px;
  }
  .svc-row {
    display: grid;
    grid-template-columns: auto 1fr auto auto;
    align-items: center;
    gap: 6px;
    padding: 5px 4px;
    border-bottom: 1px solid var(--border);
    font-size: 0.8571rem;
  }
  .svc-row:last-child {
    border-bottom: none;
  }
  .svc-row:hover {
    background: var(--row-hover);
  }
  .svc-btns {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }
  .svc-name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .svc-port {
    font-size: 0.7857rem;
  }
  .empty {
    font-size: 0.8571rem;
    padding: 6px;
  }
  .pop-foot {
    margin-top: auto;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 6px;
    padding-top: 8px;
    border-top: 1px solid var(--border);
  }
  .foot-links,
  .foot-quit {
    display: inline-flex;
    gap: 4px;
  }
</style>
