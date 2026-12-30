<script lang="ts">
  import { UiButton, UiDropdownMenu, UiStatusDot, type UiMenuItem } from '../../components/ui';
  import PluginTrustSection from './PluginTrustSection.svelte';
  import type { PluginInfo } from './api';

  let {
    plugin: p,
    busy = false,
    panelLoading = false,
    onApprove,
    onRevoke,
    onRevokeSessionToken,
    onStart,
    onStop,
    onOpenPanel,
    onOpenDbQuery,
    onToggleAutoStart,
    onUninstall,
  }: {
    plugin: PluginInfo;
    busy: boolean;
    panelLoading: boolean;
    onApprove: () => void;
    onRevoke: () => void;
    onRevokeSessionToken?: () => void;
    onStart: () => void;
    onStop: () => void;
    onOpenPanel: () => void;
    onOpenDbQuery?: () => void;
    onToggleAutoStart?: (enabled: boolean) => void;
    onUninstall?: () => void;
  } = $props();

  let expanded = $state(false);

  function shortHash(sha?: string): string {
    if (!sha) return '—';
    return sha.length > 16 ? `${sha.slice(0, 12)}…${sha.slice(-4)}` : sha;
  }

  function stateTone(info: PluginInfo): 'ok' | 'warn' | 'err' | 'off' {
    if (info.running) return 'ok';
    if (info.state === 'errored' || !info.digestOk) return 'err';
    if (!info.approved) return 'warn';
    return 'off';
  }

  const hasCapDrift = $derived.by(() => {
    if (!p.approved) return false;
    const cur = [...(p.manifest.capabilities ?? [])].sort().join(',');
    const app = [...(p.approvedCapabilities ?? [])].sort().join(',');
    return cur !== app;
  });

  const hasShaDrift = $derived(
    p.approved && Boolean(p.approvedSha256) && p.approvedSha256?.toLowerCase() !== p.manifest.sha256.toLowerCase(),
  );

  const needsApproval = $derived(!p.approved || hasCapDrift || hasShaDrift);
  const canStart = $derived(p.approved && p.digestOk && !hasCapDrift && !hasShaDrift && !p.running);
  const hasPanelCap = $derived((p.manifest.capabilities ?? []).includes('ui:panel'));
  const hasDbDriverCap = $derived(
    (p.manifest.capabilities ?? []).includes('db:driver') ||
      (p.manifest.capabilities ?? []).includes('db:driver:stream'),
  );

  const overflowItems = $derived.by<UiMenuItem[]>(() => {
    const items: UiMenuItem[] = [
      {
        id: 'details',
        label: expanded ? 'Hide details' : 'Inspect details',
        icon: 'info',
        onSelect: () => (expanded = !expanded),
      },
    ];
    if (p.running && hasPanelCap) {
      items.push({
        id: 'panel',
        label: panelLoading ? 'Loading panel…' : 'Open panel',
        icon: 'layers',
        disabled: panelLoading,
        onSelect: onOpenPanel,
      });
    }
    if (p.running && hasDbDriverCap && onOpenDbQuery) {
      items.push({
        id: 'db-query',
        label: 'Query database…',
        icon: 'database',
        onSelect: onOpenDbQuery,
      });
    }
    if (p.approved) {
      items.push({ id: 'sep-1', kind: 'separator' });
      items.push({
        id: 'revoke',
        label: 'Revoke approval…',
        icon: 'shield',
        disabled: busy,
        onSelect: onRevoke,
      });
    }
    if (onUninstall) {
      items.push({ id: 'sep-2', kind: 'separator' });
      items.push({
        id: 'uninstall',
        label: 'Uninstall…',
        icon: 'trash',
        danger: true,
        disabled: busy,
        onSelect: onUninstall,
      });
    }
    return items;
  });
</script>

