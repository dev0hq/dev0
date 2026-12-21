<script lang="ts">
  import { untrack } from 'svelte';
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiStatusDot } from '../../components/ui';
  import { copyText } from '../../lib/ui';
  import type { SSHHost, SSHTunnelStatus } from '../../lib/types';
  import { connTone } from './sshDrawerHelpers';

  interface Props {
    hosts: SSHHost[];
    activeHost: SSHHost | null;
    tunnels: SSHTunnelStatus[];
    tunLocal: number;
    tunRemote: string;
    connStateFor: (hostId: string) => string;
    envBadgeClass: (env: string) => string;
    envShort: (env: string) => string;
    onTunLocalChange: (v: number) => void;
    onTunRemoteChange: (v: string) => void;
    onStartTunnel: () => void;
    onStopTunnel: (id: string) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    hosts,
    activeHost,
    tunnels,
    tunLocal,
    tunRemote,
    connStateFor,
    envBadgeClass,
    envShort,
    onTunLocalChange,
    onTunRemoteChange,
    onStartTunnel,
    onStopTunnel,
    onLog,
  }: Props = $props();

  let tunLocalDraft = $state(untrack(() => String(tunLocal)));
  let lastTunLocal = untrack(() => tunLocal);
  $effect(() => {
    const incoming = tunLocal;
    untrack(() => {
      if (incoming !== lastTunLocal) {
        lastTunLocal = incoming;
        tunLocalDraft = String(incoming);
      }
    });
  });

  const parsedTunPort = $derived.by(() => {
    const clean = tunLocalDraft.trim();
    if (!/^\d+$/.test(clean)) return null;
    const n = Number(clean);
    if (!Number.isInteger(n) || n < 1 || n > 65535) return null;
    return n;
  });

  const tunnelValidationError = $derived.by(() => {
    if (!activeHost) return 'Select or connect a host first.';
    if (parsedTunPort === null) return 'Local port must be 1–65535.';
    if (!tunRemote.trim()) return 'Enter a remote host:port target.';
    return '';
  });

  function hostForId(id: string): SSHHost | null {
    return hosts.find((h) => h.id === id) ?? null;
  }

  function handleTunnelPortInput(val: string) {
    tunLocalDraft = val;
    const clean = val.trim();
    if (/^\d+$/.test(clean)) {
      const n = Number(clean);
      if (Number.isInteger(n) && n >= 1 && n <= 65535) {
        onTunLocalChange(n);
      }
    }
  }

  function handleTunnelSubmit(e: SubmitEvent) {
    e.preventDefault();
    if (tunnelValidationError || parsedTunPort === null) return;
    onTunLocalChange(parsedTunPort);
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
    <div class="host-ctx">
      <UiStatusDot tone={connTone(activeConn)} title={activeConn} />
      <strong class="truncate">{activeHost.label}</strong>
      <span class="env-pill {envBadgeClass(activeHost.env)}">{envShort(activeHost.env)}</span>
    </div>
  {:else}
    <div class="drawer-empty">Select or connect a host to start a port forward.</div>
  {/if}

  <form class="drawer-form" onsubmit={handleTunnelSubmit}>
    <div class="row-gap-sm">
      <input
        class="ui-input mono drawer-in port-in"
        type="text"
        inputmode="numeric"
        aria-label="Local forward port (1–65535)"
        placeholder="15432"
        value={tunLocalDraft}
        aria-invalid={parsedTunPort === null}
        oninput={(e) => handleTunnelPortInput((e.currentTarget as HTMLInputElement).value)}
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
    {#if tunnelValidationError && activeHost}
      <div class="drawer-hint text-err">{tunnelValidationError}</div>
    {/if}
    <UiButton size="sm" variant="primary" type="submit" disabled={Boolean(tunnelValidationError)}>
      Start forward
    </UiButton>
  </form>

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
              <strong class="truncate">{th ? th.label : t.hostId}</strong>
              {#if th}
                <span class="env-pill {envBadgeClass(th.env)}">{envShort(th.env)}</span>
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
  .drawer-form {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .drawer-in {
    height: var(--input-h-sm);
    padding: 0 8px;
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
  }
  .port-in {
    width: 76px;
    flex: none;
  }
  .host-ctx {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 0.8571rem;
    padding: 6px 8px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border);
    background: var(--surface);
  }
  .tun-head {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 0.8571rem;
    min-width: 0;
  }
  .item-sub {
    font-size: 0.7857rem;
  }
  .env-pill {
    font-family: var(--font-mono);
    font-size: 0.7857rem;
    padding: 0 4px;
    border-radius: var(--radius-xs);
    text-transform: uppercase;
    margin-left: auto;
    flex: none;
  }
  .env-pill.red {
    background: var(--red-bg);
    color: var(--red);
  }
  .env-pill.warn {
    background: var(--accent-bg);
    color: var(--accent);
  }
  .env-pill.ok {
    background: var(--teal-bg);
    color: var(--teal);
  }
  .drawer-empty {
    font-size: 0.8571rem;
    color: var(--muted);
    padding: 8px 4px;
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
    padding: 8px 6px;
  }
</style>
