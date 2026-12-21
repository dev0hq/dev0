<script lang="ts">
  import { UiButton, UiDropdownMenu, UiStatusDot, type UiMenuItem } from '../../components/ui';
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
    onEditHost: (host: SSHHost) => void;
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
    onEditHost,
    onToggleDrawer,
    onRetry,
    onDismissHostKey,
    onOpenSafetySettings,
  }: Props = $props();
</script>

<header class="wb-toolbar">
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
  <h1 class="wb-toolbar-title">SSH</h1>
  {#if activeHost}
    <span class="wb-toolbar-sep" aria-hidden="true"></span>
    <div class="wb-toolbar-meta ssh-conn">
      <UiStatusDot tone={connDotTone(activeConn)} title={activeConn} />
      <span class="mono truncate">{activeHost.username}@{activeHost.host}:{activeHost.port}</span>
      <span class="env-pill {envBadgeClass(activeHost.env)}">{envShort(activeHost.env)}</span>
    </div>
  {/if}
  <div class="wb-toolbar-spacer"></div>
  <div class="wb-toolbar-actions">
    <UiButton variant="primary" size="sm" icon="plus" onclick={onNewHost}>New Host</UiButton>
    {#if activeHost}
      <UiButton size="sm" variant="ghost" onclick={() => onEditHost(activeHost)}>Edit</UiButton>
    {/if}
    <UiDropdownMenu
      align="end"
      triggerClass="btn-icon sm"
      triggerIcon="more-horizontal"
      triggerIconSize={14}
      ariaLabel="More SSH actions"
      items={toolbarMenuItems}
    />
    <span class="wb-toolbar-sep" aria-hidden="true"></span>
    <button
      class="btn btn-sm btn-ghost drawer-toggle"
      class:active={drawerTab === 'sftp'}
      type="button"
      aria-pressed={drawerTab === 'sftp'}
      onclick={() => onToggleDrawer('sftp')}
    >
      SFTP
    </button>
    <button
      class="btn btn-sm btn-ghost drawer-toggle"
      class:active={drawerTab === 'tunnels'}
      type="button"
      aria-pressed={drawerTab === 'tunnels'}
      onclick={() => onToggleDrawer('tunnels')}
    >
      Tunnels{#if tunnelsCount > 0}&nbsp;({tunnelsCount}){/if}
    </button>
    <button
      class="btn btn-sm btn-ghost drawer-toggle"
      class:active={drawerTab === 'snippets'}
      type="button"
      aria-pressed={drawerTab === 'snippets'}
      onclick={() => onToggleDrawer('snippets')}
    >
      Snippets{#if snippetsCount > 0}&nbsp;({snippetsCount}){/if}
    </button>
  </div>
</header>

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
  .ssh-conn {
    gap: 6px;
  }
  .env-pill {
    font-family: var(--font-mono);
    font-size: 0.7857rem;
    font-weight: 600;
    text-transform: uppercase;
    padding: 0 4px;
    border-radius: var(--radius-xs);
    color: var(--muted);
    flex: none;
  }
  .env-pill.red {
    color: var(--red);
    background: var(--red-bg);
  }
  .env-pill.warn {
    color: var(--accent);
    background: var(--accent-bg);
  }
  .env-pill.ok {
    color: var(--teal);
    background: var(--teal-bg);
  }
  .drawer-toggle {
    position: relative;
  }
  .drawer-toggle.active {
    background: var(--surface-2);
    color: var(--text);
  }
  .drawer-toggle.active::after {
    content: '';
    position: absolute;
    left: 6px;
    right: 6px;
    bottom: 0;
    height: var(--indicator-w);
    background: var(--accent);
  }
  .banner-acts {
    flex: none;
  }
</style>
