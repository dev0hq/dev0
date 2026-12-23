<script lang="ts">
  import { onMount } from 'svelte';
  import { UiButton, UiEmptyState, UiSplitPane, UiToolbar } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import type { ShellContext } from '../../lib/moduleTypes';
  import type { Site } from '../../lib/types';
  import { loadPref } from '../../lib/ui';
  import {
    workspacesApi,
    type WorkspaceActionResult,
    type WorkspaceDoctorReport,
    type WorkspaceInspection,
    type WorkspaceVaultStatus,
  } from './api';
  import WorkspaceBundleDialog from './WorkspaceBundleDialog.svelte';
  import WorkspaceOverlaysPanel from './WorkspaceOverlaysPanel.svelte';
  import { loadRecentWorkspaceDirs, rememberWorkspaceDir, shortDirLabel } from './workspacesHelpers';
  import WorkspacesActionCard from './WorkspacesActionCard.svelte';
  import WorkspacesConfirmDialog from './WorkspacesConfirmDialog.svelte';
  import WorkspacesDetailCard from './WorkspacesDetailCard.svelte';
  import WorkspacesDoctorSection from './WorkspacesDoctorSection.svelte';
  import WorkspacesSitePicker, { type WorkspaceRailEntry } from './WorkspacesSitePicker.svelte';
  import WorkspacesVaultModal from './WorkspacesVaultModal.svelte';

  let { ctx }: { ctx: ShellContext } = $props();

  let projectDir = $state(loadPref('workspacesLastDir', ''));
  let recentDirs = $state.raw<string[]>(loadRecentWorkspaceDirs());
  let loadedSites = $state.raw<Site[] | null>(null);
  let sitesLoading = $state(false);
  let sitesErr = $state('');
  let inspection = $state.raw<WorkspaceInspection | null>(null);
  let vaultStatus = $state.raw<WorkspaceVaultStatus | null>(null);
  let vaultModalOpen = $state(false);
  let bundleModalOpen = $state(false);
  let doctor = $state.raw<WorkspaceDoctorReport | null>(null);
  let actionResult = $state.raw<WorkspaceActionResult | null>(null);
  let activeWorkspaceOverride = $state<string | null>(null);
  let loading = $state(false);
  let busyAction = $state('');
  let errMsg = $state('');
  let confirmAction = $state<'trust' | 'revoke' | 'migrate' | null>(null);

  const activeWorkspaceDir = $derived(
    activeWorkspaceOverride ?? ctx.getData<{ activeWorkspace?: string }>('workspaces', {}).activeWorkspace ?? '',
  );
  const localSites = $derived(loadedSites ?? ctx.getData<Site[]>('sites', []));

  const isActiveWorkspace = $derived(
    Boolean(
      inspection?.path && activeWorkspaceDir && inspection.path.toLowerCase() === activeWorkspaceDir.toLowerCase(),
    ),
  );
  const hasOtherActive = $derived(Boolean(activeWorkspaceDir && !isActiveWorkspace));

  const railEntries = $derived.by<WorkspaceRailEntry[]>(() => {
    const out: WorkspaceRailEntry[] = [];
    const seen = new Set<string>();
    for (const s of localSites) {
      const key = s.path.trim().toLowerCase();
      if (!key || seen.has(key)) continue;
      seen.add(key);
      out.push({ path: s.path, label: s.domain || s.name, subtitle: s.path, isSite: true });
    }
    for (const dir of recentDirs) {
      const key = dir.trim().toLowerCase();
      if (!key || seen.has(key)) continue;
      seen.add(key);
      out.push({ path: dir, label: shortDirLabel(dir), subtitle: dir, isSite: false });
    }
    return out;
  });

  const trustHookEntries = $derived.by(() => {
    const hooks = inspection?.manifest?.hooks;
    if (!hooks) return [];
    return Object.entries(hooks).filter(([, cmd]) => Boolean(cmd?.trim())) as [string, string][];
  });

  function rememberDir(dir: string) {
    recentDirs = rememberWorkspaceDir(recentDirs, dir);
  }

  async function loadSites() {
    sitesLoading = true;
    sitesErr = '';
    try {
      loadedSites = await workspacesApi.listLocalSites();
    } catch (err) {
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

  async function generateLock(portable = false) {
    if (!inspection?.path) return;
    busyAction = 'lock';
    errMsg = '';
    try {
      if (portable) {
        await workspacesApi.generateWorkspaceLockPortable(inspection.path);
        ctx.pushLog('workspaces', 'ok', 'Generated portable .dev0.lock');
      } else {
        await workspacesApi.generateWorkspaceLock(inspection.path);
        ctx.pushLog('workspaces', 'ok', 'Generated .dev0.lock');
      }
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
        ctx.pushLog('workspaces', 'ok', `Migrated .dev0.json to v4 in ${dir}`);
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
      activeWorkspaceOverride = (await workspacesApi.activeWorkspace()) || '';
    } catch {
      activeWorkspaceOverride = '';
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
        activeWorkspaceOverride = res.path || inspection.path;
      } else if (action === 'down' && isActiveWorkspace) {
        activeWorkspaceOverride = '';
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

  function handleKeydown(e: KeyboardEvent) {
    if (confirmAction !== null || vaultModalOpen || bundleModalOpen || e.ctrlKey || e.metaKey || e.altKey) return;
    const target = e.target as HTMLElement | null;
    if (target && (['INPUT', 'TEXTAREA', 'SELECT'].includes(target.tagName) || target.isContentEditable)) return;

    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      if (railEntries.length === 0) return;
      e.preventDefault();
      const idx = railEntries.findIndex((r) => r.path.toLowerCase() === projectDir.trim().toLowerCase());
      const step = e.key === 'ArrowDown' ? 1 : -1;
      const nextIdx =
        idx < 0 ? (step > 0 ? 0 : railEntries.length - 1) : (idx + step + railEntries.length) % railEntries.length;
      void inspect(railEntries[nextIdx].path);
      return;
    }
    if (!inspection?.hasManifest || busyAction) return;
    if (e.key === 'Enter') {
      e.preventDefault();
      if (!inspection.trust.trusted) confirmAction = 'trust';
      else void runLifecycle(isActiveWorkspace ? 'down' : hasOtherActive ? 'switch' : 'up');
    } else if (e.key === 'd' || e.key === 'D') {
      e.preventDefault();
      void runDoctor();
    } else if (e.key === 'l' || e.key === 'L') {
      e.preventDefault();
      void generateLock(false);
    }
  }

  onMount(() => {
    void loadSites();
    void refreshActive();
    const initialDir = (projectDir || activeWorkspaceDir).trim();
    if (initialDir) {
      projectDir = initialDir;
      if (coreApi.isDesktop()) {
        void inspect(initialDir);
      }
    }
  });
</script>

<svelte:window onkeydown={handleKeydown} />

<div class="workbench">
  <UiToolbar title="Workspaces">
    {#snippet meta()}
      {#if inspection}
        <span class="mono muted truncate">{inspection.manifest?.name || inspection.path}</span>
      {:else}
        <span class="muted">.dev0.json v4</span>
      {/if}
    {/snippet}
    {#snippet actions()}
      <UiButton size="sm" variant="ghost" icon="archive" onclick={() => (bundleModalOpen = true)}>Bundle</UiButton>
      <UiButton
        size="sm"
        variant="ghost"
        icon="refresh"
        disabled={loading || !projectDir.trim()}
        {loading}
        onclick={() => void inspect()}
      >
        Inspect
      </UiButton>
    {/snippet}
  </UiToolbar>

  {#if errMsg}
    <div class="inline-banner err" role="alert">
      <span class="err-text">{errMsg}</span>
      {#if projectDir.trim()}
        <UiButton size="sm" variant="ghost" onclick={() => void inspect()}>Retry</UiButton>
      {/if}
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={() => (errMsg = '')} />
    </div>
  {/if}

  <div class="ws-split-wrap">
    <UiSplitPane
      storageKey="workspacesSplit"
      defaultSize={260}
      minFirst={210}
      maxFirst={380}
      ariaLabel="Resize workspaces rail"
    >
      {#snippet first()}
        <WorkspacesSitePicker
          {projectDir}
          {activeWorkspaceDir}
          entries={railEntries}
          {sitesLoading}
          {sitesErr}
          onDirChange={(next) => (projectDir = next)}
          onInspect={(dir) => void inspect(dir)}
          onPickFolder={() => void pickFolder()}
          onRetrySites={() => void loadSites()}
        />
      {/snippet}

      {#snippet second()}
        <div class="ws-pane">
          {#if !inspection}
            <UiEmptyState
              icon={errMsg ? 'alert-circle' : 'layers'}
              title={errMsg ? 'Could not inspect workspace' : 'Select a workspace'}
              description={errMsg
                ? 'Check the directory path and permissions, then retry.'
                : 'Pick a local site from the rail or browse to a folder containing .dev0.json v4.'}
              centered={true}
            />
          {:else}
            <WorkspacesDetailCard
              {inspection}
              {vaultStatus}
              isActive={isActiveWorkspace}
              {hasOtherActive}
              {busyAction}
              onLifecycle={(action) => void runLifecycle(action)}
              onConfirm={(action) => (confirmAction = action)}
              onDoctor={() => void runDoctor()}
              onGenerateLock={(portable) => void generateLock(portable)}
              onOpenVault={() => (vaultModalOpen = true)}
            />

            {#if inspection.path}
              <WorkspaceOverlaysPanel
                projectDir={inspection.path}
                manifestSha={inspection.manifestSha256}
                onApplied={() => {
                  if (inspection?.path) void inspect(inspection.path);
                }}
                onLog={(src, lvl, msg) => ctx.pushLog(src, lvl, msg)}
              />
            {/if}

            {#if actionResult}
              <WorkspacesActionCard result={actionResult} onDismiss={() => (actionResult = null)} />
            {/if}

            {#if doctor}
              <WorkspacesDoctorSection {doctor} />
            {/if}
          {/if}
        </div>
      {/snippet}
    </UiSplitPane>
  </div>
</div>

<WorkspacesConfirmDialog
  action={confirmAction}
  {inspection}
  {trustHookEntries}
  onClose={() => (confirmAction = null)}
  onConfirm={() => void executeConfirmed()}
/>

<WorkspaceBundleDialog
  open={bundleModalOpen}
  projectDir={inspection?.path ?? projectDir}
  workspaceName={inspection?.manifest?.name ?? ''}
  onClose={() => (bundleModalOpen = false)}
  onLog={(src, lvl, msg) => ctx.pushLog(src, lvl, msg)}
/>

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
  .ws-split-wrap {
    flex: 1 1 auto;
    min-height: 0;
    display: flex;
  }
  .ws-pane {
    height: 100%;
    overflow: auto;
    display: flex;
    flex-direction: column;
  }
  .err-text {
    overflow-wrap: anywhere;
    flex: 1;
    min-width: 0;
  }
</style>
