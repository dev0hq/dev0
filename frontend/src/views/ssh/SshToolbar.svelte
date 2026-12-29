<script lang="ts">
  import { UiButton, UiDropdownMenu, UiStatusDot, UiToolbar, type UiMenuItem } from '../../components/ui';
  import type { SSHHost } from '../../lib/types';
  import { connDotTone, envBadgeClass, envShort } from './sshHelpers';

  interface Props {
    showSidebar: boolean;
    activeHost: SSHHost | null;
    activeConn: string;
    toolbarMenuItems: UiMenuItem[];
    drawerTab: 'none' | 'sftp' | 'tunnels' | 'snippets';
    tunnelsCount: number;
    snippetsCount: number;
    loadError: string;
    hostKeyChangedMsg: string;
    onToggleSidebar: () => void;
    onNewHost: () => void;
    onToggleDrawer: (kind: 'sftp' | 'tunnels' | 'snippets') => void;
    onRetry: () => void;
    onDismissHostKey: () => void;
    onOpenSafetySettings?: () => void;
  }

  let {
    showSidebar,
    activeHost,
    activeConn,
    toolbarMenuItems,
    drawerTab,
    tunnelsCount,
    snippetsCount,
    loadError,
    hostKeyChangedMsg,
    onToggleSidebar,
    onNewHost,
    onToggleDrawer,
    onRetry,
    onDismissHostKey,
    onOpenSafetySettings,
  }: Props = $props();
</script>

<UiToolbar title="SSH">
  {#snippet meta()}
    <div class="ssh-meta">
      <UiButton
        variant="icon"
        size="sm"
        icon="panel-left"
        active={showSidebar}
        ariaPressed={showSidebar}
        ariaLabel="Toggle sessions sidebar"
        title="Sessions"
        onclick={onToggleSidebar}
      />
      {#if activeHost}
        <UiStatusDot tone={connDotTone(activeConn)} title={activeConn} />
        <span class="mono truncate">{activeHost.username}@{activeHost.host}:{activeHost.port}</span>
        <span class="badge {envBadgeClass(activeHost.env)}">{envShort(activeHost.env)}</span>
        {#if activeHost.forwardAgent}
          <span class="badge warn" title="SSH agent forwarding is enabled for this host">Agent fwd</span>
        {/if}
      {/if}
    </div>
  {/snippet}

  {#snippet actions()}
    <div class="ssh-seg" role="group" aria-label="SSH inspector panels">
      <button
        class={['ssh-seg-btn', { active: Boolean(drawerTab === 'sftp') }]}
        type="button"
        aria-pressed={drawerTab === 'sftp'}
        onclick={() => onToggleDrawer('sftp')}
      >
        SFTP
      </button>
      <button
        class={['ssh-seg-btn', { active: Boolean(drawerTab === 'tunnels') }]}
        type="button"
        aria-pressed={drawerTab === 'tunnels'}
        onclick={() => onToggleDrawer('tunnels')}
      >
        Tunnels{#if tunnelsCount > 0}&nbsp;({tunnelsCount}){/if}
      </button>
      <button
        class={['ssh-seg-btn', { active: Boolean(drawerTab === 'snippets') }]}
        type="button"
        aria-pressed={drawerTab === 'snippets'}
        onclick={() => onToggleDrawer('snippets')}
      >
        Snippets{#if snippetsCount > 0}&nbsp;({snippetsCount}){/if}
      </button>
    </div>
    <UiButton variant="primary" size="sm" icon="plus" onclick={onNewHost}>New Host</UiButton>
    <UiDropdownMenu
      align="end"
      triggerClass="btn-icon sm"
      triggerIcon="more-horizontal"
      triggerIconSize={14}
      ariaLabel="More SSH actions"
      items={toolbarMenuItems}
    />
  {/snippet}
</UiToolbar>

{#if loadError}
  <div class="inline-banner err" role="alert">
    <span class="truncate">Could not load SSH data: {loadError}</span>
    <UiButton size="sm" variant="ghost" onclick={onRetry}>Retry</UiButton>
  </div>
{/if}

{#if hostKeyChangedMsg}
  <div class="inline-banner warn" role="alert">
    <span class="truncate">
      <strong>HOST KEY CHANGED:</strong>
      {hostKeyChangedMsg} Verify the change out-of-band before removing the old key.
    </span>
    <div class="row-gap-sm banner-acts">
      {#if onOpenSafetySettings}
        <UiButton size="sm" variant="ghost" onclick={onOpenSafetySettings}>Settings → Safety</UiButton>
      {/if}
      <UiButton size="sm" variant="ghost" onclick={onDismissHostKey}>Dismiss</UiButton>
    </div>
  </div>
{/if}

<style>
  .ssh-meta {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  .ssh-seg {
    display: inline-flex;
    align-items: center;
    gap: 2px;
    padding: 2px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
  }
  .ssh-seg-btn {
    height: 22px;
    padding: 0 8px;
    border-radius: var(--radius-xs);
    font-size: 0.7857rem;
    font-weight: 400;
    color: var(--muted);
    background: transparent;
    white-space: nowrap;
  }
  .ssh-seg-btn:hover,
  .ssh-seg-btn:focus-visible {
    color: var(--text);
  }
  .ssh-seg-btn:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: -1px;
  }
  .ssh-seg-btn.active {
    background: var(--surface-2);
    color: var(--text);
    font-weight: 600;
  }
  .banner-acts {
    flex: none;
  }
</style>
