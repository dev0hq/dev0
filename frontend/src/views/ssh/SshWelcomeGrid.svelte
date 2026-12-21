<script lang="ts">
  import { UiButton, UiStatusDot } from '../../components/ui';
  import type { SSHHost } from '../../lib/types';
  import { connTone } from './sshDrawerHelpers';

  interface Props {
    hosts: SSHHost[];
    connStateFor: (hostId: string) => string;
    envBadgeClass: (env: string) => string;
    envShort: (env: string) => string;
    onOpenSessionTab: (h: SSHHost, mode: 'pty' | 'cmd') => void;
    onOpenNewHostModal: () => void;
    onOpenEditHostModal: (h: SSHHost) => void;
  }

  let {
    hosts,
    connStateFor,
    envBadgeClass,
    envShort,
    onOpenSessionTab,
    onOpenNewHostModal,
    onOpenEditHostModal,
  }: Props = $props();

  const extraHostsCount = $derived(Math.max(0, hosts.length - 6));
</script>

<div class="wt-welcome">
  <div class="wt-welcome-title">Double-click a session on the left to connect</div>
  <div class="wt-welcome-sub">
    Right-click or click Edit on any host to update credentials, port, key path, folder, or bastion host.
  </div>
  {#if hosts.length > 0}
    <div class="wt-quick-grid">
      {#each hosts.slice(0, 6) as h (h.id)}
        {@const cardConn = connStateFor(h.id)}
        <div class="wt-card">
          <div class="wt-card-top">
            <UiStatusDot tone={connTone(cardConn)} title={cardConn} />
            <strong class="truncate">{h.label}</strong>
            <span class="env-pill card-env {envBadgeClass(h.env)}">{envShort(h.env)}</span>
          </div>
          <div class="mono muted card-sub truncate">{h.username}@{h.host}:{h.port}</div>
          <div class="row-gap-sm card-acts">
            <UiButton size="sm" variant="primary" onclick={() => onOpenSessionTab(h, 'pty')}>Connect</UiButton>
            <UiButton size="sm" variant="ghost" onclick={() => onOpenEditHostModal(h)}>Edit</UiButton>
          </div>
        </div>
      {/each}
    </div>
    {#if extraHostsCount > 0}
      <div class="wt-more-note">
        +{extraHostsCount} more host{extraHostsCount === 1 ? '' : 's'} in the Sessions sidebar.
      </div>
    {/if}
  {:else}
    <UiButton variant="primary" icon="plus" onclick={onOpenNewHostModal}>Create your first SSH host</UiButton>
  {/if}
</div>

<style>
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
  .card-env {
    margin-left: auto;
  }
  .card-sub {
    font-size: 0.8571rem;
  }
  .card-acts {
    margin-top: 6px;
  }
  .wt-welcome {
    height: 100%;
    padding: 20px;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 12px;
    color: var(--text-2);
    text-align: center;
    background: var(--bg-deep);
  }
  .wt-welcome-title {
    font-size: 1.1429rem;
    font-weight: 600;
    color: var(--text);
  }
  .wt-welcome-sub {
    font-size: 0.9286rem;
    color: var(--muted);
    max-width: 440px;
  }
  .wt-more-note {
    font-size: 0.8571rem;
    color: var(--muted);
  }
  .wt-quick-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(190px, 1fr));
    gap: var(--control-gap);
    width: min(640px, 100%);
    margin-top: 4px;
  }
  .wt-card {
    text-align: left;
    padding: var(--panel-pad);
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    background: var(--surface);
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .wt-card-top {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 0.9286rem;
    color: var(--text);
    min-width: 0;
  }
</style>
