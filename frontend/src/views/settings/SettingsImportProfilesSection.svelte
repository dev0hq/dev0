<script lang="ts">
  import { UiButton, UiFormField } from '../../components/ui';
  import type { Config, DetectedStack } from '../../lib/types';

  interface Props {
    draft: Config;
    detectedStacks: DetectedStack[];
    importApache: boolean;
    importApachePort: number;
    profileName: string;
    onScanStacks: () => void;
    onBrowseAndScanStack: () => void;
    onImportApacheChange: (v: boolean) => void;
    onImportApachePortChange: (v: number) => void;
    onRunImport: (st: DetectedStack) => void;
    onProfileNameChange: (v: string) => void;
    onSaveProfile: () => void;
    onApplyProfile: (name: string) => void;
    onDeleteProfile: (name: string) => void;
  }

  let {
    draft,
    detectedStacks,
    importApache,
    importApachePort,
    profileName,
    onScanStacks,
    onBrowseAndScanStack,
    onImportApacheChange,
    onImportApachePortChange,
    onRunImport,
    onProfileNameChange,
    onSaveProfile,
    onApplyProfile,
    onDeleteProfile,
  }: Props = $props();
</script>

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
