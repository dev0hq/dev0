<script lang="ts">
  import { onMount } from 'svelte';
  import {
    UiAlertDialog,
    UiButton,
    UiEmptyState,
    UiStatusDot,
    UiTabs,
    UiToolbar,
    type UiTabItem,
  } from '../../components/ui';
  import type { ShellContext } from '../../lib/moduleTypes';
  import { pluginsApi, type PluginInfo, type PluginPack } from './api';

  let { ctx }: { ctx: ShellContext } = $props();

  let activeTab = $state<'plugins' | 'packs'>('plugins');
  let plugins = $state.raw<PluginInfo[]>([]);
  let packs = $state.raw<PluginPack[]>([]);
  let loading = $state(false);
  let busyId = $state('');
  let errMsg = $state('');
  let loadErr = $state('');
  let approveTarget = $state<PluginInfo | null>(null);
  let revokeTarget = $state<PluginInfo | null>(null);

  const tabItems = $derived<UiTabItem[]>([
    { id: 'plugins', label: 'Plugins', icon: 'code', count: plugins.length },
    { id: 'packs', label: 'Packs', icon: 'layers', count: packs.length },
  ]);

  function shortHash(sha?: string): string {
    if (!sha) return '—';
    return sha.length > 16 ? `${sha.slice(0, 12)}…${sha.slice(-4)}` : sha;
  }

  function stateTone(p: PluginInfo): 'ok' | 'warn' | 'err' | 'off' {
    if (p.running) return 'ok';
    if (p.state === 'errored' || !p.digestOk) return 'err';
    if (!p.approved) return 'warn';
    return 'off';
  }

  function capsMismatch(p: PluginInfo): boolean {
    if (!p.approved) return false;
    const cur = [...(p.manifest.capabilities ?? [])].sort().join(',');
    const app = [...(p.approvedCapabilities ?? [])].sort().join(',');
    return cur !== app;
  }

  function digestMismatch(p: PluginInfo): boolean {
    return (
      p.approved && Boolean(p.approvedSha256) && p.approvedSha256?.toLowerCase() !== p.manifest.sha256.toLowerCase()
    );
  }

  async function refresh() {
    loading = true;
    errMsg = '';
    loadErr = '';
    try {
      const [pluginsRes, packsRes] = await Promise.allSettled([pluginsApi.listPlugins(), pluginsApi.listPacks()]);
      const errs: string[] = [];
      if (pluginsRes.status === 'fulfilled') plugins = pluginsRes.value;
      else errs.push(`Plugins: ${String(pluginsRes.reason)}`);
      if (packsRes.status === 'fulfilled') packs = packsRes.value;
      else errs.push(`Packs: ${String(packsRes.reason)}`);
      if (errs.length > 0) {
        const msg = errs.join(' · ');
        errMsg = msg;
        loadErr = msg;
        ctx.pushLog('plugins', 'err', msg);
      }
    } finally {
      loading = false;
    }
  }

  async function confirmApprove() {
    const tgt = approveTarget;
    approveTarget = null;
    if (!tgt) return;
    busyId = tgt.manifest.id;
    errMsg = '';
    try {
      await pluginsApi.approvePlugin(tgt.manifest.id);
      ctx.pushLog('plugins', 'ok', `Approved plugin "${tgt.manifest.name}"`);
      await refresh();
    } catch (err) {
      errMsg = String(err);
      ctx.pushLog('plugins', 'err', errMsg);
    } finally {
      busyId = '';
    }
  }

  async function confirmRevoke() {
    const tgt = revokeTarget;
    revokeTarget = null;
    if (!tgt) return;
    busyId = tgt.manifest.id;
    errMsg = '';
    try {
      await pluginsApi.revokePlugin(tgt.manifest.id);
      ctx.pushLog('plugins', 'ok', `Revoked plugin "${tgt.manifest.name}"`);
      await refresh();
    } catch (err) {
      errMsg = String(err);
      ctx.pushLog('plugins', 'err', errMsg);
    } finally {
      busyId = '';
    }
  }

  async function startPlugin(p: PluginInfo) {
    busyId = p.manifest.id;
    errMsg = '';
    try {
      await pluginsApi.startPlugin(p.manifest.id);
      ctx.pushLog('plugins', 'ok', `Started plugin "${p.manifest.name}"`);
      await refresh();
    } catch (err) {
      errMsg = String(err);
      ctx.pushLog('plugins', 'err', errMsg);
    } finally {
      busyId = '';
    }
  }

  async function stopPlugin(p: PluginInfo) {
    busyId = p.manifest.id;
    errMsg = '';
    try {
      await pluginsApi.stopPlugin(p.manifest.id);
      ctx.pushLog('plugins', 'ok', `Stopped plugin "${p.manifest.name}"`);
      await refresh();
    } catch (err) {
      errMsg = String(err);
      ctx.pushLog('plugins', 'err', errMsg);
    } finally {
      busyId = '';
    }
  }

  onMount(() => void refresh());
