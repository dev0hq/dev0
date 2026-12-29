<script lang="ts">
  import { UiButton, UiEmptyState, UiMetaRow, UiTabs, type UiTabItem } from '../../components/ui';
  import type { BackupInfo, DBConnection } from '../../lib/types';
  import DbBackupSchedulesPanel from './DbBackupSchedulesPanel.svelte';
  import DbEncryptedRestoreDialog from './DbEncryptedRestoreDialog.svelte';
  import { formatBytes } from './dbHelpers';

  interface Props {
    active: DBConnection | null;
    backups: BackupInfo[];
    pruning?: boolean;
    onRestoreBackup: (b: BackupInfo) => void;
    onRestoreSQL?: (b: BackupInfo) => void;
    onDeleteBackup?: (b: BackupInfo) => void;
    onPruneBackups: () => void;
    onEncryptedRestored?: (connId: string) => void;
    onBackupExported?: () => void;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let {
    active,
    backups,
    pruning = false,
    onRestoreBackup,
    onRestoreSQL,
    onDeleteBackup,
    onPruneBackups,
    onEncryptedRestored,
    onBackupExported,
    onLog,
  }: Props = $props();

  let matchActiveOnly = $state(false);
  let encDialogOpen = $state(false);
  let encInitialPath = $state('');
  let enc2DialogOpen = $state(false);
  let enc2Mode = $state<'export' | 'restore'>('export');
  let enc2InitialPath = $state('');
  let Enc2DialogComp = $state.raw<typeof import('./DbEncryptedBackupV2Dialog.svelte').default | null>(null);
  let viewTab = $state<'backups' | 'schedules'>('backups');

  async function openEnc2Dialog(mode: 'export' | 'restore', path = '') {
    enc2Mode = mode;
    enc2InitialPath = path;
    if (!Enc2DialogComp) {
      const mod = await import('./DbEncryptedBackupV2Dialog.svelte');
      Enc2DialogComp = mod.default;
    }
    enc2DialogOpen = true;
  }

  const backupTabs = $derived<UiTabItem[]>([
    { id: 'backups', label: 'Backups', icon: 'archive', count: backups.length || undefined },
    { id: 'schedules', label: 'Schedules', icon: 'clock' },
  ]);

  function formatTimestamp(raw: string): string {
    if (!raw) return '';
    const d = new Date(raw);
    if (Number.isNaN(d.getTime())) return raw;
    return d.toLocaleString(undefined, { dateStyle: 'short', timeStyle: 'short' });
  }

  function backupExtTag(name: string): string {
    const lower = name.toLowerCase();
    if (lower.endsWith('.sqlite.bak') || lower.endsWith('.db.bak') || lower.endsWith('.sqlite3.bak')) {
      return '.sqlite.bak';
    }
    if (lower.endsWith('.sql.gz.enc')) return '.sql.gz.enc';
    if (lower.endsWith('.sql.gz')) return '.sql.gz';
    if (lower.endsWith('.sql')) return '.sql';
    if (lower.endsWith('.bak')) return '.bak';
    return 'file';
  }

  function isEncryptedBackup(name: string): boolean {
    return name.toLowerCase().endsWith('.sql.gz.enc');
  }

  function openEncryptedRestore(path = '') {
    encInitialPath = path;
    encDialogOpen = true;
  }

  function isSQLDump(name: string): boolean {
    const lower = name.toLowerCase();
    return lower.endsWith('.sql') || lower.endsWith('.sql.gz');
  }

  function matchesActiveDB(b: BackupInfo, conn: DBConnection | null): boolean {
    if (!conn) return false;
    const hay = b.name.toLowerCase();
    const candidates: string[] = [];
    if (conn.label.trim()) {
      const slug = conn.label
        .trim()
        .toLowerCase()
        .replace(/[^a-z0-9]+/g, '-')
        .replace(/^-|-$/g, '');
      candidates.push(conn.label.trim().toLowerCase());
      if (slug) candidates.push(slug);
    }
    if (conn.databaseName.trim()) candidates.push(conn.databaseName.trim().toLowerCase());
    if (conn.filePath.trim()) {
      const base = conn.filePath.split(/[/\\]/).pop() ?? '';
      const stem = base.replace(/\.(sqlite3|sqlite|db)$/i, '').toLowerCase();
      if (stem) candidates.push(stem);
    }
    return candidates.some((c) => c.length >= 2 && hay.includes(c));
  }

  const visibleBackups = $derived.by(() => {
    if (!matchActiveOnly || !active) return backups;
    return backups.filter((b) => matchesActiveDB(b, active));
  });
</script>

<section class="wb-pane backups-pane">
  <div class="sub-bar">
    <div class="row-gap-sm min-w-0">
      <UiTabs
        variant="segmented"
        size="sm"
        ariaLabel="Backup views"
        items={backupTabs}
        value={viewTab}
        onValueChange={(v) => (viewTab = v === 'schedules' ? 'schedules' : 'backups')}
      />
      {#if viewTab === 'backups'}
        <span class="mono muted sub-meta">
          {visibleBackups.length}{matchActiveOnly ? ` / ${backups.length}` : ''}
        </span>
      {/if}
    </div>
    {#if viewTab === 'backups'}
      <div class="row-gap-sm">
        {#if active}
          <UiButton
            size="sm"
            title="Stream-export encrypted DEV0ENC2 backup using an OS keyring passphrase reference"
            onclick={() => void openEnc2Dialog('export')}
          >
            Stream enc v2…
          </UiButton>
          <UiButton
            size="sm"
            disabled={active.readOnly}
            title={active.readOnly
              ? 'Restore disabled on read-only connection'
              : 'Restore encrypted .sql.gz.enc backup (DEV0ENC1 / DEV0ENC2)'}
            onclick={() => openEncryptedRestore('')}
          >
            Restore encrypted…
          </UiButton>
          <UiButton
            size="sm"
            variant={matchActiveOnly ? 'primary' : 'ghost'}
            ariaPressed={matchActiveOnly}
            onclick={() => (matchActiveOnly = !matchActiveOnly)}
          >
            Active DB
          </UiButton>
        {/if}
        <UiButton size="sm" disabled={backups.length === 0 || pruning} loading={pruning} onclick={onPruneBackups}>
          {pruning ? 'Pruning…' : 'Prune old'}
        </UiButton>
      </div>
    {/if}
  </div>

  {#if viewTab === 'schedules'}
    <DbBackupSchedulesPanel {active} {onLog} />
  {:else}
    <div class="sec-scroll">
      {#if backups.length === 0}
        <UiEmptyState
          centered
          icon="archive"
          title="No backups yet"
          description="Create a Snapshot or SQL dump from the Database toolbar."
        />
      {:else if visibleBackups.length === 0}
        <UiEmptyState
          centered
          icon="archive"
          title="No matching backups"
          description={`None matched "${active?.label ?? ''}".`}
        >
          {#snippet action()}
            <UiButton size="sm" onclick={() => (matchActiveOnly = false)}>Show all backups</UiButton>
          {/snippet}
        </UiEmptyState>
      {:else}
        {#each visibleBackups as b (b.path)}
          {const ext = $derived(backupExtTag(b.name))}
          {const encrypted = $derived(isEncryptedBackup(b.name))}
          {const sqlDump = $derived(isSQLDump(b.name))}
          {const isActiveMatch = $derived(matchesActiveDB(b, active))}
          <div class="list-row">
            <div class="list-row-main">
              <div class="row-gap-sm min-w-0">
                <span class="list-row-title mono" title={b.name}>{b.name}</span>
                {#if isActiveMatch}
                  <span class="active-dot-tag">active</span>
                {/if}
              </div>
              <div class="list-row-sub">
                <UiMetaRow mono items={[ext, formatBytes(b.size), b.createdAt ? formatTimestamp(b.createdAt) : null]} />
              </div>
            </div>
            <div class="row-gap-sm backup-actions">
              {#if active && encrypted}
                <UiButton
                  size="sm"
                  disabled={active.readOnly}
                  title={active.readOnly
                    ? 'Restore disabled on read-only connection'
                    : `Restore ${b.name} via OS keyring`}
                  onclick={() => void openEnc2Dialog('restore', b.path)}
                >
                  Keyring restore
                </UiButton>
                <UiButton
                  size="sm"
                  disabled={active.readOnly}
                  title={active.readOnly ? 'Restore disabled on read-only connection' : `Restore encrypted ${b.name}`}
                  onclick={() => openEncryptedRestore(b.path)}
                >
                  Restore encrypted
                </UiButton>
              {:else if active?.engine === 'sqlite' && !sqlDump}
                <UiButton
                  size="sm"
                  disabled={active.readOnly}
                  title={active.readOnly ? 'Restore disabled on read-only connection' : `Restore ${b.name}`}
                  onclick={() => onRestoreBackup(b)}
                >
                  Restore
                </UiButton>
              {:else if active && onRestoreSQL && sqlDump}
                <UiButton
                  size="sm"
                  disabled={active.readOnly}
                  title={active.readOnly ? 'Restore disabled on read-only connection' : `Restore SQL dump ${b.name}`}
                  onclick={() => onRestoreSQL(b)}
                >
                  Restore SQL
                </UiButton>
              {/if}
              {#if onDeleteBackup}
                <div class="row-hover-actions">
                  <UiButton
                    variant="icon"
                    size="sm"
                    icon="trash"
                    className="danger"
                    title={`Delete ${b.name}`}
                    ariaLabel={`Delete backup ${b.name}`}
                    onclick={() => onDeleteBackup(b)}
                  />
                </div>
              {/if}
            </div>
          </div>
        {/each}
      {/if}
    </div>
  {/if}
</section>

<DbEncryptedRestoreDialog
  open={encDialogOpen}
  initialPath={encInitialPath}
  {active}
  onClose={() => (encDialogOpen = false)}
  onRestored={onEncryptedRestored}
  {onLog}
/>

{#if Enc2DialogComp && enc2DialogOpen}
  <Enc2DialogComp
    open={enc2DialogOpen}
    mode={enc2Mode}
    initialPath={enc2InitialPath}
    {active}
    onClose={() => (enc2DialogOpen = false)}
    onDone={enc2Mode === 'export' ? () => onBackupExported?.() : onEncryptedRestored}
    {onLog}
  />
{/if}

<style>
  .backups-pane {
    flex: 1;
    min-width: 0;
    min-height: 0;
  }
  .sub-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    min-height: 36px;
    padding: 4px 12px;
    background: var(--bg);
    border-bottom: 1px solid var(--border);
    flex: none;
    min-width: 0;
  }
  .sub-meta {
    font-size: 0.8571rem;
  }
  .sec-scroll {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
  }
  .active-dot-tag {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--accent);
    flex: none;
  }
  .backup-actions {
    flex: none;
  }
</style>
