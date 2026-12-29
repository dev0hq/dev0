<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiStatusDot } from '../../components/ui';
  import { dotTone, type TerminalTab } from './terminalHelpers';

  interface Props {
    tabs: TerminalTab[];
    activeTabId: string;
    hasActiveTab: boolean;
    renamingTabId: string;
    renameDraft: string;
    shellLabel: (id: string) => string;
    onSelectTab: (id: string) => void;
    onStartRename: (tab: TerminalTab) => void;
    onCommitRename: () => void;
    onCancelRename: () => void;
    onCloseTab: (id: string) => void;
    onDuplicateActive: () => void;
    onCreateTab: () => void;
    onTabKeydown: (e: KeyboardEvent, idx: number) => void;
  }

  let {
    tabs,
    activeTabId,
    hasActiveTab,
    renamingTabId,
    renameDraft = $bindable(),
    shellLabel,
    onSelectTab,
    onStartRename,
    onCommitRename,
    onCancelRename,
    onCloseTab,
    onDuplicateActive,
    onCreateTab,
    onTabKeydown,
  }: Props = $props();
  function tabStatusLabel(tab: TerminalTab): string {
    if (tab.status !== 'connected') return tab.status;
    if (tab.commandState === 'running') return 'Running command';
    if (tab.commandState === 'err') return `Last command exited ${tab.lastExitCode ?? 'non-zero'}`;
    return 'Connected';
  }
</script>

<div class="term-tabbar">
  <div class="term-tabs" role="tablist" aria-label="Local terminal tabs">
    {#each tabs as tab, idx (tab.id)}
      <div class={['term-tab-wrap', { active: Boolean(tab.id === activeTabId) }]}>
        {#if renamingTabId === tab.id}
          <input
            id="term-rename-{tab.id}"
            class="tab-rename-in"
            type="text"
            aria-label="Rename terminal tab"
            bind:value={renameDraft}
            onblur={onCommitRename}
            onkeydown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault();
                onCommitRename();
              } else if (e.key === 'Escape') {
                e.preventDefault();
                onCancelRename();
              }
            }}
          />
        {:else}
          <button
            id="term-tab-{tab.id}"
            class="term-tab-btn"
            type="button"
            role="tab"
            tabindex={tab.id === activeTabId ? 0 : -1}
            aria-selected={tab.id === activeTabId}
            aria-controls="term-panel-{tab.id}"
            title="{tab.title} — {shellLabel(tab.shell)}{tab.cwd ? ` (${tab.cwd})` : ''} — {tabStatusLabel(tab)}"
            onclick={() => onSelectTab(tab.id)}
            ondblclick={() => onStartRename(tab)}
            onmousedown={(e) => {
              if (e.button === 1) e.preventDefault();
            }}
            onauxclick={(e) => {
              if (e.button === 1) onCloseTab(tab.id);
            }}
            onkeydown={(e) => onTabKeydown(e, idx)}
          >
            <UiStatusDot tone={dotTone(tab)} title={tabStatusLabel(tab)} />
            <span class="tab-title">{tab.title}</span>
            {#if tab.commandState === 'running'}
              <span class="tab-cmd-tag mono" title="Command running">run</span>
            {:else if tab.commandState === 'err' && tab.lastExitCode !== null && tab.lastExitCode !== undefined}
              <span class="tab-cmd-tag err mono" title="Last exit code {tab.lastExitCode}">{tab.lastExitCode}</span>
            {/if}
          </button>
        {/if}
        <button class="term-tab-x" type="button" aria-label="Close {tab.title}" onclick={() => onCloseTab(tab.id)}>
          <Icon name="close" size={12} />
        </button>
      </div>
    {/each}
  </div>
  <div class="term-tab-acts">
    <UiButton
      variant="icon"
      size="sm"
      icon="copy"
      ariaLabel="Duplicate active terminal tab"
      title="Duplicate active tab"
      disabled={!hasActiveTab}
      onclick={onDuplicateActive}
    />
    <UiButton
      variant="icon"
      size="sm"
      icon="plus"
      ariaLabel="New terminal tab"
      title="New terminal tab (Ctrl+Shift+T)"
      onclick={onCreateTab}
    />
  </div>
</div>

<style>
  .term-tabbar {
    height: 34px;
    flex: none;
    display: flex;
    align-items: center;
    justify-content: space-between;
    background: var(--bg);
    border-bottom: 1px solid var(--border);
    padding-right: 6px;
    gap: 6px;
  }
  .term-tabs {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: stretch;
    overflow-x: auto;
    height: 100%;
  }
  .term-tab-wrap {
    display: inline-flex;
    align-items: center;
    border-right: 1px solid var(--border);
    max-width: 196px;
    flex: none;
    padding-right: 4px;
    border-bottom: 2px solid transparent;
  }
  .term-tab-wrap.active {
    background: var(--term-bg);
    border-bottom-color: var(--accent);
  }
  .term-tab-btn {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 100%;
    padding: 0 6px 0 10px;
    font-size: 0.8571rem;
    color: var(--muted);
    min-width: 0;
  }
  .term-tab-wrap.active .term-tab-btn {
    color: var(--text);
  }
  .tab-title {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    max-width: 128px;
  }
  .tab-cmd-tag {
    font-size: 0.7143rem;
    padding: 0 4px;
    border-radius: var(--radius-xs);
    background: var(--surface-2);
    color: var(--text-2);
    flex: none;
  }
  .tab-cmd-tag.err {
    background: var(--red-bg);
    color: var(--red);
  }
  .tab-rename-in {
    width: 124px;
    height: 22px;
    margin: 0 4px 0 6px;
    padding: 0 6px;
    font-size: 0.8571rem;
    border-radius: var(--radius-xs);
    border: 1px solid var(--accent);
    background: var(--bg-deep);
    color: var(--text);
  }
  .term-tab-x {
    display: grid;
    place-items: center;
    color: var(--muted);
    width: 20px;
    height: 20px;
    border-radius: var(--radius-xs);
    flex: none;
  }
  .term-tab-x:hover,
  .term-tab-x:focus-visible {
    color: var(--text);
    background: var(--surface-2);
  }
  .term-tab-acts {
    display: inline-flex;
    align-items: center;
    gap: 2px;
    flex: none;
  }
</style>
