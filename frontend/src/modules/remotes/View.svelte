<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import { UiButton, UiEmptyState, UiToolbar } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import type { ShellContext } from '../../lib/moduleTypes';
  import type { SSHTunnelStatus } from '../../lib/types';
  import RemoteDetailPanel from './RemoteDetailPanel.svelte';
  import RemoteDialogs from './RemoteDialogs.svelte';
  import RemoteFormModal from './RemoteFormModal.svelte';
  import RemoteLogsDrawer from './RemoteLogsDrawer.svelte';
  import RemoteSidebar from './RemoteSidebar.svelte';
  import {
    computeSpecSha256,
    isProdEnv,
    remotesApi,
    shortSha,
    type Devbox,
    type RemoteLogsResult,
    type RemoteStatusReport,
    type TrustStatus,
    type TunnelValidationResult,
  } from './api';

  let { ctx }: { ctx: ShellContext } = $props();

  let devboxes = $state.raw<Devbox[]>([]);
  let sshHosts = $state.raw<{ id: string; label: string; host: string; port: number }[]>([]);
  let selectedId = $state('');
  let filter = $state('');
  let loading = $state(false);
  let loadErr = $state('');
  let bannerErr = $state('');
  let saving = $state(false);

  let trustMap = $state<Record<string, TrustStatus>>({});
  let shaMap = $state<Record<string, string>>({});
  let reportMap = $state<Record<string, RemoteStatusReport>>({});
  let tunnelMap = $state<Record<string, TunnelValidationResult>>({});
  let activeTunnelsMap = $state<Record<string, SSHTunnelStatus[]>>({});
  let checkingId = $state('');
  let validatingId = $state('');
  let startingTunnelsId = $state('');
  let stoppingTunnelsId = $state('');
  let busyService = $state('');

  let formOpen = $state(false);
  let editingBox = $state<Devbox | null>(null);
  let trustTarget = $state<Devbox | null>(null);
  let revokeTarget = $state<Devbox | null>(null);
  let deleteTarget = $state<Devbox | null>(null);
  let prodAction = $state<{ box: Devbox; service: string; action: 'start' | 'stop' | 'restart' } | null>(null);
  let prodTunnelTarget = $state<{ box: Devbox; mode: 'validate' | 'start' } | null>(null);

  let logsOpen = $state(false);
  let logsService = $state('');
  let logsLines = $state(200);
  let logsLoading = $state(false);
  let logsErr = $state('');
  let logsResult = $state<RemoteLogsResult | null>(null);

  const filtered = $derived.by(() => {
    const q = filter.trim().toLowerCase();
    if (!q) return devboxes;
    return devboxes.filter(
      (b) =>
        b.name.toLowerCase().includes(q) ||
        b.id.toLowerCase().includes(q) ||
        b.host.toLowerCase().includes(q) ||
        (b.env ?? '').toLowerCase().includes(q),
    );
  });

  const selected = $derived(devboxes.find((b) => b.id === selectedId) ?? null);

  async function refresh() {
    loading = true;
    loadErr = '';
    bannerErr = '';
    try {
      const [boxesRes, hostsRes] = await Promise.allSettled([
        remotesApi.listRemotesWithTrust(),
        remotesApi.listSSHHosts(),
      ]);
      if (boxesRes.status === 'fulfilled') {
        const items = boxesRes.value;
        devboxes = items.map((i) => i.devbox);
        const nextTrust: Record<string, TrustStatus> = {};
        const nextSha: Record<string, string> = {};
        const nextActive: Record<string, SSHTunnelStatus[]> = {};
        for (const item of items) {
          nextTrust[item.devbox.id] = item.trust;
          nextSha[item.devbox.id] = item.trust.currentSha256 || (await computeSpecSha256(item.devbox));
          nextActive[item.devbox.id] = item.activeTunnels ?? [];
        }
        trustMap = nextTrust;
        shaMap = nextSha;
        activeTunnelsMap = nextActive;
        if (!selectedId || !devboxes.some((b) => b.id === selectedId)) {
          selectedId = devboxes[0]?.id ?? '';
        }
      } else {
        loadErr = String(boxesRes.reason);
        bannerErr = loadErr;
        ctx.pushLog('remotes', 'err', loadErr);
      }
      if (hostsRes.status === 'fulfilled') {
        sshHosts = hostsRes.value.map((h) => ({ id: h.id, label: h.label, host: h.host, port: h.port }));
      }
    } finally {
      loading = false;
    }
  }

  async function handleSave(box: Devbox) {
    saving = true;
    bannerErr = '';
    try {
      const saved = await remotesApi.saveRemote(box);
      const sha = await computeSpecSha256(saved);
      const prevTrust = trustMap[saved.id];
      if (prevTrust?.approvedSha256 && prevTrust.approvedSha256 !== sha) {
        trustMap = {
          ...trustMap,
          [saved.id]: {
            ...prevTrust,
            trusted: false,
            currentSha256: sha,
            reason: 'canonical spec changed since approval (drift detected)',
          },
        };
      }
      formOpen = false;
      editingBox = null;
      selectedId = saved.id;
      ctx.pushLog('remotes', 'ok', `Saved remote devbox "${saved.name}"`);
      await refresh();
    } catch (err) {
      bannerErr = String(err);
      ctx.pushLog('remotes', 'err', bannerErr);
    } finally {
      saving = false;
    }
  }

  async function confirmTrust() {
    const box = trustTarget;
    trustTarget = null;
    if (!box) return;
    bannerErr = '';
    try {
      const rec = await remotesApi.trustRemote(box.id);
      trustMap = {
        ...trustMap,
        [box.id]: {
          id: box.id,
          trusted: true,
          currentSha256: rec.specSha256,
          approvedSha256: rec.specSha256,
          approvedAt: rec.approvedAt,
        },
      };
      ctx.pushLog('remotes', 'ok', `Trusted "${box.name}" (${shortSha(rec.specSha256)})`);
    } catch (err) {
      bannerErr = String(err);
      ctx.pushLog('remotes', 'err', bannerErr);
    }
  }

  async function confirmRevoke() {
    const box = revokeTarget;
    revokeTarget = null;
    if (!box) return;
    bannerErr = '';
    try {
      await remotesApi.revokeRemoteTrust(box.id);
      trustMap = {
        ...trustMap,
        [box.id]: { id: box.id, trusted: false, currentSha256: shaMap[box.id], reason: 'trust revoked by user' },
      };
      ctx.pushLog('remotes', 'info', `Revoked trust for "${box.name}"`);
    } catch (err) {
      bannerErr = String(err);
      ctx.pushLog('remotes', 'err', bannerErr);
    }
  }

  async function confirmDelete() {
    const box = deleteTarget;
    deleteTarget = null;
    if (!box) return;
    bannerErr = '';
    try {
      await remotesApi.deleteRemote(box.id);
      const nextTrust = { ...trustMap };
      delete nextTrust[box.id];
      const nextReports = { ...reportMap };
      delete nextReports[box.id];
      trustMap = nextTrust;
      reportMap = nextReports;
      if (selectedId === box.id) selectedId = '';
      ctx.pushLog('remotes', 'info', `Deleted devbox "${box.name}"`);
      await refresh();
    } catch (err) {
      bannerErr = String(err);
      ctx.pushLog('remotes', 'err', bannerErr);
    }
  }

  async function checkStatus(box: Devbox) {
    checkingId = box.id;
    bannerErr = '';
    try {
      const report = await remotesApi.checkRemoteStatus(box.id);
      reportMap = { ...reportMap, [box.id]: report };
      if (report.trust) trustMap = { ...trustMap, [box.id]: report.trust };
      ctx.pushLog('remotes', 'ok', `Checked status for "${box.name}" (${report.services.length} services)`);
    } catch (err) {
      const msg = String(err);
      bannerErr = msg;
      if (/trust|drift|pinned|approved/i.test(msg)) {
        trustMap = {
          ...trustMap,
          [box.id]: { id: box.id, trusted: false, currentSha256: shaMap[box.id], reason: msg },
        };
      }
      ctx.pushLog('remotes', 'err', msg);
    } finally {
      checkingId = '';
    }
  }

  function requestServiceAction(box: Devbox, service: string, action: 'start' | 'stop' | 'restart') {
    if (isProdEnv(box.env)) {
      prodAction = { box, service, action };
      return;
    }
    void runServiceAction(box, service, action, false);
  }

  async function runServiceAction(
    box: Devbox,
    service: string,
    action: 'start' | 'stop' | 'restart',
    confirmProd: boolean,
  ) {
    busyService = service;
    bannerErr = '';
    try {
      const res = await remotesApi.controlRemoteService(box.id, service, action, confirmProd);
      ctx.pushLog(
        'remotes',
        res.exitCode === 0 ? 'ok' : 'warn',
        `${action} ${service} on ${box.name} (exit ${res.exitCode})`,
      );
      await checkStatus(box);
    } catch (err) {
      bannerErr = String(err);
      ctx.pushLog('remotes', 'err', bannerErr);
    } finally {
      busyService = '';
    }
  }

  async function fetchLogs(box: Devbox, service: string, lines: number) {
    logsLoading = true;
    logsErr = '';
    try {
      logsResult = await remotesApi.getRemoteLogs(box.id, service, lines);
    } catch (err) {
      logsErr = String(err);
      ctx.pushLog('remotes', 'err', logsErr);
    } finally {
      logsLoading = false;
    }
  }

  function openLogs(box: Devbox, service: string) {
    logsService = service;
    logsResult = null;
    logsErr = '';
    logsOpen = true;
    void fetchLogs(box, service, logsLines);
  }

  function requestValidateTunnels(box: Devbox) {
    if (isProdEnv(box.env)) {
      prodTunnelTarget = { box, mode: 'validate' };
      return;
    }
    void runValidateTunnels(box, false);
  }

  function requestStartTunnels(box: Devbox) {
    if (isProdEnv(box.env)) {
      prodTunnelTarget = { box, mode: 'start' };
      return;
    }
    void runStartTunnels(box, false);
  }

  async function runValidateTunnels(box: Devbox, confirmProd: boolean) {
    validatingId = box.id;
    bannerErr = '';
    try {
      const res = await remotesApi.validateRemoteTunnels(box.id, confirmProd);
      tunnelMap = { ...tunnelMap, [box.id]: res };
      ctx.pushLog(
        'remotes',
        res.valid ? 'ok' : 'warn',
        `Tunnels for ${box.name}: ${res.valid ? 'valid' : `${res.errors.length} issue(s)`}`,
      );
    } catch (err) {
      bannerErr = String(err);
      ctx.pushLog('remotes', 'err', bannerErr);
    } finally {
      validatingId = '';
    }
  }

  async function runStartTunnels(box: Devbox, confirmProd: boolean) {
    startingTunnelsId = box.id;
    bannerErr = '';
    try {
      const started = await remotesApi.startRemoteTunnels(box.id, confirmProd);
      activeTunnelsMap = { ...activeTunnelsMap, [box.id]: started };
      ctx.pushLog('remotes', 'ok', `Started ${started.length} tunnel(s) for "${box.name}"`);
    } catch (err) {
      bannerErr = String(err);
      ctx.pushLog('remotes', 'err', bannerErr);
    } finally {
      startingTunnelsId = '';
    }
  }

  async function runStopTunnels(box: Devbox) {
    stoppingTunnelsId = box.id;
    bannerErr = '';
    try {
      const stopped = await remotesApi.stopRemoteTunnels(box.id);
      activeTunnelsMap = { ...activeTunnelsMap, [box.id]: [] };
      ctx.pushLog('remotes', 'info', `Stopped ${stopped} tunnel(s) for "${box.name}"`);
    } catch (err) {
      bannerErr = String(err);
      ctx.pushLog('remotes', 'err', bannerErr);
    } finally {
      stoppingTunnelsId = '';
    }
  }

  function applyLiveTunnels(list: SSHTunnelStatus[]) {
    const next: Record<string, SSHTunnelStatus[]> = {};
    for (const box of devboxes) {
      const prefix = `remote:${box.id}:`;
      next[box.id] = list.filter((t) => t.id.startsWith(prefix) && t.active);
    }
    activeTunnelsMap = next;
  }

  let offTunnels: (() => void) | null = null;
  onMount(() => {
    void refresh();
    if (coreApi.isDesktop()) {
      offTunnels = Events.On('ssh:tunnels-changed', (ev) => {
        if (Array.isArray(ev.data)) {
          applyLiveTunnels(ev.data as SSHTunnelStatus[]);
        }
      });
    }
  });
  onDestroy(() => {
    offTunnels?.();
    offTunnels = null;
  });
