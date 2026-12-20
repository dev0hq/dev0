<script lang="ts" module>
  export interface PHPABI {
    version: string;
    majorMinor: string;
    threadSafety: string;
    architecture: string;
    compiler: string;
    extDir: string;
  }

  export interface PHPExtensionDLL {
    name: string;
    fileName: string;
    path: string;
    size: number;
    enabled: boolean;
    lineKind: string;
  }
</script>

<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiEmptyState, UiFormField, UiSelect, UiStatusDot } from '../../components/ui';
  import type { PHPVersion } from '../../lib/types';

  interface Props {
    phpVersions: PHPVersion[];
    selectedPHPDir: string;
    abi: PHPABI | null;
    dlls: PHPExtensionDLL[];
    loading?: boolean;
    busy?: string;
    error?: string;
    onSelectPHPDir: (dir: string) => void;
    onRefresh: () => void;
    onInstallDLL: (phpDir: string, sourcePath: string, enableInIni: boolean) => void;
  }

  let {
    phpVersions,
    selectedPHPDir,
    abi,
    dlls,
    loading = false,
    busy = '',
    error = '',
    onSelectPHPDir,
    onRefresh,
    onInstallDLL,
  }: Props = $props();

  let dllFilter = $state('');
  let sourcePath = $state('');
  let enableInIni = $state(true);

  const controlsDisabled = $derived(loading || busy !== '');
  const versionItems = $derived(
    phpVersions.map((pv) => ({
      value: pv.dir,
      label: `PHP ${pv.version} · ${pv.source}`,
    })),
  );
  const filteredDLLs = $derived.by(() => {
    const q = dllFilter.trim().toLowerCase();
    if (!q) return dlls;
    return dlls.filter((d) => d.name.toLowerCase().includes(q) || d.fileName.toLowerCase().includes(q));
  });
  const canInstall = $derived(Boolean(selectedPHPDir && sourcePath.trim() && /\.(dll|zip)$/i.test(sourcePath.trim())));

  function formatBytes(bytes: number): string {
    if (bytes >= 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
    if (bytes >= 1024) return `${Math.round(bytes / 1024)} KB`;
    return `${bytes} B`;
  }
</script>

<div class="ext-panel stack">
  {#if error}
    <div class="inline-banner err" role="alert">{error}</div>
  {/if}

  {#if phpVersions.length === 0}
    <UiEmptyState
      title="No PHP installations detected"
      description="Install a local PHP runtime to inspect its ABI and manage extension DLLs."
      icon="plug"
      centered={true}
    />
  {:else}
    <div class="ext-top">
      <UiSelect
        items={versionItems}
        value={selectedPHPDir}
        disabled={controlsDisabled}
        compact={true}
        mono={true}
        maxWidth="280px"
        ariaLabel="Select PHP version for extensions"
        onValueChange={onSelectPHPDir}
      />
      <UiButton size="sm" icon="refresh" {loading} disabled={controlsDisabled} onclick={onRefresh}>Refresh</UiButton>
    </div>

    {#if abi}
      <div class="abi-strip mono">
        <span class="abi-chip">PHP {abi.majorMinor}</span>
        {#if abi.threadSafety}
          <span class="abi-chip">{abi.threadSafety}</span>
        {/if}
        {#if abi.architecture}
          <span class="abi-chip">{abi.architecture}</span>
        {/if}
        {#if abi.compiler}
          <span class="abi-chip">{abi.compiler}</span>
        {/if}
        {#if abi.extDir}
          <span class="abi-dir muted truncate" title={abi.extDir}>{abi.extDir}</span>
        {/if}
      </div>
    {/if}

    <section class="ext-section">
      <div class="ext-head">
        <span class="ext-title">Installed DLLs ({filteredDLLs.length}/{dlls.length})</span>
        <div class="ext-search-wrap">
          <span class="search-ico" aria-hidden="true"><Icon name="search" size={12} /></span>
          <input
            class="ui-input ext-search"
            type="text"
            aria-label="Filter extension DLLs"
            placeholder="Filter…"
            bind:value={dllFilter}
          />
        </div>
      </div>

      {#if filteredDLLs.length === 0}
        <p class="muted ext-empty">No matching php_*.dll files found in ext/.</p>
      {:else}
        <div class="ext-table-wrap">
          <table class="ext-table">
            <thead>
              <tr>
                <th>Extension</th>
                <th>File</th>
                <th>Size</th>
              </tr>
            </thead>
            <tbody>
              {#each filteredDLLs as dll (dll.fileName)}
                <tr>
                  <td>
                    <UiStatusDot
                      tone={dll.enabled ? 'ok' : 'off'}
                      label={dll.name}
                      mono={true}
                      title={dll.enabled ? `Enabled (${dll.lineKind})` : 'Not enabled in php.ini'}
                    />
                  </td>
                  <td class="mono muted">{dll.fileName}</td>
                  <td class="mono muted">{formatBytes(dll.size)}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    </section>

    <section class="ext-section">
      <div class="ext-head">
        <span class="ext-title">Install local extension (.dll or .zip)</span>
      </div>
      <form
        class="ext-form stack"
        onsubmit={(e) => {
          e.preventDefault();
          if (!controlsDisabled && canInstall) {
            onInstallDLL(selectedPHPDir, sourcePath.trim(), enableInIni);
          }
        }}
      >
        <UiFormField
          label="Local file path"
          forId="php-ext-source-path"
          required
          hint="Strictly validates php_*.dll naming, zip-slip safety, and ABI compatibility."
          error={sourcePath.trim() && !/\.(dll|zip)$/i.test(sourcePath.trim())
            ? 'Provide a path ending in .dll or .zip.'
            : undefined}
        >
          <input
            id="php-ext-source-path"
            class="ui-input mono"
            type="text"
            placeholder="C:\Downloads\php_redis-6.0.2-8.3-ts-vs16-x64.zip"
            disabled={controlsDisabled}
            bind:value={sourcePath}
          />
        </UiFormField>
        <div class="ext-form-foot">
          <label class="ext-check">
            <input type="checkbox" disabled={controlsDisabled} bind:checked={enableInIni} />
            <span>Enable in php.ini after install</span>
          </label>
          <UiButton
            variant="primary"
            size="sm"
            type="submit"
            icon="download"
            loading={busy === 'dll'}
            disabled={controlsDisabled || !canInstall}
          >
            {busy === 'dll' ? 'Installing…' : 'Install DLL'}
          </UiButton>
        </div>
      </form>
    </section>
  {/if}
</div>

<style>
  .ext-panel {
    gap: 14px;
    min-width: 0;
  }
  .ext-top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    flex-wrap: wrap;
  }
  .abi-strip {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-ctx);
    font-size: 0.7857rem;
  }
  .abi-chip {
    padding: 2px 6px;
    border: 1px solid var(--border);
    border-radius: var(--radius-xs);
    background: var(--surface-1);
    color: var(--text);
  }
  .abi-dir {
    flex: 1;
    min-width: 120px;
    text-align: right;
  }
  .ext-section {
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg-ctx);
    overflow: hidden;
    min-width: 0;
  }
  .ext-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 8px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--surface-1);
  }
  .ext-title {
    font-size: 0.8571rem;
    font-weight: 600;
    color: var(--text);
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
    width: 150px;
    padding: 0 8px 0 26px;
    border-radius: var(--radius-sm);
    font-size: 0.8571rem;
  }
  .ext-empty {
    margin: 0;
    padding: 12px;
    font-size: 0.8571rem;
  }
  .ext-table-wrap {
    max-height: 200px;
    overflow: auto;
  }
  .ext-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.8571rem;
  }
  .ext-table th,
  .ext-table td {
    padding: 7px 12px;
    text-align: left;
    border-bottom: 1px solid var(--border);
  }
  .ext-table th {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
    text-transform: uppercase;
    letter-spacing: 0.05em;
    background: var(--bg);
  }
  .ext-table tbody tr:last-child td {
    border-bottom: none;
  }
  .ext-form {
    padding: 12px;
    gap: 10px;
  }
  .ext-form-foot {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    flex-wrap: wrap;
  }
  .ext-check {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 0.8571rem;
    color: var(--text-2);
    cursor: pointer;
  }
</style>
