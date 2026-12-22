import { runtimeApi } from '../../lib/coreApi';
import { cachedFetch, invalidateCache } from '../../lib/ttlCache';
import { servicesApi } from '../../modules/services/api';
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
} from '../../lib/types';
import { isValidHTTPSURL } from './serviceTableHelpers';

export interface ActOpts {
  refreshServices?: boolean;
  refreshPorts?: boolean;
  refreshPHP?: boolean;
}

export interface ServicesStateDeps {
  getServices: () => ServiceStatus[];
  onUpdate: (next: ServiceStatus[]) => void;
  onLog: (source: string, level: string, message: string) => void;
}

export class ServicesController {
  private readonly deps: ServicesStateDeps;

  busy = $state('');
  initialLoading = $state(false);
  portEditId = $state('');
  portEditVal = $state('');
  portOwners = $state.raw<Record<number, PortOwner>>({});

  phpVersions = $state.raw<PHPVersion[]>([]);
  phpPools = $state.raw<PHPPoolStatus[]>([]);
  showPHPPanel = $state(false);
  selectedPHPDir = $state('');
  pendingPHPDir = $state<string | null>(null);
  iniState = $state.raw<PHPIniSettings | null>(null);
  iniLoading = $state(false);
  iniError = $state('');
  private iniSeq = 0;
  extDraft = $state.raw<Record<string, boolean>>({});
  dirDraft = $state.raw<Record<string, string>>({});
  savedExtSnapshot = $state.raw<Record<string, boolean>>({});
  savedDirSnapshot = $state.raw<Record<string, string>>({});

  installSvc = $state<ServiceStatus | null>(null);
  installURL = $state('');
  installSHA = $state('');
  installPage = $state('');
  installBusy = $state(false);
  installPhase = $state<'resolve' | 'install' | ''>('');
  private installSeq = 0;

  showPresetModal = $state(false);
  presets = $state.raw<ServiceManifest[]>([]);
  presetsLoading = $state(false);
  presetInstallingId = $state('');
  presetError = $state('');
  private presetSeq = 0;

  showRuntimesModal = $state(false);
  runtimesTab = $state<'node' | 'php'>('node');
  nodeVersions = $state.raw<NodeVersion[]>([]);
  composerStatus = $state.raw<ComposerStatus | null>(null);
  rtPHPDir = $state('');
  phpABI = $state.raw<PHPABI | null>(null);
  phpDLLs = $state.raw<PHPExtensionDLL[]>([]);
  nodeRuntimesLoading = $state(false);
  phpRuntimesLoading = $state(false);
  runtimesBusy = $state('');
  nodeRuntimesError = $state('');
  phpRuntimesError = $state('');
  private runtimesNodeSeq = 0;
  private runtimesPHPSeq = 0;

  iniDirtyCount = $derived.by(() => {
    if (!this.iniState) return 0;
    let count = 0;
    for (const key of Object.keys(this.extDraft)) {
      if (Boolean(this.extDraft[key]) !== Boolean(this.savedExtSnapshot[key])) count++;
    }
    for (const key of Object.keys(this.dirDraft)) {
      if ((this.dirDraft[key] ?? '') !== (this.savedDirSnapshot[key] ?? '')) count++;
    }
    return count;
  });

  installURLValid = $derived(isValidHTTPSURL(this.installURL));
  installSHAValid = $derived(/^[0-9a-fA-F]{64}$/.test(this.installSHA.trim()));

  constructor(deps: ServicesStateDeps) {
    this.deps = deps;
  }

  applySingleService = (updated: ServiceStatus) => {
    const services = this.deps.getServices();
    const exists = services.some((s) => s.id === updated.id);
    this.deps.onUpdate(exists ? services.map((s) => (s.id === updated.id ? updated : s)) : [...services, updated]);
  };

  resetIniDrafts = () => {
    this.iniState = null;
    this.extDraft = {};
    this.dirDraft = {};
    this.savedExtSnapshot = {};
    this.savedDirSnapshot = {};
  };

  refreshPortOwners = async (force = false) => {
    try {
      this.portOwners = await cachedFetch('services:ports', 30_000, () => runtimeApi.inspectServicePorts(), force);
    } catch (err) {
      this.portOwners = {};
      this.deps.onLog('ports', 'warn', `Failed to inspect service ports: ${String(err)}`);
    }
  };

