<script lang="ts">
  import {
    UiButton,
    UiDropdownMenu,
    UiSelect,
    UiTabs,
    UiToolbar,
    type UiMenuItem,
    type UiSelectItem,
  } from '../../components/ui';
  import { MODE_ITEMS } from './terminalHelpers';

  interface Props {
    mode: 'interactive' | 'runner';
    splitMode: 'none' | 'horizontal' | 'vertical';
    currentWorkDir: string;
    currentShell: string;
    workDirItems: UiSelectItem[];
    shellItems: UiSelectItem[];
    command: string;
    running: boolean;
    overflowItems: UiMenuItem[];
    onWorkDirChange: (next: string) => void;
    onShellChange: (next: string) => void;
    onModeChange: (next: 'interactive' | 'runner') => void;
    onToggleSplit: (dir: 'horizontal' | 'vertical') => void;
    onCommandKeydown: (e: KeyboardEvent) => void;
    onRunCommand: () => void;
  }

  let {
    mode,
    splitMode,
    currentWorkDir,
    currentShell,
    workDirItems,
    shellItems,
    command = $bindable(),
    running,
    overflowItems,
    onWorkDirChange,
    onShellChange,
    onModeChange,
    onToggleSplit,
    onCommandKeydown,
    onRunCommand,
  }: Props = $props();
</script>

<UiToolbar title="Terminal">
  {#snippet center()}
    <div class="term-bar-center">
      <UiSelect
        compact
        mono
        maxWidth="200px"
        ariaLabel="Working directory"
        items={workDirItems}
        value={currentWorkDir}
        onValueChange={onWorkDirChange}
      />
      {#if mode === 'interactive'}
        <UiSelect
          compact
          maxWidth="148px"
          ariaLabel="Shell executable"
          items={shellItems}
          value={currentShell}
          onValueChange={onShellChange}
        />
      {:else}
        <input
          class="ui-input runner-cmd mono flex-1"
          type="text"
          aria-label="Command to execute"
          placeholder="Command (e.g. git status, php -v)"
          bind:value={command}
          onkeydown={onCommandKeydown}
        />
        <UiButton
          variant="primary"
          size="sm"
          icon="play"
          loading={running}
          disabled={running || !command.trim()}
          onclick={onRunCommand}
        >
          {running ? 'Running…' : 'Run'}
        </UiButton>
      {/if}
    </div>
  {/snippet}

  {#snippet actions()}
    <UiTabs
      variant="segmented"
      size="sm"
      ariaLabel="Terminal mode"
      items={MODE_ITEMS}
      value={mode}
      onValueChange={(next) => onModeChange(next as 'interactive' | 'runner')}
    />
    {#if mode === 'interactive'}
      <button
        class={['btn-icon', { active: Boolean(splitMode === 'horizontal') }]}
        type="button"
        title="Split right (Ctrl+Shift+\)"
        aria-label="Split right"
        aria-pressed={splitMode === 'horizontal'}
        onclick={() => onToggleSplit('horizontal')}
      >
        <svg
          width="14"
          height="14"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="1.75"
          aria-hidden="true"
        >
          <rect x="3" y="4" width="18" height="16" rx="2" />
          <line x1="12" y1="4" x2="12" y2="20" />
        </svg>
      </button>
      <button
        class={['btn-icon', { active: Boolean(splitMode === 'vertical') }]}
        type="button"
        title="Split down"
        aria-label="Split down"
        aria-pressed={splitMode === 'vertical'}
        onclick={() => onToggleSplit('vertical')}
      >
        <svg
          width="14"
          height="14"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="1.75"
          aria-hidden="true"
        >
          <rect x="3" y="4" width="18" height="16" rx="2" />
          <line x1="3" y1="12" x2="21" y2="12" />
        </svg>
      </button>
    {/if}
    <UiDropdownMenu
      triggerClass="btn-icon"
      triggerIcon="more-horizontal"
      triggerIconSize={15}
      align="end"
      ariaLabel="More terminal actions"
      items={overflowItems}
    />
  {/snippet}
</UiToolbar>

<style>
  .term-bar-center {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
    flex: 1;
  }
  .runner-cmd {
    height: var(--input-h-sm);
    min-width: 140px;
    font-size: 0.8571rem;
  }
</style>
