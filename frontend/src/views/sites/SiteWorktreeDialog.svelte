<script lang="ts">
  import { untrack } from 'svelte';
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiDialog, UiFormField, UiSelect, type UiSelectItem } from '../../components/ui';
  import type { DBConnection, Site } from '../../lib/types';
  import { databaseApi } from '../../modules/database/api';
  import { sitesApi, type WorktreeStack } from '../../modules/sites/api';
  import { isProdDbEnv, worktreeSlug } from './sitesViewHelpers';

  interface Props {
    open: boolean;
    site: Site | null;
    initialBranch?: string;
    gitBranches?: string[];
    onClose: () => void;
    onProvisioned?: (stack: WorktreeStack) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { open, site, initialBranch = '', gitBranches = [], onClose, onProvisioned, onLog }: Props = $props();

  let branch = $state('');
  let cloneDb = $state(false);
  let dbConnId = $state('');
  let enableTls = $state(true);
  let skipTemplate = $state(false);
  let runHooks = $state(false);
  let redisPrefix = $state('');
  let dbConnections = $state.raw<DBConnection[]>([]);
  let loadingConns = $state(false);
  let busy = $state(false);
  let errMsg = $state('');

  const sqlConnections = $derived(dbConnections.filter((c) => c.engine.toLowerCase() !== 'redis'));
  const selectedConn = $derived(sqlConnections.find((c) => c.id === dbConnId) ?? null);
  const selectedConnIsProd = $derived(Boolean(selectedConn && isProdDbEnv(selectedConn.env)));
  const slug = $derived(branch.trim() ? worktreeSlug(branch) : '');
  const previewDomain = $derived(site && slug ? `${slug}.${site.domain}` : '');
  const scheme = $derived(enableTls || site?.tlsEnabled ? 'https' : 'http');
  const defaultRedisPrefix = $derived(slug && cloneDb ? `${slug.replaceAll('-', '_')}_` : '');
  const branchItems = $derived<UiSelectItem[]>(gitBranches.map((br) => ({ value: br, label: br })));
  const dbConnItems = $derived<UiSelectItem[]>([
    { value: '', label: 'Auto-detect local SQLite from .env' },
    ...sqlConnections.map((c) => ({
      value: c.id,
      label: `${c.label} (${c.engine}${c.env ? ` · ${c.env}` : ''})${isProdDbEnv(c.env) ? ' [PROD — refused]' : ''}`,
    })),
  ]);
  const canSubmit = $derived(Boolean(site && branch.trim() && !busy && !(cloneDb && selectedConnIsProd)));

  async function loadDBConnections() {
    loadingConns = true;
    try {
      dbConnections = await databaseApi.listDBConnections();
    } catch {
      dbConnections = [];
    } finally {
      loadingConns = false;
    }
  }

  $effect(() => {
    if (open) {
      untrack(() => {
        branch = initialBranch || '';
        cloneDb = false;
        dbConnId = '';
        enableTls = site?.tlsEnabled ?? true;
        skipTemplate = false;
        runHooks = false;
        redisPrefix = '';
        errMsg = '';
        busy = false;
        void loadDBConnections();
      });
    }
  });

  async function handleSubmit() {
    if (!site || !canSubmit) return;
    const cleanBranch = branch.trim();
    if (cloneDb && selectedConnIsProd && selectedConn) {
      errMsg = `Refusing to clone database from production connection "${selectedConn.label}" (env="${selectedConn.env}").`;
      return;
    }
    busy = true;
    errMsg = '';
    try {
      const stack = await sitesApi.provisionWorktreeStack({
        site: site.domain,
        branch: cleanBranch,
        cloneDb,
        dbConnId: cloneDb && dbConnId ? dbConnId : undefined,
        enableTls,
        redisPrefix: redisPrefix.trim() || undefined,
        runHooks,
        skipTemplate,
      });
      onLog('worktree', 'ok', `Provisioned ${stack.domain}${stack.clonedDb ? ` (DB: ${stack.clonedDb})` : ''}`);
      onProvisioned?.(stack);
      onClose();
    } catch (err) {
      const msg = String(err);
      errMsg = msg;
      onLog('worktree', 'err', msg);
    } finally {
      busy = false;
    }
  }
</script>

<UiDialog
  {open}
  title="Launch Worktree Stack"
  description={site
    ? `Create an isolated Git worktree environment for ${site.domain} with its own local domain and .env.`
    : 'Select a site first.'}
  width="500px"
  dismissible={!busy}
  initialFocus="#wt-stack-branch"
  {onClose}
>
  <form
    class="stack wt-form"
    onsubmit={(e) => {
      e.preventDefault();
      void handleSubmit();
    }}
  >
    {#if branchItems.length > 0}
      <UiFormField label="Existing branch (optional)" forId="wt-stack-branch-pick">
        <UiSelect
          id="wt-stack-branch-pick"
          fullWidth
          mono
          disabled={busy}
          placeholder="Choose a branch or type below…"
          items={branchItems}
          value={gitBranches.includes(branch) ? branch : ''}
          onValueChange={(next) => {
            branch = next;
          }}
        />
      </UiFormField>
    {/if}

    <UiFormField
      label="Branch name"
      forId="wt-stack-branch"
      required
      hint={previewDomain ? `URL: ${scheme}://${previewDomain}` : 'Domain will be <branch-slug>.<site>.'}
    >
      <input
        id="wt-stack-branch"
        class="ui-input mono w-full"
        type="text"
        placeholder="feat/checkout-v2"
        disabled={busy}
        bind:value={branch}
      />
    </UiFormField>

    <div class="wt-toggles">
      <label class="wt-check">
        <input type="checkbox" disabled={busy} bind:checked={enableTls} />
        <span>Enable HTTPS with a local leaf TLS certificate</span>
      </label>

      <label class="wt-check">
        <input type="checkbox" disabled={busy} bind:checked={cloneDb} />
        <span>Clone isolated database for this branch (non-prod only)</span>
      </label>

      <label class="wt-check">
        <input type="checkbox" disabled={busy} bind:checked={skipTemplate} />
        <span>Skip <code>.dev0.json</code> worktree template defaults</span>
      </label>

      <label class="wt-check">
        <input type="checkbox" disabled={busy || skipTemplate} bind:checked={runHooks} />
        <span>Run trusted <code>postCreate</code> template hooks</span>
      </label>
    </div>

    {#if cloneDb}
      <UiFormField
        label="Source database connection"
        forId="wt-stack-db-conn"
        hint={loadingConns ? 'Loading saved connections…' : 'Clones are strictly blocked on production environments.'}
      >
        <UiSelect
          id="wt-stack-db-conn"
          fullWidth
          disabled={busy || loadingConns}
          items={dbConnItems}
          value={dbConnId}
          onValueChange={(next) => {
            dbConnId = next;
            errMsg = '';
          }}
        />
      </UiFormField>

      {#if selectedConnIsProd && selectedConn}
        <div class="wt-alert err" role="alert">
          <Icon name="shield" size={14} />
          <span>
            Refusing to clone database from production connection
            <strong class="mono">{selectedConn.label}</strong>
            (env=<span class="mono">{selectedConn.env}</span>). Pick a local, dev, or staging connection instead.
          </span>
        </div>
      {/if}

      <UiFormField
        label="Redis prefix override (optional)"
        forId="wt-stack-redis-prefix"
        hint={defaultRedisPrefix ? `Defaults to "${defaultRedisPrefix}" when blank.` : 'Isolates cache/queue keys.'}
      >
        <input
          id="wt-stack-redis-prefix"
          class="ui-input mono w-full"
          type="text"
          placeholder={defaultRedisPrefix || 'feat_branch_'}
          disabled={busy}
          bind:value={redisPrefix}
        />
      </UiFormField>
    {/if}

    {#if errMsg}
      <div class="wt-alert err" role="alert">
        <Icon name="alert-triangle" size={14} />
        <span class="wt-err-text">{errMsg}</span>
      </div>
    {/if}

    <div class="form-actions">
      <UiButton size="sm" variant="ghost" disabled={busy} onclick={onClose}>Cancel</UiButton>
      <UiButton type="submit" size="sm" variant="primary" icon="layers" loading={busy} disabled={!canSubmit}>
        {busy ? 'Provisioning…' : 'Launch stack'}
      </UiButton>
    </div>
  </form>
</UiDialog>

<style>
  .wt-form {
    gap: 12px;
  }
  .wt-toggles {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--bg-deep);
  }
  .wt-check {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    font-size: 0.8571rem;
    color: var(--text-2);
    cursor: pointer;
  }
  .wt-check input[type='checkbox'] {
    accent-color: var(--accent);
  }
  .wt-alert {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    padding: 8px 10px;
    border-radius: var(--radius-md);
    font-size: 0.8571rem;
    line-height: 1.4;
  }
  .wt-alert.err {
    border: 1px solid var(--red-border);
    background: var(--red-bg);
    color: var(--red);
  }
  .wt-err-text {
    overflow-wrap: anywhere;
  }
</style>