  refreshPHPVersions = async (force = false) => {
    try {
      this.phpVersions = await cachedFetch('meta:phpVersions', 30_000, () => runtimeApi.listPHPVersions(), force);
      if (!this.selectedPHPDir && this.phpVersions.length > 0) {
        this.selectedPHPDir = (this.phpVersions.find((v) => v.iniPath) ?? this.phpVersions[0]).dir;
      } else if (this.selectedPHPDir && !this.phpVersions.some((v) => v.dir === this.selectedPHPDir)) {
        this.selectedPHPDir =
          this.phpVersions.length > 0 ? (this.phpVersions.find((v) => v.iniPath) ?? this.phpVersions[0]).dir : '';
        this.iniSeq++;
        this.resetIniDrafts();
        this.iniError = '';
        this.iniLoading = false;
      }
    } catch (err) {
      this.phpVersions = [];
      this.deps.onLog('php', 'warn', `Failed to list PHP versions: ${String(err)}`);
    }
  };

  refreshExtras = async (force = false) => {
    if (this.deps.getServices().length === 0) this.initialLoading = true;
    try {
      await Promise.all([this.refreshPortOwners(force), this.refreshPHPVersions(force)]);
    } finally {
      this.initialLoading = false;
    }
  };

  loadIni = async (dir: string) => {
    const seq = ++this.iniSeq;
    this.selectedPHPDir = dir;
    this.iniError = '';
    this.resetIniDrafts();

    const chosen = this.phpVersions.find((v) => v.dir === dir);
    const path = chosen?.iniPath ?? '';
    if (!path) {
      this.iniLoading = false;
      return;
    }

    this.iniLoading = true;
    try {
      const parsed = await runtimeApi.readPHPIni(path);
      if (seq !== this.iniSeq) return;
      this.iniState = parsed;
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
      this.extDraft = { ...ex };
      this.dirDraft = { ...dirs };
      this.savedExtSnapshot = { ...ex };
      this.savedDirSnapshot = { ...dirs };
    } catch (err) {
      if (seq !== this.iniSeq) return;
      this.resetIniDrafts();
      this.iniError = String(err);
      this.deps.onLog('php', 'err', String(err));
    } finally {
      if (seq === this.iniSeq) this.iniLoading = false;
    }
  };

  requestSelectPHPDir = (dir: string) => {
    if (dir === this.selectedPHPDir) return;
    if (this.iniDirtyCount > 0) {
      this.pendingPHPDir = dir;
      return;
    }
    void this.loadIni(dir);
  };

  togglePHPPanel = async () => {
    this.showPHPPanel = !this.showPHPPanel;
    if (this.showPHPPanel && this.selectedPHPDir && !this.iniState && !this.iniLoading) {
      await this.loadIni(this.selectedPHPDir);
    }
  };

  saveIni = async (restartPHP = false) => {
    if (this.iniLoading || !this.iniState) return;
    const iniPath = this.phpVersions.find((v) => v.dir === this.selectedPHPDir)?.iniPath ?? '';
    if (!iniPath || this.iniState.iniPath !== iniPath) return;
    const targetDir = this.selectedPHPDir;
    this.busy = restartPHP ? 'php-ini-restart' : 'php-ini';
    this.iniError = '';
    try {
      const bak = await runtimeApi.writePHPIni(iniPath, {
        extensions: this.extDraft,
        directives: this.dirDraft,
      });
      this.deps.onLog('php', 'ok', bak ? 'Saved php.ini (backup created)' : 'Saved php.ini');
      await this.loadIni(targetDir);
      if (restartPHP) {
        const phpSvc = this.deps
          .getServices()
          .find((s) => s.id === 'php' || s.id === 'php-cgi' || s.id.startsWith('php-'));
        if (phpSvc && phpSvc.status === 'running') {
          const restarted = await servicesApi.restartService(phpSvc.id);
          invalidateCache('services:ports');
          this.applySingleService(restarted);
          this.deps.onLog('php', 'ok', `Restarted ${phpSvc.name}`);
        } else {
          this.deps.onLog('php', 'info', 'Saved php.ini (no running PHP service to restart)');
        }
      }
    } catch (err) {
      this.iniError = String(err);
      this.deps.onLog('php', 'err', String(err));
    } finally {
      this.busy = '';
    }
  };

