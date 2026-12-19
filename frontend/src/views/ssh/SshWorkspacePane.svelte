<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import XTermPane from '../../components/XTermPane.svelte';
  import { backend } from '../../lib/backend';
  import type { Snippet, SSHHost } from '../../lib/types';

  interface SessionTab {
    tabId: string;
    hostId: string;
    label: string;
    env: string;
    mode: 'pty' | 'cmd';
    status: 'connecting' | 'connected' | 'closed' | 'error' | 'idle';
    cmdOut: string;
  }

  interface Props {
    hosts: SSHHost[];
    tabs: SessionTab[];
    activeTabId: string;
    selectedHost: SSHHost | null;
    activeHost: SSHHost | null;
    snippets: Snippet[];
    quickCmd: string;
    connStateFor: (hostId: string) => string;
    connDotColor: (st: string) => string;
    envBadgeClass: (env: string) => string;
    envShort: (env: string) => string;
    onSelectTab: (tabId: string) => void;
    onCloseTab: (tabId: string) => void;
    onToggleTabMode: (tab: SessionTab) => void;
    onOpenSessionTab: (h: SSHHost, mode: 'pty' | 'cmd') => void;
    onOpenNewHostModal: () => void;
    onOpenEditHostModal: (h: SSHHost) => void;
    onStartTabPTY: (tab: SessionTab, cols: number, rows: number) => Promise<void>;
    onTabStatus: (tabId: string, status: SessionTab['status']) => void;
    onManageSnippets: () => void;
    onQuickCmdChange: (val: string) => void;
    onSendCommand: (cmd: string, snip?: Snippet) => void;
  }

  let {
    hosts,
    tabs,
    activeTabId,
    selectedHost,
    activeHost,
    snippets,
    quickCmd,
    connStateFor,
    connDotColor,
    envBadgeClass,
    envShort,
    onSelectTab,
    onCloseTab,
    onToggleTabMode,
    onOpenSessionTab,
    onOpenNewHostModal,
    onOpenEditHostModal,
    onStartTabPTY,
    onTabStatus,
    onManageSnippets,
    onQuickCmdChange,
    onSendCommand,
  }: Props = $props();

  const activeTab = $derived(tabs.find((t) => t.tabId === activeTabId) ?? null);
</script>

