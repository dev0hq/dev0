<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiDropdownMenu, UiStatusDot, UiToolbar, type UiMenuItem } from '../../components/ui';
  import type { DNSStatus } from '../../lib/types';

  interface Props {
    sitesCount: number;
    tld: string;
    dnsStatus: DNSStatus;
    toolbarMenuItems: UiMenuItem[];
    onSyncAllVhosts: () => void;
    onOpenQuickApp: () => void;
  }

  let { sitesCount, tld, dnsStatus, toolbarMenuItems, onSyncAllVhosts, onOpenQuickApp }: Props = $props();
</script>

<UiToolbar title="Sites">
  {#snippet meta()}
    <span class="meta-item mono">{sitesCount} site{sitesCount === 1 ? '' : 's'}</span>
    <span class="meta-item mono">.{tld}</span>
    <span class="meta-item">
      <UiStatusDot
        tone={dnsStatus.running ? 'ok' : 'idle'}
        label={dnsStatus.running ? `DNS :${dnsStatus.port}` : 'DNS off'}
        title={dnsStatus.running
          ? `Loopback DNS active on ${dnsStatus.listenAddr} (*.${dnsStatus.tld})`
          : 'Loopback DNS inactive (configure in Settings)'}
        mono={true}
      />
    </span>
  {/snippet}

  {#snippet actions()}
    <button class="btn btn-sm" type="button" onclick={onSyncAllVhosts}>Sync vhosts</button>
    <button class="btn btn-sm btn-primary" type="button" onclick={onOpenQuickApp}>
      <Icon name="plus" size={13} />
      <span>Quick App</span>
    </button>
    <UiDropdownMenu
      triggerClass="btn-icon"
      triggerIcon="more-horizontal"
      triggerIconSize={15}
      align="end"
      ariaLabel="More site actions"
      items={toolbarMenuItems}
    />
  {/snippet}
</UiToolbar>

<style>
  .meta-item {
    display: inline-flex;
    align-items: center;
    font-size: 0.8571rem;
    color: var(--text-2);
    white-space: nowrap;
  }
</style>