  act = async (label: string, fn: () => Promise<unknown>, opts: ActOpts = {}): Promise<boolean> => {
    this.busy = label;
    try {
      const res = await fn();
      invalidateCache('services:ports');
      if (opts.refreshServices) {
        this.deps.onUpdate(await servicesApi.listServices());
      }
      const hasConflict =
        (Array.isArray(res) && res.some((s) => (s as ServiceStatus)?.status === 'conflict')) ||
        Boolean(res && typeof res === 'object' && 'status' in res && (res as ServiceStatus).status === 'conflict');
      if (opts.refreshPorts || hasConflict) {
        await this.refreshPortOwners(true);
      }
      if (opts.refreshPHP) {
        await this.refreshPHPVersions(true);
      }
      return true;
    } catch (err) {
      this.deps.onLog('services', 'err', String(err));
      return false;
    } finally {
      this.busy = '';
    }
  };

  switchGlobalPHP = async (ver: string) => {
    await this.act('php-switch', async () => {
      const updated = await runtimeApi.setActivePHP(ver);
      this.deps.onUpdate(updated);
      this.deps.onLog('php', 'ok', `Active PHP set to ${ver}`);
      return updated;
    });
  };

  savePort = async (id: string): Promise<boolean> => {
    const port = Number(this.portEditVal);
    if (!Number.isInteger(port) || port < 1 || port > 65535) {
      this.deps.onLog('services', 'warn', 'Enter a valid TCP port between 1 and 65535');
      return false;
    }
    const ok = await this.act(
      `port-${id}`,
      async () => {
        const next = await servicesApi.setServicePort(id, port);
        this.deps.onUpdate(next);
        return next;
      },
      { refreshPorts: true },
    );
    if (ok) {
      this.portEditId = '';
    }
    return ok;
  };

  assignFreePort = async (svc: ServiceStatus) => {
    await this.act(
      `free-${svc.id}`,
      async () => {
        const free = await runtimeApi.assignFreeServicePort(svc.id, svc.activePort || svc.ports[0] || 8080);
        this.deps.onLog('ports', 'ok', `Moved ${svc.name} to free port ${free}`);
      },
      { refreshServices: true, refreshPorts: true },
    );
  };

  scanInstalled = () => {
    void this.act(
      'scan',
      async () => {
        const next = await servicesApi.scanRuntimes();
        this.deps.onUpdate(next);
        return next;
      },
      { refreshPorts: true, refreshPHP: true },
    );
  };

  loadPresets = async () => {
    const seq = ++this.presetSeq;
    this.presetsLoading = true;
    this.presetError = '';
    try {
      const list = await servicesApi.listServicePresets();
      if (seq !== this.presetSeq) return;
      this.presets = list;
    } catch (err) {
      if (seq !== this.presetSeq) return;
      this.presetError = String(err);
      this.deps.onLog('services', 'err', `Failed to load service presets: ${String(err)}`);
    } finally {
      if (seq === this.presetSeq) this.presetsLoading = false;
    }
  };

  openPresetModal = () => {
    this.showPresetModal = true;
    void this.loadPresets();
  };

  closePresetModal = () => {
    if (this.presetInstallingId !== '') return;
    this.presetSeq++;
    this.showPresetModal = false;
    this.presetError = '';
  };

  installPreset = async (id: string) => {
    if (this.presetInstallingId !== '') return;
    this.presetInstallingId = id;
    this.presetError = '';
    try {
      const mf = await servicesApi.installServicePreset(id);
      invalidateCache('services:ports');
      const next = await servicesApi.listServices();
      this.deps.onUpdate(next);
      await this.refreshPortOwners(true);
      this.deps.onLog('services', 'ok', `Added preset ${mf.name} (${mf.id})`);
    } catch (err) {
      this.presetError = String(err);
      this.deps.onLog('services', 'err', `Failed to add preset ${id}: ${String(err)}`);
    } finally {
      this.presetInstallingId = '';
    }
  };

