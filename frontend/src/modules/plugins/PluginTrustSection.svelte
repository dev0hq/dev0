<script lang="ts">
  import { UiButton } from '../../components/ui';
  import type { PluginInfo } from './api';

  let {
    plugin: p,
    busy = false,
    onRevokeSessionToken,
  }: {
    plugin: PluginInfo;
    busy: boolean;
    onRevokeSessionToken?: () => void;
  } = $props();

  function shortTokenId(id?: string): string {
    if (!id) return '—';
    return id.length > 14 ? `${id.slice(0, 8)}…${id.slice(-4)}` : id;
  }

  function formatTTL(seconds?: number, revoked?: boolean): string {
    if (revoked) return 'Revoked';
    const s = Math.max(0, Math.floor(seconds ?? 0));
    if (s <= 0) return 'Expired';
    const m = Math.floor(s / 60);
    const rem = s % 60;
    return m > 0 ? `${m}m ${rem}s remaining` : `${rem}s remaining`;
  }

  const token = $derived(p.sessionToken);
  const canRevoke = $derived(Boolean(p.running && token && !token.revoked && onRevokeSessionToken));
</script>

<section class="pts-box" aria-label="Plugin trust and session token audit">
  <div class="pts-row">
    <span class="pts-label">Digest</span>
    <span class="badge {p.digestOk ? 'ok' : 'err'}">{p.digestOk ? 'SHA-256 verified' : 'Mismatch'}</span>
    {#if p.approved && p.approvedAt}
      <span class="mono muted pts-meta">Approved {p.approvedAt}</span>
    {/if}
  </div>

  <div class="pts-row">
    <span class="pts-label">Protocol</span>
    <span class="badge {(p.protocolVersion ?? 0) >= 7 ? 'ok' : 'off'} mono">v{p.protocolVersion ?? 0}</span>
    {#if p.features?.length}
      <div class="pts-chips">
        {#each p.features as feat (feat)}
          <span class="badge off mono">{feat}</span>
        {/each}
      </div>
    {:else}
      <span class="muted pts-meta">No negotiated features reported</span>
    {/if}
  </div>

  <div class="pts-row pts-token-row">
    <span class="pts-label">Session</span>
    {#if token}
      <div class="pts-token-body">
        <div class="pts-token-head">
          <span class="mono" title={token.tokenId}>ID {shortTokenId(token.tokenId)}</span>
          <span class="badge {token.revoked ? 'err' : token.ttlSeconds > 0 ? 'ok' : 'warn'} mono">
            {formatTTL(token.ttlSeconds, token.revoked)}
          </span>
          {#if token.expiresAt && !token.revoked}
            <span class="mono muted pts-meta">exp {token.expiresAt}</span>
          {/if}
          {#if canRevoke}
            <UiButton size="sm" variant="ghost" icon="shield" disabled={busy} onclick={onRevokeSessionToken}>
              Revoke token
            </UiButton>
          {/if}
        </div>
        {#if token.capabilities?.length}
          <div class="pts-chips">
            {#each token.capabilities as cap (cap)}
              <span class="badge mono">{cap}</span>
            {/each}
          </div>
        {/if}
      </div>
    {:else}
      <span class="muted pts-meta">{p.running ? 'No token metadata reported' : 'Issued on plugin start'}</span>
    {/if}
  </div>
</section>

<style>
  .pts-box {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg);
    font-size: 0.7857rem;
  }
  .pts-row {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px 8px;
    min-width: 0;
  }
  .pts-token-row {
    align-items: flex-start;
  }
  .pts-label {
    width: 76px;
    flex: none;
    color: var(--muted);
  }
  .pts-meta {
    font-size: 0.75rem;
    overflow-wrap: anywhere;
  }
  .pts-token-body {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .pts-token-head {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
  }
  .pts-chips {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }
</style>