</script>

<div class="workbench">
  <UiToolbar title="Remotes">
    {#snippet meta()}
      <span class="muted">{devboxes.length} devbox{devboxes.length === 1 ? '' : 'es'}</span>
    {/snippet}
    {#snippet actions()}
      <UiButton size="sm" icon="refresh" {loading} onclick={() => void refresh()}>Refresh</UiButton>
      <UiButton
        size="sm"
        variant="primary"
        icon="plus"
        onclick={() => {
          editingBox = null;
          formOpen = true;
        }}
      >
        New devbox
      </UiButton>
    {/snippet}
  </UiToolbar>

  {#if bannerErr}
    <div class="inline-banner err" role="alert">
      <span class="rm-err-msg">{bannerErr}</span>
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={() => (bannerErr = '')} />
    </div>
  {/if}

  <div class="rm-split">
    <RemoteSidebar
      devboxes={filtered}
      totalCount={devboxes.length}
      {loading}
      {filter}
      {selectedId}
      {trustMap}
      onFilterChange={(v) => (filter = v)}
      onSelect={(id) => (selectedId = id)}
      onEdit={(box) => {
        editingBox = box;
        formOpen = true;
      }}
      onDelete={(box) => (deleteTarget = box)}
    />

    <section class="wb-pane rm-pane" aria-label="Remote devbox details">
      {#if loadErr && devboxes.length === 0}
        <UiEmptyState icon="alert-circle" title="Could not load remotes" description={loadErr} centered>
          {#snippet action()}<UiButton size="sm" icon="refresh" onclick={() => void refresh()}>
              Retry
            </UiButton>{/snippet}
        </UiEmptyState>
      {:else if !selected}
        <UiEmptyState
          icon="server"
          title="No remote devboxes yet"
          description="Register an SSH devbox to pin its SHA-256 spec, inspect systemd/supervisord services, tail redacted logs, and validate loopback-only tunnels."
          centered
        >
          {#snippet action()}
            <UiButton
              variant="primary"
              size="sm"
              icon="plus"
              onclick={() => {
                editingBox = null;
                formOpen = true;
              }}
            >
              New devbox
            </UiButton>
          {/snippet}
        </UiEmptyState>
      {:else}
        <div class="rm-scroll">
          <RemoteDetailPanel
            devbox={selected}
            trust={trustMap[selected.id] ?? null}
            computedSha={shaMap[selected.id] ?? ''}
            report={reportMap[selected.id] ?? null}
            checkingStatus={checkingId === selected.id}
            {busyService}
            validatingTunnels={validatingId === selected.id}
            startingTunnels={startingTunnelsId === selected.id}
            stoppingTunnels={stoppingTunnelsId === selected.id}
            activeTunnels={activeTunnelsMap[selected.id] ?? []}
            tunnelValidation={tunnelMap[selected.id] ?? null}
            onTrust={() => (trustTarget = selected)}
            onRevoke={() => (revokeTarget = selected)}
            onCheckStatus={() => void checkStatus(selected)}
            onEdit={() => {
              editingBox = selected;
              formOpen = true;
            }}
            onDelete={() => (deleteTarget = selected)}
            onServiceAction={(svc, act) => requestServiceAction(selected, svc, act)}
            onViewLogs={(svc) => openLogs(selected, svc)}
            onValidateTunnels={() => requestValidateTunnels(selected)}
            onStartTunnels={() => requestStartTunnels(selected)}
            onStopTunnels={() => void runStopTunnels(selected)}
          />
        </div>
      {/if}
    </section>
  </div>
</div>

<RemoteFormModal
  open={formOpen}
  editing={editingBox}
  {sshHosts}
  {saving}
  onSave={handleSave}
  onClose={() => {
    formOpen = false;
    editingBox = null;
  }}
/>

<RemoteLogsDrawer
  open={logsOpen}
  devboxName={selected?.name ?? ''}
  service={logsService}
  lines={logsLines}
  loading={logsLoading}
  error={logsErr}
  result={logsResult}
  onLinesChange={(n) => {
    logsLines = n;
    if (selected && logsService) void fetchLogs(selected, logsService, n);
  }}
  onRefresh={() => selected && logsService && void fetchLogs(selected, logsService, logsLines)}
  onClose={() => (logsOpen = false)}
  onLog={(lvl, msg) => ctx.pushLog('remotes', lvl, msg)}
/>

<RemoteDialogs
  {trustTarget}
  trustSha={trustTarget ? (shaMap[trustTarget.id] ?? '') : ''}
  {revokeTarget}
  {deleteTarget}
  {prodAction}
  {prodTunnelTarget}
  onCancelTrust={() => (trustTarget = null)}
  onConfirmTrust={() => void confirmTrust()}
  onCancelRevoke={() => (revokeTarget = null)}
  onConfirmRevoke={() => void confirmRevoke()}
  onCancelDelete={() => (deleteTarget = null)}
  onConfirmDelete={() => void confirmDelete()}
  onCancelProdAction={() => (prodAction = null)}
  onConfirmProdAction={() => {
    const target = prodAction;
    prodAction = null;
    if (target) void runServiceAction(target.box, target.service, target.action, true);
  }}
  onCancelProdTunnel={() => (prodTunnelTarget = null)}
  onConfirmProdTunnel={() => {
    const target = prodTunnelTarget;
    prodTunnelTarget = null;
    if (!target) return;
    if (target.mode === 'start') void runStartTunnels(target.box, true);
    else void runValidateTunnels(target.box, true);
  }}
/>

<style>
  .rm-split {
    flex: 1;
    min-width: 0;
    min-height: 0;
    display: grid;
    grid-template-columns: var(--sidebar-w) minmax(0, 1fr);
    overflow: hidden;
  }
  .rm-pane {
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }
  .rm-scroll {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
  }
  .rm-err-msg {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  @media (max-width: 760px) {
    .rm-split {
      grid-template-columns: minmax(0, 1fr);
      grid-template-rows: 200px minmax(0, 1fr);
    }
  }
</style>
