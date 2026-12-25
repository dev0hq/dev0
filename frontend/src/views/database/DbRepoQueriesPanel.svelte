<script lang="ts">
  import { UiAlertDialog, UiButton, UiEmptyState } from '../../components/ui';
  import { loadPref, savePref } from '../../lib/ui';
  import { databaseApi, type WorkspaceSQLQuery } from '../../modules/database/api';

  interface Props {
    open: boolean;
    connLabel?: string;
    activeDatabase?: string;
    currentSql: string;
    onLoadSql: (sql: string, title: string) => void;
    onClose: () => void;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let { open, connLabel = '', activeDatabase = '', currentSql, onLoadSql, onClose, onLog }: Props = $props();

  let projectDir = $state(loadPref('dbRepoQueriesDir', ''));
  let items = $state.raw<WorkspaceSQLQuery[]>([]);
  let loading = $state(false);
  let saving = $state(false);
  let errMsg = $state('');
  let search = $state('');
  let name = $state('');
  let fileName = $state('');
  let folder = $state('');
  let description = $state('');
  let deleteTarget = $state<WorkspaceSQLQuery | null>(null);
  let loadedDir: string | null = null;
  let reqSeq = 0;

  const filtered = $derived.by(() => {
    const q = search.trim().toLowerCase();
    if (!q) return items;
    return items.filter(
      (it) =>
        it.name.toLowerCase().includes(q) ||
        it.fileName.toLowerCase().includes(q) ||
        (it.folder ?? '').toLowerCase().includes(q) ||
        it.sql.toLowerCase().includes(q),
    );
  });

  const grouped = $derived.by(() => {
    const map = new Map<string, WorkspaceSQLQuery[]>();
    for (const it of filtered) {
      const key = it.folder?.trim() || 'Root';
      const bucket = map.get(key) ?? [];
      bucket.push(it);
      map.set(key, bucket);
    }
    return [...map.entries()].sort(([a], [b]) => a.localeCompare(b));
  });

  function slugFileName(rawName: string): string {
    const base = rawName
      .trim()
      .toLowerCase()
      .replace(/[^a-z0-9_-]+/g, '-')
      .replace(/^-+|-+$/g, '');
    return base ? `${base}.sql` : '';
  }

  async function refresh(dirOverride?: string) {
    const dir = (dirOverride ?? projectDir).trim();
    if (!dir) {
      items = [];
      loadedDir = '';
      return;
    }
    savePref('dbRepoQueriesDir', dir);
    const seq = ++reqSeq;
    loading = true;
    errMsg = '';
    try {
      const next = await databaseApi.listWorkspaceSQLQueries(dir);
      if (seq !== reqSeq) return;
      items = next;
      loadedDir = dir;
    } catch (err) {
      if (seq !== reqSeq) return;
      errMsg = String(err);
      onLog?.('db', 'err', `Failed to load .dev0/queries: ${errMsg}`);
    } finally {
      if (seq === reqSeq) loading = false;
    }
  }

  async function handleSave() {
    const dir = projectDir.trim();
    const cleanName = name.trim();
    const sqlText = currentSql.trim();
    if (!dir || !cleanName || !sqlText) return;
    const cleanFile = fileName.trim() || slugFileName(cleanName);
    saving = true;
    errMsg = '';
    try {
      await databaseApi.saveWorkspaceSQLQuery(dir, {
        fileName: cleanFile,
        name: cleanName,
        folder: folder.trim() || undefined,
        description: description.trim() || undefined,
        connection: connLabel || undefined,
        database: activeDatabase || undefined,
        sql: sqlText,
      });
      name = '';
      fileName = '';
      description = '';
      onLog?.('db', 'ok', `Saved repo query "${cleanName}" to .dev0/queries/${cleanFile}`);
      await refresh(dir);
    } catch (err) {
      errMsg = String(err);
      onLog?.('db', 'err', `Failed to save repo query: ${errMsg}`);
    } finally {
      saving = false;
    }
  }

  async function confirmDelete() {
    const tgt = deleteTarget;
    deleteTarget = null;
    const dir = projectDir.trim();
    if (!tgt || !dir) return;
    errMsg = '';
    try {
      await databaseApi.deleteWorkspaceSQLQuery(dir, tgt.fileName);
      items = items.filter((q) => q.fileName !== tgt.fileName);
      onLog?.('db', 'ok', `Deleted repo query "${tgt.fileName}"`);
    } catch (err) {
      errMsg = String(err);
      onLog?.('db', 'err', `Failed to delete repo query: ${errMsg}`);
    }
  }

  $effect(() => {
    if (!open) {
      reqSeq++;
      return;
    }
    const dir = projectDir.trim();
    if (dir && loadedDir !== dir) {
      void refresh(dir);
    }
  });
</script>

{#if open}
  <aside class="rq-drawer" aria-label="Repository SQL queries">
    <div class="wb-pane-head rq-head">
      <strong class="rq-title mono">.dev0/queries</strong>
      <div class="row-gap-sm">
        <UiButton
          variant="icon"
          size="sm"
          icon="refresh"
          disabled={loading || !projectDir.trim()}
          ariaLabel="Refresh repo SQL queries"
          onclick={() => void refresh()}
        />
        <UiButton variant="icon" size="sm" icon="close" ariaLabel="Close repo SQL queries" onclick={onClose} />
      </div>
    </div>

    <form
      class="rq-dir-form"
      onsubmit={(e) => {
        e.preventDefault();
        void refresh();
      }}
    >
      <input
        class="rq-in mono"
        type="text"
        placeholder="Workspace project path…"
        aria-label="Workspace project directory"
        bind:value={projectDir}
      />
      <UiButton size="sm" type="submit" disabled={loading || !projectDir.trim()}>Load</UiButton>
    </form>

    <form
      class="rq-form"
      onsubmit={(e) => {
        e.preventDefault();
        void handleSave();
      }}
    >
      <input class="rq-in" type="text" placeholder="Query name" aria-label="Repo query name" bind:value={name} />
      <div class="rq-row2">
        <input
          class="rq-in mono"
          type="text"
          placeholder="file.sql (auto)"
          aria-label="Repo query filename"
          bind:value={fileName}
        />
        <input class="rq-in" type="text" placeholder="Folder" aria-label="Repo query folder" bind:value={folder} />
      </div>
      <input
        class="rq-in"
        type="text"
        placeholder="Description (optional)"
        aria-label="Repo query description"
        bind:value={description}
      />
      <UiButton
        size="sm"
        type="submit"
        icon="save"
        disabled={saving || !projectDir.trim() || !name.trim() || !currentSql.trim()}
        loading={saving}
      >
        Save current SQL to repo
      </UiButton>
    </form>

    <div class="rq-search-wrap">
      <input
        class="rq-in"
        type="text"
        placeholder="Filter repo queries…"
        aria-label="Filter repo queries"
        bind:value={search}
      />
    </div>

    {#if errMsg}
      <div class="inline-banner err" role="alert">
        <span class="err-text">{errMsg}</span>
        <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={() => (errMsg = '')} />
      </div>
    {/if}

    <div class="rq-list">
      {#if !projectDir.trim()}
        <UiEmptyState
          icon="file-text"
          title="Set workspace path"
          description="Enter a project directory to browse and commit .dev0/queries/*.sql files."
        />
      {:else if !loading && grouped.length === 0}
        <UiEmptyState
          icon="file-text"
          title="No repo queries"
          description="Save the active SQL buffer to create a version-controlled .dev0/queries/*.sql file."
        />
      {:else}
        {#each grouped as [groupName, list] (groupName)}
          <div class="rq-group">
            <div class="rq-group-head">{groupName}</div>
            {#each list as q (q.fileName)}
              <div class="rq-row">
                <button
                  type="button"
                  class="rq-row-btn"
                  title={q.description || q.sql}
                  onclick={() => onLoadSql(q.sql, q.name || q.fileName)}
                >
                  <span class="rq-row-title truncate">{q.name || q.fileName}</span>
                  <span class="rq-row-meta mono truncate">{q.fileName}{q.database ? ` · ${q.database}` : ''}</span>
                </button>
                <UiButton
                  variant="icon"
                  size="sm"
                  icon="trash"
                  title={`Delete ${q.fileName}`}
                  ariaLabel={`Delete ${q.fileName}`}
                  onclick={() => (deleteTarget = q)}
                />
              </div>
            {/each}
          </div>
        {/each}
      {/if}
    </div>
  </aside>
{/if}

<UiAlertDialog
  open={deleteTarget !== null}
  title="Delete repo SQL file?"
  description={deleteTarget ? `Remove .dev0/queries/${deleteTarget.fileName} from disk?` : ''}
  onClose={() => (deleteTarget = null)}
>
  {#snippet actions()}
    <UiButton onclick={() => (deleteTarget = null)}>Cancel</UiButton>
    <UiButton variant="danger" onclick={() => void confirmDelete()}>Delete</UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .rq-drawer {
    width: min(296px, 40vw);
    min-width: 210px;
    flex: none;
    height: 100%;
    border-left: 1px solid var(--border);
    background: var(--bg);
    display: flex;
    flex-direction: column;
    min-height: 0;
  }
  .rq-head {
    min-height: 34px;
  }
  .rq-title {
    font-size: 0.8571rem;
    font-weight: 600;
  }
  .rq-dir-form {
    display: flex;
    gap: 6px;
    padding: 8px 10px;
    border-bottom: 1px solid var(--border);
  }
  .rq-form {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 8px 10px;
    border-bottom: 1px solid var(--border);
  }
  .rq-row2 {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 6px;
  }
  .rq-search-wrap {
    padding: 6px 10px;
    border-bottom: 1px solid var(--border);
  }
  .rq-in {
    width: 100%;
    height: var(--input-h-sm);
    padding: 0 8px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
    color: var(--text);
    font-size: 0.8571rem;
    min-width: 0;
  }
  .rq-in:focus-visible {
    outline: 2px solid transparent;
    outline-offset: -2px;
    border-color: var(--accent-border);
    box-shadow: var(--focus-ring);
  }
  .rq-list {
    flex: 1;
    min-height: 0;
    overflow: auto;
    padding: 6px 8px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .rq-group {
    display: flex;
    flex-direction: column;
    gap: 3px;
  }
  .rq-group-head {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
    padding: 4px 4px 0;
  }
  .rq-row {
    display: flex;
    align-items: center;
    gap: 4px;
    border-radius: var(--radius-sm);
    padding: 4px 4px 4px 6px;
  }
  .rq-row:hover {
    background: var(--surface-2);
  }
  .rq-row-btn {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 2px;
    background: transparent;
    border: none;
    padding: 0;
    color: var(--text);
    text-align: left;
    cursor: pointer;
  }
  .rq-row-title {
    font-size: 0.8571rem;
    font-weight: 500;
    width: 100%;
  }
  .rq-row-meta {
    font-size: 0.7143rem;
    color: var(--muted);
    width: 100%;
  }
  .err-text {
    overflow-wrap: anywhere;
    min-width: 0;
    flex: 1;
  }
</style>
