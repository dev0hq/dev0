<script lang="ts">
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

<section class="panel">
  <div class="panel-head">
    <span>PHP versions & php.ini toggles</span>
    <div class="actions">
      {#if iniDirtyCount > 0}
        <span class="badge warn">{iniDirtyCount} unsaved</span>
      {/if}
      {#if phpVersions.length > 0}
        <select
          class="ver-pick"
          aria-label="Select PHP version"
          disabled={controlsDisabled}
          value={selectedPHPDir}
          onchange={(e) => {
            const nextDir = (e.currentTarget as HTMLSelectElement).value;
            e.currentTarget.value = selectedPHPDir;
            onSelectDir(nextDir);
          }}
        >
          {#each phpVersions as pv (pv.dir)}
            <option value={pv.dir}>PHP {pv.version} ({pv.source}, :{pv.port})</option>
          {/each}
        </select>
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
          {busy === 'php-ini-restart' ? 'Restarting…' : 'Save & restart PHP'}
        </button>
      {/if}
    </div>
  </div>
  <div class="panel-body">
    {#if iniError}
      <div class="err-box" role="alert" style="margin-bottom:12px;">{iniError}</div>
    {/if}
    {#if phpVersions.length === 0}
      <p class="muted" style="margin:0;">
        No local PHP installs detected yet (checked managed runtimes, Laragon, XAMPP, and PATH).
      </p>
    {:else if iniLoading}
      <div class="ini-grid" aria-busy="true">
        <div>
          <div class="skel" style="height:12px;width:96px;margin-bottom:10px;"></div>
          <div class="ext-grid">
            {#each [1, 2, 3, 4, 5, 6] as n (n)}
              <div class="skel" style="height:30px;"></div>
            {/each}
          </div>
        </div>
        <div>
          <div class="skel" style="height:12px;width:140px;margin-bottom:10px;"></div>
          <div class="dir-grid">
            {#each [1, 2, 3, 4] as n (n)}
              <div class="skel" style="height:44px;"></div>
            {/each}
          </div>
        </div>
      </div>
    {:else if !iniState}
      <p class="muted" style="margin:0;">
        {iniError
          ? 'Could not load php.ini for the selected PHP installation.'
          : 'Selected PHP installation has no php.ini or php.ini-development file.'}
      </p>
    {:else}
      <div class="ini-grid">
        <div class="ini-col">
          <div class="sub-head">
            <div class="sub-label" style="margin:0;">
              Extensions ({filteredExtensions.length}/{iniState.extensions.length})
            </div>
            <div class="ext-filters">
              <input
                class="ext-search"
                type="text"
                aria-label="Filter PHP extensions"
                placeholder="Filter extensions…"
                bind:value={extQuery}
              />
              <label class="enabled-toggle">
                <input type="checkbox" bind:checked={enabledOnly} />
                <span>Enabled only</span>
              </label>
            </div>
          </div>
          {#if filteredExtensions.length === 0}
            <p class="muted" style="margin:8px 0 0;font-size:0.9286rem;">No extensions match the current filter.</p>
          {:else}
            <div class="ext-grid">
              {#each filteredExtensions as ext (ext.name)}
                <label class="ext-chip">
                  <input
                    type="checkbox"
                    disabled={controlsDisabled}
                    checked={Boolean(extDraft[ext.name])}
                    onchange={(e) => onExtChange(ext.name, (e.currentTarget as HTMLInputElement).checked)}
                  />
                  <span class="mono">{ext.name}</span>
                </label>
              {/each}
            </div>
          {/if}
        </div>
        <div class="ini-col">
          <div class="sub-label">
            Directives
            <span class="ini-path mono" title={iniState.iniPath}>({iniState.iniPath})</span>
          </div>
          <div class="dir-grid">
            {#each Object.keys(dirDraft) as key (key)}
              <label class="dir-field">
                <span class="mono muted">{key}</span>
                <input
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
</section>

<style>
  .ver-pick {
    height: 28px;
    padding: 0 6px;
    border-radius: 4px;
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.8571rem;
  }
  .ini-grid {
    display: grid;
    grid-template-columns: 1.2fr 1fr;
    gap: 18px;
  }
  .ini-col {
    min-width: 0;
  }
  .sub-head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    margin-bottom: 8px;
  }
  .sub-label {
    font-size: 0.7857rem;
    font-weight: 700;
    text-transform: uppercase;
    letter-spacing: 0.06em;
    color: var(--muted);
    margin-bottom: 8px;
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 6px;
    min-width: 0;
  }
  .ini-path {
    font-size: 0.7857rem;
    font-weight: 400;
    text-transform: none;
    letter-spacing: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    max-width: 100%;
  }
  .ext-filters {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .ext-search {
    height: 28px;
    width: 150px;
    padding: 0 8px;
    border-radius: 4px;
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.8571rem;
  }
  .enabled-toggle {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 0.8571rem;
    color: var(--text-2);
    cursor: pointer;
  }
  .ext-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(128px, 1fr));
    gap: 6px;
  }
  .ext-chip {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: var(--list-row-pad);
    border-radius: 4px;
    border: 1px solid var(--border);
    background: var(--bg-deep);
    font-size: 0.8571rem;
    cursor: pointer;
  }
  .dir-grid {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .dir-field {
    display: flex;
    flex-direction: column;
    gap: 3px;
    font-size: 0.8571rem;
  }
  .dir-field input {
    height: 30px;
    padding: 0 8px;
    border-radius: 4px;
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-family: var(--font-mono);
    font-size: 0.8571rem;
  }
  .err-box {
    padding: 10px 14px;
    border-radius: 5px;
    background: var(--red-bg);
    color: var(--red);
    border: 1px solid var(--red-border);
    font-size: 0.9286rem;
  }
  @media (max-width: 980px) {
    .ini-grid {
      grid-template-columns: 1fr;
    }
  }
</style>
