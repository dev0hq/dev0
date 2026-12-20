<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiSelect, UiStatusDot } from '../../components/ui';
  import type { PHPIniSettings, PHPVersion } from '../../lib/types';

  interface Props {
    phpVersions: PHPVersion[];
    selectedPHPDir: string;
    iniState: PHPIniSettings | null;
    iniLoading: boolean;
    iniError: string;
    iniDirtyCount: number;
    extDraft: Record<string, boolean>;
    dirDraft: Record<string, string>;
    busy: string;
    onSelectDir: (dir: string) => void;
    onSwitchActive: (version: string) => void;
    onSaveIni: () => void;
    onSaveAndRestart: () => void;
    onExtChange: (name: string, val: boolean) => void;
    onDirChange: (key: string, val: string) => void;
  }

  let {
    phpVersions,
    selectedPHPDir,
    iniState,
    iniLoading,
    iniError,
    iniDirtyCount,
    extDraft,
    dirDraft,
    busy,
    onSelectDir,
    onSwitchActive,
    onSaveIni,
    onSaveAndRestart,
    onExtChange,
    onDirChange,
  }: Props = $props();

  let extQuery = $state('');
  let enabledOnly = $state(false);

  const controlsDisabled = $derived(busy !== '' || iniLoading);
  const versionItems = $derived(
    phpVersions.map((pv) => ({
      value: pv.dir,
      label: `PHP ${pv.version} · ${pv.source} :${pv.port}`,
    })),
  );
  const filteredExtensions = $derived.by(() => {
    if (!iniState) return [];
    const q = extQuery.trim().toLowerCase();
    return iniState.extensions.filter((ext) => {
      if (enabledOnly && !extDraft[ext.name]) return false;
      if (q && !ext.name.toLowerCase().includes(q)) return false;
      return true;
    });
  });
</script>

