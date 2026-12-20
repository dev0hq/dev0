<script lang="ts">
  import { UiButton, UiFormField, UiSelect, type UiSelectItem } from '../../components/ui';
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

  const editorSelectItems = $derived.by((): UiSelectItem[] => {
    const items: UiSelectItem[] = [{ value: '', label: 'First detected editor' }];
    for (const ed of foundEditors) {
      items.push({ value: ed.id, label: `${ed.name} (${ed.source})` });
    }
    for (const ce of draft.customEditors ?? []) {
      if (!detectedEditors.some((d) => d.id === ce.id && d.found)) {
        items.push({ value: ce.id, label: `${ce.name} (custom)` });
      }
    }
    return items;
  });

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

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Paths and local stack</h2>
    <UiButton size="sm" icon="plus" onclick={onAddWwwRoot}>Add project root</UiButton>
  </div>
  <div class="section-body form-stack">
    <div class="form-field">
      <span class="form-label">Project root directories</span>
      {#if draft.wwwRoots.length === 0}
        <p class="form-hint">No root folders selected yet. Add a folder containing your local projects.</p>
      {:else}
        <div class="hairline-list">
          {#each draft.wwwRoots as root, idx (root)}
            <div class="list-row path-row">
              <span class="mono truncate flex-1" title={root}>{root}</span>
              <div class="row-gap-sm">
                <UiButton
                  variant="icon"
                  size="sm"
                  icon="external"
                  title="Open folder"
                  ariaLabel="Open {root}"
                  onclick={() => openAbs(root)}
                />
                <UiButton
                  variant="icon"
                  size="sm"
                  icon="trash"
                  title="Remove folder"
                  ariaLabel="Remove {root}"
                  className="danger"
                  onclick={() => onRemoveWwwRoot(idx)}
                />
              </div>
            </div>
          {/each}
        </div>
      {/if}
    </div>

    <div class="form-grid-2">
      <UiFormField label="Local TLD" forId="settings-tld" error={tldError || undefined}>
        <input
          id="settings-tld"
          class="ui-input mono"
          type="text"
          spellcheck="false"
          aria-invalid={Boolean(tldError)}
          value={draft.tld}
          oninput={(e) => patch({ tld: (e.currentTarget as HTMLInputElement).value })}
        />
      </UiFormField>
      <UiFormField label="Default bind address" forId="settings-bind" error={bindError || undefined}>
        <input
          id="settings-bind"
          class="ui-input mono"
          type="text"
          spellcheck="false"
          aria-invalid={Boolean(bindError)}
          value={draft.bindAddress}
          oninput={(e) => patch({ bindAddress: (e.currentTarget as HTMLInputElement).value })}
        />
      </UiFormField>
    </div>

    {#if isNonLoopbackBind && !bindError}
      <div class="inline-banner warn">
        Bind address "{draft.bindAddress}" is not loopback (127.0.0.1 or ::1). Services may be reachable on your
        network.
      </div>
    {/if}

    <div class="form-grid-2">
      <UiFormField label="Managed runtimes directory" forId="settings-runtime-dir">
        <div class="path-picker">
          <input
            id="settings-runtime-dir"
            class="ui-input mono flex-1"
            type="text"
            spellcheck="false"
            value={draft.runtimeDir}
            oninput={(e) => patch({ runtimeDir: (e.currentTarget as HTMLInputElement).value })}
          />
          <UiButton size="sm" onclick={() => onBrowseField('runtimeDir', 'Select managed runtimes folder')}>
            Browse
          </UiButton>
        </div>
      </UiFormField>
      <UiFormField label="DB backup directory" forId="settings-backup-dir">
        <div class="path-picker">
          <input
            id="settings-backup-dir"
            class="ui-input mono flex-1"
            type="text"
            spellcheck="false"
            value={draft.backupDir}
            oninput={(e) => patch({ backupDir: (e.currentTarget as HTMLInputElement).value })}
          />
          <UiButton size="sm" onclick={() => onBrowseField('backupDir', 'Select DB backup folder')}>Browse</UiButton>
        </div>
      </UiFormField>
    </div>

    <div class="row-wrap">
      <UiButton size="sm" variant="ghost" icon="external" onclick={() => openKey('base')}>Open config folder</UiButton>
      <UiButton size="sm" variant="ghost" icon="external" onclick={() => openKey('services')}>Open services.d</UiButton>
      <UiButton size="sm" variant="ghost" icon="external" onclick={() => openKey('runtimes')}>Open runtimes</UiButton>
      <UiButton size="sm" variant="ghost" icon="external" onclick={() => openKey('backups')}>Open backups</UiButton>
    </div>
  </div>
</section>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Default editor</h2>
  </div>
  <div class="section-body form-stack">
    {#if editorsError}
      <div class="inline-banner err" role="alert">
        <span>Failed to detect installed editors: {editorsError}</span>
        {#if onRetryEditors}
          <UiButton size="sm" onclick={onRetryEditors}>Retry</UiButton>
        {/if}
      </div>
    {/if}
    <UiFormField
      label="Global default editor"
      forId="settings-default-editor"
      hint="Can be overridden per project in .dev0.json."
    >
      <UiSelect
        id="settings-default-editor"
        items={editorSelectItems}
        value={draft.defaultEditor ?? ''}
        fullWidth
        onValueChange={(v) => patch({ defaultEditor: v })}
      />
    </UiFormField>

    {#if (draft.customEditors ?? []).length > 0}
      <div class="hairline-list">
        {#each draft.customEditors ?? [] as ce (ce.id)}
          <div class="list-row path-row">
            <div class="list-row-main">
              <span class="list-row-title">{ce.name}</span>
              <span class="list-row-sub mono" title={ce.path}>{ce.path}</span>
            </div>
            <UiButton
              variant="icon"
              size="sm"
              icon="trash"
              title="Remove custom editor"
              ariaLabel="Remove {ce.name}"
              className="danger"
              onclick={() => onRemoveCustomEditor(ce.id)}
            />
          </div>
        {/each}
      </div>
    {/if}

    <div class="form-grid-2">
      <UiFormField label="Custom editor name" forId="custom-editor-name">
        <input
          id="custom-editor-name"
          class="ui-input"
          type="text"
          placeholder="Fleet, Rider"
          value={customEdName}
          oninput={(e) => onCustomEdNameChange((e.currentTarget as HTMLInputElement).value)}
        />
      </UiFormField>
      <UiFormField label="Launch arguments" forId="custom-editor-args">
        <input
          id="custom-editor-args"
          class="ui-input mono"
          type="text"
          spellcheck="false"
          placeholder={'{{.Path}}'}
          value={customEdArgs}
          oninput={(e) => onCustomEdArgsChange((e.currentTarget as HTMLInputElement).value)}
        />
      </UiFormField>
    </div>

    <UiFormField label="Executable path (.exe / .cmd)" forId="custom-editor-path">
      <div class="path-picker">
        <input
          id="custom-editor-path"
          class="ui-input mono flex-1"
          type="text"
          spellcheck="false"
          placeholder="C:\path\to\editor.exe"
          value={customEdPath}
          oninput={(e) => onCustomEdPathChange((e.currentTarget as HTMLInputElement).value)}
        />
        <UiButton size="sm" onclick={onPickCustomEditorExe}>Browse</UiButton>
        <UiButton
          size="sm"
          icon="plus"
          disabled={!customEdName.trim() || !customEdPath.trim()}
          onclick={onAddCustomEditor}
        >
          Add editor
        </UiButton>
      </div>
    </UiFormField>
  </div>
</section>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Import from Laragon / XAMPP</h2>
    <div class="row-gap-sm">
      <UiButton size="sm" icon="search" onclick={onScanStacks}>Scan</UiButton>
      <UiButton size="sm" onclick={onBrowseAndScanStack}>Browse folder</UiButton>
    </div>
  </div>
  <div class="section-body form-stack">
    {#if detectedStacks.length === 0}
      <p class="form-hint">
        Scan to detect Laragon or XAMPP installs and import project folders and optional Apache presets.
      </p>
    {:else}
      <div class="form-grid-2">
        <label class="check-row stack-check">
          <span class="check-row-meta">
            <span class="check-row-title">Install Apache preset when found</span>
          </span>
          <input
            type="checkbox"
            checked={importApache}
            onchange={(e) => onImportApacheChange((e.currentTarget as HTMLInputElement).checked)}
          />
        </label>
        <UiFormField label="Apache port" forId="import-apache-port">
          <input
            id="import-apache-port"
            class="ui-input mono"
            type="number"
            min="1"
            max="65535"
            value={importApachePort}
            oninput={(e) => onImportApachePortChange(Number((e.currentTarget as HTMLInputElement).value) || 8080)}
          />
        </UiFormField>
      </div>
      <div class="hairline-list">
        {#each detectedStacks as st (st.rootDir)}
          <div class="list-row path-row">
            <div class="list-row-main">
              <span class="list-row-title mono">{st.kind.toUpperCase()}: {st.rootDir}</span>
              <span class="list-row-sub">
                {st.siteCount} sites · Services: {Object.keys(st.services).join(', ') || 'none'}
              </span>
            </div>
            <UiButton size="sm" onclick={() => onRunImport(st)}>Import</UiButton>
          </div>
        {/each}
      </div>
    {/if}
  </div>
</section>

<section class="settings-section">
  <div class="section-head">
    <h2 class="section-title">Stack profiles</h2>
  </div>
  <div class="section-body form-stack">
    {#if (draft.profiles ?? []).length > 0}
      <div class="hairline-list">
        {#each draft.profiles ?? [] as p (p.name)}
          <div class="list-row path-row">
            <div class="list-row-main">
              <span class="list-row-title">{p.name}</span>
              <span class="list-row-sub mono">PHP {p.activePhp || 'default'} · {p.defaultEditor || 'auto IDE'}</span>
            </div>
            <div class="row-gap-sm">
              <UiButton size="sm" onclick={() => onApplyProfile(p.name)}>Apply</UiButton>
              <span class="row-hover-actions">
                <UiButton
                  variant="icon"
                  size="sm"
                  icon="trash"
                  title="Delete profile"
                  ariaLabel="Delete profile {p.name}"
                  className="danger"
                  onclick={() => onDeleteProfile(p.name)}
                />
              </span>
            </div>
          </div>
        {/each}
      </div>
    {:else}
      <p class="form-hint">
        No stack profiles saved yet. Save your active PHP version and default editor as a reusable preset.
      </p>
    {/if}
    <div class="path-picker">
      <input
        class="ui-input flex-1"
        type="text"
        aria-label="New stack profile name"
        placeholder="Profile name (e.g. Legacy PHP 7.2)"
        value={profileName}
        oninput={(e) => onProfileNameChange((e.currentTarget as HTMLInputElement).value)}
      />
      <UiButton size="sm" icon="save" disabled={!profileName.trim()} onclick={onSaveProfile}>Save current</UiButton>
    </div>
  </div>
</section>

<style>
  .settings-section {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .section-body {
    padding-top: 12px;
  }
  .form-stack {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .hairline-list {
    display: flex;
    flex-direction: column;
    border-top: 1px solid var(--border);
  }
  .path-row {
    padding-left: 0;
    padding-right: 0;
  }
  .path-picker {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    align-items: center;
  }
  .path-picker input {
    min-width: 160px;
  }
  .stack-check {
    border-bottom: none;
    padding: 4px 0;
    cursor: pointer;
  }
  .stack-check input[type='checkbox'] {
    flex: none;
    accent-color: var(--accent);
  }
</style>
