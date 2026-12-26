<script lang="ts">
  import {
    UiButton,
    UiDropdownMenu,
    UiSelect,
    UiTabs,
    UiToolbar,
    type UiMenuItem,
    type UiSelectItem,
    type UiTabItem,
  } from '../../components/ui';
  import type { HttpTopMode } from './httpHelpers';

  interface Props {
    modeTabs: UiTabItem[];
    activeMode: HttpTopMode;
    envItems: UiSelectItem[];
    activeEnvId: string;
    clientMenuItems: UiMenuItem[];
    whPort: number;
    whRunning: boolean;
    whBusy: boolean;
    whMenuItems: UiMenuItem[];
    onModeChange: (mode: HttpTopMode) => void;
    onEnvChange: (id: string) => void;
    onWhPortChange: (port: number) => void;
    onToggleWH: () => void;
    onRefreshWH: () => void;
  }

  let {
    modeTabs,
    activeMode,
    envItems,
    activeEnvId,
    clientMenuItems,
    whPort,
    whRunning,
    whBusy,
    whMenuItems,
    onModeChange,
    onEnvChange,
    onWhPortChange,
    onToggleWH,
    onRefreshWH,
  }: Props = $props();
</script>

<UiToolbar title="HTTP">
  {#snippet center()}
    <UiTabs
      variant="segmented"
      size="sm"
      ariaLabel="HTTP workspace mode"
      items={modeTabs}
      value={activeMode}
      onValueChange={(v) => onModeChange(v as HttpTopMode)}
    />
  {/snippet}
  {#snippet actions()}
    {#if activeMode === 'client'}
      <UiSelect
        compact
        ariaLabel="Active environment"
        items={envItems}
        value={activeEnvId}
        onValueChange={onEnvChange}
        className="env-select"
      />
      <UiDropdownMenu
        triggerClass="btn-icon sm"
        triggerIcon="more-horizontal"
        triggerIconSize={14}
        align="end"
        ariaLabel="HTTP client actions"
        items={clientMenuItems}
      />
    {:else if activeMode === 'webhooks'}
      <input
        class="ui-input mono port-in"
        type="number"
        min="1"
        max="65535"
        aria-label="Webhook listener port"
        value={whPort}
        oninput={(e) => onWhPortChange(Number((e.currentTarget as HTMLInputElement).value))}
        disabled={whRunning || whBusy}
      />
      <UiButton
        size="sm"
        variant={whRunning ? 'default' : 'primary'}
        icon={whRunning ? 'stop' : 'play'}
        disabled={whBusy}
        onclick={onToggleWH}
      >
        {whRunning ? 'Stop' : 'Listen'}
      </UiButton>
      <UiButton
        variant="icon"
        size="sm"
        icon="refresh"
        disabled={whBusy}
        title="Refresh webhooks"
        ariaLabel="Refresh webhooks"
        onclick={onRefreshWH}
      />
      <UiDropdownMenu
        triggerClass="btn-icon sm"
        triggerIcon="more-horizontal"
        triggerIconSize={14}
        align="end"
        ariaLabel="Webhook actions"
        items={whMenuItems}
      />
    {/if}
  {/snippet}
</UiToolbar>

<style>
  :global(.env-select) {
    min-width: 110px;
    max-width: 170px;
  }
  .port-in {
    width: 74px;
    height: var(--input-h-sm);
    padding: 0 8px;
    font-size: 0.8571rem;
  }
</style>
