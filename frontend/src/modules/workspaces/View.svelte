<script lang="ts">
  import { onMount } from 'svelte';
  import { UiAlertDialog, UiButton, UiEmptyState, UiStatusDot, UiToolbar } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import type { ShellContext } from '../../lib/moduleTypes';
  import { loadPref, savePref } from '../../lib/ui';
  import { workspacesApi, type WorkspaceDoctorReport, type WorkspaceInspection } from './api';
  import WorkspacesDoctorSection from './WorkspacesDoctorSection.svelte';

  let { ctx }: { ctx: ShellContext } = $props();

  function loadRecentDirs(): string[] {
    try {
      const parsed: unknown = JSON.parse(loadPref('workspacesRecentDirs', '[]'));
      return Array.isArray(parsed) ? parsed.filter((x): x is string => typeof x === 'string') : [];
    } catch {
      return [];
    }
  }

  let projectDir = $state(loadPref('workspacesLastDir', ''));
  let recentDirs = $state.raw<string[]>(loadRecentDirs());
  let inspection = $state.raw<WorkspaceInspection | null>(null);
  let doctor = $state.raw<WorkspaceDoctorReport | null>(null);
  let loading = $state(false);
  let busyAction = $state('');
  let errMsg = $state('');
  let confirmAction = $state<'trust' | 'revoke' | 'migrate' | null>(null);

  const trustTone = $derived<'ok' | 'warn' | 'err' | 'off'>(
    !inspection?.hasManifest
      ? 'off'
      : inspection.trust.trusted
        ? 'ok'
        : inspection.trust.approvedSha256
          ? 'err'
          : 'warn',
  );

  const trustLabel = $derived(
    !inspection?.hasManifest
      ? 'No manifest'
      : inspection.trust.trusted
        ? 'Trusted'
        : inspection.trust.approvedSha256
          ? 'Digest changed'
          : 'Untrusted',
  );

  const runtimeEntries = $derived.by(() => {
    const rt = inspection?.manifest?.runtimes;
    if (!rt) return [];
    return Object.entries(rt).filter(([, v]) => Boolean(v)) as [string, string][];
  });

  function rememberDir(dir: string) {
    const trimmed = dir.trim();
    if (!trimmed) return;
    savePref('workspacesLastDir', trimmed);
    const next = [trimmed, ...recentDirs.filter((d) => d !== trimmed)].slice(0, 5);
    recentDirs = next;
    savePref('workspacesRecentDirs', JSON.stringify(next));
  }

  function shortHash(sha?: string): string {
    if (!sha) return '—';
    return sha.length > 16 ? `${sha.slice(0, 12)}…${sha.slice(-4)}` : sha;
  }

  async function inspect(target?: string) {
    const dir = (target ?? projectDir).trim();
    if (!dir) return;
    projectDir = dir;
    loading = true;
    errMsg = '';
    try {
      const res = await workspacesApi.inspectWorkspace(dir);
      inspection = res;
      doctor = null;
      rememberDir(dir);
    } catch (err) {
      errMsg = String(err);
      ctx.pushLog('workspaces', 'err', errMsg);
    } finally {
      loading = false;
    }
  }

  async function pickFolder() {
    const picked = await coreApi.pickDirectory('Select workspace folder', projectDir || '');
    if (picked) await inspect(picked);
  }

  async function runDoctor() {
    if (!inspection?.path) return;
    busyAction = 'doctor';
    errMsg = '';
    try {
      doctor = await workspacesApi.workspaceDoctor(inspection.path);
      ctx.pushLog('workspaces', doctor.ok ? 'ok' : 'warn', `Doctor completed (${doctor.checks.length} checks)`);
    } catch (err) {
      errMsg = String(err);
      ctx.pushLog('workspaces', 'err', errMsg);
    } finally {
      busyAction = '';
    }
  }

  async function generateLock() {
    if (!inspection?.path) return;
    busyAction = 'lock';
    errMsg = '';
    try {
      await workspacesApi.generateWorkspaceLock(inspection.path);
      ctx.pushLog('workspaces', 'ok', 'Generated .dev0.lock');
      await inspect(inspection.path);
      if (doctor) await runDoctor();
    } catch (err) {
      errMsg = String(err);
      ctx.pushLog('workspaces', 'err', errMsg);
    } finally {
      busyAction = '';
    }
  }

  async function executeConfirmed() {
    const action = confirmAction;
    const dir = inspection?.path;
    confirmAction = null;
    if (!action || !dir) return;
    busyAction = action;
    errMsg = '';
    try {
      if (action === 'trust') {
        await workspacesApi.trustWorkspace(dir);
        ctx.pushLog('workspaces', 'ok', `Trusted workspace ${dir}`);
      } else if (action === 'revoke') {
        await workspacesApi.revokeWorkspaceTrust(dir);
        ctx.pushLog('workspaces', 'ok', `Revoked trust for ${dir}`);
      } else {
        await workspacesApi.migrateWorkspaceManifest(dir);
        ctx.pushLog('workspaces', 'ok', `Migrated .dev0.json to v2 in ${dir}`);
      }
      await inspect(dir);
    } catch (err) {
      errMsg = String(err);
      ctx.pushLog('workspaces', 'err', errMsg);
    } finally {
      busyAction = '';
    }
  }

  onMount(() => {
    if (projectDir.trim() && coreApi.isDesktop()) {
      void inspect(projectDir);
    }
  });
