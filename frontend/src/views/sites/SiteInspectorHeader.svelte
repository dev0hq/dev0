<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiDropdownMenu, UiSelect, UiStatusDot, type UiMenuItem } from '../../components/ui';
  import type { EditorInfo, Site } from '../../lib/types';

  interface Props {
    selected: Site;
    foundEditors: EditorInfo[];
    resolvedEditor: EditorInfo | null;
    pickedEditorId: string;
    siteMenuItems: (site: Site) => UiMenuItem[];
    onOpenSelectedSite: () => void;
    onOpenShell: () => void;
    onOpenEditor: (id?: string) => void;
    onPickedEditorChange: (id: string) => void;
    onOpenWorktreeDialog: () => void;
    onJumpTerminal?: (path: string) => void;
  }

  let {
    selected,
    foundEditors,
    resolvedEditor,
    pickedEditorId,
    siteMenuItems,
    onOpenSelectedSite,
    onOpenShell,
    onOpenEditor,
    onPickedEditorChange,
    onOpenWorktreeDialog,
    onJumpTerminal,
  }: Props = $props();

  const siteUrl = $derived(`${selected.tlsEnabled ? 'https' : 'http'}://${selected.domain}`);
</script>

<div class="site-head">
  <div class="site-head-left min-w-0">
    <strong class="mono truncate site-domain" title={selected.path}>{selected.domain}</strong>
    <span class="tls-pill" title={selected.tlsEnabled ? 'HTTPS enabled' : 'HTTP only'}>
      <UiStatusDot tone={selected.tlsEnabled ? 'ok' : 'idle'} />
      <span class={['mono tls-label', { 'is-https': Boolean(selected.tlsEnabled) }]}>
        {selected.tlsEnabled ? 'HTTPS' : 'HTTP'}
      </span>
    </span>
    {#if selected.git.isRepo}
      <UiStatusDot
        tone={selected.git.dirty > 0 ? 'warn' : 'ok'}
        label={selected.git.dirty > 0 ? `${selected.git.branch} +${selected.git.dirty}` : selected.git.branch}
        title="{selected.git.branch} ({selected.git.summary})"
        mono={true}
      />
    {/if}
  </div>

  <div class="site-head-actions">
    <button
      class="btn btn-sm btn-primary"
      type="button"
      title="Open in browser ({siteUrl}) [o]"
      aria-label="Open {siteUrl} in browser"
      onclick={onOpenSelectedSite}
    >
      <Icon name="external" size={13} />
      <span>Open</span>
    </button>

    <div class="ed-split">
      <button
        class="btn btn-sm btn-ghost"
        type="button"
        title="Open in {resolvedEditor?.name ?? 'Editor'} [e]"
        onclick={() => onOpenEditor()}
      >
        <Icon name="code" size={13} />
        <span>{resolvedEditor?.name ?? 'Editor'}</span>
      </button>
      {#if foundEditors.length > 1}
        <UiSelect
          compact={true}
          align="end"
          maxWidth="112px"
          ariaLabel="Choose editor"
          value={pickedEditorId || resolvedEditor?.id || ''}
          items={foundEditors.map((ed) => ({ value: ed.id, label: ed.name }))}
          onValueChange={(next) => {
            onPickedEditorChange(next);
            onOpenEditor(next);
          }}
        />
      {/if}
    </div>

    {#if selected.git.isRepo}
      <button
        class="btn btn-sm btn-ghost"
        type="button"
        title="Launch ephemeral branch worktree stack for {selected.domain}"
        onclick={onOpenWorktreeDialog}
      >
        <Icon name="layers" size={13} />
        <span>Worktree</span>
      </button>
    {/if}

    <button
      class="btn btn-sm btn-ghost"
      type="button"
      title="Open Terminal at {selected.path}"
      onclick={() => (onJumpTerminal ? onJumpTerminal(selected.path) : onOpenShell())}
    >
      <Icon name="terminal" size={13} />
      <span>Terminal</span>
    </button>

    <UiDropdownMenu
      triggerClass="btn-icon"
      triggerIcon="more-horizontal"
      triggerIconSize={14}
      align="end"
      ariaLabel="Actions for {selected.domain}"
      items={siteMenuItems(selected)}
    />
  </div>
</div>

<style>
  .site-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    min-height: 38px;
    padding: 0 14px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
    min-width: 0;
  }
  .site-head-left {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .site-domain {
    font-size: 0.9286rem;
    color: var(--text);
  }
  .tls-pill {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    flex: none;
  }
  .tls-label {
    font-size: 0.7143rem;
    color: var(--muted);
  }
  .tls-label.is-https {
    color: var(--text-2);
  }
  .site-head-actions {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    flex: none;
  }
  .ed-split {
    display: inline-flex;
    align-items: center;
    gap: 2px;
  }
</style>
