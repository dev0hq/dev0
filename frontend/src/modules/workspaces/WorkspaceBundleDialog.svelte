<script lang="ts">
  import { UiButton, UiDialog, UiFormField, UiTabs } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import { workspacesApi, type BundleDiffPreview, type BundleExportResult, type BundleImportResult } from './api';
  import { resolveBundleOutputPath, sanitizeBundleBaseName, SHA256_RE } from './workspacesHelpers';

  interface Props {
    open: boolean;
    projectDir: string;
    workspaceName?: string;
    onClose: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { open, projectDir, workspaceName = '', onClose, onLog }: Props = $props();

  const modeTabs = [
    { id: 'export', label: 'Export' },
    { id: 'import', label: 'Import' },
  ];

  let tab = $state<'export' | 'import'>('export');
  let outDir = $state('');
  let fileName = $state('team.dev0.bundle');
  let inPath = $state('');
  let expectedSha = $state('');
  let busy = $state(false);
  let errMsg = $state('');
  let copied = $state(false);
  let exportResult = $state.raw<BundleExportResult | null>(null);
  let diffPreview = $state.raw<BundleDiffPreview | null>(null);
  let importResult = $state.raw<BundleImportResult | null>(null);

  const shaTrimmed = $derived(expectedSha.trim());
  const shaValid = $derived(SHA256_RE.test(shaTrimmed));
  const resolvedOutPath = $derived(resolveBundleOutputPath(outDir, fileName));

  $effect(() => {
    if (!open) return;
    outDir = projectDir || '';
    fileName = `${sanitizeBundleBaseName(workspaceName)}.dev0.bundle`;
    inPath = '';
    expectedSha = '';
    errMsg = '';
    copied = false;
    exportResult = null;
    diffPreview = null;
    importResult = null;
  });

  async function pickOutDir() {
    try {
      const picked = await coreApi.pickDirectory('Select export folder', outDir || projectDir || '');
      if (picked) outDir = picked;
    } catch (err) {
      errMsg = String(err);
    }
  }

  async function pickBundleFile() {
    try {
      const picked = await coreApi.pickFile('Select team bundle', 'dev0 bundle', '*.dev0.bundle;*.json');
      if (picked) inPath = picked;
    } catch (err) {
      errMsg = String(err);
    }
  }

  async function copyDigest(digest: string) {
    let ok = await coreApi.setClipboardText(digest).catch(() => false);
    if (!ok && navigator.clipboard?.writeText) {
      ok = await navigator.clipboard.writeText(digest).then(
        () => true,
        () => false,
      );
    }
    if (ok) {
      copied = true;
      setTimeout(() => (copied = false), 1800);
    }
  }

  async function handleExport() {
    if (!resolvedOutPath) return void (errMsg = 'Choose an export folder and filename.');
    busy = true;
    errMsg = '';
    exportResult = null;
    copied = false;
    try {
      const res = await workspacesApi.exportDev0Bundle(projectDir, resolvedOutPath);
      exportResult = res;
      onLog('workspaces', 'ok', `Exported team bundle to ${res.path}`);
    } catch (err) {
      errMsg = String(err);
      onLog('workspaces', 'err', errMsg);
    } finally {
      busy = false;
    }
  }

  async function handlePreview() {
    if (!inPath.trim()) return void (errMsg = 'Choose a .dev0.bundle file to preview.');
    if (!shaValid) return void (errMsg = 'Enter the expected 64-character SHA-256 hex digest.');
    busy = true;
    errMsg = '';
    diffPreview = null;
    try {
      diffPreview = await workspacesApi.previewDev0Bundle(inPath.trim(), shaTrimmed.toLowerCase());
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function handleImport() {
    if (!inPath.trim()) return void (errMsg = 'Choose a .dev0.bundle file to import.');
    if (!shaValid) return void (errMsg = 'Enter the expected 64-character SHA-256 hex digest.');
    busy = true;
    errMsg = '';
    importResult = null;
    try {
      const res = await workspacesApi.importDev0Bundle(inPath.trim(), shaTrimmed.toLowerCase());
      importResult = res;
      onLog('workspaces', 'ok', `Imported verified bundle "${res.name || inPath}"`);
    } catch (err) {
      errMsg = String(err);
      onLog('workspaces', 'err', errMsg);
    } finally {
      busy = false;
    }
  }
</script>

<UiDialog
  {open}
  title="Team Bundle (.dev0.bundle)"
  description="Share manifests, DB/Redis/SSH templates, saved queries, and HTTP collections without secrets."
  width="560px"
  {onClose}
>
  <div class="stack">
    <UiTabs
      variant="segmented"
      size="sm"
      ariaLabel="Team bundle action"
      items={modeTabs}
      value={tab}
      onValueChange={(next) => {
        tab = next as 'export' | 'import';
        errMsg = '';
      }}
    />

    {#if errMsg}
      <div class="inline-banner err" role="alert">{errMsg}</div>
    {/if}

    {#if tab === 'export'}
      <div class="bd-note">Zero secrets included. Passwords, tokens, keys, and vault files are never exported.</div>
      <UiFormField label="Export directory" forId="bundle-out-dir" required={true}>
        <div class="row-gap-sm">
          <input
            id="bundle-out-dir"
            class="ui-input mono flex-1"
            type="text"
            placeholder="Output folder…"
            bind:value={outDir}
          />
          <UiButton size="sm" icon="folder" onclick={() => void pickOutDir()}>Browse</UiButton>
        </div>
      </UiFormField>
      <UiFormField
        label="Bundle filename"
        forId="bundle-filename"
        hint={resolvedOutPath ? `Output: ${resolvedOutPath}` : 'Appends .dev0.bundle automatically.'}
        required={true}
      >
        <input id="bundle-filename" class="ui-input mono" type="text" bind:value={fileName} />
      </UiFormField>
      {#if exportResult}
        <div class="bd-result" role="status">
          <div class="row-between">
            <strong class="text-ok">Bundle exported</strong>
            <span class="mono muted">{exportResult.bytes} bytes</span>
          </div>
          <div class="row-gap-sm mono bd-digest-row">
            <span class="bd-digest" title={exportResult.digestSha256}>{exportResult.digestSha256}</span>
            <UiButton
              size="sm"
              variant="ghost"
              icon={copied ? 'check' : 'copy'}
              onclick={() => void copyDigest(exportResult!.digestSha256)}
            >
              {copied ? 'Copied' : 'Copy'}
            </UiButton>
          </div>
          <div class="mono muted bd-counts">
            {exportResult.dbTemplates} DB · {exportResult.redisTemplates} Redis · {exportResult.sshTemplates} SSH ·
            {exportResult.savedQueries} queries · {exportResult.httpCollections} HTTP
            {#if exportResult.workspaceQueries}
              · {exportResult.workspaceQueries} sql files{/if}
          </div>
        </div>
      {/if}
      <div class="form-actions">
        <UiButton onclick={onClose}>Close</UiButton>
        <UiButton
          variant="primary"
          icon="download"
          loading={busy}
          disabled={busy || !resolvedOutPath}
          onclick={() => void handleExport()}
        >
          Export bundle
        </UiButton>
      </div>
    {:else}
      <div class="bd-note">Fail-closed import verifies the SHA-256 digest and rejects any secret material.</div>
      <UiFormField label="Bundle file" forId="bundle-in-path" required={true}>
        <div class="row-gap-sm">
          <input
            id="bundle-in-path"
            class="ui-input mono flex-1"
            type="text"
            placeholder="Select .dev0.bundle…"
            bind:value={inPath}
          />
          <UiButton size="sm" icon="file" onclick={() => void pickBundleFile()}>Browse</UiButton>
        </div>
      </UiFormField>
      <UiFormField
        label="Expected SHA-256 digest"
        forId="bundle-sha"
        hint="64-character hex digest shared out-of-band by the bundle author."
        error={shaTrimmed && !shaValid ? 'Must be exactly 64 hexadecimal characters.' : ''}
        required={true}
      >
        <input
          id="bundle-sha"
          class="ui-input mono"
          type="text"
          autocomplete="off"
          placeholder="Paste 64-hex SHA-256…"
          bind:value={expectedSha}
        />
      </UiFormField>
      {#if diffPreview}
        <div class="bd-note" role="status">
          <div class="row-between">
            <strong>Dry-run diff ({diffPreview.name || 'bundle'})</strong>
            <span class="mono muted">
              +{diffPreview.created} create · ~{diffPreview.updated} update · ={diffPreview.unchanged} unchanged
            </span>
          </div>
          {#if diffPreview.items.length > 0}
            <div class="bd-diff-list mono">
              {#each diffPreview.items.slice(0, 12) as item (item.id)}
                <div class="bd-diff-row">
                  <span class="badge {item.action === 'create' ? 'ok' : item.action === 'update' ? 'warn' : ''}">
                    {item.action}
                  </span>
                  <span>{item.section}</span>
                  <span class="truncate">{item.label}</span>
                </div>
              {/each}
            </div>
          {/if}
        </div>
      {/if}
      {#if importResult}
        <div class="bd-result" role="status">
          <strong class="text-ok">Imported {importResult.name || 'bundle'}</strong>
          <div class="mono muted bd-counts">
            {importResult.importedDb} DB · {importResult.importedRedis} Redis · {importResult.importedSsh} SSH ·
            {importResult.importedQueries} queries · {importResult.importedHttp} HTTP
          </div>
        </div>
      {/if}
      <div class="form-actions">
        <UiButton onclick={onClose}>Close</UiButton>
        <UiButton
          variant="ghost"
          icon="search"
          loading={busy}
          disabled={busy || !inPath.trim() || !shaValid}
          onclick={() => void handlePreview()}
        >
          Preview diff
        </UiButton>
        <UiButton
          variant="primary"
          icon="upload"
          loading={busy}
          disabled={busy || !inPath.trim() || !shaValid}
          onclick={() => void handleImport()}
        >
          Verify &amp; import
        </UiButton>
      </div>
    {/if}
  </div>
</UiDialog>

<style>
  .bd-note {
    font-size: 0.8571rem;
    color: var(--text-2);
    padding: 7px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
  }
  .bd-result {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 10px;
    border: 1px solid var(--teal);
    border-radius: var(--radius-sm);
    background: var(--teal-bg);
    font-size: 0.8571rem;
  }
  .bd-digest-row {
    font-size: 0.7857rem;
  }
  .bd-digest {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
    color: var(--text);
  }
  .bd-counts {
    font-size: 0.7857rem;
  }
  .bd-diff-list {
    display: flex;
    flex-direction: column;
    gap: 4px;
    margin-top: 6px;
    font-size: 0.7857rem;
    max-height: 140px;
    overflow-y: auto;
  }
  .bd-diff-row {
    display: grid;
    grid-template-columns: auto auto minmax(0, 1fr);
    gap: 6px;
    align-items: center;
  }
</style>
