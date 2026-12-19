<script lang="ts">
  import { onMount } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import Icon from '../components/Icon.svelte';
  import PhpIniPanel from './services/PhpIniPanel.svelte';
  import RuntimeInstallModal from './services/RuntimeInstallModal.svelte';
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
  let portInputEl: HTMLInputElement | undefined = $state();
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

  $effect(() => {
    if (portEditId && portInputEl) {
      portInputEl.focus();
      portInputEl.select();
    }
  });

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

<div class="table-wrap svc-wrap">
  <table class="svc-table">
    <colgroup>
      <col style="width:24%;" />
      <col style="width:9%;" />
      <col style="width:8%;" />
      <col style="width:9%;" />
      <col style="width:23%;" />
      <col style="width:11%;" />
      <col style="width:16%;" />
    </colgroup>
    <thead>
      <tr>
        <th>Service</th>
        <th>Source</th>
        <th>Version</th>
        <th>Port</th>
        <th>Health probe</th>
        <th>Status</th>
        <th style="text-align:right;">Control</th>
      </tr>
    </thead>
    <tbody>
      {#each services as svc, idx (svc.id)}
        {@const owner = svc.status === 'conflict' ? portOwners[svc.activePort] : undefined}
        <tr>
          <td>
            <strong>{svc.name}</strong>
            {#if svc.status === 'conflict' && owner && !owner.isSelf}
              <div class="conflict-bar">
                <span class="err-hint">Blocked by {owner.processName} (PID {owner.pid})</span>
                <div class="conflict-btns">
                  <button class="btn btn-sm" type="button" onclick={() => (killTarget = { svcName: svc.name, owner })}>Stop PID</button>
                  <button class="btn btn-sm" type="button" onclick={() => assignFreePort(svc)}>Free port</button>
                </div>
              </div>
            {:else if svc.lastError}
              <div class="err-hint">{svc.lastError}</div>
              {#if svc.status === 'conflict'}
                <div class="conflict-btns">
                  <button class="btn btn-sm" type="button" onclick={() => assignFreePort(svc)}>Free port</button>
                </div>
              {/if}
            {/if}
          </td>
          <td class="mono muted">{svc.source}</td>
          <td class="mono">{svc.version || 'auto'}</td>
          <td class="port-td">
            <div class="port-cell">
              <button
                class="mono port-link"
                class:editing={portEditId === svc.id}
                type="button"
                title="Change port"
                onclick={() => {
                  if (portEditId === svc.id) {
                    portEditId = '';
                    return;
                  }
                  portEditId = svc.id;
                  portEditVal = String(svc.activePort || svc.ports[0] || '');
                }}
              >
                {svc.activePort || svc.ports.join(', ')}
              </button>
              {#if portEditId === svc.id}
                <div
                  class="port-popover"
                  class:flip={idx >= services.length - 2}
                  role="dialog"
                  aria-label="Edit port for {svc.name}"
                >
                  <input
                    bind:this={portInputEl}
                    class="port-in"
                    type="number"
                    min="1"
                    max="65535"
                    bind:value={portEditVal}
                    onkeydown={(e) => {
                      if (e.key === 'Enter') savePort(svc.id);
                      if (e.key === 'Escape') portEditId = '';
                    }}
                  />
                  <button class="btn btn-sm btn-primary" type="button" onclick={() => savePort(svc.id)}>Set</button>
                  <button class="btn btn-sm" type="button" aria-label="Cancel port edit" onclick={() => (portEditId = '')}><Icon name="close" size={12} /></button>
                </div>
              {/if}
            </div>
          </td>
          <td class="mono muted probe-cell">{(svc.healthProbe || 'none').replace(/^http:/, '')}</td>
          <td><span class="badge {badgeClass(svc.status)}">{svc.status}</span></td>
          <td style="text-align:right;">
            <div class="row-actions">
              {#if svc.candidates && svc.candidates.length > 1}
                <select
                  class="ver-pick"
                  value={svc.binaryPath}
                  onchange={(e) => {
                    const val = (e.currentTarget as HTMLSelectElement).value;
                    act(`bin-${svc.id}`, async () => {
                      const next = await backend.setServiceBinary(svc.id, val);
                      onUpdate(next);
                      return next;
                    });
                  }}
                >
                  {#each svc.candidates as cand (cand.path)}
                    <option value={cand.path}>{cand.source} ({cand.version})</option>
                  {/each}
                </select>
              {/if}
              {#if svc.status === 'running'}
                <button
                  class="btn btn-sm"
                  type="button"
                  onclick={() =>
                    act(`restart-${svc.id}`, async () => {
                      const next = await backend.restartService(svc.id);
                      applySingleService(next);
                      return next;
                    })}
                >
                  Restart
                </button>
                <button
                  class="btn btn-sm"
                  type="button"
                  onclick={() => act(`stop-${svc.id}`, () => backend.stopService(svc.id), { refreshServices: true })}
                >
                  Stop
                </button>
              {:else if svc.status === 'missing'}
                <button class="btn btn-sm btn-primary" type="button" onclick={() => openInstall(svc)}>Install</button>
              {:else}
                <button
                  class="btn btn-sm btn-primary"
                  type="button"
                  onclick={() =>
                    act(`start-${svc.id}`, async () => {
                      const next = await backend.startService(svc.id);
                      applySingleService(next);
                      return next;
                    })}
                >
                  Start
                </button>
              {/if}
            </div>
          </td>
        </tr>
      {/each}
    </tbody>
  </table>
</div>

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

<style>
  .svc-wrap { overflow: visible; }
  .svc-table { table-layout: fixed; }
  .probe-cell { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .err-hint { font-size: 12px; color: var(--red); margin-top: 2px; }
  .conflict-bar { display: flex; flex-direction: column; gap: 4px; margin-top: 2px; }
  .conflict-btns { display: inline-flex; gap: 6px; margin-top: 2px; }
  .row-actions { display: inline-flex; align-items: center; gap: 6px; }
  .port-td { overflow: visible; }
  .port-cell { position: relative; display: inline-block; }
  .port-link { color: var(--text); text-decoration: underline dotted var(--border-strong); padding: 2px 4px; border-radius: 4px; }
  .port-link.editing { background: var(--accent-bg); color: var(--accent); text-decoration: none; }
  .port-popover {
    position: absolute;
    top: calc(100% + 6px);
    left: 0;
    z-index: 25;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 8px;
    border-radius: 6px;
    background: var(--surface);
    border: 1px solid var(--border-strong);
    box-shadow: var(--shadow-sm);
    white-space: nowrap;
  }
  .port-popover.flip { top: auto; bottom: calc(100% + 6px); }
  .port-in { width: 84px; height: 28px; padding: 0 8px; border-radius: 4px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text); font-family: var(--font-mono); font-size: 12px; }
  .ver-pick { height: 28px; padding: 0 6px; border-radius: 4px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text); font-size: 12px; }
</style>
