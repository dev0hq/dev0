<script lang="ts">
  import type { ComponentProps } from 'svelte';
  import {
    UiButton,
    UiDropdownMenu,
    UiMetaRow,
    UiSafeModeBadge,
    UiStatusDot,
    UiToolbar,
    type UiMenuItem,
  } from '../../components/ui';
  import type { DBConnection } from '../../lib/types';

  interface Props {
    active: DBConnection | null;
    activeEnvTone: ComponentProps<typeof UiStatusDot>['tone'];
    activeSshMeta: string | null;
    safeModeDefault: boolean;
    savedQueriesOpen: boolean;
    historyOpen: boolean;
    runningId: string;
    hasSql: boolean;
    menuItems: UiMenuItem[];
    onOpenQuickJump: () => void;
    onToggleSavedQueries: () => void;
    onToggleHistory: () => void;
    onCancelQuery: () => void;
    onRunQuery: () => void;
  }

  let {
    active,
    activeEnvTone,
    activeSshMeta,
    safeModeDefault,
    savedQueriesOpen,
    historyOpen,
    runningId,
    hasSql,
    menuItems,
    onOpenQuickJump,
    onToggleSavedQueries,
    onToggleHistory,
    onCancelQuery,
    onRunQuery,
  }: Props = $props();
</script>

<UiToolbar title="Database">
  {#snippet meta()}
    {#if active}
      <UiStatusDot tone={activeEnvTone} label={active.label} title={active.env} />
      <UiMetaRow
        mono
        items={[active.engine, active.engine === 'sqlite' ? null : `${active.host}:${active.port}`, activeSshMeta]}
      />
    {:else}
      <span class="muted">No connection</span>
    {/if}
    <UiSafeModeBadge enabled={safeModeDefault} />
  {/snippet}
  {#snippet actions()}
    <UiButton
      variant="icon"
      icon="search"
      title="Quick jump (Ctrl+P)"
      ariaLabel="Quick jump"
      onclick={onOpenQuickJump}
    />
    <UiButton
      variant="icon"
      icon="bookmark"
      active={savedQueriesOpen}
      title="Saved queries"
      ariaLabel="Saved queries"
      onclick={onToggleSavedQueries}
    />
    <UiButton
      variant="icon"
      icon="history"
      active={historyOpen}
      disabled={!active}
      title="Query history"
      ariaLabel="Query history"
      onclick={onToggleHistory}
    />
    {#if runningId}
      <UiButton size="sm" icon="stop" onclick={onCancelQuery}>Cancel</UiButton>
    {:else}
      <UiButton
        variant="primary"
        size="sm"
        icon="play"
        disabled={!active || !hasSql}
        title="Run query (Ctrl+Enter)"
        onclick={onRunQuery}
      >
        Run
      </UiButton>
    {/if}
    <UiDropdownMenu
      triggerClass="btn-icon"
      triggerIcon="more-horizontal"
      align="end"
      ariaLabel="Database actions"
      items={menuItems}
    />
  {/snippet}
</UiToolbar>
