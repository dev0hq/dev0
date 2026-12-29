<script lang="ts">
  import { UiButton, UiDropdownMenu, UiStatusDot, type UiMenuItem } from '../../components/ui';
  import type { WorkspaceInspection, WorkspaceVaultStatus } from './api';

  interface Props {
    inspection: WorkspaceInspection;
    vaultStatus?: WorkspaceVaultStatus | null;
    isActive: boolean;
    hasOtherActive: boolean;
    busyAction: string;
    onLifecycle: (action: 'up' | 'down' | 'switch') => void;
    onConfirm: (action: 'trust' | 'revoke' | 'migrate') => void;
    onDoctor: () => void;
    onGenerateLock: (portable?: boolean) => void;
    onOpenVault: () => void;
  }

  let {
    inspection,
    vaultStatus = null,
    isActive,
    hasOtherActive,
    busyAction,
    onLifecycle,
    onConfirm,
    onDoctor,
    onGenerateLock,
    onOpenVault,
  }: Props = $props();

  const trustTone = $derived<'ok' | 'warn' | 'err' | 'off'>(
    !inspection.hasManifest
      ? 'off'
      : inspection.trust.trusted
        ? 'ok'
        : inspection.trust.approvedSha256
          ? 'err'
          : 'warn',
  );

  const trustLabel = $derived(
    !inspection.hasManifest
      ? 'No manifest'
      : inspection.trust.trusted
        ? 'Trusted'
        : inspection.trust.approvedSha256
          ? 'Digest changed'
          : 'Untrusted',
  );

  const trustBadgeClass = $derived(
    !inspection.hasManifest
      ? 'badge off'
      : inspection.trust.trusted
        ? 'badge ok'
        : inspection.trust.approvedSha256
          ? 'badge err'
          : 'badge warn',
  );

  const primaryAction = $derived.by(() => {
    if (!inspection.hasManifest) return null;
    if (!inspection.trust.trusted) {
      return {
        label: 'Approve trust',
        icon: 'shield',
        loading: busyAction === 'trust',
        run: () => onConfirm('trust'),
      };
    }
    if (isActive) {
      return {
        label: 'Down',
        icon: 'stop',
        loading: busyAction === 'down',
        run: () => onLifecycle('down'),
      };
    }
    if (hasOtherActive) {
      return {
        label: 'Switch',
        icon: 'layers',
        loading: busyAction === 'switch',
        run: () => onLifecycle('switch'),
      };
    }
    return {
      label: 'Up',
      icon: 'play',
      loading: busyAction === 'up',
      run: () => onLifecycle('up'),
    };
  });

  const overflowItems = $derived.by<UiMenuItem[]>(() => {
    if (!inspection.hasManifest) return [];
    const items: UiMenuItem[] = [
      {
        id: 'up',
        label: 'Up',
        icon: 'play',
        disabled: Boolean(busyAction) || !inspection.trust.trusted,
        onSelect: () => onLifecycle('up'),
      },
      {
        id: 'switch',
        label: 'Switch active',
        icon: 'layers',
        disabled: Boolean(busyAction) || !inspection.trust.trusted || isActive,
        onSelect: () => onLifecycle('switch'),
      },
      {
        id: 'down',
        label: 'Down',
        icon: 'stop',
        disabled: Boolean(busyAction),
        onSelect: () => onLifecycle('down'),
      },
      { kind: 'separator', id: 'sep-lock' },
      {
        id: 'lock',
        label: 'Generate .dev0.lock',
        icon: 'lock',
        shortcut: 'L',
        disabled: Boolean(busyAction),
        onSelect: () => onGenerateLock(false),
      },
      {
        id: 'lock-portable',
        label: 'Generate portable lockfile',
        icon: 'lock',
        disabled: Boolean(busyAction),
        onSelect: () => onGenerateLock(true),
      },
      {
        id: 'vault',
        label: 'Vault (.dev0.vault)…',
        icon: 'key',
        disabled: Boolean(busyAction),
        onSelect: onOpenVault,
      },
    ];
    if (inspection.needsMigration) {
      items.push({
        id: 'migrate',
        label: 'Migrate v3 → v4',
        icon: 'refresh',
        disabled: Boolean(busyAction),
        onSelect: () => onConfirm('migrate'),
      });
    }
    if (inspection.trust.approvedSha256 || inspection.trust.trusted) {
      items.push(
        { kind: 'separator', id: 'sep-danger' },
        {
          id: 'revoke',
          label: 'Revoke trust',
          icon: 'shield',
          danger: true,
          disabled: Boolean(busyAction),
          onSelect: () => onConfirm('revoke'),
        },
      );
    }
    return items;
  });

  const runtimeEntries = $derived.by(() => {
    const rt = inspection.manifest?.runtimes;
    if (!rt) return [];
    return Object.entries(rt).filter(([, v]) => Boolean(v)) as [string, string][];
  });

  const hookEntries = $derived.by(() => {
    const hooks = inspection.manifest?.hooks;
    if (!hooks) return [];
    return Object.entries(hooks).filter(([, cmd]) => Boolean(cmd?.trim())) as [string, string][];
  });

  const hasVault = $derived(Boolean(vaultStatus?.vaultExists ?? inspection.vaultExists));
  const vaultBytes = $derived(vaultStatus?.sizeBytes ?? inspection.vaultSizeBytes ?? 0);
  const unsealedCount = $derived(vaultStatus?.unsealedKeys?.length ?? 0);

  function shortHash(sha?: string): string {
    if (!sha) return '—';
    return sha.length > 16 ? `${sha.slice(0, 12)}…${sha.slice(-4)}` : sha;
  }
