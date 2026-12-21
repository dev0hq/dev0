<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import XTermPane from '../../components/XTermPane.svelte';
  import { UiButton, UiStatusDot } from '../../components/ui';
  import { sshApi } from '../../modules/ssh/api';
  import type { Snippet, SSHHost } from '../../lib/types';
  import { connTone } from './sshDrawerHelpers';
  import SshWelcomeGrid from './SshWelcomeGrid.svelte';

  interface SessionTab {
    tabId: string;
    ptySeq: number;
    ptyMounted: boolean;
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
    isActive?: boolean;
    fontSize?: number;
    connStateFor: (hostId: string) => string;
    envBadgeClass: (env: string) => string;
    envShort: (env: string) => string;
    onSelectTab: (tabId: string) => void;
    onCloseTab: (tabId: string) => void;
    onToggleTabMode: (tab: SessionTab) => void;
    onReconnectTab: (tab: SessionTab) => void;
    onOpenSessionTab: (h: SSHHost, mode: 'pty' | 'cmd') => void;
    onOpenNewHostModal: () => void;
    onOpenEditHostModal: (h: SSHHost) => void;
    onPopOutHost?: (h: SSHHost) => void;
    onStartTabPTY: (tab: SessionTab, ptySessionId: string, cols: number, rows: number) => Promise<void>;
    onTabStreamError?: (tab: SessionTab, message: string) => void;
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
    isActive = true,
    fontSize = 13,
    connStateFor,
    envBadgeClass,
    envShort,
    onSelectTab,
    onCloseTab,
    onToggleTabMode,
    onReconnectTab,
    onOpenSessionTab,
    onOpenNewHostModal,
    onOpenEditHostModal,
    onPopOutHost,
    onStartTabPTY,
    onTabStreamError,
    onTabStatus,
    onManageSnippets,
    onQuickCmdChange,
    onSendCommand,
  }: Props = $props();

  const activeTab = $derived(tabs.find((t) => t.tabId === activeTabId) ?? null);
  const extraSnippetsCount = $derived(Math.max(0, snippets.length - 6));
  let quickbarOpen = $state(false);
  const showQuickbar = $derived(activeTab?.mode === 'cmd' || (!activeTab && quickbarOpen) || quickbarOpen);

  function hostForTab(hostId: string): SSHHost | null {
    return hosts.find((h) => h.id === hostId) ?? null;
  }

  function handleWindowKeydown(e: KeyboardEvent) {
    if (!isActive) return;
    if ((e.ctrlKey || e.metaKey) && e.shiftKey && e.key.toLowerCase() === 's') {
      e.preventDefault();
      quickbarOpen = !quickbarOpen;
    }
  }

  function ptySessionId(tab: SessionTab): string {
    return tab.ptySeq > 1 ? `${tab.tabId}-${tab.ptySeq}` : tab.tabId;
  }

  function handleTabKeydown(e: KeyboardEvent, idx: number) {
    if (tabs.length === 0) return;
    if (e.key === ' ') {
      e.preventDefault();
      onSelectTab(tabs[idx].tabId);
      return;
    }
    let nextIdx = -1;
    if (e.key === 'ArrowRight') nextIdx = (idx + 1) % tabs.length;
    else if (e.key === 'ArrowLeft') nextIdx = (idx - 1 + tabs.length) % tabs.length;
    else if (e.key === 'Home') nextIdx = 0;
    else if (e.key === 'End') nextIdx = tabs.length - 1;
    if (nextIdx >= 0) {
      e.preventDefault();
      const target = tabs[nextIdx];
      onSelectTab(target.tabId);
      queueMicrotask(() => {
        document.getElementById(`ssh-tab-${target.tabId}`)?.focus();
      });
    }
  }
</script>

<svelte:window onkeydown={handleWindowKeydown} />

