<script lang="ts">
  import { UiAlertDialog, UiButton, UiEmptyState, UiMetaRow } from '../../components/ui';
  import type { DBConnection } from '../../lib/types';
  import { databaseApi, type DBBackupSchedule } from '../../modules/database/api';
  import DbBackupScheduleForm from './DbBackupScheduleForm.svelte';
  import { formatBytes } from './dbHelpers';

  interface Props {
    active: DBConnection | null;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let { active, onLog }: Props = $props();

  let schedules = $state.raw<DBBackupSchedule[]>([]);
  let loading = $state(false);
  let saving = $state(false);
  let runningId = $state('');
  let errMsg = $state('');
  let noticeMsg = $state('');
  let formOpen = $state(false);
  let deleteTarget = $state<DBBackupSchedule | null>(null);

  let editingId = $state('');
  let editingPassRef = $state('');
  let label = $state('');
  let cron = $state('0 2 * * *');
  let backupDir = $state('');
  let keepLast = $state(7);
  let enabled = $state(true);
  let passphrase = $state('');

  let loadedConnId = '';
  let reqSeq = 0;

  function openNew() {
    editingId = '';
    editingPassRef = '';
    label = active ? `${active.label} encrypted backup` : '';
    cron = '0 2 * * *';
    backupDir = '';
    keepLast = 7;
    enabled = true;
    passphrase = '';
    errMsg = '';
    noticeMsg = '';
    formOpen = true;
  }

  function openEdit(sched: DBBackupSchedule) {
    editingId = sched.id;
    editingPassRef = sched.passphraseRef;
    label = sched.label;
    cron = sched.cron;
    backupDir = sched.backupDir;
    keepLast = sched.retention > 0 ? sched.retention : 7;
    enabled = sched.enabled;
    passphrase = '';
    errMsg = '';
    noticeMsg = '';
    formOpen = true;
  }

  async function refresh(connIdOverride?: string) {
    const cid = connIdOverride ?? active?.id ?? '';
    if (!cid) {
      schedules = [];
      loadedConnId = '';
      return;
    }
    const seq = ++reqSeq;
    loading = true;
    errMsg = '';
    try {
      const next = await databaseApi.listDBBackupSchedules(cid);
      if (seq !== reqSeq) return;
      schedules = next;
      loadedConnId = cid;
    } catch (err) {
      if (seq !== reqSeq) return;
      errMsg = String(err);
      onLog?.('db', 'err', `Failed to load backup schedules: ${errMsg}`);
    } finally {
      if (seq === reqSeq) loading = false;
    }
  }

  async function handleSave() {
    if (!active) return;
    if (!editingId && !passphrase.trim()) {
      errMsg = 'An encryption passphrase is required for a new backup schedule.';
      return;
    }
    saving = true;
    errMsg = '';
    noticeMsg = '';
    const secret = passphrase;
    try {
      const saved = await databaseApi.saveDBBackupSchedule(
        {
          id: editingId,
          connectionId: active.id,
          label: label.trim() || `${active.label} encrypted backup`,
          cron: cron.trim(),
          backupDir: backupDir.trim(),
          retention: Math.min(365, Math.max(1, Math.round(Number(keepLast) || 7))),
          passphraseRef: editingPassRef,
          enabled,
          createdAt: '',
          updatedAt: '',
        },
        secret,
      );
      passphrase = '';
      formOpen = false;
      noticeMsg = `Saved schedule "${saved.label}". Passphrase stored in OS keyring.`;
      onLog?.('db', 'ok', noticeMsg);
      await refresh(active.id);
    } catch (err) {
      errMsg = String(err);
      onLog?.('db', 'err', `Failed to save backup schedule: ${errMsg}`);
    } finally {
      saving = false;
    }
  }

  async function handleRunNow(sched: DBBackupSchedule) {
    if (runningId) return;
    runningId = sched.id;
    errMsg = '';
    noticeMsg = '';
    try {
      const res = await databaseApi.runDBBackupScheduleNow(sched.id);
      noticeMsg = `Backed up ${res.fileName} (${res.rows} rows, ${formatBytes(res.bytes)}, ${res.durationMs} ms).`;
      onLog?.('db', 'ok', noticeMsg);
      await refresh(active?.id);
    } catch (err) {
      errMsg = String(err);
      onLog?.('db', 'err', `Scheduled backup failed: ${errMsg}`);
      await refresh(active?.id);
    } finally {
      runningId = '';
    }
  }

  async function confirmDelete() {
    const tgt = deleteTarget;
    deleteTarget = null;
    if (!tgt) return;
    errMsg = '';
    noticeMsg = '';
    try {
      await databaseApi.deleteDBBackupSchedule(tgt.id);
      schedules = schedules.filter((s) => s.id !== tgt.id);
      if (editingId === tgt.id) formOpen = false;
      onLog?.('db', 'ok', `Deleted backup schedule "${tgt.label}" and removed its keyring passphrase.`);
    } catch (err) {
      errMsg = String(err);
      onLog?.('db', 'err', `Failed to delete backup schedule: ${errMsg}`);
    }
  }

  function formatTs(raw?: string): string {
    if (!raw) return 'Never run';
    const d = new Date(raw);
    return Number.isNaN(d.getTime()) ? raw : d.toLocaleString(undefined, { dateStyle: 'short', timeStyle: 'short' });
  }

  $effect(() => {
    const cid = active?.id ?? '';
    if (cid !== loadedConnId) {
      formOpen = false;
      passphrase = '';
      noticeMsg = '';
      void refresh(cid);
    }
  });
</script>

<div class="bs-root">
  <div class="bs-bar">
    <span class="mono muted bs-meta">
      {schedules.length} encrypted schedule{schedules.length === 1 ? '' : 's'}
    </span>
    <div class="row-gap-sm">
      <UiButton size="sm" variant="ghost" icon="refresh" disabled={!active || loading} onclick={() => void refresh()}>
        Refresh
      </UiButton>
      <UiButton size="sm" variant="primary" icon="plus" disabled={!active} onclick={openNew}>New schedule</UiButton>
    </div>
  </div>

  {#if errMsg}
    <div class="inline-banner err" role="alert">
      <span class="flex-1 min-w-0">{errMsg}</span>
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={() => (errMsg = '')} />
    </div>
  {/if}
  {#if noticeMsg}
    <div class="inline-banner ok" role="status">
      <span class="flex-1 min-w-0">{noticeMsg}</span>
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss notice" onclick={() => (noticeMsg = '')} />
    </div>
  {/if}

  {#if formOpen}
    <DbBackupScheduleForm
      {editingId}
      bind:label
      bind:cron
      bind:backupDir
      bind:keepLast
      bind:enabled
      bind:passphrase
      {saving}
      onSubmit={() => void handleSave()}
      onCancel={() => ((formOpen = false), (passphrase = ''))}
    />
  {/if}

  <div class="bs-list">
    {#if !active}
      <UiEmptyState
        centered
        icon="clock"
        title="No connection selected"
        description="Select a SQL connection to manage encrypted backup schedules."
      />
    {:else if !loading && schedules.length === 0}
      <UiEmptyState
        centered
        icon="clock"
        title="No backup schedules"
        description="Automate DEV0ENC1 encrypted backups with retention and OS keyring passphrase storage."
      />
    {:else}
      {#each schedules as s (s.id)}
        <div class="list-row">
          <div class="list-row-main">
            <div class="row-gap-sm min-w-0">
              <span class="list-row-title truncate">{s.label}</span>
              <span class={['badge mono', { off: Boolean(!s.enabled) }]}>{s.enabled ? 'enabled' : 'paused'}</span>
              {#if s.lastStatus === 'ok'}
                <span class="badge ok mono">last: ok</span>
              {:else if s.lastStatus === 'error'}
                <span class="badge err mono" title={s.lastError || 'Backup failed'}>last: error</span>
              {/if}
            </div>
            <div class="list-row-sub">
              <UiMetaRow
                mono
                items={[
                  s.cron,
                  `keep ${s.retention}`,
                  s.passphraseRef ? 'keyring ref set' : 'no keyring ref',
                  `last: ${formatTs(s.lastRunAt)}`,
                ]}
              />
            </div>
            {#if s.backupDir}
              <div class="bs-dir mono muted truncate" title={s.backupDir}>{s.backupDir}</div>
            {/if}
            {#if s.lastError && s.lastStatus === 'error'}
              <div class="bs-err mono">{s.lastError}</div>
            {/if}
          </div>
          <div class="row-gap-sm bs-actions">
            <UiButton
              size="sm"
              icon="play"
              disabled={runningId !== ''}
              loading={runningId === s.id}
              onclick={() => void handleRunNow(s)}
            >
              {runningId === s.id ? 'Running…' : 'Run now'}
            </UiButton>
            <UiButton variant="icon" size="sm" icon="edit" ariaLabel={`Edit ${s.label}`} onclick={() => openEdit(s)} />
            <UiButton
              variant="icon"
              size="sm"
              icon="trash"
              className="danger"
              ariaLabel={`Delete ${s.label}`}
              onclick={() => (deleteTarget = s)}
            />
          </div>
        </div>
      {/each}
    {/if}
  </div>
</div>

<UiAlertDialog
  open={deleteTarget !== null}
  title="Delete backup schedule?"
  description={deleteTarget
    ? `Remove "${deleteTarget.label}" and delete its stored passphrase from your OS keyring?`
    : ''}
  onClose={() => (deleteTarget = null)}
>
  {#snippet actions()}
    <UiButton onclick={() => (deleteTarget = null)}>Cancel</UiButton>
    <UiButton variant="danger" onclick={() => void confirmDelete()}>Delete</UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .bs-root {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }
  .bs-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    min-height: 36px;
    padding: 4px 12px;
    background: var(--bg);
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .bs-meta {
    font-size: 0.8571rem;
  }
  .bs-list {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
  }
  .bs-dir,
  .bs-err {
    font-size: 0.7143rem;
    margin-top: 2px;
  }
  .bs-err {
    color: var(--red);
    overflow-wrap: anywhere;
  }
  .bs-actions {
    flex: none;
  }
  .badge.ok {
    color: var(--teal);
    background: var(--teal-bg);
  }
  .badge.err {
    color: var(--red);
    background: var(--red-bg);
  }
</style>
