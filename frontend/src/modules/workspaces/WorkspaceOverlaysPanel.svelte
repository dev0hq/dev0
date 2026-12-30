<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import { UiAlertDialog, UiButton, UiStatusDot } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import { workspacesApi, type WorkspaceOverlayInfo, type WorkspaceOverlayResult } from './api';

  interface Props {
    projectDir: string;
    manifestSha?: string;
    onApplied: (res: WorkspaceOverlayResult) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { projectDir, manifestSha = '', onApplied, onLog }: Props = $props();

  let overlays = $state.raw<WorkspaceOverlayInfo[]>([]);
  let loading = $state(false);
  let busyName = $state('');
  let errMsg = $state('');
  let pendingProd = $state<WorkspaceOverlayInfo | null>(null);
  let loadToken = 0;

  const activeOverlay = $derived(overlays.find((o) => o.active) ?? null);

  async function loadOverlays() {
    const dir = projectDir.trim();
    const token = ++loadToken;
    if (!dir) {
      overlays = [];
      errMsg = '';
      return;
    }
    loading = true;
    errMsg = '';
    try {
      const list = await workspacesApi.listWorkspaceOverlays(dir);
      if (token === loadToken) overlays = list ?? [];
    } catch (err) {
      if (token === loadToken) {
        overlays = [];
        errMsg = String(err);
      }
    } finally {
      if (token === loadToken) loading = false;
    }
  }

  async function applyOverlay(name: string, confirmProd: boolean) {
    const dir = projectDir.trim();
    if (!dir) return;
    busyName = name || '__clear__';
    errMsg = '';
    try {
      const res = await workspacesApi.applyWorkspaceOverlay(dir, name, confirmProd);
      await loadOverlays();
      onApplied(res);
      onLog(
        'workspaces',
        res.isProd ? 'warn' : 'ok',
        name ? `Applied overlay "${name}"${res.safeMode ? ' (Safe Mode ON)' : ''}` : 'Cleared active overlay',
      );
    } catch (err) {
      errMsg = String(err);
      onLog('workspaces', 'err', errMsg);
    } finally {
      busyName = '';
    }
  }

  function handleApplyClick(ov: WorkspaceOverlayInfo) {
    if (ov.isProd) pendingProd = ov;
    else void applyOverlay(ov.name, false);
  }

  $effect(() => {
    void projectDir;
    void manifestSha;
    void loadOverlays();
  });

  let offOverlayTunnels: (() => void) | null = null;
  onMount(() => {
    if (!coreApi.isDesktop()) return;
    offOverlayTunnels = Events.On('workspace:overlay-tunnels', (event) => {
      const payload = (event.data ?? {}) as { projectDir?: string; overlay?: string; tunnels?: string[] };
      const curDir = projectDir.trim().toLowerCase();
      const evtDir = (payload.projectDir ?? '').trim().toLowerCase();
      if (curDir && evtDir && curDir !== evtDir) return;
      const list = Array.isArray(payload.tunnels) ? payload.tunnels.filter(Boolean) : [];
      if (list.length === 0) return;
      const ovLabel = payload.overlay ? `"${payload.overlay}"` : 'active';
      onLog('workspaces', 'warn', `Overlay ${ovLabel} requests SSH tunnel(s): ${list.join(', ')}`);
    });
  });
  onDestroy(() => {
    offOverlayTunnels?.();
    offOverlayTunnels = null;
  });
</script>

<section class="ov-section" aria-label="Workspace overlays">
  <header class="ov-head">
    <div class="row-gap-sm">
      <h3 class="ov-title">Overlays (.dev0.json v10)</h3>
      {#if activeOverlay}
        <span class="badge ok mono">{activeOverlay.name}</span>
      {/if}
    </div>
    <div class="row-gap-sm">
      {#if activeOverlay}
        <UiButton
          size="sm"
          variant="ghost"
          disabled={Boolean(busyName) || loading}
          loading={busyName === '__clear__'}
          onclick={() => void applyOverlay('', false)}
        >
          Clear
        </UiButton>
      {/if}
      <UiButton
        size="sm"
        variant="ghost"
        icon="refresh"
        disabled={loading || !projectDir.trim()}
        {loading}
        onclick={() => void loadOverlays()}
      >
        Refresh
      </UiButton>
    </div>
  </header>

  {#if errMsg}
    <div class="inline-banner err" role="alert">
      <span class="ov-wrap flex-1">{errMsg}</span>
      <UiButton size="sm" variant="ghost" onclick={() => void loadOverlays()}>Retry</UiButton>
    </div>
  {/if}

  {#if loading && overlays.length === 0}
    <div class="ov-empty muted">Loading overlays…</div>
  {:else if overlays.length === 0}
    <div class="ov-empty muted">
      No overlays declared. Add an <code class="mono">overlays</code> map in <code class="mono">.dev0.json</code> v9.
    </div>
  {:else}
    {#each overlays as ov (ov.name)}
      <article class={['ov-card', { active: Boolean(ov.active), prod: Boolean(ov.isProd) }]}>
        <div class="row-between row-wrap">
          <div class="row-gap-sm row-wrap min-w-0">
            <UiStatusDot tone={ov.active ? 'ok' : ov.isProd ? 'err' : 'off'} />
            <span class="mono ov-name">{ov.name}</span>
            {#if ov.active}<span class="badge ok">Active</span>{/if}
            {#if ov.isProd}<span class="badge err">Prod</span>{/if}
            {#if ov.safeMode}<span class="badge warn">Safe Mode</span>{/if}
          </div>
          <UiButton
            size="sm"
            variant={ov.active ? 'ghost' : ov.isProd ? 'danger' : 'primary'}
            disabled={ov.active || Boolean(busyName)}
            loading={busyName === ov.name}
            onclick={() => handleApplyClick(ov)}
          >
            {ov.active ? 'Applied' : 'Apply overlay'}
          </UiButton>
        </div>
        <div class="ov-meta mono">
          <span><span class="muted">env:</span> {ov.env || '—'}</span>
          <span><span class="muted">dbConnId:</span> {ov.dbConnId || '—'}</span>
          <span><span class="muted">httpEnv:</span> {ov.httpEnv || '—'}</span>
          <span><span class="muted">safeMode:</span> {ov.safeMode ? 'on' : 'off'}</span>
          <span class="ov-wrap">
            <span class="muted">sshTunnels:</span>
            {ov.sshTunnels?.length ? ov.sshTunnels.join(', ') : 'none'}
          </span>
        </div>
      </article>
    {/each}
  {/if}
</section>

<UiAlertDialog
  open={pendingProd !== null}
  title="Apply production overlay?"
  description={pendingProd
    ? `Overlay "${pendingProd.name}" targets a production environment and enforces Safe Mode ON.`
    : ''}
  initialFocus=".ov-confirm-prod"
  onClose={() => {
    if (!busyName) pendingProd = null;
  }}
>
  {#snippet body()}
    {#if pendingProd}
      <div class="ov-prod-detail mono">
        <div>env: {pendingProd.env || 'production'}</div>
        <div>dbConnId: {pendingProd.dbConnId || '—'}</div>
        <div>httpEnv: {pendingProd.httpEnv || '—'}</div>
        <div>sshTunnels: {pendingProd.sshTunnels?.length ? pendingProd.sshTunnels.join(', ') : 'none'}</div>
        <div>safeMode: on (enforced)</div>
      </div>
    {/if}
  {/snippet}
  {#snippet actions()}
    <UiButton disabled={Boolean(busyName)} onclick={() => (pendingProd = null)}>Cancel</UiButton>
    <UiButton
      variant="danger"
      className="ov-confirm-prod"
      loading={Boolean(pendingProd && busyName === pendingProd.name)}
      disabled={Boolean(busyName)}
      onclick={async () => {
        const target = pendingProd;
        if (!target) return;
        pendingProd = null;
        await applyOverlay(target.name, true);
      }}
    >
      Apply prod overlay
    </UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .ov-section {
    display: flex;
    flex-direction: column;
    border-bottom: 1px solid var(--border);
  }
  .ov-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 8px 14px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
  }
  .ov-title {
    margin: 0;
    font-size: 0.8571rem;
    font-weight: 600;
    color: var(--text-2);
  }
  .ov-wrap {
    overflow-wrap: anywhere;
  }
  .ov-empty {
    padding: 10px 14px;
    font-size: 0.8571rem;
  }
  .ov-card {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 10px 14px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
  }
  .ov-card:last-child {
    border-bottom: none;
  }
  .ov-card.active {
    background: var(--surface);
    box-shadow: inset var(--indicator-w) 0 0 var(--teal);
  }
  .ov-card.prod:not(.active) {
    box-shadow: inset var(--indicator-w) 0 0 var(--red);
  }
  .ov-name {
    font-weight: 600;
    color: var(--text);
  }
  .ov-meta {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 14px;
    font-size: 0.7857rem;
    color: var(--text-2);
  }
  .ov-prod-detail {
    padding: 8px 10px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--red-border);
    background: var(--red-bg);
    color: var(--banner-prod-fg);
    font-size: 0.7857rem;
  }
</style>