<section class="wb-pane flex-1" aria-label="SSH sessions workspace">
  <div class="wt-tabbar">
    <div class="wt-tabs" role="tablist" aria-label="Open SSH session tabs">
      {#each tabs as tab, idx (tab.tabId)}
        <div class="wt-tab" class:active={tab.tabId === activeTabId}>
          <button
            id="ssh-tab-{tab.tabId}"
            class="wt-tab-btn"
            role="tab"
            type="button"
            tabindex={tab.tabId === activeTabId ? 0 : -1}
            aria-selected={tab.tabId === activeTabId}
            aria-controls="ssh-panel-{tab.tabId}"
            title="{tab.label} ({tab.status}) · Middle-click to close"
            onclick={() => onSelectTab(tab.tabId)}
            onmousedown={(e) => {
              if (e.button === 1) e.preventDefault();
            }}
            onauxclick={(e) => {
              if (e.button === 1) onCloseTab(tab.tabId);
            }}
            onkeydown={(e) => handleTabKeydown(e, idx)}
          >
            <UiStatusDot tone={connTone(tab.status)} title={tab.status} />
            <span class="wt-tab-label">{tab.label}</span>
            {#if hostForTab(tab.hostId)?.forwardAgent}
              <span class="badge warn tab-fwd" title="SSH agent forwarding active">Agent</span>
            {/if}
          </button>
          <button class="wt-tab-x" type="button" aria-label="Close {tab.label}" onclick={() => onCloseTab(tab.tabId)}>
            <Icon name="close" size={12} />
          </button>
        </div>
      {/each}
    </div>
    {#if activeTab && (activeTab.status === 'closed' || activeTab.status === 'error')}
      <button class="wt-mode-btn reconnect" type="button" onclick={() => onReconnectTab(activeTab)}>Reconnect</button>
    {/if}
    {#if activeTab && onPopOutHost}
      {@const tabHost = hosts.find((h) => h.id === activeTab.hostId) ?? null}
      {#if tabHost}
        <UiButton
          variant="icon"
          size="sm"
          icon="external"
          title="Open {activeTab.label} in a new SSH window"
          ariaLabel="Open {activeTab.label} in a new SSH window"
          onclick={() => onPopOutHost(tabHost)}
        />
      {/if}
    {/if}
    {#if activeTab && activeTab.mode === 'pty'}
      <button
        class="wt-mode-btn"
        class:active={quickbarOpen}
        type="button"
        aria-pressed={quickbarOpen}
        title="Toggle quick-command bar (Ctrl+Shift+S)"
        onclick={() => (quickbarOpen = !quickbarOpen)}
      >
        Quick bar
      </button>
    {/if}
    {#if activeTab}
      <button
        class="wt-mode-btn"
        type="button"
        aria-pressed={activeTab.mode === 'cmd'}
        onclick={() => onToggleTabMode(activeTab)}
      >
        {activeTab.mode === 'pty' ? 'Shell' : 'Runner'}
      </button>
    {/if}
    <UiButton
      variant="icon"
      size="sm"
      icon="plus"
      title="New session tab"
      ariaLabel="New session tab"
      onclick={() => (selectedHost ? onOpenSessionTab(selectedHost, 'pty') : onOpenNewHostModal())}
    />
  </div>

  <div class="wt-stage">
    {#if tabs.length === 0}
      <SshWelcomeGrid
        {hosts}
        {connStateFor}
        {envBadgeClass}
        {envShort}
        {onOpenSessionTab}
        {onOpenNewHostModal}
        {onOpenEditHostModal}
      />
    {:else}
      {#each tabs as tab (tab.tabId)}
        {@const sessId = ptySessionId(tab)}
        <div
          id="ssh-panel-{tab.tabId}"
          class="wt-pane"
          class:hidden={tab.tabId !== activeTabId}
          role="tabpanel"
          aria-labelledby="ssh-tab-{tab.tabId}"
        >
          {#if tab.ptyMounted}
            <div class="wt-subpane" class:hidden={tab.mode !== 'pty'}>
              {#key sessId}
                <XTermPane
                  streamName="pty:ssh"
                  streamOpen={{ sessionId: sessId, hostId: tab.hostId }}
                  dataEvent={`sshpty:data:${sessId}`}
                  exitEvent={`sshpty:exit:${sessId}`}
                  active={isActive && tab.tabId === activeTabId && tab.mode === 'pty'}
                  {fontSize}
                  onStart={(cols, rows) => onStartTabPTY(tab, sessId, cols, rows)}
                  onInput={(data) => sshApi.writeSSHPTY(sessId, data)}
                  onResize={(cols, rows) => sshApi.resizeSSHPTY(sessId, cols, rows)}
                  onClose={() => sshApi.closeSSHPTY(sessId)}
                  onReconnect={() => onReconnectTab(tab)}
                  onStreamError={(msg) => onTabStreamError?.(tab, msg)}
                  onStatus={(st) => onTabStatus(tab.tabId, st)}
                />
              {/key}
            </div>
          {/if}
          {#if tab.mode === 'cmd'}
            <pre class="wt-cmd-out">{tab.cmdOut}</pre>
          {/if}
        </div>
      {/each}
    {/if}
  </div>

  {#if showQuickbar}
    <div class="wt-quickbar">
      <div class="wt-chips">
        {#each snippets.slice(0, 6) as s (s.id)}
          <button
            class="wt-chip"
            type="button"
            disabled={!activeHost}
            title={s.command}
            onclick={() => onSendCommand(s.command, s)}
          >
            {s.name}
          </button>
        {/each}
        {#if extraSnippetsCount > 0}
          <button class="wt-chip" type="button" title="View all snippets" onclick={onManageSnippets}>
            +{extraSnippetsCount} more
          </button>
        {/if}
        <button class="wt-chip" type="button" aria-label="Manage snippets" onclick={onManageSnippets}>
          <Icon name="plus" size={12} />
        </button>
      </div>
      <div class="wt-send">
        <input
          class="ui-input mono flex-1 wt-send-in"
          type="text"
          aria-label={activeTab?.mode === 'pty' ? 'Send line to active SSH shell' : 'Send command to SSH host'}
          placeholder={!activeHost
            ? 'Select a host first'
            : activeTab?.mode === 'pty'
              ? 'Send line to shell…'
              : `Send command to ${activeHost.label}…`}
          value={quickCmd}
          disabled={!activeHost}
          oninput={(e) => onQuickCmdChange((e.currentTarget as HTMLInputElement).value)}
          onkeydown={(e) => {
            if (e.key === 'Enter') onSendCommand(quickCmd);
          }}
        />
        <UiButton size="sm" disabled={!activeHost || !quickCmd.trim()} onclick={() => onSendCommand(quickCmd)}>
          Send
        </UiButton>
      </div>
    </div>
  {/if}
</section>

<style>
  .wt-tabbar {
    height: 34px;
    flex: none;
    display: flex;
    align-items: center;
    background: var(--bg);
    border-bottom: 1px solid var(--border);
    padding-right: 6px;
    gap: 4px;
  }
  .wt-tabs {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: stretch;
    overflow-x: auto;
    height: 100%;
  }
  .wt-tab {
    display: inline-flex;
    align-items: center;
    border-right: 1px solid var(--border);
    border-bottom: 2px solid transparent;
    max-width: 180px;
    flex: none;
    padding-right: 4px;
  }
  .wt-tab.active {
    background: var(--term-bg);
    border-bottom-color: var(--accent);
  }
  .wt-tab-btn {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 100%;
    padding: 0 6px 0 10px;
    font-size: 0.8571rem;
    color: var(--muted);
    min-width: 0;
  }
  .wt-tab.active .wt-tab-btn {
    color: var(--text);
  }
  .wt-tab-label {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    max-width: 120px;
  }
  .tab-fwd {
    font-size: 0.7143rem;
    padding: 0 5px;
  }
  .wt-tab-x {
    display: grid;
    place-items: center;
    color: var(--muted);
    width: 20px;
    height: 20px;
    border-radius: var(--radius-xs);
    flex: none;
  }
  .wt-tab-x:hover,
  .wt-tab-x:focus-visible {
    color: var(--text);
    background: var(--surface-2);
  }
  .wt-mode-btn {
    height: 22px;
    padding: 0 8px;
    font-size: 0.7857rem;
    border-radius: var(--radius-xs);
    border: 1px solid var(--border-strong);
    color: var(--text-2);
    white-space: nowrap;
    flex: none;
  }
  .wt-mode-btn:hover,
  .wt-mode-btn.active {
    background: var(--surface-2);
    color: var(--text);
  }
  .wt-mode-btn.reconnect {
    color: var(--accent);
    border-color: var(--accent-border);
    background: var(--surface-2);
  }
  .wt-stage {
    flex: 1;
    min-height: 0;
    position: relative;
    background: var(--term-bg);
    overflow: hidden;
  }
  .wt-pane {
    position: absolute;
    inset: 0;
    display: flex;
    flex-direction: column;
  }
  .wt-subpane {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
  }
  .wt-pane.hidden,
  .wt-subpane.hidden {
    display: none;
  }
  .wt-cmd-out {
    margin: 0;
    padding: var(--panel-pad);
    height: 100%;
    overflow: auto;
    font-family: var(--font-mono);
    font-size: 0.9286rem;
    color: var(--term-text);
    white-space: pre-wrap;
  }
  .wt-quickbar {
    flex: none;
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 8px 10px;
    background: var(--bg);
    border-top: 1px solid var(--border);
  }
  .wt-chips {
    display: flex;
    gap: 4px;
    flex-wrap: nowrap;
    overflow-x: auto;
  }
  .wt-chip {
    height: 22px;
    padding: 0 8px;
    display: inline-flex;
    align-items: center;
    border-radius: var(--radius-xs);
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text-2);
    font-size: 0.7857rem;
    white-space: nowrap;
    flex: none;
  }
  .wt-chip:hover:not(:disabled) {
    background: var(--surface-2);
    color: var(--text);
  }
  .wt-chip:disabled {
    opacity: 0.45;
    cursor: not-allowed;
  }
  .wt-send {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .wt-send-in {
    height: var(--input-h-sm);
    font-size: 0.8571rem;
  }
</style>