  refreshNodeRuntimes = async () => {
    const seq = ++this.runtimesNodeSeq;
    this.nodeRuntimesLoading = true;
    this.nodeRuntimesError = '';
    try {
      const [nodes, composer] = await Promise.all([servicesApi.listNodeVersions(), servicesApi.getComposerStatus()]);
      if (seq !== this.runtimesNodeSeq) return;
      this.nodeVersions = nodes;
      this.composerStatus = composer;
    } catch (err) {
      if (seq !== this.runtimesNodeSeq) return;
      this.nodeRuntimesError = String(err);
      this.deps.onLog('runtimes', 'err', `Failed to inspect Node/Composer: ${String(err)}`);
    } finally {
      if (seq === this.runtimesNodeSeq) this.nodeRuntimesLoading = false;
    }
  };

  refreshPHPRuntimes = async (dirOverride?: string) => {
    const seq = ++this.runtimesPHPSeq;
    const targetDir = dirOverride ?? (this.rtPHPDir || this.selectedPHPDir || this.phpVersions[0]?.dir || '');
    this.rtPHPDir = targetDir;
    if (!targetDir) {
      this.phpABI = null;
      this.phpDLLs = [];
      this.phpRuntimesLoading = false;
      this.phpRuntimesError = '';
      return;
    }
    const chosen = this.phpVersions.find((v) => v.dir === targetDir);
    this.phpRuntimesLoading = true;
    this.phpRuntimesError = '';
    try {
      const [abi, dlls] = await Promise.all([
        chosen?.phpExe ? servicesApi.inspectPHPABI(chosen.phpExe) : Promise.resolve(null),
        servicesApi.listPHPExtensionDLLs(targetDir),
      ]);
      if (seq !== this.runtimesPHPSeq) return;
      this.phpABI = abi;
      this.phpDLLs = dlls;
    } catch (err) {
      if (seq !== this.runtimesPHPSeq) return;
      this.phpABI = null;
      this.phpDLLs = [];
      this.phpRuntimesError = String(err);
      this.deps.onLog('php', 'err', `Failed to inspect PHP extensions: ${String(err)}`);
    } finally {
      if (seq === this.runtimesPHPSeq) this.phpRuntimesLoading = false;
    }
  };

  openRuntimesModal = (tab: 'node' | 'php' = 'node') => {
    this.runtimesTab = tab;
    this.showRuntimesModal = true;
    this.nodeRuntimesError = '';
    this.phpRuntimesError = '';
    void this.refreshNodeRuntimes();
    void this.refreshPHPRuntimes();
  };

  closeRuntimesModal = () => {
    if (this.runtimesBusy !== '') return;
    this.runtimesNodeSeq++;
    this.runtimesPHPSeq++;
    this.showRuntimesModal = false;
    this.nodeRuntimesLoading = false;
    this.phpRuntimesLoading = false;
    this.nodeRuntimesError = '';
    this.phpRuntimesError = '';
  };

  handleInstallComposer = async (expectedSHA256: string) => {
    if (this.runtimesBusy !== '') return;
    this.runtimesBusy = 'composer';
    this.nodeRuntimesError = '';
    try {
      const next = await servicesApi.installComposer(expectedSHA256);
      this.composerStatus = next;
      this.deps.onLog(
        'composer',
        'ok',
        next.version ? `Installed Composer v${next.version}` : 'Installed Composer PHAR',
      );
    } catch (err) {
      this.nodeRuntimesError = String(err);
      this.deps.onLog('composer', 'err', `Composer install failed: ${String(err)}`);
    } finally {
      this.runtimesBusy = '';
    }
  };

  handleInstallDLL = async (phpDir: string, sourcePath: string, enableInIni: boolean) => {
    if (this.runtimesBusy !== '') return;
    this.runtimesBusy = 'dll';
    this.phpRuntimesError = '';
    try {
      const installed = await servicesApi.installPHPExtensionDLL(phpDir, sourcePath, enableInIni);
      this.deps.onLog('php', 'ok', `Installed extension ${installed.fileName}`);
      await this.refreshPHPRuntimes(phpDir);
    } catch (err) {
      this.phpRuntimesError = String(err);
      this.deps.onLog('php', 'err', `Extension DLL install failed: ${String(err)}`);
    } finally {
      this.runtimesBusy = '';
    }
  };

  openInstall = async (svc: ServiceStatus) => {
    const seq = ++this.installSeq;
    this.installSvc = svc;
    this.installURL = svc.downloadUrl || '';
    this.installSHA = '';
    this.installPage = '';
    this.installBusy = false;
    this.installPhase = '';
    try {
      const pages = await runtimeApi.officialDownloadPages();
      if (seq !== this.installSeq || this.installSvc?.id !== svc.id) return;
      this.installPage = pages[svc.id] ?? '';
    } catch {
      if (seq !== this.installSeq || this.installSvc?.id !== svc.id) return;
      this.installPage = '';
    }
  };