<article class={['pl-row', { expanded: Boolean(expanded) }]}>
  <div class="pl-row-head">
    <button class="pl-row-main" type="button" aria-expanded={expanded} onclick={() => (expanded = !expanded)}>
      {#if p.running || stateTone(p) !== 'off'}
        <UiStatusDot tone={stateTone(p)} />
      {/if}
      <span class="pl-name truncate">{p.manifest.name}</span>
      <span class="mono muted pl-ver">v{p.manifest.version}</span>
      {#if (p.protocolVersion ?? 0) > 0}
        <span class="badge {(p.protocolVersion ?? 0) >= 8 ? 'ok' : 'off'} mono">v{p.protocolVersion}</span>
      {/if}
      {#if !p.digestOk}
        <span class="badge err">Digest mismatch</span>
      {:else if hasCapDrift}
        <span class="badge err">Permissions changed</span>
      {:else if hasShaDrift}
        <span class="badge err">Binary updated</span>
      {:else if !p.approved}
        <span class="badge warn">Approval required</span>
      {:else if p.running}
        <span class="mono muted pl-status">Running · PID {p.pid}</span>
      {:else}
        <span class="muted pl-status">Stopped</span>
      {/if}
    </button>

    <div class="row-gap-sm pl-row-acts">
      {#if p.running && hasPanelCap}
        <UiButton size="sm" variant="ghost" icon="layers" loading={panelLoading} onclick={onOpenPanel}>Panel</UiButton>
      {/if}
      {#if needsApproval}
        <UiButton size="sm" variant="primary" icon="shield" disabled={busy || !p.digestOk} onclick={onApprove}>
          Approve…
        </UiButton>
      {:else if p.running}
        <UiButton size="sm" variant="ghost" icon="stop" disabled={busy} onclick={onStop}>Stop</UiButton>
      {:else}
        <UiButton size="sm" variant="ghost" icon="play" disabled={busy || !canStart} onclick={onStart}>Start</UiButton>
      {/if}
      <UiDropdownMenu
        align="end"
        triggerClass="btn-icon sm"
        triggerIcon="more-horizontal"
        triggerIconSize={14}
        ariaLabel="More actions for {p.manifest.name}"
        items={overflowItems}
      />
    </div>
  </div>

  {#if expanded}
    <div class="pl-drawer">
      {#if p.manifest.description}
        <p class="pl-desc">{p.manifest.description}</p>
      {/if}

      <PluginTrustSection plugin={p} {busy} {onRevokeSessionToken} />

      <div class="pl-kv">
        <div class="kv-row">
          <span class="kv-label">ID</span>
          <span class="mono">{p.manifest.id}</span>
        </div>
        <div class="kv-row">
          <span class="kv-label">Protocol</span>
          <span class="mono">
            {(p.protocolVersion ?? 0) >= 8
              ? `v${p.protocolVersion} (zero-trust JSON-RPC 2.0)`
              : `v${p.protocolVersion ?? 0} (legacy)`}
          </span>
        </div>
        <div class="kv-row">
          <span class="kv-label">SHA-256</span>
          <span class="mono" title={p.manifest.sha256}>{shortHash(p.manifest.sha256)}</span>
        </div>
        <div class="kv-row">
          <span class="kv-label">Entry</span>
          <span class="mono truncate" title={p.manifest.entry}>{p.manifest.entry}</span>
        </div>
        <div class="kv-row">
          <span class="kv-label">Location</span>
          <span class="mono truncate" title={p.dir}>{p.dir}</span>
        </div>
        <div class="kv-row">
          <span class="kv-label">Permissions</span>
          <div class="pl-caps">
            {#if (p.manifest.capabilities?.length ?? 0) === 0}
              <span class="muted">None</span>
            {:else}
              {#each p.manifest.capabilities as cap (cap)}
                <span class="badge mono">{cap}</span>
              {/each}
            {/if}
          </div>
        </div>
      </div>

      {#if p.approved && onToggleAutoStart}
        <label class="pl-autostart">
          <input
            type="checkbox"
            checked={Boolean(p.autoStart)}
            disabled={busy || !p.digestOk || hasCapDrift || hasShaDrift}
            onchange={(e) => onToggleAutoStart((e.currentTarget as HTMLInputElement).checked)}
          />
          <span>Start automatically when dev0 launches (hash verified on every start)</span>
        </label>
      {/if}

      {#if p.verifyError || p.lastError}
        <div class="pl-err mono">{p.verifyError || p.lastError}</div>
      {/if}
      {#if p.lastStderr}
        <details class="pl-stderr">
          <summary>Recent error output</summary>
          <pre class="mono">{p.lastStderr}</pre>
        </details>
      {/if}
    </div>
  {/if}
</article>

<style>
  .pl-row {
    border-bottom: 1px solid var(--border);
    display: flex;
    flex-direction: column;
  }
  .pl-row:last-child {
    border-bottom: none;
  }
  .pl-row-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 7px 6px;
    min-height: 36px;
  }
  .pl-row-head:hover {
    background: var(--surface-2);
  }
  .pl-row-main {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 8px;
    text-align: left;
    color: var(--text);
  }
  .pl-name {
    font-size: 0.9286rem;
    font-weight: 600;
  }
  .pl-ver,
  .pl-status {
    font-size: 0.7857rem;
    flex: none;
  }
  .pl-row-acts {
    flex: none;
  }
  .pl-drawer {
    padding: 8px 12px 12px 24px;
    border-top: 1px solid var(--border);
    background: var(--bg-deep);
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .pl-desc {
    margin: 0;
    font-size: 0.8571rem;
    color: var(--text-2);
  }
  .pl-kv {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 0.7857rem;
  }
  .kv-row {
    display: flex;
    align-items: baseline;
    gap: 10px;
    min-width: 0;
  }
  .kv-label {
    width: 84px;
    flex: none;
    color: var(--muted);
  }
  .pl-caps {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 4px;
  }
  .pl-autostart {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 0.7857rem;
    color: var(--text-2);
    cursor: pointer;
    width: fit-content;
  }
  .pl-autostart input[type='checkbox'] {
    accent-color: var(--accent);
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
    background: var(--bg);
    border: 1px solid var(--border);
    max-height: 140px;
    overflow: auto;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
</style>