</script>

<section class="ws-inspector">
  <header class="ws-head">
    <div class="ws-head-title">
      <UiStatusDot tone={trustTone} />
      <h2 class="ws-title truncate">{inspection.manifest?.name || 'Workspace'}</h2>
      <span class={trustBadgeClass}>{trustLabel}</span>
      {#if isActive}
        <span class="badge ok">Active</span>
      {/if}
      {#if inspection.needsMigration}
        <span class="badge warn">v3 manifest</span>
      {:else if inspection.manifest?.schemaVersion}
        <span class="badge mono">v{inspection.manifest.schemaVersion}</span>
      {/if}
    </div>

    {#if inspection.hasManifest}
      <div class="ws-head-actions">
        {#if primaryAction}
          <UiButton
            size="sm"
            variant="primary"
            icon={primaryAction.icon}
            disabled={Boolean(busyAction)}
            loading={primaryAction.loading}
            onclick={primaryAction.run}
          >
            {primaryAction.label}
          </UiButton>
        {/if}
        <UiButton
          size="sm"
          variant="ghost"
          icon="check-circle"
          disabled={Boolean(busyAction)}
          loading={busyAction === 'doctor'}
          onclick={onDoctor}
        >
          Doctor
        </UiButton>
        <UiDropdownMenu
          items={overflowItems}
          align="end"
          triggerClass="btn btn-sm btn-icon"
          triggerIcon="more"
          ariaLabel="More workspace actions"
          title="More workspace actions"
        />
      </div>
    {/if}
  </header>

  <div class="ws-section">
    <div class="kv-row">
      <span class="muted">Path</span>
      <span class="mono truncate" title={inspection.path}>{inspection.path}</span>
    </div>
    <div class="kv-row">
      <span class="muted">Manifest SHA-256</span>
      <span class="mono" title={inspection.manifestSha256 || ''}>{shortHash(inspection.manifestSha256)}</span>
    </div>
    <div class="kv-row">
      <span class="muted">Approved SHA-256</span>
      <span class="mono" title={inspection.trust.approvedSha256 || ''}>
        {shortHash(inspection.trust.approvedSha256)}
      </span>
    </div>
    <div class="kv-row">
      <span class="muted">Lockfile</span>
      <span class="mono">
        {inspection.lockExists ? `.dev0.lock (${inspection.lock?.generatedAt ?? 'present'})` : 'Missing'}
      </span>
    </div>
    <div class="kv-row">
      <span class="muted">Vault (.dev0.vault)</span>
      <span class="mono">
        {hasVault ? `Sealed (${vaultBytes} B)` : 'Not configured'}{unsealedCount > 0
          ? ` (${unsealedCount} key(s) in OS Keyring)`
          : ''}
      </span>
    </div>
  </div>

  {#if inspection.manifest?.remote || inspection.manifest?.proxy || inspection.manifest?.database || hookEntries.length > 0}
    <div class="ws-section">
      <div class="ws-section-label">Stack &amp; Remote</div>
      {#if inspection.manifest?.remote}
        {const rem = $derived(inspection.manifest.remote)}
        <div class="kv-row">
          <span class="muted">Remote devbox</span>
          <span class="mono truncate">
            {rem.devbox || rem.host || 'Configured'}{rem.workDir ? ` (${rem.workDir})` : ''}{rem.autoUse
              ? ' [auto]'
              : ''}
          </span>
        </div>
      {/if}
      {#if inspection.manifest?.proxy}
        {const px = $derived(inspection.manifest.proxy)}
        <div class="kv-row">
          <span class="muted">Proxy</span>
          <span class="mono">
            {px.engine || 'default'}{px.httpPort ? ` :${px.httpPort}` : ''}{px.httpsPort
              ? `/:${px.httpsPort}`
              : ''}{px.trafficCapture ? ' [capture]' : ''}
          </span>
        </div>
      {/if}
      {#if inspection.manifest?.database}
        {const db = $derived(inspection.manifest.database)}
        <div class="kv-row">
          <span class="muted">Database</span>
          <span class="mono truncate">
            {db.engine || 'db'}{db.name ? ` / ${db.name}` : ''}{db.seedCommand ? ` (seed: ${db.seedCommand})` : ''}
          </span>
        </div>
      {/if}
      {#each hookEntries as [hName, hCmd] (hName)}
        <div class="kv-row">
          <span class="muted">Hook ({hName})</span>
          <span class="mono truncate" title={hCmd}>{hCmd}</span>
        </div>
      {/each}
    </div>
  {/if}

  {#if inspection.trust.reason}
    <div class="ws-note">{inspection.trust.reason}</div>
  {/if}

  {#if runtimeEntries.length > 0 || (inspection.manifest?.services?.length ?? 0) > 0 || (inspection.manifest?.tasks?.length ?? 0) > 0 || (inspection.manifest?.routes?.length ?? 0) > 0}
    <div class="ws-section ws-tags">
      {#each runtimeEntries as [name, ver] (name)}
        <span class="badge mono">{name} {ver}</span>
      {/each}
      {#each inspection.manifest?.services ?? [] as svc (svc)}
        <span class="badge">{svc}</span>
      {/each}
      {#if (inspection.manifest?.tasks?.length ?? 0) > 0}
        <span class="badge">{inspection.manifest?.tasks?.length} tasks</span>
      {/if}
      {#if (inspection.manifest?.routes?.length ?? 0) > 0}
        <span class="badge">{inspection.manifest?.routes?.length} routes</span>
      {/if}
    </div>
  {/if}
</section>

<style>
  .ws-inspector {
    display: flex;
    flex-direction: column;
  }
  .ws-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 8px 14px;
    min-height: 40px;
    border-bottom: 1px solid var(--border);
    flex-wrap: wrap;
  }
  .ws-head-title {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    flex: 1 1 200px;
  }
  .ws-title {
    margin: 0;
    font-size: 0.9286rem;
    font-weight: 600;
  }
  .ws-head-actions {
    display: flex;
    align-items: center;
    gap: 4px;
    flex-shrink: 0;
  }
  .ws-section {
    padding: 8px 14px;
    border-bottom: 1px solid var(--border);
  }
  .ws-section-label {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
    margin-bottom: 4px;
  }
  .ws-note {
    padding: 8px 14px;
    border-bottom: 1px solid var(--border);
    font-size: 0.7857rem;
    color: var(--text-2);
  }
  .ws-tags {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
</style>
