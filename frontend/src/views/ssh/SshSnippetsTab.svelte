<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiSelect } from '../../components/ui';
  import type { Snippet, SSHHost } from '../../lib/types';
  import { envGuardItems } from './sshDrawerHelpers';

  interface Props {
    activeHost: SSHHost | null;
    snippets: Snippet[];
    snipName: string;
    snipCmd: string;
    snipEnvGuard: string;
    onSnipNameChange: (v: string) => void;
    onSnipCmdChange: (v: string) => void;
    onSnipEnvGuardChange: (v: string) => void;
    onSaveSnippet: () => void;
    onRunSnippet: (cmd: string, snip: Snippet) => void;
    onDeleteSnippet: (snip: Snippet) => void;
  }

  let {
    activeHost,
    snippets,
    snipName,
    snipCmd,
    snipEnvGuard,
    onSnipNameChange,
    onSnipCmdChange,
    onSnipEnvGuardChange,
    onSaveSnippet,
    onRunSnippet,
    onDeleteSnippet,
  }: Props = $props();

  function handleSnippetSubmit(e: SubmitEvent) {
    e.preventDefault();
    if (!snipName.trim() || !snipCmd.trim()) return;
    onSaveSnippet();
  }
</script>

<div class="wt-drawer-body">
  <form class="drawer-form" onsubmit={handleSnippetSubmit}>
    <input
      class="ui-input drawer-in"
      type="text"
      aria-label="Snippet name"
      placeholder="Snippet name"
      value={snipName}
      oninput={(e) => onSnipNameChange((e.currentTarget as HTMLInputElement).value)}
    />
    <input
      class="ui-input mono drawer-in"
      type="text"
      spellcheck="false"
      aria-label="Snippet command"
      placeholder="Command"
      value={snipCmd}
      oninput={(e) => onSnipCmdChange((e.currentTarget as HTMLInputElement).value)}
    />
    <UiSelect
      compact
      fullWidth
      ariaLabel="Production safety guard"
      items={envGuardItems}
      value={snipEnvGuard}
      onValueChange={onSnipEnvGuardChange}
    />
    <UiButton size="sm" variant="primary" type="submit" disabled={!snipName.trim() || !snipCmd.trim()}>
      Add snippet
    </UiButton>
  </form>

  <div class="sftp-list">
    {#if snippets.length === 0}
      <div class="drawer-empty">No snippets saved yet.</div>
    {:else}
      {#each snippets as s (s.id)}
        <div class="list-row drawer-item">
          <div class="list-row-main">
            <div class="tun-head">
              <strong class="truncate">{s.name}</strong>
              {#if s.envGuard === 'confirm-prod'}
                <span class="env-pill warn">prod-guard</span>
              {/if}
            </div>
            <div class="mono muted item-sub truncate">{s.command}</div>
          </div>
          <div class="row-hover-actions">
            <button
              class="btn-icon sm"
              type="button"
              title="Run snippet"
              aria-label="Run {s.name}"
              disabled={!activeHost}
              onclick={() => onRunSnippet(s.command, s)}
            >
              <Icon name="play" size={12} />
            </button>
            <button
              class="btn-icon sm danger"
              type="button"
              title="Delete snippet"
              aria-label="Delete {s.name}"
              onclick={() => onDeleteSnippet(s)}
            >
              <Icon name="trash" size={12} />
            </button>
          </div>
        </div>
      {/each}
    {/if}
  </div>
</div>

<style>
  .wt-drawer-body {
    flex: 1;
    padding: var(--panel-pad);
    display: flex;
    flex-direction: column;
    gap: var(--control-gap);
    min-height: 0;
    overflow-y: auto;
  }
  .drawer-form {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .drawer-in {
    height: var(--input-h-sm);
    padding: 0 8px;
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
  }
  .tun-head {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 0.8571rem;
    min-width: 0;
  }
  .item-sub {
    font-size: 0.7857rem;
  }
  .env-pill {
    font-family: var(--font-mono);
    font-size: 0.7857rem;
    padding: 0 4px;
    border-radius: var(--radius-xs);
    text-transform: uppercase;
    margin-left: auto;
    flex: none;
  }
  .env-pill.warn {
    background: var(--accent-bg);
    color: var(--accent);
  }
  .drawer-empty {
    font-size: 0.8571rem;
    color: var(--muted);
    padding: 8px 4px;
  }
  .sftp-list {
    flex: 1;
    display: flex;
    flex-direction: column;
    min-height: 0;
    overflow-y: auto;
  }
  .drawer-item {
    padding: 8px 6px;
  }
</style>