</script>

<div class="workbench">
  <UiToolbar title="Plugins">
    {#snippet meta()}
      <span class="muted">plugins.d and packs.d</span>
    {/snippet}
    {#snippet actions()}
      <UiButton size="sm" icon="refresh" {loading} onclick={() => void refresh()}>Refresh</UiButton>
    {/snippet}
  </UiToolbar>

  {#if errMsg}
    <div class="inline-banner err" role="alert">
      <span class="err-text">{errMsg}</span>
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={() => (errMsg = '')} />
    </div>
  {/if}

  <div class="pl-tabs-bar">
    <UiTabs
      variant="underline"
      size="sm"
      ariaLabel="Plugins and packs tabs"
      items={tabItems}
      value={activeTab}
      onValueChange={(v) => (activeTab = v as 'plugins' | 'packs')}
    />
  </div>

  <div class="pl-body">
    {#if activeTab === 'plugins'}
      {#if plugins.length === 0 && !loading}
        {#if loadErr}
          <UiEmptyState
            icon="alert-circle"
            title="Could not load plugins"
            description="Retry reading plugins.d after checking permissions or logs."
            centered={true}
          >
            {#snippet action()}
              <UiButton size="sm" icon="refresh" onclick={() => void refresh()}>Retry</UiButton>
            {/snippet}
          </UiEmptyState>
        {:else}
          <UiEmptyState
            icon="code"
            title="No plugins discovered"
            description="Place out-of-process stdio JSON-RPC plugins in plugins.d/. Each plugin requires explicit SHA-256 and capability approval before starting."
            centered={true}
          />
        {/if}
      {:else}
        {#each plugins as p (p.manifest.id)}
          {@const hasCapDrift = capsMismatch(p)}
          {@const hasShaDrift = digestMismatch(p)}
          {@const canStart = p.approved && p.digestOk && !hasCapDrift && !hasShaDrift && !p.running}
          <article class="pl-card">
            <div class="pl-card-head">
              <div class="row-gap min-w-0">
                <UiStatusDot tone={stateTone(p)} />
                <strong class="pl-name">{p.manifest.name}</strong>
                <span class="mono muted pl-id">{p.manifest.id} · v{p.manifest.version}</span>
                <span class="pl-badge {p.digestOk ? 'ok' : 'err'}">
                  {p.digestOk ? 'SHA-256 OK' : 'SHA-256 FAIL'}
                </span>
                {#if p.approved}
                  <span class="pl-badge {hasCapDrift || hasShaDrift ? 'err' : 'ok'}">
                    {hasCapDrift ? 'Caps changed' : hasShaDrift ? 'Digest changed' : 'Approved'}
                  </span>
                {:else}
                  <span class="pl-badge warn">Unapproved</span>
                {/if}
                {#if p.running}
                  <span class="pl-badge ok mono">PID {p.pid}</span>
                {/if}
              </div>
              <div class="row-gap-sm">
                {#if !p.approved || hasCapDrift || hasShaDrift}
                  <UiButton
                    size="sm"
                    variant="primary"
                    icon="shield"
                    disabled={busyId === p.manifest.id || !p.digestOk}
                    onclick={() => (approveTarget = p)}
                  >
                    Approve…
                  </UiButton>
                {/if}
                {#if p.approved}
                  <UiButton
                    size="sm"
                    variant="default"
                    disabled={busyId === p.manifest.id}
                    onclick={() => (revokeTarget = p)}
                  >
                    Revoke
                  </UiButton>
                {/if}
                {#if p.running}
                  <UiButton
                    size="sm"
                    icon="stop"
                    disabled={busyId === p.manifest.id}
                    onclick={() => void stopPlugin(p)}
                  >
                    Stop
                  </UiButton>
                {:else}
                  <UiButton
                    size="sm"
                    icon="play"
                    disabled={busyId === p.manifest.id || !canStart}
                    onclick={() => void startPlugin(p)}
                  >
                    Start
                  </UiButton>
                {/if}
              </div>
            </div>

            {#if p.manifest.description}
              <p class="pl-desc">{p.manifest.description}</p>
            {/if}

            <div class="pl-meta">
              <span class="mono muted" title={p.manifest.sha256}>sha256: {shortHash(p.manifest.sha256)}</span>
              <span class="mono muted truncate" title={p.manifest.entry}>entry: {p.manifest.entry}</span>
              <span class="mono muted truncate" title={p.dir}>dir: {p.dir}</span>
            </div>

            <div class="pl-caps">
              <span class="pl-caps-label">Capabilities:</span>
              {#if (p.manifest.capabilities?.length ?? 0) === 0}
                <span class="pl-badge">none</span>
              {:else}
                {#each p.manifest.capabilities as cap (cap)}
                  <span class="pl-badge mono">{cap}</span>
                {/each}
              {/if}
            </div>

            {#if p.verifyError || p.lastError}
              <div class="pl-err mono">{p.verifyError || p.lastError}</div>
            {/if}
            {#if p.lastStderr}
              <details class="pl-stderr">
                <summary>Last stderr</summary>
                <pre class="mono">{p.lastStderr}</pre>
              </details>
            {/if}
          </article>
        {/each}
      {/if}
    {:else if packs.length === 0 && !loading}
      {#if loadErr}
        <UiEmptyState
          icon="alert-circle"
          title="Could not load packs"
          description="Retry reading packs.d after checking permissions or logs."
          centered={true}
        >
          {#snippet action()}
            <UiButton size="sm" icon="refresh" onclick={() => void refresh()}>Retry</UiButton>
          {/snippet}
        </UiEmptyState>
      {:else}
        <UiEmptyState
          icon="layers"
          title="No declarative packs found"
          description="Add declarative JSON extension packs under packs.d/ (zero executable code)."
          centered={true}
        />
      {/if}
    {:else}
      {#each packs as pack (pack.id)}
        <article class="pl-card">
          <div class="pl-card-head">
            <div class="row-gap min-w-0">
              <strong class="pl-name">{pack.name}</strong>
              <span class="mono muted pl-id">{pack.id}{pack.version ? ` · v${pack.version}` : ''}</span>
              <span class="pl-badge ok">Declarative</span>
            </div>
          </div>
          {#if pack.description}
            <p class="pl-desc">{pack.description}</p>
          {/if}
          <div class="pl-caps">
            <span class="pl-badge mono">{pack.serviceManifests?.length ?? 0} services</span>
            <span class="pl-badge mono">{pack.logParsers?.length ?? 0} log parsers</span>
            <span class="pl-badge mono">{pack.httpTemplates?.length ?? 0} HTTP templates</span>
            <span class="pl-badge mono">{pack.scaffolds?.length ?? 0} scaffolds</span>
          </div>
          {#if pack.filePath}
            <div class="mono muted pl-path truncate" title={pack.filePath}>{pack.filePath}</div>
          {/if}
        </article>
      {/each}
    {/if}
  </div>
</div>

<UiAlertDialog
  open={approveTarget !== null}
  title="Approve plugin execution?"
  description="Out-of-process plugins run on your machine with the capabilities listed below. Approval pins this exact binary SHA-256 digest and capability set."
  onClose={() => (approveTarget = null)}
>
  {#snippet body()}
    {#if approveTarget}
      <div class="pl-dialog-meta mono">
        <div>
          <strong>{approveTarget.manifest.name}</strong> ({approveTarget.manifest.id} v{approveTarget.manifest.version})
        </div>
        <div>Entry: {approveTarget.manifest.entry}</div>
        <div>SHA-256: {approveTarget.manifest.sha256}</div>
        <div>Capabilities: {(approveTarget.manifest.capabilities ?? []).join(', ') || 'none'}</div>
      </div>
    {/if}
  {/snippet}
  {#snippet actions()}
    <UiButton onclick={() => (approveTarget = null)}>Cancel</UiButton>
    <UiButton variant="primary" onclick={() => void confirmApprove()}>Approve plugin</UiButton>
  {/snippet}
</UiAlertDialog>

<UiAlertDialog
  open={revokeTarget !== null}
  title="Revoke plugin approval?"
  description="Stops the plugin process if running and removes its pinned SHA-256 approval."
  onClose={() => (revokeTarget = null)}
>
  {#snippet actions()}
    <UiButton onclick={() => (revokeTarget = null)}>Cancel</UiButton>
    <UiButton variant="danger" onclick={() => void confirmRevoke()}>Revoke</UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .pl-tabs-bar {
    padding: 0 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
  }
  .pl-body {
    flex: 1;
    min-height: 0;
    overflow: auto;
    padding: 12px 14px;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .pl-card {
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    background: var(--surface);
    padding: var(--panel-pad);
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .pl-card-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
  }
  .pl-name {
    font-size: 1rem;
    font-weight: 600;
  }
  .pl-id {
    font-size: 0.7857rem;
  }
  .pl-desc {
    margin: 0;
    font-size: 0.8571rem;
    color: var(--text-2);
  }
  .pl-meta {
    display: flex;
    flex-wrap: wrap;
    gap: 6px 14px;
    font-size: 0.7857rem;
  }
  .pl-caps {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
  }
  .pl-caps-label {
    font-size: 0.7857rem;
    color: var(--muted);
  }
  .pl-badge {
    font-size: 0.7857rem;
    padding: 2px 7px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border);
    background: var(--surface-2);
    color: var(--text-2);
  }
  .pl-badge.ok {
    border-color: color-mix(in srgb, var(--teal) 40%, var(--border));
    background: var(--teal-bg);
    color: var(--teal);
  }
  .pl-badge.warn {
    border-color: var(--accent-border);
    background: var(--accent-bg);
    color: var(--banner-warn-fg);
  }
  .pl-badge.err {
    border-color: var(--red-border);
    background: var(--red-bg);
    color: var(--red);
  }
  .pl-err {
    font-size: 0.7857rem;
    padding: 6px 9px;
    border-radius: var(--radius-sm);
    background: var(--red-bg);
    border: 1px solid var(--red-border);
    color: var(--red);
    overflow-wrap: anywhere;
  }
  .pl-stderr {
    font-size: 0.7857rem;
    color: var(--text-2);
  }
  .pl-stderr pre {
    margin: 6px 0 0;
    padding: 8px;
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
    border: 1px solid var(--border);
    max-height: 140px;
    overflow: auto;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .pl-path {
    font-size: 0.7857rem;
  }
  .pl-dialog-meta {
    font-size: 0.7857rem;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
    color: var(--text-2);
    overflow-wrap: anywhere;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .err-text {
    overflow-wrap: anywhere;
    flex: 1;
    min-width: 0;
  }
</style>
