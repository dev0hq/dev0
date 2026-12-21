<script lang="ts">
  import { onMount } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import Icon from '../components/Icon.svelte';
  import { UiDropdownMenu, UiStatusDot, UiToolbar, type UiMenuItem } from '../components/ui';
  import PhpIniPanel from './services/PhpIniPanel.svelte';
  import PresetInspectModal from './services/PresetInspectModal.svelte';
  import RuntimeInstallModal from './services/RuntimeInstallModal.svelte';
  import RuntimesModal from './services/RuntimesModal.svelte';
  import ScheduledJobsModal from './services/ScheduledJobsModal.svelte';
  import ServicePresetModal from './services/ServicePresetModal.svelte';
  import ServiceTable from './services/ServiceTable.svelte';
  import { runtimeApi } from '../lib/coreApi';
  import { cachedFetch, invalidateCache } from '../lib/ttlCache';
  import { servicesApi } from '../modules/services/api';
  import type {
    ComposerStatus,
    NodeVersion,
    PHPABI,
    PHPExtensionDLL,
    PHPIniSettings,
    PHPPoolStatus,
    PHPVersion,
    PortOwner,
    ServiceManifest,
    ServiceStatus,
  } from '../lib/types';

  interface Props {
    services: ServiceStatus[];
    bindAddress: string;
    tld: string;
    safeMode: boolean;
    activePhp?: string;
    mailpitUnread: number;
    onOpenMailpit: () => void;
    onUpdate: (next: ServiceStatus[]) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    services,
    bindAddress,
    tld,
    safeMode: _safeMode,
    activePhp = '',
    mailpitUnread,
    onOpenMailpit,
    onUpdate,
    onLog,
  }: Props = $props();

  let busy = $state('');
  let initialLoading = $state(false);
  let svcQuery = $state('');
  let portEditId = $state('');
  let portEditVal = $state('');
  let portOwners = $state.raw<Record<number, PortOwner>>({});
  let killTarget = $state<{ svcName: string; owner: PortOwner } | null>(null);
  let confirmStopAll = $state(false);

  let phpVersions = $state.raw<PHPVersion[]>([]);
  let phpPools = $state.raw<PHPPoolStatus[]>([]);
  let showPHPPanel = $state(false);
  let selectedPHPDir = $state('');
  let pendingPHPDir = $state<string | null>(null);
  let iniState = $state.raw<PHPIniSettings | null>(null);
  let iniLoading = $state(false);
  let iniError = $state('');
  let iniSeq = 0;
  let extDraft = $state.raw<Record<string, boolean>>({});
  let dirDraft = $state.raw<Record<string, string>>({});
  let savedExtSnapshot = $state.raw<Record<string, boolean>>({});
  let savedDirSnapshot = $state.raw<Record<string, string>>({});

  let installSvc = $state<ServiceStatus | null>(null);
  let installURL = $state('');
  let installSHA = $state('');
  let installPage = $state('');
  let installBusy = $state(false);
  let installPhase = $state<'resolve' | 'install' | ''>('');
  let installSeq = 0;

  let showPresetModal = $state(false);
  let presets = $state.raw<ServiceManifest[]>([]);
  let presetsLoading = $state(false);
  let presetInstallingId = $state('');
  let presetError = $state('');
  let presetSeq = 0;

  let showRuntimesModal = $state(false);
  let showScheduledJobsModal = $state(false);
  let showInspectModal = $state(false);
  let inspectTab = $state<'minio' | 'meili'>('minio');
  let runtimesTab = $state<'node' | 'php'>('node');
  let nodeVersions = $state.raw<NodeVersion[]>([]);
  let composerStatus = $state.raw<ComposerStatus | null>(null);
  let rtPHPDir = $state('');
  let phpABI = $state.raw<PHPABI | null>(null);
  let phpDLLs = $state.raw<PHPExtensionDLL[]>([]);
  let nodeRuntimesLoading = $state(false);
  let phpRuntimesLoading = $state(false);
  let runtimesBusy = $state('');
  let nodeRuntimesError = $state('');
  let phpRuntimesError = $state('');
  let runtimesNodeSeq = 0;
  let runtimesPHPSeq = 0;

  interface ActOpts {
    refreshServices?: boolean;
    refreshPorts?: boolean;
    refreshPHP?: boolean;
  }

  const runningServices = $derived(services.filter((s) => s.status === 'running'));
  const runningCount = $derived(runningServices.length);
  const conflictCount = $derived(services.filter((s) => s.status === 'conflict').length);
  const installedServices = $derived(services.filter((s) => s.status !== 'missing' && s.binaryPath !== ''));
  const allInstalledRunning = $derived(
    installedServices.length > 0 && installedServices.every((s) => s.status === 'running'),
  );
  const hasApache = $derived(services.some((s) => s.id === 'apache'));
  const phpLabel = $derived(activePhp || (phpVersions.length > 0 ? phpVersions[0].version : ''));
  const filteredServices = $derived.by(() => {
    const q = svcQuery.trim().toLowerCase();
    if (!q) return services;
    return services.filter(
      (s) =>
        s.name.toLowerCase().includes(q) ||
        s.id.toLowerCase().includes(q) ||
        s.category.toLowerCase().includes(q) ||
        s.status.toLowerCase().includes(q),
    );
  });

  const iniDirtyCount = $derived.by(() => {
    if (!iniState) return 0;
    let count = 0;
    for (const key of Object.keys(extDraft)) {
      if (Boolean(extDraft[key]) !== Boolean(savedExtSnapshot[key])) count++;
    }
    for (const key of Object.keys(dirDraft)) {
      if ((dirDraft[key] ?? '') !== (savedDirSnapshot[key] ?? '')) count++;
    }
    return count;
  });
  const iniDirty = $derived(iniDirtyCount > 0);

  const moreMenuItems = $derived.by<UiMenuItem[]>(() => {
    const items: UiMenuItem[] = [
      {
        id: 'scan',
        label: busy === 'scan' ? 'Scanning…' : 'Scan installed',
        icon: 'search',
        disabled: busy !== '',
        onSelect: scanInstalled,
      },
      {
        id: 'reload',
        label: busy === 'reload' ? 'Reloading…' : 'Reload manifests',
        icon: 'refresh',
        disabled: busy !== '',
        onSelect: () => {
          void act(
            'reload',
            async () => {
              const next = await servicesApi.reloadManifests();
              onUpdate(next);
              onLog('services', 'ok', `Reloaded ${next.length} service manifests`);
              return next;
            },
            { refreshPorts: true },
          );
        },
      },
    ];
    if (!hasApache) {
      items.push({
        id: 'apache',
        label: 'Add Apache',
        icon: 'plus',
        disabled: busy !== '',
        onSelect: () => {
          void act(
            'apache',
            async () => {
              const next = await runtimeApi.installApachePreset(8080);
              onUpdate(next);
              return next;
            },
            { refreshPorts: true },
          );
        },
      });
    }
    items.push(
      { kind: 'separator', id: 'sep-mail' },
      {
        id: 'mailpit',
        label: mailpitUnread > 0 ? `Mailpit (${mailpitUnread})` : 'Mailpit',
        icon: 'mail',
        onSelect: onOpenMailpit,
      },
    );
    if (runningCount > 0 && !allInstalledRunning) {
      items.push(
        { kind: 'separator', id: 'sep-stop' },
        {
          id: 'stop-all',
          label: 'Stop all running',
          icon: 'stop',
          danger: true,
          disabled: busy !== '',
          onSelect: () => (confirmStopAll = true),
        },
      );
    }
    return items;
  });

  function isValidHTTPSURL(raw: string): boolean {
    try {
      const parsed = new URL(raw.trim());
      return parsed.protocol === 'https:' && parsed.hostname.length > 0;
    } catch {
      return false;
    }
  }

  const installURLValid = $derived(isValidHTTPSURL(installURL));
  const installSHAValid = $derived(/^[0-9a-fA-F]{64}$/.test(installSHA.trim()));

  async function refreshPortOwners(force = false) {
    try {
      portOwners = await cachedFetch('services:ports', 30_000, () => runtimeApi.inspectServicePorts(), force);
    } catch (err) {
      portOwners = {};
      onLog('ports', 'warn', `Failed to inspect service ports: ${String(err)}`);
    }
  }

  async function refreshPHPVersions(force = false) {
    try {
      phpVersions = await cachedFetch('meta:phpVersions', 30_000, () => runtimeApi.listPHPVersions(), force);
      if (!selectedPHPDir && phpVersions.length > 0) {
        selectedPHPDir = (phpVersions.find((v) => v.iniPath) ?? phpVersions[0]).dir;
      } else if (selectedPHPDir && !phpVersions.some((v) => v.dir === selectedPHPDir)) {
        selectedPHPDir = phpVersions.length > 0 ? (phpVersions.find((v) => v.iniPath) ?? phpVersions[0]).dir : '';
        iniSeq++;
        iniState = null;
        extDraft = {};
        dirDraft = {};
        savedExtSnapshot = {};
        savedDirSnapshot = {};
        iniError = '';
        iniLoading = false;
      }
    } catch (err) {
      phpVersions = [];
      onLog('php', 'warn', `Failed to list PHP versions: ${String(err)}`);
    }
  }

  async function refreshExtras(force = false) {
    if (services.length === 0) initialLoading = true;
    try {
      await Promise.all([refreshPortOwners(force), refreshPHPVersions(force)]);
    } finally {
      initialLoading = false;
    }
  }

  function applySingleService(updated: ServiceStatus) {
    const exists = services.some((s) => s.id === updated.id);
    onUpdate(exists ? services.map((s) => (s.id === updated.id ? updated : s)) : [...services, updated]);
  }

  function resetIniDrafts() {
    iniState = null;
    extDraft = {};
    dirDraft = {};
    savedExtSnapshot = {};
    savedDirSnapshot = {};
  }

  async function loadIni(dir: string) {
    const seq = ++iniSeq;
    selectedPHPDir = dir;
    iniError = '';
    resetIniDrafts();

    const chosen = phpVersions.find((v) => v.dir === dir);
    const path = chosen?.iniPath ?? '';
    if (!path) {
      iniLoading = false;
      return;
    }

    iniLoading = true;
    try {
      const parsed = await runtimeApi.readPHPIni(path);
      if (seq !== iniSeq) return;
      iniState = parsed;
      const ex: Record<string, boolean> = {};
      for (const e of parsed.extensions) ex[e.name] = e.enabled;
      const dirs: Record<string, string> = {
        memory_limit: parsed.directives.memory_limit ?? '',
        upload_max_filesize: parsed.directives.upload_max_filesize ?? '',
        post_max_size: parsed.directives.post_max_size ?? '',
        max_execution_time: parsed.directives.max_execution_time ?? '',
        display_errors: parsed.directives.display_errors ?? '',
        'date.timezone': parsed.directives['date.timezone'] ?? '',
      };
      extDraft = { ...ex };
      dirDraft = { ...dirs };
      savedExtSnapshot = { ...ex };
      savedDirSnapshot = { ...dirs };
    } catch (err) {
      if (seq !== iniSeq) return;
      resetIniDrafts();
      iniError = String(err);
      onLog('php', 'err', String(err));
    } finally {
      if (seq === iniSeq) iniLoading = false;
    }
  }

  function requestSelectPHPDir(dir: string) {
    if (dir === selectedPHPDir) return;
    if (iniDirty) {
      pendingPHPDir = dir;
      return;
    }
    void loadIni(dir);
  }

  async function togglePHPPanel() {
    showPHPPanel = !showPHPPanel;
    if (showPHPPanel && selectedPHPDir && !iniState && !iniLoading) {
      await loadIni(selectedPHPDir);
    }
  }

  async function saveIni(restartPHP = false) {
    if (iniLoading || !iniState) return;
    const iniPath = phpVersions.find((v) => v.dir === selectedPHPDir)?.iniPath ?? '';
    if (!iniPath || iniState.iniPath !== iniPath) return;
    const targetDir = selectedPHPDir;
    busy = restartPHP ? 'php-ini-restart' : 'php-ini';
    iniError = '';
    try {
      const bak = await runtimeApi.writePHPIni(iniPath, {
        extensions: extDraft,
        directives: dirDraft,
      });
      onLog('php', 'ok', bak ? `Saved php.ini (backup created)` : 'Saved php.ini');
      await loadIni(targetDir);
      if (restartPHP) {
        const phpSvc = services.find((s) => s.id === 'php' || s.id === 'php-cgi' || s.id.startsWith('php-'));
        if (phpSvc && phpSvc.status === 'running') {
          const restarted = await servicesApi.restartService(phpSvc.id);
          invalidateCache('services:ports');
          applySingleService(restarted);
          onLog('php', 'ok', `Restarted ${phpSvc.name}`);
        } else {
          onLog('php', 'info', 'Saved php.ini (no running PHP service to restart)');
        }
      }
    } catch (err) {
      iniError = String(err);
      onLog('php', 'err', String(err));
    } finally {
      busy = '';
    }
  }

  async function switchGlobalPHP(ver: string) {
    await act('php-switch', async () => {
      const updated = await runtimeApi.setActivePHP(ver);
      onUpdate(updated);
      onLog('php', 'ok', `Active PHP set to ${ver}`);
      return updated;
    });
  }

  async function act(label: string, fn: () => Promise<unknown>, opts: ActOpts = {}): Promise<boolean> {
    busy = label;
    try {
      const res = await fn();
      invalidateCache('services:ports');
      if (opts.refreshServices) {
        onUpdate(await servicesApi.listServices());
      }
      const hasConflict =
        (Array.isArray(res) && res.some((s) => (s as ServiceStatus)?.status === 'conflict')) ||
        Boolean(res && typeof res === 'object' && 'status' in res && (res as ServiceStatus).status === 'conflict');
      if (opts.refreshPorts || hasConflict) {
        await refreshPortOwners(true);
      }
      if (opts.refreshPHP) {
        await refreshPHPVersions(true);
      }
      return true;
    } catch (err) {
      onLog('services', 'err', String(err));
      return false;
    } finally {
      busy = '';
    }
  }

  async function savePort(id: string): Promise<boolean> {
    const port = Number(portEditVal);
    if (!Number.isInteger(port) || port < 1 || port > 65535) {
      onLog('services', 'warn', 'Enter a valid TCP port between 1 and 65535');
      return false;
    }
    const ok = await act(
      `port-${id}`,
      async () => {
        const next = await servicesApi.setServicePort(id, port);
        onUpdate(next);
        return next;
      },
      { refreshPorts: true },
    );
    if (ok) {
      portEditId = '';
    }
    return ok;
  }

  async function assignFreePort(svc: ServiceStatus) {
    await act(
      `free-${svc.id}`,
      async () => {
        const free = await runtimeApi.assignFreeServicePort(svc.id, svc.activePort || svc.ports[0] || 8080);
        onLog('ports', 'ok', `Moved ${svc.name} to free port ${free}`);
      },
      { refreshServices: true, refreshPorts: true },
    );
  }

  function closeInstall() {
    if (installBusy) return;
    installSeq++;
    installSvc = null;
    installBusy = false;
    installPhase = '';
  }

  async function loadPresets() {
    const seq = ++presetSeq;
    presetsLoading = true;
    presetError = '';
    try {
      const list = await servicesApi.listServicePresets();
      if (seq !== presetSeq) return;
      presets = list;
    } catch (err) {
      if (seq !== presetSeq) return;
      presetError = String(err);
      onLog('services', 'err', `Failed to load service presets: ${String(err)}`);
    } finally {
      if (seq === presetSeq) presetsLoading = false;
    }
  }

  function openPresetModal() {
    showPresetModal = true;
    void loadPresets();
  }

  function closePresetModal() {
    if (presetInstallingId !== '') return;
    presetSeq++;
    showPresetModal = false;
    presetError = '';
  }

  async function installPreset(id: string) {
    if (presetInstallingId !== '') return;
    presetInstallingId = id;
    presetError = '';
    try {
      const mf = await servicesApi.installServicePreset(id);
      invalidateCache('services:ports');
      const next = await servicesApi.listServices();
      onUpdate(next);
      await refreshPortOwners(true);
      onLog('services', 'ok', `Added preset ${mf.name} (${mf.id})`);
    } catch (err) {
      presetError = String(err);
      onLog('services', 'err', `Failed to add preset ${id}: ${String(err)}`);
    } finally {
      presetInstallingId = '';
    }
  }

  async function refreshNodeRuntimes() {
    const seq = ++runtimesNodeSeq;
    nodeRuntimesLoading = true;
    nodeRuntimesError = '';
    try {
      const [nodes, composer] = await Promise.all([servicesApi.listNodeVersions(), servicesApi.getComposerStatus()]);
      if (seq !== runtimesNodeSeq) return;
      nodeVersions = nodes;
      composerStatus = composer;
    } catch (err) {
      if (seq !== runtimesNodeSeq) return;
      nodeRuntimesError = String(err);
      onLog('runtimes', 'err', `Failed to inspect Node/Composer: ${String(err)}`);
    } finally {
      if (seq === runtimesNodeSeq) nodeRuntimesLoading = false;
    }
  }

  async function refreshPHPRuntimes(dirOverride?: string) {
    const seq = ++runtimesPHPSeq;
    const targetDir = dirOverride ?? (rtPHPDir || selectedPHPDir || phpVersions[0]?.dir || '');
    rtPHPDir = targetDir;
    if (!targetDir) {
      phpABI = null;
      phpDLLs = [];
      phpRuntimesLoading = false;
      phpRuntimesError = '';
      return;
    }
    const chosen = phpVersions.find((v) => v.dir === targetDir);
    phpRuntimesLoading = true;
    phpRuntimesError = '';
    try {
      const [abi, dlls] = await Promise.all([
        chosen?.phpExe ? servicesApi.inspectPHPABI(chosen.phpExe) : Promise.resolve(null),
        servicesApi.listPHPExtensionDLLs(targetDir),
      ]);
      if (seq !== runtimesPHPSeq) return;
      phpABI = abi;
      phpDLLs = dlls;
    } catch (err) {
      if (seq !== runtimesPHPSeq) return;
      phpABI = null;
      phpDLLs = [];
      phpRuntimesError = String(err);
      onLog('php', 'err', `Failed to inspect PHP extensions: ${String(err)}`);
    } finally {
      if (seq === runtimesPHPSeq) phpRuntimesLoading = false;
    }
  }

  function openRuntimesModal(tab: 'node' | 'php' = 'node') {
    runtimesTab = tab;
    showRuntimesModal = true;
    nodeRuntimesError = '';
    phpRuntimesError = '';
    void refreshNodeRuntimes();
    void refreshPHPRuntimes();
  }

  function closeRuntimesModal() {
    if (runtimesBusy !== '') return;
    runtimesNodeSeq++;
    runtimesPHPSeq++;
    showRuntimesModal = false;
    nodeRuntimesLoading = false;
    phpRuntimesLoading = false;
    nodeRuntimesError = '';
    phpRuntimesError = '';
  }

  async function handleInstallComposer(expectedSHA256: string) {
    if (runtimesBusy !== '') return;
    runtimesBusy = 'composer';
    nodeRuntimesError = '';
    try {
      const next = await servicesApi.installComposer(expectedSHA256);
      composerStatus = next;
      onLog('composer', 'ok', next.version ? `Installed Composer v${next.version}` : 'Installed Composer PHAR');
    } catch (err) {
      nodeRuntimesError = String(err);
      onLog('composer', 'err', `Composer install failed: ${String(err)}`);
    } finally {
      runtimesBusy = '';
    }
  }

  async function handleInstallDLL(phpDir: string, sourcePath: string, enableInIni: boolean) {
    if (runtimesBusy !== '') return;
    runtimesBusy = 'dll';
    phpRuntimesError = '';
    try {
      const installed = await servicesApi.installPHPExtensionDLL(phpDir, sourcePath, enableInIni);
      onLog('php', 'ok', `Installed extension ${installed.fileName}`);
      await refreshPHPRuntimes(phpDir);
    } catch (err) {
      phpRuntimesError = String(err);
      onLog('php', 'err', `Extension DLL install failed: ${String(err)}`);
    } finally {
      runtimesBusy = '';
    }
  }

  async function openInstall(svc: ServiceStatus) {
    const seq = ++installSeq;
    installSvc = svc;
    installURL = svc.downloadUrl || '';
    installSHA = '';
    installPage = '';
    installBusy = false;
    installPhase = '';
    try {
      const pages = await runtimeApi.officialDownloadPages();
      if (seq !== installSeq || installSvc?.id !== svc.id) return;
      installPage = pages[svc.id] ?? '';
    } catch {
      if (seq !== installSeq || installSvc?.id !== svc.id) return;
      installPage = '';
    }
  }

  async function resolveLatest() {
    if (!installSvc || installBusy) return;
    const seq = ++installSeq;
    const svcId = installSvc.id;
    installBusy = true;
    installPhase = 'resolve';
    try {
      const asset = await runtimeApi.resolveLatestRuntime(svcId);
      if (seq !== installSeq || installSvc?.id !== svcId) return;
      installURL = asset.url;
      installSHA = asset.sha256;
      installPage = asset.pageUrl || installPage;
      onLog('installer', 'ok', `Resolved ${svcId} ${asset.version}${asset.sha256 ? ' + SHA-256' : ''}`);
    } catch (err) {
      if (seq !== installSeq || installSvc?.id !== svcId) return;
      onLog('installer', 'warn', String(err));
    } finally {
      if (seq === installSeq) {
        installBusy = false;
        installPhase = '';
      }
    }
  }

  async function runInstall() {
    if (!installSvc || installBusy || !installURLValid || !installSHAValid) return;
    const seq = ++installSeq;
    const svcId = installSvc.id;
    const url = installURL.trim();
    const sha = installSHA.trim();
    installBusy = true;
    installPhase = 'install';
    try {
      const next = await runtimeApi.installServiceRuntime(svcId, url, sha);
      if (seq !== installSeq || installSvc?.id !== svcId) return;
      invalidateCache('services:ports');
      invalidateCache('meta:phpVersions');
      onUpdate(next);
      installSvc = null;
      await refreshExtras(true);
    } catch (err) {
      if (seq !== installSeq || installSvc?.id !== svcId) return;
      onLog('installer', 'err', String(err));
    } finally {
      if (seq === installSeq) {
        installBusy = false;
        installPhase = '';
      }
    }
  }

  function scanInstalled() {
    void act(
      'scan',
      async () => {
        const next = await servicesApi.scanRuntimes();
        onUpdate(next);
        return next;
      },
      { refreshPorts: true, refreshPHP: true },
    );
  }

  function badgeClass(status: string): string {
    if (status === 'running') return 'ok';
    if (status === 'conflict' || status === 'error') return 'red';
    if (status === 'missing') return 'warn';
    return 'off';
  }

  function handleWindowClick(e: MouseEvent) {
    if (!portEditId) return;
    const t = e.target as HTMLElement | null;
    if (!t?.closest('.port-cell') && !t?.closest('.port-popover-inner')) {
      portEditId = '';
    }
  }

  async function refreshPHPPools() {
    try {
      phpPools = await servicesApi.listPHPPools();
    } catch (err) {
      onLog('services', 'warn', `Failed to list PHP pools: ${String(err)}`);
    }
  }

  async function togglePHPPool(pool: PHPPoolStatus) {
    busy = `pool-${pool.version}`;
    try {
      if (pool.status === 'running') {
        await servicesApi.stopPHPPool(pool.version);
        onLog('services', 'info', `Stopped PHP ${pool.version} pool`);
      } else {
        await servicesApi.startPHPPool(pool.version);
        onLog('services', 'ok', `Started PHP ${pool.version} pool on :${pool.port}`);
      }
      await refreshPHPPools();
    } catch (err) {
      onLog('services', 'err', `PHP ${pool.version} pool error: ${String(err)}`);
    } finally {
      busy = '';
    }
  }

  async function syncSitePools() {
    busy = 'sync-pools';
    try {
      phpPools = await servicesApi.syncSitePHPPools();
      onLog('services', 'ok', `Synced ${phpPools.length} PHP pool(s)`);
    } catch (err) {
      onLog('services', 'err', `PHP pool sync warning: ${String(err)}`);
      await refreshPHPPools();
    } finally {
      busy = '';
    }
  }

  onMount(() => {
    void refreshExtras(false);
    void refreshPHPPools();
  });