<section class="ini-panel">
  <div class="wb-pane-head ini-head">
    <div class="row-gap">
      <span>PHP & php.ini</span>
      {#if iniDirtyCount > 0}
        <UiStatusDot tone="warn" label="{iniDirtyCount} unsaved" mono={true} />
      {/if}
    </div>
    <div class="row-wrap ini-actions">
      {#if phpVersions.length > 0}
        <UiSelect
          items={versionItems}
          value={selectedPHPDir}
          disabled={controlsDisabled}
          compact={true}
          mono={true}
          maxWidth="250px"
          ariaLabel="Select PHP version"
          onValueChange={onSelectDir}
        />
        <button
          class="btn btn-sm"
          type="button"
          disabled={controlsDisabled}
          onclick={() => {
            const chosen = phpVersions.find((v) => v.dir === selectedPHPDir);
            if (chosen) onSwitchActive(chosen.version);
          }}
        >
          Set active
        </button>
      {/if}
      {#if iniState}
        <button class="btn btn-sm" type="button" disabled={controlsDisabled} onclick={onSaveIni}>
          {busy === 'php-ini' ? 'Saving…' : 'Save php.ini'}
        </button>
        <button class="btn btn-sm btn-primary" type="button" disabled={controlsDisabled} onclick={onSaveAndRestart}>
          {busy === 'php-ini-restart' ? 'Restarting…' : 'Save & restart'}
        </button>
      {/if}
    </div>
  </div>

  {#if iniError}
    <div class="inline-banner err" role="alert">{iniError}</div>
  {/if}

  <div class="ini-body">
    {#if phpVersions.length === 0}
      <p class="muted ini-empty">No local PHP installs detected.</p>
    {:else if iniLoading}
      <div class="ini-grid" aria-busy="true">
        <div class="ini-col">
          <div class="skel skel-heading"></div>
          <div class="ext-grid">
            {#each [1, 2, 3, 4, 5, 6] as n (n)}
              <div class="skel skel-ext"></div>
            {/each}
          </div>
        </div>
        <div class="ini-col">
          <div class="skel skel-heading-lg"></div>
          <div class="dir-grid">
            {#each [1, 2, 3, 4] as n (n)}
              <div class="skel skel-dir"></div>
            {/each}
          </div>
        </div>
      </div>
    {:else if !iniState}
      <p class="muted ini-empty">
        {iniError
          ? 'Could not load php.ini for the selected PHP installation.'
          : 'Selected PHP installation has no php.ini or php.ini-development file.'}
      </p>
    {:else}
      <div class="ini-grid">
        <div class="ini-col ext-col">
          <div class="sub-head">
            <span class="sub-label">Extensions ({filteredExtensions.length}/{iniState.extensions.length})</span>
            <div class="ext-filters">
              <div class="ext-search-wrap">
                <span class="search-ico" aria-hidden="true"><Icon name="search" size={12} /></span>
                <input
                  class="ui-input ext-search"
                  type="text"
                  aria-label="Filter PHP extensions"
                  placeholder="Filter…"
                  bind:value={extQuery}
                />
              </div>
              <label class="enabled-toggle">
                <input type="checkbox" bind:checked={enabledOnly} />
                <span>Enabled only</span>
              </label>
            </div>
          </div>
          {#if filteredExtensions.length === 0}
            <p class="muted ini-empty">No extensions match the current filter.</p>
          {:else}
            <div class="ext-grid">
              {#each filteredExtensions as ext (ext.name)}
                <label class="check-row ext-row">
                  <span class="mono truncate ext-name">{ext.name}</span>
                  <input
                    type="checkbox"
                    disabled={controlsDisabled}
                    checked={Boolean(extDraft[ext.name])}
                    onchange={(e) => onExtChange(ext.name, (e.currentTarget as HTMLInputElement).checked)}
                  />
                </label>
              {/each}
            </div>
          {/if}
        </div>
        <div class="ini-col dir-col">
          <div class="sub-head">
            <span class="sub-label">Directives</span>
          </div>
          <div class="dir-grid">
            {#each Object.keys(dirDraft) as key (key)}
              <label class="form-field">
                <span class="form-label mono muted">{key}</span>
                <input
                  class="ui-input mono dir-input"
                  type="text"
                  disabled={controlsDisabled}
                  value={dirDraft[key]}
                  oninput={(e) => onDirChange(key, (e.currentTarget as HTMLInputElement).value)}
                />
              </label>
            {/each}
          </div>
        </div>
      </div>
    {/if}
  </div>

  {#if iniState?.iniPath}
    <footer class="ini-footer">
      <Icon name="doc" size={12} />
      <span class="mono muted truncate" title={iniState.iniPath}>{iniState.iniPath}</span>
    </footer>
  {/if}
</section>

<style>
  .ini-panel {
    border-top: 1px solid var(--border);
    background: var(--bg);
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .ini-head {
    flex-wrap: wrap;
    padding: 6px 14px;
  }
  .ini-actions {
    gap: 6px;
  }
  .ini-body {
    padding: 0;
  }
  .ini-empty {
    margin: 0;
    padding: 14px;
    font-size: 0.9286rem;
  }
  .ini-grid {
    display: grid;
    grid-template-columns: minmax(0, 1.35fr) minmax(0, 1fr);
    min-width: 0;
  }
  .ini-col {
    padding: 14px;
    min-width: 0;
  }
  .ext-col {
    border-right: 1px solid var(--border);
  }
  .sub-head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    margin-bottom: 10px;
  }
  .sub-label {
    font-size: 0.7857rem;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.06em;
    color: var(--muted);
  }
  .ext-filters {
    display: inline-flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  }
  .ext-search-wrap {
    position: relative;
    display: inline-flex;
    align-items: center;
  }
  .search-ico {
    position: absolute;
    left: 8px;
    color: var(--muted);
    display: inline-flex;
    pointer-events: none;
  }
  .ext-search {
    height: var(--input-h-sm);
    width: 148px;
    padding: 0 8px 0 26px;
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
  }
  .enabled-toggle {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 0.8571rem;
    color: var(--text-2);
    cursor: pointer;
    white-space: nowrap;
  }
  .ext-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(168px, 1fr));
    column-gap: 20px;
  }
  .ext-row {
    padding: 7px 4px;
    gap: 10px;
    cursor: pointer;
    border-bottom: 1px solid var(--border);
  }
  .ext-row:hover {
    background: var(--surface-hover);
  }
  .ext-row:last-child {
    border-bottom: 1px solid var(--border);
  }
  .ext-name {
    font-size: 0.8571rem;
  }
  .dir-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 10px 12px;
  }
  .dir-input {
    height: var(--input-h-sm);
    font-size: 0.8571rem;
  }
  .ini-footer {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 6px 14px;
    border-top: 1px solid var(--border);
    background: var(--bg-ctx);
    color: var(--muted);
    font-size: 0.7857rem;
    min-width: 0;
  }
  .skel-heading {
    height: 12px;
    width: 96px;
    margin-bottom: 10px;
  }
  .skel-heading-lg {
    height: 12px;
    width: 120px;
    margin-bottom: 10px;
  }
  .skel-ext {
    height: 28px;
    margin-bottom: 6px;
  }
  .skel-dir {
    height: 44px;
  }
  @media (max-width: 980px) {
    .ini-grid {
      grid-template-columns: minmax(0, 1fr);
    }
    .ext-col {
      border-right: none;
      border-bottom: 1px solid var(--border);
    }
    .dir-grid {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
