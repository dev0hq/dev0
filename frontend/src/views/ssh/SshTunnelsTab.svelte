<script lang="ts">
  import { untrack } from 'svelte';
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiStatusDot } from '../../components/ui';
  import { copyText } from '../../lib/ui';
  import type { SavedTunnel, SSHHost, SSHTunnelStatus } from '../../lib/types';
  import { connTone } from './sshDrawerHelpers';

  interface Props {
    hosts: SSHHost[];
    activeHost: SSHHost | null;
    tunnels: SSHTunnelStatus[];
    savedTunnels?: SavedTunnel[];
    tunKind?: 'local' | 'remote' | 'socks';
    tunLocal: number;
    tunRemote: string;
    tunRemotePort?: number;
    tunLocalAddr?: string;
    tunLabel?: string;
    connStateFor: (hostId: string) => string;
    envBadgeClass: (env: string) => string;
    envShort: (env: string) => string;
    onTunKindChange?: (v: 'local' | 'remote' | 'socks') => void;
    onTunLocalChange: (v: number) => void;
    onTunRemoteChange: (v: string) => void;
    onTunRemotePortChange?: (v: number) => void;
    onTunLocalAddrChange?: (v: string) => void;
    onTunLabelChange?: (v: string) => void;
    onStartTunnel: () => void;
    onSaveTunnelProfile?: () => void;
    onStartSavedTunnel?: (profile: SavedTunnel) => void;
    onDeleteSavedTunnel?: (id: string) => void;
    onStopTunnel: (id: string) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    hosts,
    activeHost,
    tunnels,
    savedTunnels = [],
    tunKind = 'local',
    tunLocal,
    tunRemote,
    tunRemotePort = 8080,
    tunLocalAddr = '127.0.0.1:8000',
    tunLabel = '',
    connStateFor,
    envBadgeClass,
    envShort,
    onTunKindChange = () => {},
    onTunLocalChange,
    onTunRemoteChange,
    onTunRemotePortChange = () => {},
    onTunLocalAddrChange = () => {},
    onTunLabelChange = () => {},
    onStartTunnel,
    onSaveTunnelProfile = () => {},
    onStartSavedTunnel = () => {},
    onDeleteSavedTunnel = () => {},
    onStopTunnel,
    onLog,
  }: Props = $props();

  let tunLocalDraft = $state(untrack(() => String(tunLocal)));
  let lastTunLocal = untrack(() => tunLocal);
  let tunRemotePortDraft = $state(untrack(() => String(tunRemotePort)));
  let lastTunRemotePort = untrack(() => tunRemotePort);

  $effect(() => {
    const incoming = tunLocal;
    untrack(() => {
      if (incoming !== lastTunLocal) {
        lastTunLocal = incoming;
        tunLocalDraft = String(incoming);
      }
    });
  });

  $effect(() => {
    const incoming = tunRemotePort;
    untrack(() => {
      if (incoming !== lastTunRemotePort) {
        lastTunRemotePort = incoming;
        tunRemotePortDraft = String(incoming);
      }
    });
  });

  function parsePort(raw: string): number | null {
    const clean = raw.trim();
    if (!/^\d+$/.test(clean)) return null;
    const n = Number(clean);
    if (!Number.isInteger(n) || n < 1 || n > 65535) return null;
    return n;
  }

  const parsedLocalPort = $derived(parsePort(tunLocalDraft));
  const parsedRemotePort = $derived(parsePort(tunRemotePortDraft));

  const tunnelValidationError = $derived.by(() => {
    if (!activeHost) return 'Select or connect a host first.';
    if (tunKind === 'remote') {
      if (parsedRemotePort === null) return 'Remote port must be 1–65535.';
      if (!tunLocalAddr.trim()) return 'Enter a local host:port target.';
      return '';
    }
    if (tunKind === 'socks') {
      if (parsedLocalPort === null) return 'SOCKS5 port must be 1–65535.';
      return '';
    }
    if (parsedLocalPort === null) return 'Local port must be 1–65535.';
    if (!tunRemote.trim()) return 'Enter a remote host:port target.';
    return '';
  });

  function hostForId(id: string): SSHHost | null {
    return hosts.find((h) => h.id === id) ?? null;
  }

  function kindFlag(kind?: string): string {
    if (kind === 'remote') return '-R';
    if (kind === 'socks') return '-D';
    return '-L';
  }

  function savedProfileSummary(p: SavedTunnel): string {
    if (p.kind === 'remote') return `remote:${p.remotePort} → ${p.localAddr}`;
    if (p.kind === 'socks') return `127.0.0.1:${p.localPort} (SOCKS5)`;
    return `127.0.0.1:${p.localPort} → ${p.remoteAddr}`;
  }

  function isSavedActive(profileId: string): boolean {
    return tunnels.some((t) => t.id === `saved-${profileId}` && t.active);
  }

  function handleLocalPortInput(val: string) {
    tunLocalDraft = val;
    const n = parsePort(val);
    if (n !== null) onTunLocalChange(n);
  }

  function handleRemotePortInput(val: string) {
    tunRemotePortDraft = val;
    const n = parsePort(val);
    if (n !== null) onTunRemotePortChange(n);
  }

  function handleTunnelSubmit(e: SubmitEvent) {
    e.preventDefault();
    if (tunnelValidationError) return;
    if (tunKind === 'remote' && parsedRemotePort !== null) {
      onTunRemotePortChange(parsedRemotePort);
    } else if (parsedLocalPort !== null) {
      onTunLocalChange(parsedLocalPort);
    }
    onStartTunnel();
  }

  async function copyTunnelAddr(addr: string) {
    const ok = await copyText(addr);
    onLog('ssh', ok ? 'ok' : 'warn', ok ? `Copied ${addr}` : 'Clipboard write failed');
  }
