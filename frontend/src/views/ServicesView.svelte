<script lang="ts">
  import { onMount } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import PhpIniPanel from './services/PhpIniPanel.svelte';
  import RuntimeInstallModal from './services/RuntimeInstallModal.svelte';
  import ServiceTable from './services/ServiceTable.svelte';
  import { backend } from '../lib/backend';
  import type { PHPIniSettings, PHPVersion, PortOwner, ServiceStatus } from '../lib/types';

  interface Props {
    services: ServiceStatus[];
    bindAddress: string;
    tld: string;
    safeMode: boolean;
    mailpitUnread: number;
    onUpdate: (next: ServiceStatus[]) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { services, bindAddress, tld, safeMode, mailpitUnread, onUpdate, onLog }: Props = $props();
  let busy = $state('');
  let portEditId = $state('');
  let portEditVal = $state('');
  let portOwners = $state<Record<number, PortOwner>>({});
  let killTarget = $state<{ svcName: string; owner: PortOwner } | null>(null);

  let phpVersions = $state<PHPVersion[]>([]);
  let showPHPPanel = $state(false);
  let selectedPHPDir = $state('');
  let iniState = $state<PHPIniSettings | null>(null);
  let extDraft = $state<Record<string, boolean>>({});
  let dirDraft = $state<Record<string, string>>({});

  let installSvc = $state<ServiceStatus | null>(null);
  let installURL = $state('');
  let installSHA = $state('');
  let installPage = $state('');
  let installBusy = $state(false);
  let installSeq = 0;

  interface ActOpts {
    refreshServices?: boolean;
    refreshPorts?: boolean;
    refreshPHP?: boolean;
  }

  const runningCount = $derived(services.filter((s) => s.status === 'running').length);
  const conflictCount = $derived(services.filter((s) => s.status === 'conflict').length);
  const detectedCount = $derived(services.filter((s) => s.binaryPath !== '').length);
  const hasApache = $derived(services.some((s) => s.id === 'apache'));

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

  async function refreshPortOwners() {
    try {
      portOwners = await backend.inspectServicePorts();
    } catch {
      portOwners = {};
    }
  }

  async function refreshPHPVersions() {
    try {
      phpVersions = await backend.listPHPVersions();
      if (!selectedPHPDir && phpVersions.length > 0) {
        selectedPHPDir = (phpVersions.find((v) => v.iniPath) ?? phpVersions[0]).dir;
      }
    } catch {
      phpVersions = [];
    }
  }

  async function refreshExtras() {
    await Promise.all([refreshPortOwners(), refreshPHPVersions()]);
  }

  function applySingleService(updated: ServiceStatus) {
    const exists = services.some((s) => s.id === updated.id);
    onUpdate(exists ? services.map((s) => (s.id === updated.id ? updated : s)) : [...services, updated]);
  }

  async function loadIni(dir: string) {
    selectedPHPDir = dir;
    const chosen = phpVersions.find((v) => v.dir === dir);
    const path = chosen?.iniPath ?? '';
    if (!path) {
      iniState = null;
      return;
    }
    try {
      const parsed = await backend.readPHPIni(path);
      iniState = parsed;
      const ex: Record<string, boolean> = {};
      for (const e of parsed.extensions) ex[e.name] = e.enabled;
      extDraft = ex;
      dirDraft = {
        memory_limit: parsed.directives.memory_limit ?? '',
        upload_max_filesize: parsed.directives.upload_max_filesize ?? '',
        post_max_size: parsed.directives.post_max_size ?? '',
        max_execution_time: parsed.directives.max_execution_time ?? '',
        display_errors: parsed.directives.display_errors ?? '',
        'date.timezone': parsed.directives['date.timezone'] ?? '',
      };
    } catch (err) {
      onLog('php', 'err', String(err));
    }
  }

  async function saveIni() {
    const iniPath = phpVersions.find((v) => v.dir === selectedPHPDir)?.iniPath ?? '';
    if (!iniPath) return;
    busy = 'php-ini';
    try {
      const bak = await backend.writePHPIni(iniPath, {
        extensions: extDraft,
        directives: dirDraft,
      });
      onLog('php', 'ok', bak ? `Saved php.ini (backup created)` : 'Saved php.ini');
      await loadIni(selectedPHPDir);
    } catch (err) {
      onLog('php', 'err', String(err));
    } finally {
      busy = '';
    }
  }

  async function switchGlobalPHP(ver: string) {
    await act('php-switch', async () => {
      const updated = await backend.setActivePHP(ver);
      onUpdate(updated);
      onLog('php', 'ok', `Active PHP set to ${ver}`);
      return updated;
    });
  }

  async function act(label: string, fn: () => Promise<unknown>, opts: ActOpts = {}) {
    busy = label;
    try {
      const res = await fn();
      if (opts.refreshServices) {
        onUpdate(await backend.listServices());
      }
      const hasConflict =
        (Array.isArray(res) && res.some((s) => (s as ServiceStatus)?.status === 'conflict')) ||
        Boolean(res && typeof res === 'object' && 'status' in res && (res as ServiceStatus).status === 'conflict');
      if (opts.refreshPorts || hasConflict) {
        await refreshPortOwners();
      }
      if (opts.refreshPHP) {
        await refreshPHPVersions();
      }
    } catch (err) {
      onLog('services', 'err', String(err));
    } finally {
      busy = '';
    }
  }

  async function savePort(id: string) {
    const port = Number(portEditVal);
    if (!Number.isInteger(port) || port < 1 || port > 65535) {
      onLog('services', 'warn', 'Enter a valid TCP port between 1 and 65535');
      return;
    }
    await act(
      `port-${id}`,
      async () => {
        const next = await backend.setServicePort(id, port);
        onUpdate(next);
        return next;
      },
      { refreshPorts: true }
    );
    portEditId = '';
  }

  async function assignFreePort(svc: ServiceStatus) {
    await act(
      `free-${svc.id}`,
      async () => {
        const free = await backend.assignFreeServicePort(svc.id, svc.activePort || svc.ports[0] || 8080);
        onLog('ports', 'ok', `Moved ${svc.name} to free port ${free}`);
      },
      { refreshServices: true, refreshPorts: true }
    );
  }

  function closeInstall() {
    installSeq++;
    installSvc = null;
    installBusy = false;
  }

  async function openInstall(svc: ServiceStatus) {
    const seq = ++installSeq;
    installSvc = svc;
    installURL = svc.downloadUrl || '';
    installSHA = '';
    installPage = '';
    installBusy = false;
    try {
      const pages = await backend.officialDownloadPages();
      if (seq !== installSeq || installSvc?.id !== svc.id) return;
      installPage = pages[svc.id] ?? '';
    } catch {
      if (seq !== installSeq || installSvc?.id !== svc.id) return;
      installPage = '';
    }
  }

  async function resolveLatest() {
    if (!installSvc) return;
    const seq = ++installSeq;
    const svcId = installSvc.id;
    installBusy = true;
    try {
      const asset = await backend.resolveLatestRuntime(svcId);
      if (seq !== installSeq || installSvc?.id !== svcId) return;
      installURL = asset.url;
      installSHA = asset.sha256;
      installPage = asset.pageUrl || installPage;
      onLog('installer', 'ok', `Resolved ${svcId} ${asset.version}${asset.sha256 ? ' + SHA-256' : ''}`);
    } catch (err) {
      if (seq !== installSeq || installSvc?.id !== svcId) return;
      onLog('installer', 'warn', String(err));
    } finally {
      if (seq === installSeq) installBusy = false;
    }
  }

  async function runInstall() {
    if (!installSvc || !installURLValid || !installSHAValid) return;
    const seq = ++installSeq;
    const svcId = installSvc.id;
    const url = installURL.trim();
    const sha = installSHA.trim();
    installBusy = true;
    try {
      const next = await backend.installServiceRuntime(svcId, url, sha);
      if (seq !== installSeq || installSvc?.id !== svcId) return;
      onUpdate(next);
      installSvc = null;
      await refreshExtras();
    } catch (err) {
      if (seq !== installSeq || installSvc?.id !== svcId) return;
      onLog('installer', 'err', String(err));
    } finally {
      if (seq === installSeq) installBusy = false;
    }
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
    if (!t?.closest('.port-cell')) {
      portEditId = '';
    }
  }

  onMount(refreshExtras);
</script>

<svelte:window
  onclick={handleWindowClick}
  onkeydown={(e) => {
    if (e.key === 'Escape' && installSvc && !killTarget) closeInstall();
  }}
/>

<div class="page-head">
  <div>
    <h1>Services</h1>
    <p class="page-sub">
      Manifest-driven local daemons bound to {bindAddress} inside a Windows Job Object.
    </p>
  </div>
  <div class="actions">
    <button
      class="btn"
      type="button"
      onclick={async () => {
        showPHPPanel = !showPHPPanel;
        if (showPHPPanel && selectedPHPDir && !iniState) {
          await loadIni(selectedPHPDir);
        }
      }}
    >
      {showPHPPanel ? 'Hide PHP / ini' : 'PHP & php.ini'}
    </button>
    {#if !hasApache}
      <button
        class="btn"
        type="button"
        disabled={busy !== ''}
        onclick={() =>
          act(
            'apache',
            async () => {
              const next = await backend.installApachePreset(8080);
              onUpdate(next);
              return next;
            },
            { refreshPorts: true }
          )}
      >
        Add Apache
      </button>
    {/if}
    <button
      class="btn"
      type="button"
      disabled={busy !== ''}
      onclick={() =>
        act(
          'scan',
          async () => {
            const next = await backend.scanRuntimes();
            onUpdate(next);
            return next;
          },
          { refreshPorts: true, refreshPHP: true }
        )}
    >
      Scan installed
    </button>
    <button
      class="btn"
      type="button"
      disabled={busy !== ''}
      onclick={() =>
        act('stop-all', async () => {
          const next = await backend.stopAllServices();
          onUpdate(next);
          return next;
        })}
    >
      Stop all
    </button>
    <button
      class="btn btn-primary"
      type="button"
      disabled={busy !== ''}
      onclick={() =>
        act('start-all', async () => {
          const next = await backend.startAllServices();
          onUpdate(next);
          return next;
        })}
    >
      Start all
    </button>
  </div>
</div>

<div class="summary-strip">
  <div class="metric">
    <div class="metric-label">Running</div>
    <div class="metric-val">{runningCount} / {services.length}</div>
    <div class="metric-note {conflictCount > 0 ? 'warn' : 'ok'}">
      {conflictCount > 0 ? `${conflictCount} port conflict` : 'All checked ports clear'}
    </div>
  </div>
  <div class="metric">
    <div class="metric-label">Detected binaries</div>
    <div class="metric-val">{detectedCount}</div>
    <div class="metric-note">Managed, Laragon, XAMPP, PATH</div>
  </div>
  <div class="metric">
    <div class="metric-label">PHP versions</div>
    <div class="metric-val">{phpVersions.length}</div>
    <div class="metric-note">{phpVersions.length > 0 ? `Latest ${phpVersions[0].version}` : 'Scan or install PHP'}</div>
  </div>
  <div class="metric">
    <div class="metric-label">Mailpit / Safety</div>
    <div class="metric-val">{mailpitUnread} unread</div>
    <div class="metric-note ok">.{tld} · Safe {safeMode ? 'ON' : 'OFF'}</div>
  </div>
</div>

<ServiceTable
  {services}
  {portOwners}
  {portEditId}
  {portEditVal}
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
      const next = await backend.setServiceBinary(id, binaryPath);
      onUpdate(next);
      return next;
    })}
  onStart={(id) =>
    act(`start-${id}`, async () => {
      const next = await backend.startService(id);
      applySingleService(next);
      return next;
    })}
  onStop={(id) => act(`stop-${id}`, () => backend.stopService(id), { refreshServices: true })}
  onRestart={(id) =>
    act(`restart-${id}`, async () => {
      const next = await backend.restartService(id);
      applySingleService(next);
      return next;
    })}
  onOpenInstall={openInstall}
/>

{#if showPHPPanel}
  <PhpIniPanel
    {phpVersions}
    {selectedPHPDir}
    {iniState}
    {extDraft}
    {dirDraft}
    {busy}
    onSelectDir={loadIni}
    onSwitchActive={switchGlobalPHP}
    onSaveIni={saveIni}
    onExtChange={(name, val) => (extDraft = { ...extDraft, [name]: val })}
    onDirChange={(key, val) => (dirDraft = { ...dirDraft, [key]: val })}
  />
{/if}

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
      act(
        `kill-${tgt.owner.pid}`,
        () => backend.killPortOwner(tgt.owner.port, tgt.owner.pid, tgt.owner.processName),
        { refreshServices: true, refreshPorts: true }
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
  urlValid={installURLValid}
  shaValid={installSHAValid}
  onURLChange={(v) => (installURL = v)}
  onSHAChange={(v) => (installSHA = v)}
  onResolveLatest={resolveLatest}
  onInstall={runInstall}
  onClose={closeInstall}
/>

