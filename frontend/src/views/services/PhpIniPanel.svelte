<script lang="ts">
  import type { PHPIniSettings, PHPVersion } from '../../lib/types';

  interface Props {
    phpVersions: PHPVersion[];
    selectedPHPDir: string;
    iniState: PHPIniSettings | null;
    extDraft: Record<string, boolean>;
    dirDraft: Record<string, string>;
    busy: string;
    onSelectDir: (dir: string) => void;
    onSwitchActive: (version: string) => void;
    onSaveIni: () => void;
    onExtChange: (name: string, val: boolean) => void;
    onDirChange: (key: string, val: string) => void;
  }

  let {
    phpVersions,
    selectedPHPDir,
    iniState,
    extDraft,
    dirDraft,
    busy,
    onSelectDir,
    onSwitchActive,
    onSaveIni,
    onExtChange,
    onDirChange,
  }: Props = $props();
</script>

<section class="panel">
  <div class="panel-head">
    <span>PHP versions & php.ini toggles</span>
    <div class="actions">
      {#if phpVersions.length > 0}
        <select
          class="ver-pick"
          value={selectedPHPDir}
          onchange={(e) => onSelectDir((e.currentTarget as HTMLSelectElement).value)}
        >
          {#each phpVersions as pv (pv.dir)}
            <option value={pv.dir}>PHP {pv.version} ({pv.source}, :{pv.port})</option>
          {/each}
        </select>
        <button
          class="btn btn-sm"
          type="button"
          onclick={() => {
            const chosen = phpVersions.find((v) => v.dir === selectedPHPDir);
            if (chosen) onSwitchActive(chosen.version);
          }}
        >
          Set active
        </button>
      {/if}
      {#if iniState}
        <button class="btn btn-sm btn-primary" type="button" disabled={busy === 'php-ini'} onclick={onSaveIni}>Save php.ini</button>
      {/if}
    </div>
  </div>
  <div class="panel-body">
    {#if phpVersions.length === 0}
      <p class="muted" style="margin:0;">No local PHP installs detected yet (checked managed runtimes, Laragon, XAMPP, and PATH).</p>
    {:else if !iniState}
      <p class="muted" style="margin:0;">Selected PHP installation has no php.ini or php.ini-development file.</p>
    {:else}
      <div class="ini-grid">
        <div>
          <div class="sub-label">Extensions</div>
          <div class="ext-grid">
            {#each iniState.extensions as ext (ext.name)}
              <label class="ext-chip">
                <input
                  type="checkbox"
                  checked={Boolean(extDraft[ext.name])}
                  onchange={(e) => onExtChange(ext.name, (e.currentTarget as HTMLInputElement).checked)}
                />
                <span class="mono">{ext.name}</span>
              </label>
            {/each}
          </div>
        </div>
        <div>
          <div class="sub-label">Directives ({iniState.iniPath})</div>
          <div class="dir-grid">
            {#each Object.keys(dirDraft) as key (key)}
              <label class="dir-field">
                <span class="mono muted">{key}</span>
                <input
                  type="text"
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
  .ver-pick { height: 28px; padding: 0 6px; border-radius: 4px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text); font-size: 12px; }
  .ini-grid { display: grid; grid-template-columns: 1.2fr 1fr; gap: 18px; }
  .sub-label { font-size: 11px; font-weight: 700; text-transform: uppercase; letter-spacing: 0.06em; color: var(--muted); margin-bottom: 8px; }
  .ext-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(128px, 1fr)); gap: 6px; }
  .ext-chip { display: flex; align-items: center; gap: 6px; padding: 5px 8px; border-radius: 4px; border: 1px solid var(--border); background: var(--bg-deep); font-size: 12px; cursor: pointer; }
  .dir-grid { display: flex; flex-direction: column; gap: 8px; }
  .dir-field { display: flex; flex-direction: column; gap: 3px; font-size: 12px; }
  .dir-field input { height: 30px; padding: 0 8px; border-radius: 4px; border: 1px solid var(--border-strong); background: var(--bg-deep); color: var(--text); font-family: var(--font-mono); font-size: 12px; }
</style>
