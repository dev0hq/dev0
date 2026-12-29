<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiSelect } from '../../components/ui';
  import type { NodeVersion, PHPVersion, Site, SiteNodeVersion } from '../../lib/types';

  interface Props {
    selected: Site;
    phpVersions: PHPVersion[];
    nodeVersions: NodeVersion[];
    siteNodeVersion: SiteNodeVersion;
    configuredNodeVersion: string;
    aliases: string[];
    aliasesOpen: boolean;
    aliasesBusy: boolean;
    runtimeBusy: boolean;
    onToggleAliases: () => void;
    onSaveAliases: (next: string[]) => Promise<boolean>;
    onSetPHPVersion: (ver: string) => void;
    onSetNodeVersion: (ver: string) => void;
  }

  let {
    selected,
    phpVersions,
    nodeVersions,
    siteNodeVersion,
    configuredNodeVersion,
    aliases,
    aliasesOpen,
    aliasesBusy,
    runtimeBusy,
    onToggleAliases,
    onSaveAliases,
    onSetPHPVersion,
    onSetNodeVersion,
  }: Props = $props();

  let draftAlias = $state('');
  let aliasErr = $state('');

  const phpItems = $derived([
    { value: '', label: 'PHP: default' },
    ...phpVersions.map((v) => ({ value: v.version, label: `PHP ${v.version}` })),
  ]);

  const currentPHP = $derived(selected.manifest?.phpVersion?.trim() ?? '');

  const nodeDefaultLabel = $derived(
    siteNodeVersion.version ? `Node: ${siteNodeVersion.version} (${siteNodeVersion.source})` : 'Node: default',
  );

  const nodeItems = $derived([
    { value: '', label: nodeDefaultLabel },
    ...nodeVersions.map((v) => ({ value: v.version, label: `Node v${v.version}` })),
  ]);

  async function addAlias() {
    const clean = draftAlias.trim().toLowerCase();
    if (!clean) return;
    if (aliases.includes(clean)) {
      aliasErr = `${clean} is already added.`;
      return;
    }
    aliasErr = '';
    const ok = await onSaveAliases([...aliases, clean]);
    if (ok) {
      draftAlias = '';
    }
  }

  async function removeAlias(target: string) {
    aliasErr = '';
    await onSaveAliases(aliases.filter((a) => a !== target));
  }
</script>

<div class="site-meta-strip">
  <div class="meta-controls">
    {#if selected.runtime === 'php' && phpVersions.length > 0}
      <UiSelect
        compact={true}
        mono={true}
        maxWidth="136px"
        disabled={runtimeBusy}
        ariaLabel="Per-site PHP version"
        value={currentPHP}
        items={phpItems}
        onValueChange={onSetPHPVersion}
      />
    {/if}

    {#if nodeVersions.length > 0}
      <UiSelect
        compact={true}
        mono={true}
        maxWidth="168px"
        disabled={runtimeBusy}
        ariaLabel="Per-site Node.js version"
        value={configuredNodeVersion}
        items={nodeItems}
        onValueChange={onSetNodeVersion}
      />
    {/if}

    <div class="alias-summary">
      <button
        class={['btn btn-sm btn-ghost alias-toggle', { active: Boolean(aliasesOpen) }]}
        type="button"
        aria-expanded={aliasesOpen}
        onclick={onToggleAliases}
      >
        <Icon name="link" size={12} />
        <span>Aliases{aliases.length > 0 ? ` (${aliases.length})` : ''}</span>
      </button>
      {#if !aliasesOpen && aliases.length > 0}
        <div class="alias-pills">
          {#each aliases as alias (alias)}
            <span class="alias-pill mono" title={alias}>{alias}</span>
          {/each}
        </div>
      {/if}
    </div>
  </div>

  {#if aliasesOpen}
    <div class="alias-editor">
      <div class="alias-pills">
        {#if aliases.length === 0}
          <span class="muted alias-empty">No domain aliases configured.</span>
        {:else}
          {#each aliases as alias (alias)}
            <span class="alias-pill mono">
              <span>{alias}</span>
              <button
                class="alias-rm"
                type="button"
                disabled={aliasesBusy}
                aria-label="Remove alias {alias}"
                onclick={() => void removeAlias(alias)}
              >
                <Icon name="close" size={10} />
              </button>
            </span>
          {/each}
        {/if}
      </div>
      <form
        class="alias-form"
        onsubmit={(e) => {
          e.preventDefault();
          void addAlias();
        }}
      >
        <input
          class="ui-input mono alias-input"
          type="text"
          aria-label="Add site alias domain"
          placeholder="api.{selected.domain}"
          disabled={aliasesBusy}
          bind:value={draftAlias}
          onkeydown={(e) => {
            if (e.key === 'Escape') onToggleAliases();
          }}
        />
        <button class="btn btn-sm" type="submit" disabled={aliasesBusy || !draftAlias.trim()}>
          {aliasesBusy ? 'Saving…' : 'Add'}
        </button>
      </form>
      {#if aliasErr}
        <span class="alias-err" role="alert">{aliasErr}</span>
      {/if}
    </div>
  {/if}
</div>

<style>
  .site-meta-strip {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 6px 14px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
    min-width: 0;
  }
  .meta-controls {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    min-width: 0;
  }
  .alias-summary {
    display: inline-flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    min-width: 0;
  }
  .alias-toggle.active {
    background: var(--surface-2);
    color: var(--text);
  }
  .alias-pills {
    display: inline-flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    min-width: 0;
  }
  .alias-pill {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 2px 6px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    font-size: 0.7857rem;
    color: var(--text-2);
    background: var(--surface);
  }
  .alias-rm {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 16px;
    height: 16px;
    border-radius: var(--radius-sm);
    color: var(--muted);
  }
  .alias-rm:hover:not(:disabled) {
    background: var(--surface-2);
    color: var(--text);
  }
  .alias-editor {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding-top: 4px;
    border-top: 1px solid var(--border);
  }
  .alias-empty {
    font-size: 0.7857rem;
  }
  .alias-form {
    display: flex;
    align-items: center;
    gap: 6px;
    max-width: 420px;
  }
  .alias-input {
    flex: 1;
    min-width: 0;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
  }
  .alias-err {
    font-size: 0.7857rem;
    color: var(--red);
  }
</style>
