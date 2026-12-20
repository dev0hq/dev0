<script lang="ts">
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import BrandMark from './BrandMark.svelte';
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
  let siteQuery = $state('');
  let showAllSites = $state(false);
  let busy = $state('');
  let loadErr = $state('');
  let notice = $state('');
  let noticeTimer: ReturnType<typeof setTimeout> | null = null;
  let refreshSeq = 0;
  let refreshInFlight = false;
  let unmounted = false;

  const runningCount = $derived(services.filter((s) => s.status === 'running').length);
  const conflictCount = $derived(services.filter((s) => s.status === 'conflict' || s.status === 'error').length);
  const normalizedSiteQuery = $derived(siteQuery.trim().toLowerCase());
  const filteredSites = $derived(
    normalizedSiteQuery
      ? sites.filter(
          (s) =>
            s.domain.toLowerCase().includes(normalizedSiteQuery) || s.name.toLowerCase().includes(normalizedSiteQuery),
        )
      : sites,
  );
  const mailpitRunning = $derived(services.some((s) => s.id === 'mailpit' && s.status === 'running'));
  const runningWatchers = $derived(watchers.filter((w) => w.status === 'running').length);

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

  async function startAll() {
    if (busy) return;
    busy = '__all';
    loadErr = '';
    try {
      services = await servicesApi.startAllServices();
    } catch (err) {
      loadErr = String(err);
    } finally {
      busy = '';
    }
  }

  async function stopAll() {
    if (busy) return;
    busy = '__all';
    loadErr = '';
    try {
      services = await servicesApi.stopAllServices();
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

  async function openWorkbench() {
    await coreApi.restoreWindow();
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
          {runningCount}/{services.length} running{#if conflictCount > 0}
            · <span class="err-inline">
              {conflictCount}
              {conflictCount === 1 ? 'issue' : 'issues'}
            </span>{/if}{#if tunnels.length > 0}
            · {tunnels.length} tunnel{tunnels.length === 1 ? '' : 's'}{/if}{#if runningWatchers > 0}
            · {runningWatchers} watch{/if}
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

  <div class="pop-actions">
    <button
      class="btn btn-sm btn-primary"
      type="button"
      onclick={startAll}
      disabled={Boolean(busy) || (services.length > 0 && runningCount === services.length)}
    >
      Start all
    </button>
    <button class="btn btn-sm" type="button" onclick={stopAll} disabled={Boolean(busy) || runningCount === 0}>
      Stop all
    </button>
  </div>

  <section class="pop-section">
    <div class="sec-label">Services</div>
    <div class="svc-list">
      {#each services as svc (svc.id)}
        <div class="svc-row">
          <span
            class="dot"
            class:on={svc.status === 'running'}
            class:err={svc.status === 'conflict' || svc.status === 'error'}
            class:miss={svc.status === 'missing'}
            title={svc.status}
          ></span>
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
    <section class="pop-section sites-sec">
      <div class="sec-head">
        <span class="sec-label">Sites ({filteredSites.length})</span>
        {#if sites.length > 3}
          <div class="filter-wrap">
            <input
              class="site-filter"
              type="text"
              bind:value={siteQuery}
              placeholder="Filter…"
              aria-label="Filter sites"
            />
            {#if siteQuery}
              <button
                class="icon-btn"
                type="button"
                aria-label="Clear site filter"
                title="Clear filter"
                onclick={() => (siteQuery = '')}
              >
                <Icon name="close" size={11} />
              </button>
            {/if}
          </div>
        {/if}
      </div>
      <div class="site-list">
        {#each showAllSites ? filteredSites : filteredSites.slice(0, 8) as site (site.path)}
          <div class="site-row">
            <button
              class="site-open mono"
              type="button"
              title="Open {site.domain} in browser"
              onclick={() => coreApi.openURL(`${site.tlsEnabled ? 'https' : 'http'}://${site.domain}`)}
            >
              {site.domain}
            </button>
            <div class="site-actions">
              <button
                class="icon-btn"
                type="button"
                title="Copy URL"
                aria-label="Copy URL for {site.domain}"
                onclick={() => copySiteURL(site)}
              >
                <Icon name="copy" size={12} />
              </button>
              <button
                class="icon-btn"
                type="button"
                title="Open in editor"
                aria-label="Open {site.domain} in editor"
                onclick={() => openInEditor(site)}
              >
                <Icon name="code" size={12} />
              </button>
            </div>
          </div>
        {:else}
          <div class="muted empty">No site matches "{siteQuery.trim()}".</div>
        {/each}
        {#if !showAllSites && filteredSites.length > 8}
          <button class="btn btn-sm" type="button" onclick={() => (showAllSites = true)}>
            +{filteredSites.length - 8} more
          </button>
        {:else if showAllSites && filteredSites.length > 8}
          <button class="btn btn-sm" type="button" onclick={() => (showAllSites = false)}>Show fewer</button>
        {/if}
      </div>
    </section>
  {/if}

  <footer class="pop-foot">
    <div class="foot-links">
      <button class="btn btn-sm" type="button" onclick={openWorkbench}>Open dev0</button>
      {#if coreApi.isDesktop()}
        <button class="btn btn-sm" type="button" onclick={() => void coreApi.openModuleWindow('logs')}>Logs</button>
        <button class="btn btn-sm" type="button" onclick={() => void coreApi.openModuleWindow('terminal')}>Term</button>
      {/if}
    </div>
    <button class="btn btn-sm" type="button" onclick={() => coreApi.quitApp()}>Quit</button>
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
  .pop-actions {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 6px;
  }
  .pop-section {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-height: 0;
  }
  .sites-sec {
    flex: 1;
  }
  .sec-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }
  .filter-wrap {
    display: flex;
    align-items: center;
    gap: 4px;
  }
  .sec-label {
    font-size: 0.7857rem;
    text-transform: uppercase;
    letter-spacing: 0.06em;
    color: var(--muted);
  }
  .site-filter {
    width: 118px;
    height: 22px;
    padding: 0 6px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border);
    background: var(--surface);
    font-size: 0.7857rem;
  }
  .svc-list {
    display: flex;
    flex-direction: column;
    overflow-y: auto;
    max-height: 176px;
  }
  .svc-row {
    display: grid;
    grid-template-columns: 8px 1fr auto auto;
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
  .dot {
    width: 7px;
    height: 7px;
    border-radius: var(--radius-full);
    background: var(--muted);
  }
  .dot.on {
    background: var(--teal);
  }
  .dot.err {
    background: var(--red);
  }
  .dot.miss {
    opacity: 0.4;
  }
  .svc-name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .svc-port {
    font-size: 0.7857rem;
  }
  .site-list {
    display: flex;
    flex-direction: column;
    overflow-y: auto;
    flex: 1;
    min-height: 0;
  }
  .site-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 4px;
    padding: 4px;
    border-bottom: 1px solid var(--border);
    font-size: 0.8571rem;
  }
  .site-row:last-child {
    border-bottom: none;
  }
  .site-row:hover {
    background: var(--row-hover);
  }
  .site-open {
    flex: 1;
    min-width: 0;
    text-align: left;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: var(--text);
  }
  .site-open:hover {
    color: var(--accent);
  }
  .site-actions {
    display: inline-flex;
    gap: 2px;
    flex: none;
  }
  .icon-btn {
    width: 24px;
    height: 24px;
    border-radius: var(--radius-sm);
    display: grid;
    place-items: center;
    color: var(--muted);
  }
  .icon-btn:hover {
    background: var(--surface-2);
    color: var(--text);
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
  .foot-links {
    display: inline-flex;
    gap: 4px;
  }
</style>
