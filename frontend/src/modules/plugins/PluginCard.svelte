<script lang="ts">
  import { UiButton, UiStatusDot } from '../../components/ui';
  import type { PluginInfo } from './api';

  let {
    plugin: p,
    busy = false,
    panelLoading = false,
    onApprove,
    onRevoke,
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
    onStart: () => void;
    onStop: () => void;
    onOpenPanel: () => void;
    onOpenDbQuery?: () => void;
    onToggleAutoStart?: (enabled: boolean) => void;
    onUninstall?: () => void;
  } = $props();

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

  const canStart = $derived(p.approved && p.digestOk && !hasCapDrift && !hasShaDrift && !p.running);
  const hasPanelCap = $derived((p.manifest.capabilities ?? []).includes('ui:panel'));
  const hasDbDriverCap = $derived((p.manifest.capabilities ?? []).includes('db:driver'));
</script>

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
        <UiButton size="sm" variant="primary" icon="shield" disabled={busy || !p.digestOk} onclick={onApprove}>
          Approve…
        </UiButton>
      {/if}
      {#if p.approved}
        <UiButton size="sm" variant="default" disabled={busy} onclick={onRevoke}>Revoke</UiButton>
      {/if}
      {#if p.running && hasPanelCap}
        <UiButton size="sm" icon="layers" loading={panelLoading} onclick={onOpenPanel}>Panel</UiButton>
      {/if}
      {#if p.running && hasDbDriverCap && onOpenDbQuery}
        <UiButton size="sm" icon="database" onclick={onOpenDbQuery}>Query DB</UiButton>
      {/if}
      {#if p.running}
        <UiButton size="sm" icon="stop" disabled={busy} onclick={onStop}>Stop</UiButton>
      {:else}
        <UiButton size="sm" icon="play" disabled={busy || !canStart} onclick={onStart}>Start</UiButton>
      {/if}
      {#if onUninstall}
        <UiButton
          size="sm"
          variant="ghost"
          icon="trash"
          ariaLabel="Uninstall {p.manifest.name}"
          title="Uninstall plugin"
          disabled={busy}
          onclick={onUninstall}
        />
      {/if}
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
      <span>Auto-start on launch (SHA-256 verified before every start)</span>
    </label>
  {/if}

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

<style>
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
  .pl-id,
  .pl-meta,
  .pl-caps-label {
    font-size: 0.7857rem;
  }
  .pl-desc {
    margin: 0;
    font-size: 0.8571rem;
    color: var(--text-2);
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
  .pl-meta {
    display: flex;
    flex-wrap: wrap;
    gap: 6px 14px;
  }
  .pl-caps {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
  }
  .pl-caps-label {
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
</style>
