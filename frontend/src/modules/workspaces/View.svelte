<script lang="ts">
  import { onMount } from 'svelte';
  import { UiAlertDialog, UiButton, UiEmptyState, UiToolbar } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import type { ShellContext } from '../../lib/moduleTypes';
  import type { Site } from '../../lib/types';
  import { loadPref, savePref } from '../../lib/ui';
  import {
    workspacesApi,
    type WorkspaceActionResult,
    type WorkspaceDoctorReport,
    type WorkspaceInspection,
    type WorkspaceVaultStatus,
  } from './api';
  import WorkspacesActionCard from './WorkspacesActionCard.svelte';
  import WorkspacesDetailCard from './WorkspacesDetailCard.svelte';
  import WorkspacesDoctorSection from './WorkspacesDoctorSection.svelte';
  import WorkspacesSitePicker from './WorkspacesSitePicker.svelte';
  import WorkspacesVaultModal from './WorkspacesVaultModal.svelte';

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
  let localSites = $state.raw<Site[]>([]);
  let sitesLoading = $state(false);
  let sitesErr = $state('');
  let inspection = $state.raw<WorkspaceInspection | null>(null);
  let vaultStatus = $state.raw<WorkspaceVaultStatus | null>(null);
  let vaultModalOpen = $state(false);
  let doctor = $state.raw<WorkspaceDoctorReport | null>(null);
  let actionResult = $state.raw<WorkspaceActionResult | null>(null);
  let activeWorkspaceDir = $state('');
  let loading = $state(false);
  let busyAction = $state('');
  let errMsg = $state('');
  let confirmAction = $state<'trust' | 'revoke' | 'migrate' | null>(null);

  const isActiveWorkspace = $derived(
    Boolean(
      inspection?.path && activeWorkspaceDir && inspection.path.toLowerCase() === activeWorkspaceDir.toLowerCase(),
    ),
  );

  const trustHookEntries = $derived.by(() => {
    const hooks = inspection?.manifest?.hooks;
    if (!hooks) return [];
    return Object.entries(hooks).filter(([, cmd]) => Boolean(cmd?.trim())) as [string, string][];
  });

  function rememberDir(dir: string) {
    const trimmed = dir.trim();
    if (!trimmed) return;
    savePref('workspacesLastDir', trimmed);
    const next = [trimmed, ...recentDirs.filter((d) => d !== trimmed)].slice(0, 5);
    recentDirs = next;
    savePref('workspacesRecentDirs', JSON.stringify(next));
  }

  async function loadSites() {
    sitesLoading = true;
    sitesErr = '';
    try {
      const listed = await workspacesApi.listLocalSites();
      localSites = listed;
    } catch (err) {
      const cached = ctx.getData<Site[]>('sites', []);
      if (cached.length > 0 && localSites.length === 0) localSites = cached;
      sitesErr = String(err);
      ctx.pushLog('workspaces', 'warn', `Failed to list local sites: ${sitesErr}`);
    } finally {
      sitesLoading = false;
    }
  }

  async function inspect(target?: string) {
    const dir = (target ?? projectDir).trim();
    if (!dir) return;
    const switched = Boolean(inspection?.path && inspection.path.toLowerCase() !== dir.toLowerCase());
    projectDir = dir;
    loading = true;
    errMsg = '';
    try {
      const [res, vStatus] = await Promise.all([
        workspacesApi.inspectWorkspace(dir),
        workspacesApi.getWorkspaceVaultStatus(dir).catch(() => null),
      ]);
      inspection = res;
      vaultStatus = vStatus;
      doctor = null;
      rememberDir(dir);
    } catch (err) {
      if (switched) {
        inspection = null;
        vaultStatus = null;
        doctor = null;
      }
      errMsg = String(err);
      ctx.pushLog('workspaces', 'err', errMsg);
    } finally {
      loading = false;
    }
  }

  async function pickFolder() {
    try {
      const picked = await coreApi.pickDirectory('Select workspace folder', projectDir || '');
      if (picked) await inspect(picked);
    } catch (err) {
      errMsg = String(err);
      ctx.pushLog('workspaces', 'err', errMsg);
    }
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
        ctx.pushLog('workspaces', 'ok', `Migrated .dev0.json to v3 in ${dir}`);
      }
      await inspect(dir);
    } catch (err) {
      errMsg = String(err);
      ctx.pushLog('workspaces', 'err', errMsg);
    } finally {
      busyAction = '';
    }
  }

  async function refreshActive() {
    try {
      activeWorkspaceDir = (await workspacesApi.activeWorkspace()) || '';
    } catch {
      activeWorkspaceDir = '';
    }
  }

  async function runLifecycle(action: 'up' | 'down' | 'switch') {
    if (!inspection?.path) return;
    if ((action === 'up' || action === 'switch') && !inspection.trust.trusted) {
      errMsg = 'Approve trust before starting or switching this workspace.';
      return;
    }
    busyAction = action;
    errMsg = '';
    try {
      const res =
        action === 'up'
          ? await workspacesApi.workspaceUp(inspection.path)
          : action === 'down'
            ? await workspacesApi.workspaceDown(inspection.path)
            : await workspacesApi.workspaceSwitch(inspection.path);
      actionResult = res;
      if (action === 'switch' || res.active) {
        activeWorkspaceDir = res.path || inspection.path;
      } else if (action === 'down' && isActiveWorkspace) {
        activeWorkspaceDir = '';
      }
      ctx.pushLog(
        'workspaces',
        res.errors?.length ? 'warn' : 'ok',
        `Workspace ${action} finished${res.errors?.length ? ` (${res.errors.length} error(s))` : ''}`,
      );
    } catch (err) {
      errMsg = String(err);
      ctx.pushLog('workspaces', 'err', errMsg);
    } finally {
      busyAction = '';
    }
  }

  onMount(() => {
    void loadSites();
    void refreshActive();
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
        <span class="muted">.dev0.json v3</span>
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
    <WorkspacesSitePicker
      {projectDir}
      sites={localSites}
      {sitesLoading}
      {sitesErr}
      {recentDirs}
      onDirChange={(next) => (projectDir = next)}
      onInspect={(dir) => void inspect(dir)}
      onRetrySites={() => void loadSites()}
    />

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
          description="Enter or browse to a project folder to verify .dev0.json v3 trust, drift, lockfile, and .env.example keys."
          centered={true}
        />
      {/if}
    {:else}
      <WorkspacesDetailCard
        {inspection}
        {vaultStatus}
        isActive={isActiveWorkspace}
        {busyAction}
        onLifecycle={(action) => void runLifecycle(action)}
        onConfirm={(action) => (confirmAction = action)}
        onDoctor={() => void runDoctor()}
        onGenerateLock={() => void generateLock()}
        onOpenVault={() => (vaultModalOpen = true)}
      />

      {#if actionResult}
        <WorkspacesActionCard result={actionResult} onDismiss={() => (actionResult = null)} />
      {/if}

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
      : 'Migrate .dev0.json to v3?'}
  description={confirmAction === 'trust'
    ? 'Trust pins this workspace to the exact SHA-256 digest of its current .dev0.json. Any future edit will require re-approval.'
    : confirmAction === 'revoke'
      ? 'Revoking trust blocks execution of workspace-declared commands until re-approved.'
      : 'Upgrades .dev0.json to schemaVersion 3 atomically and saves a backup copy of the v2 manifest.'}
  onClose={() => (confirmAction = null)}
>
  {#snippet body()}
    {#if inspection}
      <div class="ws-dialog-meta mono">
        <div>Path: {inspection.path}</div>
        {#if confirmAction === 'trust' && inspection.manifestSha256}
          <div>SHA-256: {inspection.manifestSha256}</div>
        {/if}
        {#if confirmAction === 'trust' && trustHookEntries.length > 0}
          <div class="ws-trust-hooks">
            <div class="ws-trust-hooks-title">Declared lifecycle hooks that will run on Up / Down:</div>
            {#each trustHookEntries as [hName, hCmd] (hName)}
              <div>{hName}: {hCmd}</div>
            {/each}
          </div>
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
          : 'Migrate to v3'}
    </UiButton>
  {/snippet}
</UiAlertDialog>

{#if inspection?.path}
  <WorkspacesVaultModal
    open={vaultModalOpen}
    projectDir={inspection.path}
    {vaultStatus}
    onClose={() => (vaultModalOpen = false)}
    onCompleted={(action, res) => {
      ctx.pushLog(
        'workspaces',
        'ok',
        action === 'seal'
          ? `Sealed ${res.secretCount} secret(s) into .dev0.vault`
          : `Unsealed ${res.secretCount} secret(s) into OS Keyring`,
      );
      if (inspection?.path) void inspect(inspection.path);
    }}
  />
{/if}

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
  .ws-trust-hooks {
    margin-top: 4px;
    padding-top: 6px;
    border-top: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .ws-trust-hooks-title {
    color: var(--accent);
    font-family: var(--font-ui);
    font-weight: 600;
  }
</style>