<section class="wt-center" aria-label="SSH sessions workspace">
  <div class="wt-tabbar">
    <div class="wt-tabs">
      {#each tabs as tab (tab.tabId)}
        <div
          class="wt-tab"
          class:active={tab.tabId === activeTabId}
          role="tab"
          tabindex="0"
          aria-selected={tab.tabId === activeTabId}
          onclick={() => onSelectTab(tab.tabId)}
          onkeydown={(e) => { if (e.key === 'Enter') onSelectTab(tab.tabId); }}
        >
          <span class="dot" title={tab.status} style="background:{connDotColor(tab.status)};"></span>
          <span class="wt-tab-label">{tab.label}</span>
          <button class="wt-tab-x" type="button" aria-label="Close {tab.label}" onclick={(e) => { e.stopPropagation(); onCloseTab(tab.tabId); }}><Icon name="close" size={12} /></button>
        </div>
      {/each}
    </div>
    {#if activeTab}
      <button class="wt-mode-btn mono" type="button" onclick={() => onToggleTabMode(activeTab)}>
        {activeTab.mode === 'pty' ? 'Shell (PTY)' : 'Cmd runner'}
      </button>
    {/if}
    <button class="wt-tab-add" type="button" title="New session tab" aria-label="New session tab" onclick={() => (selectedHost ? onOpenSessionTab(selectedHost, 'pty') : onOpenNewHostModal())}><Icon name="plus" size={13} /></button>
  </div>

  <div class="wt-stage">
    {#if tabs.length === 0}
      <div class="wt-welcome">
        <div class="wt-welcome-title">Double-click a session on the left to connect</div>
        <div class="wt-welcome-sub">Right-click or click Edit on any host to update credentials, port, key path, folder, or bastion host.</div>
        {#if hosts.length > 0}
          <div class="wt-quick-grid">
            {#each hosts.slice(0, 6) as h (h.id)}
              {@const cardConn = connStateFor(h.id)}
              <div class="wt-card">
                <div class="wt-card-top">
                  <span class="dot" title={cardConn} style="background:{connDotColor(cardConn)};"></span>
                  <strong>{h.label}</strong>
                  <span class="env-pill {envBadgeClass(h.env)}" style="margin-left:auto;">{envShort(h.env)}</span>
                </div>
                <div class="mono muted" style="font-size:12px;">{h.username}@{h.host}:{h.port}</div>
                <div class="actions" style="margin-top:6px;">
                  <button class="btn btn-sm btn-primary" type="button" onclick={() => onOpenSessionTab(h, 'pty')}>Connect</button>
                  <button class="btn btn-sm" type="button" onclick={() => onOpenEditHostModal(h)}>Edit</button>
                </div>
              </div>
            {/each}
          </div>
        {:else}
          <button class="btn btn-primary" type="button" onclick={onOpenNewHostModal}>+ Create your first SSH host</button>
        {/if}
      </div>
    {:else}
      {#each tabs as tab (tab.tabId)}
        <div class="wt-pane" class:hidden={tab.tabId !== activeTabId}>
          {#if tab.mode === 'pty'}
            <XTermPane
              dataEvent={`sshpty:data:${tab.tabId}`}
              exitEvent={`sshpty:exit:${tab.tabId}`}
              onStart={(cols, rows) => onStartTabPTY(tab, cols, rows)}
              onInput={(data) => backend.writeSSHPTY(tab.tabId, data)}
              onResize={(cols, rows) => backend.resizeSSHPTY(tab.tabId, cols, rows)}
              onClose={() => backend.closeSSHPTY(tab.tabId)}
              onStatus={(st) => onTabStatus(tab.tabId, st)}
            />
          {:else}
            <pre class="wt-cmd-out">{tab.cmdOut}</pre>
          {/if}
        </div>
      {/each}
    {/if}
  </div>

  <div class="wt-quickbar">
    <div class="wt-chips">
      {#each snippets.slice(0, 6) as s (s.id)}
        <button class="wt-chip mono" type="button" disabled={!activeHost} title={s.command} onclick={() => onSendCommand(s.command, s)}>{s.name}</button>
      {/each}
      <button class="wt-chip" type="button" aria-label="Manage snippets" onclick={onManageSnippets}><Icon name="plus" size={12} /></button>
    </div>
    {#if activeTab?.mode === 'cmd'}
      <div class="wt-send">
        <input
          class="mono"
          placeholder={activeHost ? `Send command to ${activeHost.label}…` : 'Select a host first'}
          value={quickCmd}
          disabled={!activeHost}
          oninput={(e) => onQuickCmdChange((e.currentTarget as HTMLInputElement).value)}
          onkeydown={(e) => { if (e.key === 'Enter') onSendCommand(quickCmd); }}
        />
        <button class="btn btn-sm btn-primary" type="button" disabled={!activeHost || !quickCmd.trim()} onclick={() => onSendCommand(quickCmd)}>Send</button>
      </div>
    {/if}
  </div>
</section>

<style>
  .dot { width: 7px; height: 7px; border-radius: 50%; flex: none; }
  .env-pill { font-family: var(--font-mono); font-size: 11px; font-weight: 600; text-transform: uppercase; padding: 1px 5px; border-radius: 3px; border: 1px solid var(--border); color: var(--muted); }
  .env-pill.red { color: var(--red); border-color: var(--banner-prod-border); background: var(--red-bg); }
  .env-pill.warn { color: var(--accent); border-color: var(--accent-border); background: var(--accent-bg); }
  .env-pill.ok { color: var(--teal); border-color: var(--border); }

  .wt-center { flex: 1; min-width: 0; display: flex; flex-direction: column; overflow: hidden; }
  .wt-tabbar { height: 32px; flex: none; display: flex; align-items: center; background: var(--bg-ctx); border-bottom: 1px solid var(--border); padding-right: 4px; }
  .wt-tabs { flex: 1; display: flex; align-items: stretch; overflow-x: auto; height: 100%; }
  .wt-tab { display: inline-flex; align-items: center; gap: 6px; padding: 0 10px; border-right: 1px solid var(--border); font-size: 12px; color: var(--muted); cursor: pointer; max-width: 170px; }
  .wt-tab.active { background: var(--term-bg); color: var(--text); border-bottom: 2px solid var(--accent); }
  .wt-tab-label { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .wt-tab-x { display: grid; place-items: center; color: var(--muted); padding: 2px; border-radius: 3px; }
  .wt-tab-x:hover { color: var(--text); background: var(--surface-2); }
  .wt-mode-btn { height: 22px; padding: 0 8px; margin-right: 4px; font-size: 12px; border-radius: 3px; border: 1px solid var(--border-strong); color: var(--text-2); }
  .wt-tab-add { width: 24px; height: 24px; display: grid; place-items: center; border-radius: 4px; color: var(--text-2); }
  .wt-tab-add:hover { background: var(--surface-2); color: var(--text); }

  .wt-stage { flex: 1; min-height: 0; position: relative; background: var(--term-bg); overflow: hidden; }
  .wt-pane { position: absolute; inset: 0; display: flex; flex-direction: column; }
  .wt-pane.hidden { display: none; }
  .wt-cmd-out { margin: 0; padding: 14px; height: 100%; overflow: auto; font-family: var(--font-mono); font-size: 13px; color: var(--term-text); white-space: pre-wrap; }

  .wt-welcome { height: 100%; padding: 28px; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 12px; color: var(--text-2); text-align: center; background: var(--bg-deep); }
  .wt-welcome-title { font-size: 16px; font-weight: 600; color: var(--text); }
  .wt-welcome-sub { font-size: 13px; color: var(--muted); max-width: 440px; }
  .wt-quick-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(190px, 1fr)); gap: 10px; width: min(640px, 100%); margin-top: 8px; }
  .wt-card { text-align: left; padding: 12px; border: 1px solid var(--border); border-radius: 6px; background: var(--surface); display: flex; flex-direction: column; gap: 4px; }
  .wt-card-top { display: flex; align-items: center; gap: 6px; font-size: 13px; color: var(--text); }

  .wt-quickbar { flex: none; display: flex; flex-direction: column; gap: 6px; padding: 6px 8px; background: var(--bg-ctx); border-top: 1px solid var(--border); }
  .wt-chips { display: flex; gap: 4px; flex-wrap: nowrap; overflow-x: auto; }
  .wt-chip { height: 22px; padding: 0 8px; display: inline-flex; align-items: center; border-radius: 3px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text-2); font-size: 12px; white-space: nowrap; }
  .wt-chip:hover:not(:disabled) { border-color: var(--accent); color: var(--text); }
  .wt-send { display: flex; gap: 6px; }
  .wt-send input { flex: 1; height: 28px; padding: 0 9px; border-radius: 4px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text); font-size: 12px; }
</style>