</script>

<div class="workbench">
  <UiToolbar title="Workspaces">
    {#snippet meta()}
      {#if inspection}
        <span class="mono muted truncate">{inspection.manifest?.name || inspection.path}</span>
      {:else}
        <span class="muted">.dev0.json v2</span>
      {/if}
    {/snippet}
    {#snippet actions()}
      <UiButton
        size="sm"
        icon="search"
        disabled={loading || !projectDir.trim()}
        {loading}
        onclick={() => void inspect()}
      >
        Inspect
      </UiButton>
      {#if coreApi.isDesktop()}
        <UiButton size="sm" onclick={() => void pickFolder()}>Browse…</UiButton>
      {/if}
    {/snippet}
  </UiToolbar>

  {#if errMsg}
    <div class="inline-banner err" role="alert">
      <span class="err-text">{errMsg}</span>
      {#if projectDir.trim()}
        <UiButton size="sm" onclick={() => void inspect()}>Retry</UiButton>
      {/if}
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={() => (errMsg = '')} />
    </div>
  {/if}

  <div class="ws-body">
    <form
      class="ws-picker"
      onsubmit={(e) => {
        e.preventDefault();
        void inspect();
      }}
    >
      <input
        class="ws-path-in mono"
        type="text"
        aria-label="Workspace directory path"
        placeholder="C:\path\to\project (contains .dev0.json)"
        bind:value={projectDir}
      />
      {#if recentDirs.length > 0}
        <div class="ws-recent">
          {#each recentDirs as dir (dir)}
            <button type="button" class="ws-chip mono" title={dir} onclick={() => void inspect(dir)}>
              {dir.split(/[\\/]/).filter(Boolean).pop() ?? dir}
            </button>
          {/each}
        </div>
      {/if}
    </form>

    {#if !inspection}
      {#if errMsg}
        <UiEmptyState
          icon="alert-circle"
          title="Could not inspect workspace"
          description="Check the directory path and permissions, then retry."
          centered={true}
        />
      {:else}
        <UiEmptyState
          icon="layers"
          title="Inspect a workspace manifest"
          description="Enter or browse to a project folder to verify .dev0.json v2 trust, drift, lockfile, and .env.example keys."
          centered={true}
        />
      {/if}
    {:else}
      <section class="ws-card">
        <div class="ws-card-head">
          <div class="row-gap">
            <UiStatusDot tone={trustTone} />
            <strong class="ws-title">{inspection.manifest?.name || 'Workspace'}</strong>
            <span class="ws-badge">{trustLabel}</span>
            {#if inspection.migratedFromV1}
              <span class="ws-badge warn">v1 manifest</span>
            {:else if inspection.manifest?.schemaVersion}
              <span class="ws-badge mono">v{inspection.manifest.schemaVersion}</span>
            {/if}
          </div>
          <div class="row-gap-sm">
            {#if inspection.hasManifest}
              <UiButton
                size="sm"
                variant={inspection.trust.trusted ? 'default' : 'primary'}
                icon="shield"
                disabled={Boolean(busyAction) || inspection.trust.trusted}
                onclick={() => (confirmAction = 'trust')}
              >
                {inspection.trust.trusted ? 'Trusted' : 'Approve trust'}
              </UiButton>
              {#if inspection.trust.approvedSha256 || inspection.trust.trusted}
                <UiButton
                  size="sm"
                  variant="danger"
                  disabled={Boolean(busyAction)}
                  onclick={() => (confirmAction = 'revoke')}
                >
                  Revoke
                </UiButton>
              {/if}
              <UiButton
                size="sm"
                icon="check-circle"
                disabled={Boolean(busyAction)}
                loading={busyAction === 'doctor'}
                onclick={() => void runDoctor()}
              >
                Doctor
              </UiButton>
              <UiButton
                size="sm"
                icon="lock"
                disabled={Boolean(busyAction)}
                loading={busyAction === 'lock'}
                onclick={() => void generateLock()}
              >
                Generate .dev0.lock
              </UiButton>
              {#if inspection.migratedFromV1}
                <UiButton
                  size="sm"
                  disabled={Boolean(busyAction)}
                  loading={busyAction === 'migrate'}
                  onclick={() => (confirmAction = 'migrate')}
                >
                  Migrate v1 → v2
                </UiButton>
              {/if}
            {/if}
          </div>
        </div>

        <div class="ws-kv-grid">
          <div class="ws-kv">
            <span class="ws-k">Path</span>
            <span class="ws-v mono truncate" title={inspection.path}>{inspection.path}</span>
          </div>
          <div class="ws-kv">
            <span class="ws-k">Manifest SHA-256</span>
            <span class="ws-v mono" title={inspection.manifestSha256 || ''}>
              {shortHash(inspection.manifestSha256)}
            </span>
          </div>
          <div class="ws-kv">
            <span class="ws-k">Approved SHA-256</span>
            <span class="ws-v mono" title={inspection.trust.approvedSha256 || ''}>
              {shortHash(inspection.trust.approvedSha256)}
            </span>
          </div>
          <div class="ws-kv">
            <span class="ws-k">Lockfile</span>
            <span class="ws-v mono">
              {inspection.lockExists ? `.dev0.lock (${inspection.lock?.generatedAt ?? 'present'})` : 'Missing'}
            </span>
          </div>
        </div>

        {#if inspection.trust.reason}
          <div class="ws-note">{inspection.trust.reason}</div>
        {/if}

        {#if runtimeEntries.length > 0 || (inspection.manifest?.services?.length ?? 0) > 0 || (inspection.manifest?.tasks?.length ?? 0) > 0}
          <div class="ws-meta-row">
            {#each runtimeEntries as [name, ver] (name)}
              <span class="ws-badge mono">{name}: {ver}</span>
            {/each}
            {#each inspection.manifest?.services ?? [] as svc (svc)}
              <span class="ws-badge">svc: {svc}</span>
            {/each}
            {#if (inspection.manifest?.tasks?.length ?? 0) > 0}
              <span class="ws-badge">{inspection.manifest?.tasks?.length} tasks</span>
            {/if}
            {#if (inspection.manifest?.routes?.length ?? 0) > 0}
              <span class="ws-badge">{inspection.manifest?.routes?.length} routes</span>
            {/if}
          </div>
        {/if}
      </section>

      {#if doctor}
        <WorkspacesDoctorSection {doctor} />
      {/if}
    {/if}
  </div>
</div>

<UiAlertDialog
  open={confirmAction !== null}
  title={confirmAction === 'trust'
    ? 'Approve workspace trust?'
    : confirmAction === 'revoke'
      ? 'Revoke workspace trust?'
      : 'Migrate .dev0.json to v2?'}
  description={confirmAction === 'trust'
    ? 'Trust pins this workspace to the exact SHA-256 digest of its current .dev0.json. Any future edit will require re-approval.'
    : confirmAction === 'revoke'
      ? 'Revoking trust blocks execution of workspace-declared commands until re-approved.'
      : 'Upgrades .dev0.json to schemaVersion 2 atomically and saves a backup copy of the v1 manifest.'}
  onClose={() => (confirmAction = null)}
>
  {#snippet body()}
    {#if inspection}
      <div class="ws-dialog-meta mono">
        <div>Path: {inspection.path}</div>
        {#if confirmAction === 'trust' && inspection.manifestSha256}
          <div>SHA-256: {inspection.manifestSha256}</div>
        {/if}
      </div>
    {/if}
  {/snippet}
  {#snippet actions()}
    <UiButton onclick={() => (confirmAction = null)}>Cancel</UiButton>
    <UiButton variant={confirmAction === 'revoke' ? 'danger' : 'primary'} onclick={() => void executeConfirmed()}>
      {confirmAction === 'trust'
        ? 'Approve & pin digest'
        : confirmAction === 'revoke'
          ? 'Revoke trust'
          : 'Migrate to v2'}
    </UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .ws-body {
    flex: 1;
    min-height: 0;
    overflow: auto;
    padding: 12px 14px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .ws-picker {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .ws-path-in {
    height: var(--input-h);
    padding: 0 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.8571rem;
  }
  .ws-path-in:focus-visible {
    outline: 2px solid transparent;
    outline-offset: -2px;
    border-color: var(--accent-border);
    box-shadow: var(--focus-ring);
  }
  .ws-recent,
  .ws-meta-row {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .ws-chip {
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--surface);
    color: var(--text-2);
    padding: 2px 8px;
    font-size: 0.7857rem;
    cursor: pointer;
  }
  .ws-chip:hover {
    background: var(--surface-hover);
    color: var(--text);
  }
  .ws-card {
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    background: var(--surface);
    padding: var(--panel-pad);
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .ws-card-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
  }
  .ws-title {
    font-size: 1rem;
    font-weight: 600;
  }
  .ws-badge {
    font-size: 0.7857rem;
    padding: 2px 7px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border);
    background: var(--surface-2);
    color: var(--text-2);
  }
  .ws-badge.warn {
    border-color: var(--accent-border);
    background: var(--accent-bg);
    color: var(--banner-warn-fg);
  }
  .ws-kv-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
    gap: 8px 14px;
  }
  .ws-kv {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .ws-k {
    font-size: 0.7857rem;
    color: var(--muted);
  }
  .ws-v {
    font-size: 0.8571rem;
    color: var(--text);
  }
  .ws-note {
    font-size: 0.8571rem;
    color: var(--text-2);
    padding: 6px 10px;
    border-radius: var(--radius-sm);
    background: var(--surface-2);
  }
  .ws-dialog-meta {
    font-size: 0.7857rem;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
    color: var(--text-2);
    overflow-wrap: anywhere;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .err-text {
    overflow-wrap: anywhere;
    flex: 1;
    min-width: 0;
  }
</style>
