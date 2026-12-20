<script lang="ts">
  import { coreApi } from '../../lib/coreApi';
  import type { Config, DetectedStack, EditorInfo } from '../../lib/types';

  interface Props {
    draft: Config;
    isNonLoopbackBind: boolean;
    tldError?: string;
    bindError?: string;
    editorsError?: string;
    foundEditors: EditorInfo[];
    detectedEditors: EditorInfo[];
    customEdName: string;
    customEdArgs: string;
    customEdPath: string;
    detectedStacks: DetectedStack[];
    importApache: boolean;
    importApachePort: number;
    profileName: string;
    onDraftChange: (next: Config) => void;
    onAddWwwRoot: () => void;
    onRemoveWwwRoot: (idx: number) => void;
    onBrowseField: (field: 'runtimeDir' | 'backupDir', title: string) => void;
    onRemoveCustomEditor: (id: string) => void;
    onRetryEditors?: () => void;
    onCustomEdNameChange: (v: string) => void;
    onCustomEdArgsChange: (v: string) => void;
    onCustomEdPathChange: (v: string) => void;
    onPickCustomEditorExe: () => void;
    onAddCustomEditor: () => void;
    onScanStacks: () => void;
    onBrowseAndScanStack: () => void;
    onImportApacheChange: (v: boolean) => void;
    onImportApachePortChange: (v: number) => void;
    onRunImport: (st: DetectedStack) => void;
    onProfileNameChange: (v: string) => void;
    onSaveProfile: () => void;
    onApplyProfile: (name: string) => void;
    onDeleteProfile: (name: string) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    draft,
    isNonLoopbackBind,
    tldError = '',
    bindError = '',
    editorsError = '',
    foundEditors,
    detectedEditors,
    customEdName,
    customEdArgs,
    customEdPath,
    detectedStacks,
    importApache,
    importApachePort,
    profileName,
    onDraftChange,
    onAddWwwRoot,
    onRemoveWwwRoot,
    onBrowseField,
    onRemoveCustomEditor,
    onRetryEditors,
    onCustomEdNameChange,
    onCustomEdArgsChange,
    onCustomEdPathChange,
    onPickCustomEditorExe,
    onAddCustomEditor,
    onScanStacks,
    onBrowseAndScanStack,
    onImportApacheChange,
    onImportApachePortChange,
    onRunImport,
    onProfileNameChange,
    onSaveProfile,
    onApplyProfile,
    onDeleteProfile,
    onLog,
  }: Props = $props();

  function patch(fields: Partial<Config>) {
    onDraftChange({ ...draft, ...fields });
  }

  function openAbs(dir: string) {
    coreApi.openAbsoluteDir(dir).catch((err) => onLog('config', 'err', String(err)));
  }

  function openKey(target: string) {
    coreApi.openPath(target).catch((err) => onLog('config', 'err', String(err)));
  }
</script>

