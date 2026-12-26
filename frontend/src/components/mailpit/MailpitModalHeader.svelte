<script lang="ts">
  import { UiButton, UiDropdownMenu, type UiMenuItem } from '../ui';

  interface Props {
    isLoopback: boolean;
    totalCount: number;
    unreadCount: number;
    autoPoll: boolean;
    busy: boolean;
    canAudit: boolean;
    inboxMenuItems: UiMenuItem[];
    onAudit: () => void;
    onRefresh: () => void;
    onClose: () => void;
  }

  let {
    isLoopback,
    totalCount,
    unreadCount,
    autoPoll,
    busy,
    canAudit,
    inboxMenuItems,
    onAudit,
    onRefresh,
    onClose,
  }: Props = $props();
</script>

<div class="mhead">
  <div class="head-left">
    <strong class="modal-title">Mailpit inbox</strong>
    <span class="mono muted port-label">{isLoopback ? '127.0.0.1:8025' : 'Remote Mailpit'}</span>
    {#if totalCount > 0}
      <span class="badge off">{unreadCount} unread / {totalCount}</span>
    {/if}
    {#if autoPoll}
      <span class="mono text-ok poll-label">Live refresh on</span>
    {/if}
  </div>
  <div class="row-gap-sm">
    {#if canAudit}
      <UiButton size="sm" variant="ghost" onclick={onAudit}>Audit HTML</UiButton>
    {/if}
    <UiButton
      variant="icon"
      size="sm"
      icon="refresh"
      disabled={busy}
      title={busy ? 'Refreshing…' : 'Refresh inbox'}
      ariaLabel="Refresh inbox"
      onclick={onRefresh}
    />
    <UiDropdownMenu
      triggerClass="btn-icon sm"
      triggerIcon="more-horizontal"
      triggerIconSize={14}
      align="end"
      ariaLabel="Inbox actions"
      title="Inbox actions"
      items={inboxMenuItems}
    />
    <UiButton variant="icon" size="sm" icon="close" title="Close" ariaLabel="Close Mailpit inbox" onclick={onClose} />
  </div>
</div>

<style>
  .mhead {
    display: flex;
    justify-content: space-between;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    padding: 10px 14px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
  }
  .modal-title {
    font-family: var(--font-display);
    font-size: 1.0714rem;
    font-weight: 700;
    letter-spacing: -0.02em;
  }
  .head-left {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .port-label,
  .poll-label {
    font-size: 0.7857rem;
  }
</style>