</script>

<svelte:window onclick={handleWindowClick} />

<div class="workbench">
  <UiToolbar title="Services">
    {#snippet meta()}
      <span class="meta-item" title="{bindAddress} · .{tld}">
        <UiStatusDot tone={runningCount > 0 ? 'ok' : 'idle'} label="{runningCount} running" />
      </span>
      <span class="meta-sep" aria-hidden="true">·</span>
      <span class="meta-item">
        <UiStatusDot
          tone={conflictCount > 0 ? 'err' : 'idle'}
          label="{conflictCount} conflict{conflictCount === 1 ? '' : 's'}"
        />
      </span>
      {#if phpLabel}
        <span class="meta-sep" aria-hidden="true">·</span>
        <span class="meta-item mono">PHP {phpLabel}</span>
      {/if}
      <span class="meta-sep" aria-hidden="true">·</span>
      <button
        class="meta-btn"
        type="button"
        title="Open Mailpit inbox"
        aria-label="Mailpit: {mailpitUnread} unread. Open inbox."
        onclick={onOpenMailpit}
      >
        <UiStatusDot tone={mailpitUnread > 0 ? 'warn' : 'idle'} />
        <span class="mono">{mailpitUnread}</span>
        <span>unread Mailpit</span>
      </button>
    {/snippet}

    {#snippet actions()}
      <button class="btn btn-sm" type="button" disabled={busy !== ''} onclick={openPresetModal}>
        <Icon name="plus" size={13} />
        <span>Add Preset</span>
      </button>
      <button class="btn btn-sm" type="button" disabled={busy !== ''} onclick={() => openRuntimesModal('node')}>
        <Icon name="cpu" size={13} />
        <span>Runtimes</span>
      </button>
      <button class="btn btn-sm" type="button" onclick={() => (showScheduledJobsModal = true)}>
        <Icon name="clock" size={13} />
        <span>Jobs</span>
      </button>
      {#if services.some((s) => s.id === 'minio' || s.id === 'meilisearch')}
        <button
          class="btn btn-sm"
          type="button"
          onclick={() => {
            inspectTab = services.some((s) => s.id === 'minio') ? 'minio' : 'meili';
            showInspectModal = true;
          }}
        >
          <Icon name="search" size={13} />
          <span>Inspect</span>
        </button>
      {/if}
      <button
        class="btn btn-sm"
        class:php-open={showPHPPanel}
        type="button"
        aria-pressed={showPHPPanel}
        onclick={togglePHPPanel}
      >
        <Icon name="sliders" size={13} />
        <span>PHP ini</span>
      </button>
      {#if allInstalledRunning && runningCount > 0}
        <button
          class="btn btn-sm btn-primary"
          type="button"
          disabled={busy !== ''}
          onclick={() => (confirmStopAll = true)}
        >
          <Icon name="stop" size={12} />
          <span>Stop all</span>
        </button>
      {:else}
        <button
          class="btn btn-sm btn-primary"
          type="button"
          disabled={busy !== '' || installedServices.length === 0 || allInstalledRunning}
          onclick={() =>
            act('start-all', async () => {
              const next = await servicesApi.startAllServices();
              onUpdate(next);
              return next;
            })}
        >
          <Icon name="play" size={12} />
          <span>Start all</span>
        </button>
      {/if}
      <UiDropdownMenu
        triggerClass="btn-icon"
        triggerIcon="more-horizontal"
        triggerIconSize={15}
        align="end"
        ariaLabel="More service actions"
        items={moreMenuItems}
      />
    {/snippet}
  </UiToolbar>

  <div class="wb-body">
    <div class="svc-filter-bar">
      <div class="search-wrap">
        <span class="search-ico" aria-hidden="true"><Icon name="search" size={13} /></span>
        <input
          class="ui-input svc-search"
          type="search"
          aria-label="Filter services"
          placeholder="Filter services…"
          bind:value={svcQuery}
        />
      </div>
      {#if svcQuery}
        <button class="btn-icon sm" type="button" aria-label="Clear filter" onclick={() => (svcQuery = '')}>
          <Icon name="close" size={12} />
        </button>
      {/if}
      <span class="mono muted filter-count">{filteredServices.length} / {services.length}</span>
    </div>

    <div class="svc-scroll">
      <ServiceTable
        services={filteredServices}
        {portOwners}
        {portEditId}
        {portEditVal}
        {busy}
        loading={initialLoading || (busy === 'scan' && services.length === 0)}
        {badgeClass}
        onOpenPortEdit={(svc) => {
          portEditId = svc.id;
          portEditVal = String(svc.activePort || svc.ports[0] || '');
        }}
        onClosePortEdit={() => (portEditId = '')}
        onPortValChange={(v) => (portEditVal = v)}
        onSavePort={savePort}
        onAssignFreePort={assignFreePort}
        onRequestKill={(svcName, owner) => (killTarget = { svcName, owner })}
        onSetBinary={(id, binaryPath) =>
          act(`bin-${id}`, async () => {
            const next = await servicesApi.setServiceBinary(id, binaryPath);
            onUpdate(next);
            return next;
          })}
        onStart={(id) =>
          act(`start-${id}`, async () => {
            const next = await servicesApi.startService(id);
            applySingleService(next);
            return next;
          })}
        onStop={(id) => act(`stop-${id}`, () => servicesApi.stopService(id), { refreshServices: true })}
        onRestart={(id) =>
          act(`restart-${id}`, async () => {
            const next = await servicesApi.restartService(id);
            applySingleService(next);
            return next;
          })}
        onOpenInstall={openInstall}
        {onOpenMailpit}
        onScan={scanInstalled}
        {onLog}
      />

      {#if phpPools.length > 0}
        <section class="pools-strip" aria-label="Concurrent PHP pools">
          <div class="pools-head">
            <strong class="pools-title">PHP Pools</strong>
            <span class="mono muted pools-meta">
              {phpPools.filter((p) => p.status === 'running').length}/{phpPools.length} active
            </span>
            <button class="btn btn-sm" type="button" disabled={busy !== ''} onclick={syncSitePools}>
              Sync pools
            </button>
          </div>
          <div class="pools-list">
            {#each phpPools as pool (pool.version)}
              <div class="pool-row">
                <UiStatusDot
                  tone={pool.status === 'running'
                    ? 'ok'
                    : pool.status === 'conflict' || pool.status === 'error'
                      ? 'err'
                      : 'idle'}
                  label="PHP {pool.version}"
                  mono={true}
                />
                <span class="mono muted">:{pool.port}</span>
                <span class="mono muted">{pool.siteCount} site{pool.siteCount === 1 ? '' : 's'}</span>
                {#if pool.status === 'running' && pool.memoryMb}
                  <span class="mono muted">{pool.memoryMb.toFixed(1)} MB</span>
                {/if}
                {#if pool.status !== 'missing'}
                  <button
                    class="btn-icon sm pool-btn"
                    type="button"
                    disabled={busy !== ''}
                    title={pool.status === 'running'
                      ? `Stop PHP ${pool.version} pool`
                      : `Start PHP ${pool.version} pool`}
                    aria-label={pool.status === 'running'
                      ? `Stop PHP ${pool.version} pool`
                      : `Start PHP ${pool.version} pool`}
                    onclick={() => void togglePHPPool(pool)}
                  >
                    <Icon name={pool.status === 'running' ? 'stop' : 'play'} size={12} />
                  </button>
                {/if}
              </div>
            {/each}
          </div>
        </section>
      {/if}

      {#if showPHPPanel}
        <PhpIniPanel
          {phpVersions}
          {selectedPHPDir}
          {iniState}
          {iniLoading}
          {iniError}
          {iniDirtyCount}
          {extDraft}
          {dirDraft}
          {busy}
          onSelectDir={requestSelectPHPDir}
          onSwitchActive={switchGlobalPHP}
          onSaveIni={() => saveIni(false)}
          onSaveAndRestart={() => saveIni(true)}
          onExtChange={(name, val) => (extDraft = { ...extDraft, [name]: val })}
          onDirChange={(key, val) => (dirDraft = { ...dirDraft, [key]: val })}
        />
      {/if}
    </div>
  </div>
</div>

<ConfirmModal
  open={confirmStopAll}
  title="Stop all running services?"
  message={`Stop ${runningCount} running service${runningCount === 1 ? '' : 's'}?`}
  detail={runningServices.map((s) => `${s.name}${s.activePort ? ` (:${s.activePort})` : ''}`).join('\n')}
  confirmLabel="Stop all"
  danger={true}
  busy={busy === 'stop-all'}
  onCancel={() => {
    if (busy !== 'stop-all') confirmStopAll = false;
  }}
  onConfirm={async () => {
    const ok = await act('stop-all', async () => {
      const next = await servicesApi.stopAllServices();
      onUpdate(next);
      return next;
    });
    if (ok) confirmStopAll = false;
  }}
/>

<ConfirmModal
  open={pendingPHPDir !== null}
  title="Discard unsaved php.ini changes?"
  message={`Switching PHP versions will discard ${iniDirtyCount} unsaved change${iniDirtyCount === 1 ? '' : 's'}.`}
  confirmLabel="Discard & switch"
  danger={true}
  onCancel={() => (pendingPHPDir = null)}
  onConfirm={() => {
    const nextDir = pendingPHPDir;
    pendingPHPDir = null;
    if (nextDir) void loadIni(nextDir);
  }}
/>

<ConfirmModal
  open={killTarget !== null}
  title="Stop blocking process?"
  message={`Terminate ${killTarget?.owner.processName ?? ''} (PID ${killTarget?.owner.pid ?? 0}) occupying port ${killTarget?.owner.port ?? 0} for ${killTarget?.svcName ?? ''}?`}
  confirmLabel="Stop PID"
  danger={true}
  onCancel={() => (killTarget = null)}
  onConfirm={() => {
    const tgt = killTarget;
    killTarget = null;
    if (tgt) {
      void act(
        `kill-${tgt.owner.pid}`,
        () => runtimeApi.killPortOwner(tgt.owner.port, tgt.owner.pid, tgt.owner.processName),
        {
          refreshServices: true,
          refreshPorts: true,
        },
      );
    }
  }}
/>

<RuntimeInstallModal
  service={installSvc}
  {installURL}
  {installSHA}
  {installPage}
  {installBusy}
  {installPhase}
  urlValid={installURLValid}
  shaValid={installSHAValid}
  onURLChange={(v) => (installURL = v)}
  onSHAChange={(v) => (installSHA = v)}
  onResolveLatest={resolveLatest}
  onInstall={runInstall}
  onClose={closeInstall}
/>

<ServicePresetModal
  open={showPresetModal}
  {presets}
  installedIds={services.map((s) => s.id)}
  loading={presetsLoading}
  installingId={presetInstallingId}
  error={presetError}
  onInstall={installPreset}
  onRetry={loadPresets}
  onClose={closePresetModal}
/>

<RuntimesModal
  open={showRuntimesModal}
  {nodeVersions}
  {composerStatus}
  {phpVersions}
  selectedPHPDir={rtPHPDir || selectedPHPDir}
  {phpABI}
  {phpDLLs}
  nodeLoading={nodeRuntimesLoading}
  phpLoading={phpRuntimesLoading}
  busy={runtimesBusy}
  nodeError={nodeRuntimesError}
  phpError={phpRuntimesError}
  initialTab={runtimesTab}
  onSelectPHPDir={(dir) => {
    void refreshPHPRuntimes(dir);
  }}
  onRefreshNode={() => {
    void refreshNodeRuntimes();
  }}
  onInstallComposer={(sha) => {
    void handleInstallComposer(sha);
  }}
  onRefreshPHP={() => {
    void refreshPHPRuntimes();
  }}
  onInstallDLL={(dir, src, enable) => {
    void handleInstallDLL(dir, src, enable);
  }}
  onClose={closeRuntimesModal}
/>

<ScheduledJobsModal open={showScheduledJobsModal} onClose={() => (showScheduledJobsModal = false)} {onLog} />

<PresetInspectModal
  open={showInspectModal}
  initialTab={inspectTab}
  onClose={() => (showInspectModal = false)}
  {onLog}
/>

<style>
  .meta-item {
    display: inline-flex;
    align-items: center;
    font-size: 0.8571rem;
    color: var(--text-2);
    white-space: nowrap;
  }
  .meta-sep {
    color: var(--border-strong);
    flex: none;
  }
  .meta-btn {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    padding: 2px 6px;
    margin: -2px -4px;
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
    color: var(--text-2);
    white-space: nowrap;
  }
  .meta-btn:hover,
  .meta-btn:focus-visible {
    background: var(--surface-2);
    color: var(--text);
  }
  .php-open {
    background: var(--surface-2);
    border-color: var(--border-strong);
    color: var(--text);
  }
  .svc-filter-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 14px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
  }
  .search-wrap {
    position: relative;
    display: flex;
    align-items: center;
    flex: 1;
    max-width: 340px;
    min-width: 0;
  }
  .search-ico {
    position: absolute;
    left: 9px;
    color: var(--muted);
    display: inline-flex;
    pointer-events: none;
  }
  .svc-search {
    width: 100%;
    height: var(--input-h-sm);
    padding: 0 10px 0 28px;
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
  }
  .filter-count {
    margin-left: auto;
    font-size: 0.8571rem;
    flex: none;
  }
  .svc-scroll {
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow-y: auto;
  }
  .pools-strip {
    border-top: 1px solid var(--border);
    padding: 10px 14px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .pools-head {
    display: flex;
    align-items: center;
    gap: 10px;
  }
  .pools-title {
    font-size: 0.8571rem;
    font-weight: 600;
  }
  .pools-meta {
    font-size: 0.7857rem;
    margin-right: auto;
  }
  .pools-list {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .pool-row {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    padding: 4px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--surface);
    font-size: 0.7857rem;
  }
  .pool-btn {
    margin-left: 2px;
  }
</style>