<section class="panel">
  <div class="panel-head"><span>Paths and local stack</span><span class="mono muted">config.json</span></div>
  <div class="panel-body form-stack">
    <div class="field">
      <div class="field-top">
        <span>Project root directories</span>
        <button class="btn btn-sm btn-primary" type="button" onclick={onAddWwwRoot}>Add folder</button>
      </div>
      {#if draft.wwwRoots.length === 0}
        <div class="empty-roots">No root folders selected yet. Click Add folder to choose your projects directory.</div>
      {:else}
        <div class="roots-list">
          {#each draft.wwwRoots as root, idx (root)}
            <div class="root-row">
              <span class="mono root-path" title={root}>{root}</span>
              <div class="actions">
                <button class="btn btn-sm" type="button" onclick={() => openAbs(root)}>Open</button>
                <button class="btn btn-sm" type="button" onclick={() => onRemoveWwwRoot(idx)}>Remove</button>
              </div>
            </div>
          {/each}
        </div>
      {/if}
    </div>
    <div class="row-2">
      <label class="field">
        <span>Local TLD</span>
        <input
          class="mono"
          type="text"
          spellcheck="false"
          aria-invalid={Boolean(tldError)}
          value={draft.tld}
          oninput={(e) => patch({ tld: (e.currentTarget as HTMLInputElement).value })}
        />
        {#if tldError}
          <span class="val-err">{tldError}</span>
        {/if}
      </label>
      <label class="field">
        <span>Default bind address</span>
        <input
          class="mono"
          type="text"
          spellcheck="false"
          aria-invalid={Boolean(bindError)}
          value={draft.bindAddress}
          oninput={(e) => patch({ bindAddress: (e.currentTarget as HTMLInputElement).value })}
        />
        {#if bindError}
          <span class="val-err">{bindError}</span>
        {/if}
      </label>
    </div>
    {#if isNonLoopbackBind && !bindError}
      <div class="warn-note">
        Warning: bind address "{draft.bindAddress}" is not loopback (127.0.0.1 or ::1). Services may be exposed to your
        network.
      </div>
    {/if}
    <div class="row-2">
      <label class="field">
        <span>Managed runtimes directory</span>
        <div class="path-picker">
          <input
            class="mono"
            type="text"
            spellcheck="false"
            value={draft.runtimeDir}
            oninput={(e) => patch({ runtimeDir: (e.currentTarget as HTMLInputElement).value })}
          />
          <button
            class="btn btn-sm"
            type="button"
            onclick={() => onBrowseField('runtimeDir', 'Select managed runtimes folder')}
          >
            Browse
          </button>
        </div>
      </label>
      <label class="field">
        <span>DB backup directory</span>
        <div class="path-picker">
          <input
            class="mono"
            type="text"
            spellcheck="false"
            value={draft.backupDir}
            oninput={(e) => patch({ backupDir: (e.currentTarget as HTMLInputElement).value })}
          />
          <button
            class="btn btn-sm"
            type="button"
            onclick={() => onBrowseField('backupDir', 'Select DB backup folder')}
          >
            Browse
          </button>
        </div>
      </label>
    </div>
    <div class="actions">
      <button class="btn btn-sm" type="button" onclick={() => openKey('base')}>Open config folder</button>
      <button class="btn btn-sm" type="button" onclick={() => openKey('services')}>Open services.d</button>
      <button class="btn btn-sm" type="button" onclick={() => openKey('runtimes')}>Open runtimes</button>
      <button class="btn btn-sm" type="button" onclick={() => openKey('backups')}>Open backups</button>
    </div>
  </div>
</section>

<section class="panel">
  <div class="panel-head"><span>Default IDE / editor</span><span class="mono muted">Auto-detected + custom</span></div>
  <div class="panel-body form-stack">
    {#if editorsError}
      <div class="err-banner" role="alert">
        <span>Failed to detect installed editors: {editorsError}</span>
        {#if onRetryEditors}
          <button class="btn btn-sm" type="button" onclick={onRetryEditors}>Retry</button>
        {/if}
      </div>
    {/if}
    <label class="field">
      <span>Global default editor (override per project in .dev0.json)</span>
      <select
        value={draft.defaultEditor}
        onchange={(e) => patch({ defaultEditor: (e.currentTarget as HTMLSelectElement).value })}
      >
        <option value="">First detected editor</option>
        {#each foundEditors as ed (ed.id)}
          <option value={ed.id}>{ed.name} ({ed.source})</option>
        {/each}
        {#each draft.customEditors ?? [] as ce (ce.id)}
          {#if !detectedEditors.some((d) => d.id === ce.id && d.found)}
            <option value={ce.id}>{ce.name} (custom)</option>
          {/if}
        {/each}
      </select>
    </label>
    {#if (draft.customEditors ?? []).length > 0}
      <div class="roots-list">
        {#each draft.customEditors ?? [] as ce (ce.id)}
          <div class="root-row">
            <span class="mono root-path" title={ce.path}><strong>{ce.name}</strong> — {ce.path}</span>
            <button class="btn btn-sm" type="button" onclick={() => onRemoveCustomEditor(ce.id)}>Remove</button>
          </div>
        {/each}
      </div>
    {/if}
    <div class="row-2">
      <label class="field">
        <span>Editor name</span>
        <input
          type="text"
          placeholder="Fleet, Rider"
          value={customEdName}
          oninput={(e) => onCustomEdNameChange((e.currentTarget as HTMLInputElement).value)}
        />
      </label>
      <label class="field">
        <span>Launch arguments</span>
        <input
          class="mono"
          type="text"
          spellcheck="false"
          placeholder={'{{.Path}}'}
          value={customEdArgs}
          oninput={(e) => onCustomEdArgsChange((e.currentTarget as HTMLInputElement).value)}
        />
      </label>
    </div>
    <div class="field">
      <label for="custom-editor-path">Executable path (.exe / .cmd)</label>
      <div class="path-picker">
        <input
          id="custom-editor-path"
          class="mono"
          type="text"
          spellcheck="false"
          placeholder="C:\path\to\editor.exe"
          value={customEdPath}
          oninput={(e) => onCustomEdPathChange((e.currentTarget as HTMLInputElement).value)}
        />
        <button class="btn btn-sm" type="button" onclick={onPickCustomEditorExe}>Browse</button>
        <button
          class="btn btn-sm btn-primary"
          type="button"
          disabled={!customEdName.trim() || !customEdPath.trim()}
          onclick={onAddCustomEditor}
        >
          Add editor
        </button>
      </div>
    </div>
  </div>
</section>

<section class="panel">
  <div class="panel-head">
    <span>Import from Laragon / XAMPP</span>
    <div class="actions">
      <button class="btn btn-sm" type="button" onclick={onScanStacks}>Scan</button>
      <button class="btn btn-sm" type="button" onclick={onBrowseAndScanStack}>Browse folder</button>
    </div>
  </div>
  <div class="panel-body form-stack">
    {#if detectedStacks.length === 0}
      <div class="empty-roots">
        Click Scan to find Laragon or XAMPP installs (imports www/htdocs folders and optional Apache .htaccess preset).
      </div>
    {:else}
      <div class="row-2">
        <label class="chk-inline">
          <input
            type="checkbox"
            checked={importApache}
            onchange={(e) => onImportApacheChange((e.currentTarget as HTMLInputElement).checked)}
          /> Install Apache preset when found
        </label>
        <label class="field">
          <span>Apache port</span>
          <input
            class="mono"
            type="number"
            min="1"
            max="65535"
            value={importApachePort}
            oninput={(e) => onImportApachePortChange(Number((e.currentTarget as HTMLInputElement).value) || 8080)}
          />
        </label>
      </div>
      {#each detectedStacks as st (st.rootDir)}
        <div class="root-row">
          <div>
            <strong class="mono">{st.kind.toUpperCase()}: {st.rootDir}</strong>
            <div class="hint">{st.siteCount} sites · Services: {Object.keys(st.services).join(', ') || 'none'}</div>
          </div>
          <button class="btn btn-sm btn-primary" type="button" onclick={() => onRunImport(st)}>Import</button>
        </div>
      {/each}
    {/if}
  </div>
</section>

<section class="panel">
  <div class="panel-head"><span>Stack profiles</span><span class="mono muted">Quick PHP + IDE presets</span></div>
  <div class="panel-body form-stack">
    {#if (draft.profiles ?? []).length > 0}
      <div class="roots-list">
        {#each draft.profiles ?? [] as p (p.name)}
          <div class="root-row">
            <span class="mono root-path">
              <strong>{p.name}</strong> · PHP {p.activePhp || 'default'} · {p.defaultEditor || 'auto IDE'}
            </span>
            <div class="actions">
              <button class="btn btn-sm btn-primary" type="button" onclick={() => onApplyProfile(p.name)}>Apply</button>
              <button class="btn btn-sm btn-danger" type="button" onclick={() => onDeleteProfile(p.name)}>
                Delete
              </button>
            </div>
          </div>
        {/each}
      </div>
    {:else}
      <div class="empty-roots">
        No stack profiles saved yet. Save your active PHP version and default editor as a reusable preset below.
      </div>
    {/if}
    <div class="path-picker">
      <input
        type="text"
        aria-label="New stack profile name"
        placeholder="Profile name (e.g. Legacy PHP 7.2)"
        value={profileName}
        oninput={(e) => onProfileNameChange((e.currentTarget as HTMLInputElement).value)}
      />
      <button class="btn btn-sm btn-primary" type="button" disabled={!profileName.trim()} onclick={onSaveProfile}>
        Save current
      </button>
    </div>
  </div>
</section>

<style>
  .form-stack {
    display: flex;
    flex-direction: column;
    gap: var(--control-gap);
  }
  .row-2 {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: var(--control-gap);
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-size: 1rem;
    min-width: 0;
  }
  .field span,
  .field label {
    color: var(--text-2);
    font-size: 0.9286rem;
  }
  .field-top {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
  }
  input[type='text'],
  input[type='number'],
  select {
    padding: 8px 10px;
    border-radius: 5px;
    border: 1px solid var(--border-strong);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 1rem;
    min-width: 0;
  }
  input.mono {
    font-family: var(--font-mono);
    font-size: 0.9286rem;
  }
  .val-err {
    font-size: 0.8571rem;
    color: var(--red);
  }
  .err-banner {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 8px 10px;
    border-radius: 5px;
    background: var(--red-bg);
    border: 1px solid var(--red-border);
    color: var(--red);
    font-size: 0.8571rem;
  }
  .roots-list {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .root-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    padding: var(--list-row-pad);
    border: 1px solid var(--border);
    border-radius: 5px;
    background: var(--bg-ctx);
    flex-wrap: wrap;
  }
  .root-path {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    min-width: 0;
    flex: 1;
  }
  .empty-roots {
    padding: var(--panel-pad);
    border: 1px dashed var(--border-strong);
    border-radius: 5px;
    color: var(--muted);
    font-size: 0.9286rem;
  }
  .path-picker {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    align-items: center;
  }
  .path-picker input {
    flex: 1;
    min-width: 160px;
  }
  .chk-inline {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 0.9286rem;
    color: var(--text-2);
  }
  .hint {
    font-size: 0.8571rem;
    color: var(--muted);
    margin-top: 2px;
    line-height: 1.4;
  }
  .warn-note {
    font-size: 0.8571rem;
    color: var(--banner-warn-fg);
    background: var(--accent-bg);
    border: 1px solid var(--accent-border);
    border-radius: 5px;
    padding: 8px 10px;
  }
  @media (max-width: 980px) {
    .row-2 {
      grid-template-columns: 1fr;
    }
  }
</style>