</script>

<div class="wt-drawer-body">
  {#if activeHost}
    {@const activeConn = connStateFor(activeHost.id)}
    <div class="host-strip">
      <UiStatusDot tone={connTone(activeConn)} title={activeConn} />
      <strong class="truncate">{activeHost.label}</strong>
      <span class="badge {envBadgeClass(activeHost.env)}">{envShort(activeHost.env)}</span>
    </div>
  {:else}
    <div class="drawer-empty">Select or connect a host to start a port forward.</div>
  {/if}

  <div class="kind-seg" role="group" aria-label="Tunnel forward mode">
    <button type="button" class="kind-btn" class:active={tunKind === 'local'} onclick={() => onTunKindChange('local')}>
      Local -L
    </button>
    <button
      type="button"
      class="kind-btn"
      class:active={tunKind === 'remote'}
      onclick={() => onTunKindChange('remote')}
    >
      Remote -R
    </button>
    <button type="button" class="kind-btn" class:active={tunKind === 'socks'} onclick={() => onTunKindChange('socks')}>
      SOCKS5 -D
    </button>
  </div>

  <form class="drawer-form" onsubmit={handleTunnelSubmit}>
    {#if tunKind === 'local'}
      <div class="row-gap-sm">
        <input
          class="ui-input mono drawer-in port-in"
          type="text"
          inputmode="numeric"
          aria-label="Local forward port (1–65535)"
          placeholder="15432"
          value={tunLocalDraft}
          aria-invalid={parsedLocalPort === null}
          oninput={(e) => handleLocalPortInput((e.currentTarget as HTMLInputElement).value)}
        />
        <input
          class="ui-input mono flex-1 drawer-in"
          type="text"
          spellcheck="false"
          aria-label="Remote target address (host:port)"
          placeholder="127.0.0.1:5432"
          value={tunRemote}
          oninput={(e) => onTunRemoteChange((e.currentTarget as HTMLInputElement).value)}
        />
      </div>
    {:else if tunKind === 'remote'}
      <div class="row-gap-sm">
        <input
          class="ui-input mono drawer-in port-in"
          type="text"
          inputmode="numeric"
          aria-label="Remote listen port (1–65535)"
          placeholder="8080"
          value={tunRemotePortDraft}
          aria-invalid={parsedRemotePort === null}
          oninput={(e) => handleRemotePortInput((e.currentTarget as HTMLInputElement).value)}
        />
        <input
          class="ui-input mono flex-1 drawer-in"
          type="text"
          spellcheck="false"
          aria-label="Local target address (host:port)"
          placeholder="127.0.0.1:8000"
          value={tunLocalAddr}
          oninput={(e) => onTunLocalAddrChange((e.currentTarget as HTMLInputElement).value)}
        />
      </div>
    {:else}
      <input
        class="ui-input mono drawer-in"
        type="text"
        inputmode="numeric"
        aria-label="Local SOCKS5 listen port (1–65535)"
        placeholder="1080"
        value={tunLocalDraft}
        aria-invalid={parsedLocalPort === null}
        oninput={(e) => handleLocalPortInput((e.currentTarget as HTMLInputElement).value)}
      />
    {/if}

    <input
      class="ui-input drawer-in"
      type="text"
      aria-label="Profile label (optional)"
      placeholder="Profile name (optional)"
      value={tunLabel}
      oninput={(e) => onTunLabelChange((e.currentTarget as HTMLInputElement).value)}
    />

    {#if tunnelValidationError && activeHost}
      <div class="drawer-hint text-err">{tunnelValidationError}</div>
    {/if}
    <div class="row-gap-sm">
      <UiButton size="sm" variant="primary" type="submit" disabled={Boolean(tunnelValidationError)} className="flex-1">
        Start {kindFlag(tunKind)}
      </UiButton>
      <UiButton size="sm" type="button" disabled={Boolean(tunnelValidationError)} onclick={onSaveTunnelProfile}>
        Save
      </UiButton>
    </div>
  </form>

  {#if savedTunnels.length > 0}
    <div class="section-label">Saved profiles ({savedTunnels.length})</div>
    <div class="saved-list">
      {#each savedTunnels as p (p.id)}
        {@const ph = hostForId(p.hostId)}
        {@const running = isSavedActive(p.id)}
        <div class="list-row drawer-item">
          <div class="list-row-main">
            <div class="tun-head">
              <span class="badge mono">{kindFlag(p.kind)}</span>
              <strong class="truncate">{p.label}</strong>
            </div>
            <div class="mono item-sub truncate muted">
              <span>{ph ? ph.label : p.hostId}</span>
              <span>{savedProfileSummary(p)}</span>
            </div>
          </div>
          <div class="row-hover-actions">
            {#if running}
              <button
                class="btn-icon sm danger"
                type="button"
                title="Stop saved tunnel"
                aria-label="Stop {p.label}"
                onclick={() => onStopTunnel(`saved-${p.id}`)}
              >
                <Icon name="stop" size={12} />
              </button>
            {:else}
              <button
                class="btn-icon sm"
                type="button"
                title="Start saved tunnel"
                aria-label="Start {p.label}"
                onclick={() => onStartSavedTunnel(p)}
              >
                <Icon name="play" size={12} />
              </button>
            {/if}
            <button
              class="btn-icon sm danger"
              type="button"
              title="Delete saved profile"
              aria-label="Delete {p.label}"
              onclick={() => onDeleteSavedTunnel(p.id)}
            >
              <Icon name="trash" size={12} />
            </button>
          </div>
        </div>
      {/each}
    </div>
  {/if}

  <div class="section-label">Active tunnels ({tunnels.length})</div>
  <div class="sftp-list">
    {#if tunnels.length === 0}
      <div class="drawer-empty">No active port forwards.</div>
    {:else}
      {#each tunnels as t (t.id)}
        {@const th = hostForId(t.hostId)}
        <div class="list-row drawer-item">
          <div class="list-row-main">
            <div class="tun-head">
              <UiStatusDot tone={t.active ? 'ok' : 'off'} title={t.active ? 'active' : 'inactive'} />
              <span class="badge mono">{kindFlag(t.kind)}</span>
              <strong class="truncate">{th ? th.label : t.hostId}</strong>
              {#if th}
                <span class="badge {envBadgeClass(th.env)} env-end">{envShort(th.env)}</span>
              {/if}
            </div>
            <div class="mono item-sub truncate">{t.localAddr} → {t.remoteAddr}</div>
          </div>
          <div class="row-hover-actions">
            <button
              class="btn-icon sm"
              type="button"
              title="Copy local address"
              aria-label="Copy {t.localAddr}"
              onclick={() => void copyTunnelAddr(t.localAddr)}
            >
              <Icon name="copy" size={12} />
            </button>
            <button
              class="btn-icon sm danger"
              type="button"
              title="Stop tunnel"
              aria-label="Stop tunnel {t.localAddr}"
              onclick={() => onStopTunnel(t.id)}
            >
              <Icon name="stop" size={12} />
            </button>
          </div>
        </div>
      {/each}
    {/if}
  </div>
</div>

<style>
  .wt-drawer-body {
    flex: 1;
    padding: var(--panel-pad);
    display: flex;
    flex-direction: column;
    gap: var(--control-gap);
    min-height: 0;
    overflow-y: auto;
  }
  .host-strip {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 0.8571rem;
    padding-bottom: 6px;
    border-bottom: 1px solid var(--border);
  }
  .host-strip .badge {
    margin-left: auto;
  }
  .kind-seg {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    gap: 2px;
    padding: 2px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
  }
  .kind-btn {
    height: 24px;
    font-size: 0.7857rem;
    font-family: var(--font-mono);
    border-radius: var(--radius-xs);
    color: var(--muted);
    background: transparent;
  }
  .kind-btn:hover,
  .kind-btn:focus-visible {
    color: var(--text);
  }
  .kind-btn:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: -1px;
  }
  .kind-btn.active {
    background: var(--surface-2);
    color: var(--text);
    font-weight: 600;
  }
  .drawer-form {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .drawer-in {
    height: var(--input-h-sm);
    padding: 0 8px;
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
  }
  .port-in {
    width: 74px;
    flex: none;
  }
  .section-label {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
    padding-top: 4px;
    border-top: 1px solid var(--border);
  }
  .saved-list {
    display: flex;
    flex-direction: column;
    max-height: 150px;
    overflow-y: auto;
  }
  .tun-head {
    display: flex;
    align-items: center;
    gap: 5px;
    font-size: 0.8571rem;
    min-width: 0;
  }
  .env-end {
    margin-left: auto;
  }
  .item-sub {
    font-size: 0.7857rem;
  }
  .drawer-empty {
    font-size: 0.8571rem;
    color: var(--muted);
    padding: 6px 4px;
  }
  .drawer-hint {
    font-size: 0.7857rem;
    color: var(--muted);
  }
  .sftp-list {
    flex: 1;
    display: flex;
    flex-direction: column;
    min-height: 0;
    overflow-y: auto;
  }
  .drawer-item {
    padding: 7px 6px;
  }
</style>