  closeInstall = () => {
    if (this.installBusy) return;
    this.installSeq++;
    this.installSvc = null;
    this.installBusy = false;
    this.installPhase = '';
  };

  resolveLatest = async () => {
    if (!this.installSvc || this.installBusy) return;
    const seq = ++this.installSeq;
    const svcId = this.installSvc.id;
    this.installBusy = true;
    this.installPhase = 'resolve';
    try {
      const asset = await runtimeApi.resolveLatestRuntime(svcId);
      if (seq !== this.installSeq || this.installSvc?.id !== svcId) return;
      this.installURL = asset.url;
      this.installSHA = asset.sha256;
      this.installPage = asset.pageUrl || this.installPage;
      this.deps.onLog('installer', 'ok', `Resolved ${svcId} ${asset.version}${asset.sha256 ? ' + SHA-256' : ''}`);
    } catch (err) {
      if (seq !== this.installSeq || this.installSvc?.id !== svcId) return;
      this.deps.onLog('installer', 'warn', String(err));
    } finally {
      if (seq === this.installSeq) {
        this.installBusy = false;
        this.installPhase = '';
      }
    }
  };

  runInstall = async () => {
    if (!this.installSvc || this.installBusy || !this.installURLValid || !this.installSHAValid) return;
    const seq = ++this.installSeq;
    const svcId = this.installSvc.id;
    const url = this.installURL.trim();
    const sha = this.installSHA.trim();
    this.installBusy = true;
    this.installPhase = 'install';
    try {
      const next = await runtimeApi.installServiceRuntime(svcId, url, sha);
      if (seq !== this.installSeq || this.installSvc?.id !== svcId) return;
      invalidateCache('services:ports');
      invalidateCache('meta:phpVersions');
      this.deps.onUpdate(next);
      this.installSvc = null;
      await this.refreshExtras(true);
    } catch (err) {
      if (seq !== this.installSeq || this.installSvc?.id !== svcId) return;
      this.deps.onLog('installer', 'err', String(err));
    } finally {
      if (seq === this.installSeq) {
        this.installBusy = false;
        this.installPhase = '';
      }
    }
  };

  refreshPHPPools = async () => {
    try {
      this.phpPools = await servicesApi.listPHPPools();
    } catch (err) {
      this.deps.onLog('services', 'warn', `Failed to list PHP pools: ${String(err)}`);
    }
  };

  togglePHPPool = async (pool: PHPPoolStatus) => {
    this.busy = `pool-${pool.version}`;
    try {
      if (pool.status === 'running') {
        await servicesApi.stopPHPPool(pool.version);
        this.deps.onLog('services', 'info', `Stopped PHP ${pool.version} pool`);
      } else {
        await servicesApi.startPHPPool(pool.version);
        this.deps.onLog('services', 'ok', `Started PHP ${pool.version} pool on :${pool.port}`);
      }
      await this.refreshPHPPools();
    } catch (err) {
      this.deps.onLog('services', 'err', `PHP ${pool.version} pool error: ${String(err)}`);
    } finally {
      this.busy = '';
    }
  };

  syncSitePools = async () => {
    this.busy = 'sync-pools';
    try {
      this.phpPools = await servicesApi.syncSitePHPPools();
      this.deps.onLog('services', 'ok', `Synced ${this.phpPools.length} PHP pool(s)`);
    } catch (err) {
      this.deps.onLog('services', 'err', `PHP pool sync warning: ${String(err)}`);
      await this.refreshPHPPools();
    } finally {
      this.busy = '';
    }
  };

  setPoolWorkers = async (version: string, workers: number) => {
    this.busy = `pool-workers-${version}`;
    try {
      this.phpPools = await servicesApi.setPHPPoolWorkers(version, workers);
      this.deps.onLog('services', 'ok', `Set PHP ${version} pool workers to ${workers}`);
    } catch (err) {
      this.deps.onLog('services', 'err', `PHP ${version} workers update failed: ${String(err)}`);
      await this.refreshPHPPools();
    } finally {
      this.busy = '';
    }
  };
}
